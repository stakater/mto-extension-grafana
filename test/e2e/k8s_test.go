//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Timeouts. The operator resyncs every 10s (--resync-interval), so a change
// made in Grafana behind its back is undone within one period.
const (
	resync         = 10 * time.Second
	settleTimeout  = 3 * time.Minute
	restartTimeout = 5 * time.Minute
	pollInterval   = time.Second
	// commandTimeout bounds a command that waits for nothing.
	commandTimeout = time.Minute
	// helmWaitTimeout is the --timeout of a helm command that waits. helm
	// gives up after it and is killed commandTimeout later, so a release is
	// never left pending by the kill.
	helmWaitTimeout = 2 * time.Minute
	// apiTimeout bounds one Kubernetes API request: a hung request would
	// otherwise block an Eventually's poll function, which Gomega can't
	// interrupt, until the suite's timeout.
	apiTimeout = 30 * time.Second
	// waitDelay is how long run waits for a command's output to close once
	// the command is killed or has exited.
	waitDelay = 10 * time.Second
)

var (
	// k8s talks to the e2e cluster only: it is built from the kubeconfig kind
	// prints for that cluster, never from the current context.
	k8s client.Client
	// kubeconfigPath is that kubeconfig on disk, for kubectl and helm.
	kubeconfigPath string
	// clusterName is the kind cluster.
	clusterName string
)

// connectCluster builds k8s from the kubeconfig kind prints for the cluster,
// and writes it to a file for kubectl and helm, but only after it checks that
// kind-config.yaml made the cluster: until then neither can reach it.
func connectCluster(ctx context.Context, dir string) {
	out, err := run(ctx, commandTimeout, kindBinary(), "get", "kubeconfig", "--name", clusterName)
	Expect(err).NotTo(HaveOccurred(), "the kind cluster %q must exist: run make setup-test-e2e", clusterName)
	cfg, err := clientcmd.RESTConfigFromKubeConfig([]byte(out))
	Expect(err).NotTo(HaveOccurred())
	cfg.QPS, cfg.Burst = 50, 100
	cfg.Timeout = apiTimeout
	s := runtime.NewScheme()
	Expect(clientgoscheme.AddToScheme(s)).To(Succeed())
	c, err := client.New(cfg, client.Options{Scheme: s})
	Expect(err).NotTo(HaveOccurred())
	nodes := &corev1.NodeList{}
	Expect(c.List(ctx, nodes)).To(Succeed(), "listing the nodes of kind cluster %q", clusterName)
	Expect(ownCluster(nodes.Items)).To(Succeed(), "refusing kind cluster %q before any change to it", clusterName)
	k8s = c
	kubeconfigPath = filepath.Join(dir, "kubeconfig")
	Expect(writeFile(kubeconfigPath, []byte(out))).To(Succeed())
}

// run runs a command and returns its standard output; the error holds
// standard error. The command is killed after timeout, or when ctx ends, so
// a hung command never holds a spec, or an Eventually, past its own timeout.
//
// The command runs in a process group of its own, and the whole group is
// killed: the children of a pipeline would otherwise outlive it and hold its
// output open, and Wait would wait for them. waitDelay bounds that wait for a
// child that left the group.
func run(ctx context.Context, timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = projectDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd.Process.Pid) }
	cmd.WaitDelay = waitDelay
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	_, _ = fmt.Fprintf(GinkgoWriter, "running: %s %s\n", name, strings.Join(args, " "))
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, stderr.String())
	}
	return stdout.String(), nil
}

