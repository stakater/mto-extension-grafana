package e2e

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiclient "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/utils"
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
		lastLines bytes.Buffer // ring-ish buffer of last few KB of PF logs (kept in memory)
	}
)

const (
	grafanaSvcNamespace = "telemetry"
	grafanaSvcName      = "grafana-service"
	grafanaSvcPort      = 3000

	extNamespace = "mto-extension-grafana-system"
	extName      = "grafana-sample"
)

func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	_, _ = fmt.Fprintf(GinkgoWriter, "Starting mto-extension-grafana suite\n")
	RunSpecs(t, "e2e suite")
}

// safeRepoRelative replicates repoRelative but returns (path, error) instead of panicking.
func safeRepoRelative(p string) (string, error) {
	// 1) Try as given (works if CWD = repo root)
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		return p, nil
	}

	// 2) Try from repo root = dirname(this file)/../..
	_, file, _, _ := runtime.Caller(0)
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	alt := filepath.Join(repoRoot, p)
	if fi, err := os.Stat(alt); err == nil && !fi.IsDir() {
		return alt, nil
	}

	return "", fmt.Errorf("cannot find path: %s (checked %s and %s)", p, p, alt)
}

func resolveExtManifest() (string, error) {
	paths := []string{
		"test/manifests/grafana-extension.yaml",
	}
	var lastErr error
	for _, p := range paths {
		if abs, err := safeRepoRelative(p); err == nil {
			return abs, nil
		} else {
			lastErr = err
		}
	}
	return "", fmt.Errorf("grafana extension manifest not found; last error: %v", lastErr)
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
		// Fail early if a stale PF left the port bound.
		ln, e := net.Listen("tcp", "127.0.0.1:13000")
		if e != nil {
			return fmt.Errorf("local port 13000 busy: %w", e)
		}
		_ = ln.Close()

		ctx, cancel := context.WithCancel(context.Background())
		pf.cancel = cancel

		args := []string{
			"-n", grafanaSvcNamespace,
			"port-forward",
			"service/" + grafanaSvcName,
			fmt.Sprintf("%d:%d", 13000, grafanaSvcPort),
			"--address=127.0.0.1",
		}
		cmd := exec.CommandContext(ctx, "kubectl", args...)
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

		if err := cmd.Start(); err != nil {
			cancel()
			return err
		}
		pf.cmd = cmd

		// Drain function: read lines and keep only a small tail in memory.
		drain := func(r io.Reader) {
			defer pf.drainWg.Done()
			sc := bufio.NewScanner(r)
			// avoid "token too long" on bursts
			const max = 256 * 1024
			buf := make([]byte, 64*1024)
			sc.Buffer(buf, max)
			for sc.Scan() {
				line := sc.Bytes()
				if pf.lastLines.Len() > 4096 {
					pf.lastLines.Reset()
				}
				pf.lastLines.Write(line)
				pf.lastLines.WriteByte('\n')
			}
			_ = sc.Err()
		}

		pf.drainWg.Add(2)
		go drain(stdout)
		go drain(stderr)

		return nil
	}

	stopPF := func() {
		if pf.cancel != nil {
			pf.cancel()
		}
		if pf.cmd != nil && pf.cmd.Process != nil && runtime.GOOS != "windows" {
			_ = syscall.Kill(-pf.cmd.Process.Pid, syscall.SIGKILL) // -pid = group
		} else if pf.cmd != nil && pf.cmd.Process != nil {
			_ = pf.cmd.Process.Kill()
		}
		pf.drainWg.Wait()
		if pf.cmd != nil {
			_ = pf.cmd.Wait()
		}
		pf.cmd = nil
		pf.cancel = nil
	}

	DeferCleanup(stopPF)
	if err := startPF(); err != nil {
		Skip(fmt.Sprintf("Grafana port-forward unavailable: %v", err))
	}

	By("waiting for Grafana /api/health via 127.0.0.1:13000")
	ctx := context.Background()
	Eventually(func(g Gomega) {
		_, err := api.GetHealth(ctx)
		// If PF died immediately, surface logs:
		if pf.cmd != nil {
			if ps := pf.cmd.ProcessState; ps != nil && ps.Exited() {
				g.Expect(fmt.Errorf("kubectl port-forward exited early")).ToNot(HaveOccurred(),
					"kubectl PF died; last lines:\n%s", pf.lastLines.String())
			}
		}
		g.Expect(err).NotTo(HaveOccurred())
	}).WithTimeout(90*time.Second).
		WithPolling(2*time.Second).
		Should(Succeed(), "Grafana /api/health should be reachable at 127.0.0.1:13000")

	By("removing the demo extension CR so the suite's CR owns the Grafana instance")
	// CI's deploy step applies grafana-ext-inline-demo.yaml BEFORE this suite
	// runs. The one-CR-per-instance guard elects the OLDEST CR as the instance
	// owner, so a pre-existing demo CR blocks grafana-sample — every spec that
	// patches grafana-sample then has no effect (aggregated-view provisioning
	// stalls) until some container happens to delete the demo CR mid-run
	// (sso_secret_mode does). Own the instance deterministically from the start;
	// containers that restore the demo CR later re-create it YOUNGER, so it
	// stays blocked and harmless.
	if demoPath, derr := safeRepoRelative("test/manifests/grafana-ext-inline-demo.yaml"); derr == nil {
		delCmd := exec.Command("kubectl", "delete", "-f", demoPath, "--ignore-not-found")
		_, err := testutils.Run(delCmd)
		Expect(err).NotTo(HaveOccurred(), "failed to delete demo extension CR %s", demoPath)
	}

	By("applying the Grafana Extension CR")
	extPath, err := resolveExtManifest()
	Expect(err).NotTo(HaveOccurred(), "cannot resolve grafana extension manifest path")
	cmd := exec.Command("kubectl", "apply", "-f", extPath)
	_, err = testutils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "kubectl apply failed for %s", extPath)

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
