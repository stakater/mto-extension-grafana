package e2e

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiclient "github.com/stakater-ab/mto-extension-grafana/internal/client"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"

	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

var (
	api     apiclient.Client
	grafana utils.Application

	pf struct {
		cmd       *exec.Cmd
		cancel    context.CancelFunc
		drainWg   sync.WaitGroup
		lastLines bytes.Buffer // ring-ish buffer for last ~few KB of logs (not printed; for local debug)
	}
)

const (
	grafanaExtManifestPath = "test/manifests/grafana-extension.yaml"
	extNamespace           = "grafana-extension-system"
	extName                = "grafana-sample"
)

func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	_, _ = fmt.Fprintf(GinkgoWriter, "Starting grafana-tenant-extension suite\n")
	RunSpecs(t, "e2e suite")
}

var _ = BeforeSuite(func() {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))

	grafana = utils.NewGrafanaInstance()

	By("fetching admin credentials from Secret (created by operator)")
	secret, err := testutils.GetSecret(grafana.GetSecretName(), grafana.GetNamespace())
	Expect(err).ToNot(HaveOccurred(), "admin Secret must exist in %s", grafana.GetNamespace())
	Expect(secret.Data[utils.GrafanaAdminUserKey]).NotTo(BeEmpty(), "GF_SECURITY_ADMIN_USER missing")
	Expect(secret.Data[utils.GrafanaAdminPasswordKey]).NotTo(BeEmpty(), "GF_SECURITY_ADMIN_PASSWORD missing")

	By("constructing Grafana API client (localhost:13000 via port-forward)")
	api = apiclient.NewHTTPClient(
		"http://127.0.0.1:13000",
		string(secret.Data[utils.GrafanaAdminUserKey]),
		string(secret.Data[utils.GrafanaAdminPasswordKey]),
	)

	By("starting kubectl port-forward (draining stdout/stderr to avoid I/O hang)")
	startPF := func() error {
		ctx, cancel := context.WithCancel(context.Background())
		pf.cancel = cancel

		args := []string{
			"-n", grafana.GetNamespace(),
			"port-forward",
			"service/" + grafana.GetName() + "-service",
			fmt.Sprintf("%d:%d", 13000, grafana.GetServicePort()),
			"--address=127.0.0.1",
		}
		cmd := exec.CommandContext(ctx, "kubectl", args...)
		// Put kubectl in its own process group so we can kill the whole thing.
		if runtime.GOOS != "windows" {
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		}

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			cancel()
			return err
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			cancel()
			return err
		}
		// Do not attach stdin.
		// cmd.Stdin = nil

		if err := cmd.Start(); err != nil {
			cancel()
			return err
		}
		pf.cmd = cmd

		// Drain function: read lines and keep only a small tail in memory.
		drain := func(r io.Reader) {
			defer pf.drainWg.Done()
			sc := bufio.NewScanner(r)
			// set a large enough buf to avoid token too long on occasional bursts
			const max = 256 * 1024
			buf := make([]byte, 64*1024)
			sc.Buffer(buf, max)
			for sc.Scan() {
				line := sc.Bytes()
				// keep last ~4KB in buffer for debugging (not printed)
				if pf.lastLines.Len() > 4096 {
					pf.lastLines.Reset()
				}
				pf.lastLines.Write(line)
				pf.lastLines.WriteByte('\n')
			}
			_ = sc.Err() // ignore; we only drain
		}

		pf.drainWg.Add(2)
		go drain(stdout)
		go drain(stderr)

		// Reap in background so Wait() later returns immediately if already exited.
		go func() { _ = cmd.Wait() }()
		return nil
	}

	stopPF := func() {
		// Idempotent
		if pf.cancel != nil {
			pf.cancel()
		}
		// Send kill to process group to ensure tunnels die.
		if pf.cmd != nil && pf.cmd.Process != nil && runtime.GOOS != "windows" {
			_ = syscall.Kill(-pf.cmd.Process.Pid, syscall.SIGKILL) // -pid = group
		} else if pf.cmd != nil && pf.cmd.Process != nil {
			_ = pf.cmd.Process.Kill()
		}
		// Wait for pipes to drain to close.
		pf.drainWg.Wait()
		if pf.cmd != nil {
			_ = pf.cmd.Wait()
		}
		pf.cmd = nil
		pf.cancel = nil
	}

	// Always tear down, even on failures/timeouts.
	DeferCleanup(stopPF)

	Expect(startPF()).To(Succeed())

	By("waiting for Grafana /api/health via 127.0.0.1:13000")
	ctx := context.Background()
	Eventually(func(g Gomega) {
		_, err := api.GetHealth(ctx)
		// If kubectl died immediately, surface that quickly:
		if pf.cmd != nil {
			if errWait := pf.cmd.ProcessState; errWait != nil && errWait.Exited() {
				g.Expect(fmt.Errorf("kubectl port-forward exited early")).ToNot(HaveOccurred(),
					"kubectl PF died; last lines:\n%s", pf.lastLines.String())
			}
		}
		g.Expect(err).NotTo(HaveOccurred())
	}).WithTimeout(90*time.Second).
		WithPolling(2*time.Second).
		Should(Succeed(), "Grafana /api/health should be reachable at 127.0.0.1:13000")

	By("applying the Grafana Extension CR")
	cmd := exec.Command("kubectl", "apply", "-f", grafanaExtManifestPath)
	_, err = testutils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "kubectl apply failed for %s", grafanaExtManifestPath)

	By("waiting for the Grafana Extension CR to exist")
	Eventually(func() error {
		_, err := testutils.NewK8SCli().
			Get("grafanas.telemetry.tenantoperator.stakater.com", extName).
			InNamespace(extNamespace).
			Do()
		return err
	}).WithTimeout(60*time.Second).
		WithPolling(2*time.Second).
		Should(Succeed(), "expected Grafana extension CR %s/%s to be created", extNamespace, extName)
})