// killGroup kills the process group that process pid leads.
func killGroup(pid int) error {
	err := syscall.Kill(-pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

// kubectl runs a kubectl command that waits for nothing against the e2e
// cluster, whatever the current context, for at most commandTimeout.
func kubectl(ctx context.Context, args ...string) (string, error) {
	return run(ctx, commandTimeout, "kubectl", append(clusterArgs(), args...)...)
}

// kubectlWait runs a kubectl command that waits, as rollout status, wait and
// delete do: kubectl gives up after timeout, and the process is killed
// commandTimeout later.
func kubectlWait(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	args = append(append(clusterArgs(), args...), "--timeout="+timeout.String())
	return run(ctx, timeout+commandTimeout, "kubectl", args...)
}

// clusterArgs point kubectl at the e2e cluster.
func clusterArgs() []string {
	return []string{"--kubeconfig", kubeconfigPath, "--context", "kind-" + clusterName}
}

// helm runs helm against the e2e cluster, whatever the current context. A
// command that may wait (install, upgrade, uninstall) passes --timeout
// helmWaitTimeout.
func helm(ctx context.Context, args ...string) (string, error) {
	args = append([]string{"--kubeconfig", kubeconfigPath, "--kube-context", "kind-" + clusterName}, args...)
	return run(ctx, helmWaitTimeout+commandTimeout, "helm", args...)
}

// Group, versions and kinds the suite reads and writes, all as unstructured
// objects: the suite imports no operator's Go types, so it tests their CRDs
// and behaviour as a user meets them.
var (
	coreGroup     = schema.GroupVersion{Version: "v1"}
	gcoGroup      = schema.GroupVersion{Group: "grafana.stakater.com", Version: "v1alpha1"}
	upstreamGroup = schema.GroupVersion{Group: "grafana.integreatly.org", Version: "v1beta1"}
	tov2Group     = schema.GroupVersion{Group: "templates.v2.stakater.com", Version: "v2alpha1"}
	tenantGroup   = schema.GroupVersion{Group: "tenantoperator.stakater.com", Version: "v1beta3"}
)

// object returns an empty object of kind in namespace ns ("" for a
// cluster-scoped kind).
func object(gv schema.GroupVersion, kind, ns, name string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gv.WithKind(kind))
	u.SetNamespace(ns)
	u.SetName(name)
	return u
}

// list lists the objects of kind in namespace ns that match opts.
func list(ctx context.Context, gv schema.GroupVersion, kind, ns string, opts ...client.ListOption) (
	[]unstructured.Unstructured, error) {
	l := &unstructured.UnstructuredList{}
	l.SetGroupVersionKind(gv.WithKind(kind + "List"))
	if err := k8s.List(ctx, l, append(opts, client.InNamespace(ns))...); err != nil {
		return nil, fmt.Errorf("listing %s in %q: %w", kind, ns, err)
	}
	return l.Items, nil
}

// get reads obj again from the cluster.
func get(ctx context.Context, obj client.Object) error {
	return k8s.Get(ctx, client.ObjectKeyFromObject(obj), obj)
}

// gone reports whether obj no longer exists. Any error but NotFound fails.
func gone(ctx context.Context, obj client.Object) (bool, error) {
	err := get(ctx, obj)
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	return false, err
}

// apply creates obj, or replaces the spec and the metadata the suite sets of
// the one that is there, so a kept cluster converges to the fixture.
func apply(ctx context.Context, obj *unstructured.Unstructured) {
	GinkgoHelper()
	Expect(k8s.Patch(ctx, obj, client.Apply, client.FieldOwner("e2e"), client.ForceOwnership)).To(Succeed(),
		"applying %s %s", obj.GetKind(), obj.GetName())
}

// create creates obj and deletes it, waiting until it is gone, when the spec
// ends.
func create(ctx context.Context, obj client.Object) {
	GinkgoHelper()
	Expect(k8s.Create(ctx, obj)).To(Succeed())
	DeferCleanup(deleteAndWait, obj)
}

// deleteAndWait deletes obj and waits until its finalizers let it go.
func deleteAndWait(ctx context.Context, obj client.Object) {
	GinkgoHelper()
	err := k8s.Delete(ctx, obj)
	if apierrors.IsNotFound(err) {
		return
	}
	Expect(err).NotTo(HaveOccurred())
	Eventually(func() (bool, error) {
		return gone(ctx, obj)
	}).WithContext(ctx).WithTimeout(settleTimeout).Should(BeTrue(), "%s %s is still there",
		obj.GetObjectKind().GroupVersionKind().Kind, obj.GetName())
}

// conditions returns the status conditions of an unstructured object.
func conditions(u unstructured.Unstructured) []metav1.Condition {
	raw, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	out := make([]metav1.Condition, 0, len(raw))
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		var c metav1.Condition
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(m, &c); err == nil {
			out = append(out, c)
		}
	}
	return out
}

// readiness prints whether u's condition condType is True for its current
// generation: "True", or what it is instead, for a matcher's message.
func readiness(u unstructured.Unstructured, condType string) string {
	c := meta.FindStatusCondition(conditions(u), condType)
	switch {
	case c == nil:
		return "no " + condType + " condition"
	case c.ObservedGeneration != 0 && c.ObservedGeneration != u.GetGeneration():
		return fmt.Sprintf("%s for generation %d, resource at %d", condType, c.ObservedGeneration, u.GetGeneration())
	case c.Status != metav1.ConditionTrue:
		return fmt.Sprintf("%s=%s %s: %s", condType, c.Status, c.Reason, c.Message)
	}
	return string(metav1.ConditionTrue)
}

// notReady returns "kind/name: why" for each object of items that is not
// Ready, so a failure names them all at once.
func notReady(items []unstructured.Unstructured, condType string) []string {
	var out []string
	for _, u := range items {
		if r := readiness(u, condType); r != string(metav1.ConditionTrue) {
			out = append(out, u.GetKind()+"/"+u.GetName()+": "+r)
		}
	}
	return out
}

// names returns the names of items.
func names(items []unstructured.Unstructured) []string {
	out := make([]string, 0, len(items))
	for _, u := range items {
		out = append(out, u.GetName())
	}
	return out
}

// str reads a string field of u, "" when it is missing.
func str(u unstructured.Unstructured, fields ...string) string {
	s, _, _ := unstructured.NestedString(u.Object, fields...)
	return s
}

// num reads an integer field of u, 0 when it is missing.
func num(u unstructured.Unstructured, fields ...string) int64 {
	n, _, _ := unstructured.NestedInt64(u.Object, fields...)
	return n
}
