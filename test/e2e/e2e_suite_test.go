//go:build e2e

package e2e

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// thirdPartyImages are loaded into the cluster from the local Docker when it
// has them, so a run on a new cluster needn't pull them again. grafana-operator
// itself always pulls (its Deployment says imagePullPolicy: Always).
var thirdPartyImages = []string{"grafana/grafana:13.2.7", "dexidp/dex:v2.46.1", "nginx:1.27-alpine"}

// grafanaOperatorManifest installs grafana-operator v5.26.0, cluster-scoped.
const grafanaOperatorManifest = "https://github.com/grafana/grafana-operator/releases/download/" +
	"v5.26.0/kustomize-cluster_scoped.yaml"

// Where the operators run.
const (
	grafanaOperatorNS = "grafana"
	operatorNS        = "grafana-config-operator-system"
	operatorApp       = "grafana-config-operator-controller-manager"
	tov2NS            = "template-operator-v2-system"
	tov2App           = "template-operator-v2-controller-manager"
)

// operatorFlags are the grafana-config-operator flags the suite runs with:
// views on, a 10s resync, no floor under the chart's purge grace, and the
// reader tokens' audience.
var operatorFlags = []string{
	"--enable-aggregated-views", "--resync-interval=10s", "--min-purge-grace=0s",
	"--allowed-token-audiences=" + tokenAudience,
}

// stack is the namespace, the Tenant CRD, Dex, the echo backend and Grafana.
//
//go:embed stack/*.yaml
var stack embed.FS

// admin calls Grafana with the admin credentials grafana-operator made.
var admin *grafanaAPI

// workDir holds the kubeconfig, the operators' sources and the manifests of
// the run.
var workDir string

// password is every person's Dex password, made for the cluster and kept in
// the Secret e2e-dex-password. It is never printed.
var password string

// TestE2E runs the e2e suite against the kind cluster $E2E_KIND_CLUSTER,
// which make setup-test-e2e creates. It installs everything else itself.
func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	// Without this, an Eventually given the spec's context polls until the
	// spec is interrupted instead of failing after the default timeout.
	EnforceDefaultTimeoutsWhenUsingContexts()
	SetDefaultEventuallyTimeout(settleTimeout)
	SetDefaultEventuallyPollingInterval(pollInterval)
	SetDefaultConsistentlyPollingInterval(pollInterval)
	RunSpecs(t, "mto-extension-grafana e2e suite")
}

var _ = BeforeSuite(func(ctx SpecContext) {
	clusterName = envOr("E2E_KIND_CLUSTER", "mto-extension-grafana-e2e")
	var err error
	workDir, err = os.MkdirTemp("", "mto-grafana-e2e-")
	Expect(err).NotTo(HaveOccurred())
	connectCluster(ctx, workDir)
	_, _ = fmt.Fprintf(GinkgoWriter, "e2e run on kind cluster %s\n", clusterName)

	phase(ctx, "load third-party images", loadThirdPartyImages)
	phase(ctx, "build and load grafana-config-operator and Template Operator v2", buildImages)
	phase(ctx, "install grafana-operator", installGrafanaOperator)
	phase(ctx, "install the stack", installStack)
	phase(ctx, "deploy Template Operator v2", deployTOv2)
	phase(ctx, "deploy grafana-config-operator", deployOperator)
	phase(ctx, "apply the upstream content", applyUpstreamContent)
	phase(ctx, "install the bootstrap chart", func(ctx context.Context) { helmUpgrade(ctx) })
	phase(ctx, "apply the tenants", applyTenants)
	setupDone = true
}, NodeTimeout(40*time.Minute))

// setupDone is true once BeforeSuite has installed everything. ReportAfterEach
// doesn't run for BeforeSuite, so AfterSuite collects the diagnostics of a
// failed setup, while workDir still holds the kubeconfig.
var setupDone bool

var _ = AfterSuite(func(ctx SpecContext) {
	if !setupDone && k8s != nil {
		dir := filepath.Join(diagnosticsDir(), "BeforeSuite")
		collectDiagnostics(ctx, dir)
		_, _ = fmt.Fprintf(GinkgoWriter, "diagnostics of the failed setup are in %s\n", dir)
	}
	if workDir != "" {
		Expect(os.RemoveAll(workDir)).To(Succeed())
	}
}, NodeTimeout(5*time.Minute))

// The specs run in this order: Ordered keeps Ginkgo from sorting them by file,
// and ContinueOnFailure runs the rest after a failure. The ones that change
// the stack for everyone (tenant lifecycle, helm uninstall) come last.
var _ = Describe("grafana-config-mto-bootstrap", Ordered, ContinueOnFailure, func() {
	installSpecs()
	signInSpecs()
	datasourceSpecs()
	readerTokenSpecs()
	dashboardSpecs()
	aggregatedViewSpecs()
	syncSpecs()
	lifecycleSpecs()
	uninstallSpecs()
})

// How long the setup steps that wait for something may take.
const (
	// buildTimeout bounds one image build: one with no cache took 16
	// minutes on a busy machine.
	buildTimeout = 25 * time.Minute
	// imageLoadTimeout bounds loading one image into the node.
	imageLoadTimeout = 10 * time.Minute
	// crdTimeout bounds the wait for a CRD.
	crdTimeout = 2 * time.Minute
)

// phase runs one setup step and prints how long it took.
func phase(ctx context.Context, name string, step func(context.Context)) {
	GinkgoHelper()
	start := time.Now()
	By(name)
	step(ctx)
	_, _ = fmt.Fprintf(GinkgoWriter, "e2e phase %q took %s\n", name, time.Since(start).Round(time.Second))
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// projectDir is the repository root; go test runs in test/e2e.
func projectDir() string {
	wd, err := os.Getwd()
	if err != nil {
		Fail(fmt.Sprintf("reading the working directory: %v", err))
	}
	return strings.TrimSuffix(wd, "/test/e2e")
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("making the directory of %s: %w", path, err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// randomHex returns n random bytes as hex.
func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		Fail(fmt.Sprintf("reading random bytes: %v", err))
	}
	return hex.EncodeToString(b)
}

// kindBinary is $KIND, or kind.
func kindBinary() string { return envOr("KIND", "kind") }

// kindNodes lists the nodes of the e2e cluster.
func kindNodes(ctx context.Context) []string {
	out, err := run(ctx, commandTimeout, kindBinary(), "get", "nodes", "--name", clusterName)
	Expect(err).NotTo(HaveOccurred())
	return strings.Fields(out)
}

// loadImage puts a local Docker image into every node. kind load docker-image
// fails with Docker's containerd image store, so this streams docker save into
// the node's containerd, as kind does inside.
func loadImage(ctx context.Context, image string) {
	GinkgoHelper()
	for _, node := range kindNodes(ctx) {
		_, err := run(ctx, imageLoadTimeout, "bash", "-o", "pipefail", "-c",
			`docker save "$1" | docker exec -i "$2" ctr --namespace=k8s.io images import --digests --snapshotter=overlayfs -`,
			"load", image, node)
		Expect(err).NotTo(HaveOccurred(), "loading %s into %s", image, node)
	}
}

// loadIfMissing loads a local image into the nodes unless the first node
// has it already.
func loadIfMissing(ctx context.Context, image string) {
	GinkgoHelper()
	if _, err := run(ctx, commandTimeout, "docker", "exec", kindNodes(ctx)[0], "crictl", "inspecti", image); err == nil {
		return
	}
	loadImage(ctx, image)
}

func loadThirdPartyImages(ctx context.Context) {
	for _, image := range thirdPartyImages {
		if _, err := run(ctx, commandTimeout, "docker", "image", "inspect", "--format", "{{.Id}}", image); err != nil {
			continue // not in the local Docker: the node pulls it
		}
		loadIfMissing(ctx, image)
	}
}

// source is an operator the suite builds from a commit of its git checkout.
type source struct {
	// repoVar and refVar name the variables that set repo and ref.
	repoVar, refVar string
	// dir is where the commit's tree is extracted in workDir.
	dir string
	// image is the image name; the tag is e2e-<first 12 of the commit>.
	image string
}

var (
	operatorSource = source{repoVar: "OPERATOR_REPO", refVar: "OPERATOR_REF", dir: "operator",
		image: "grafana-config-operator"}
	tov2Source = source{repoVar: "TOV2_REPO", refVar: "TOV2_REF", dir: "tov2", image: "template-operator-v2"}
)

// imageTags holds each source's built image, image name -> name:tag.
var imageTags = map[string]string{}

// buildImages extracts each operator's commit with git archive, so a dirty
// checkout never leaks in, builds its image when no image of that commit is
// in the local Docker, and loads it.
func buildImages(ctx context.Context) {
	for _, s := range []source{operatorSource, tov2Source} {
		repo, ref := os.Getenv(s.repoVar), os.Getenv(s.refVar)
		Expect(repo).NotTo(BeEmpty(), "%s must name a checkout: run the suite with make test-e2e", s.repoVar)
		Expect(ref).NotTo(BeEmpty(), "%s must name a commit: test/e2e/refs.env sets it", s.refVar)
		sha, err := run(ctx, commandTimeout, "git", "-C", repo, "rev-parse", "--verify", ref+"^{commit}")
		Expect(err).NotTo(HaveOccurred(), "%s=%s is not a commit of %s=%s: fetch it", s.refVar, ref, s.repoVar, repo)
		sha = strings.TrimSpace(sha)
		dir := filepath.Join(workDir, s.dir)
		Expect(os.MkdirAll(dir, 0o755)).To(Succeed())
		_, err = run(ctx, commandTimeout, "bash", "-o", "pipefail", "-c", `git -C "$1" archive "$2" | tar -x -C "$3"`,
			"archive", repo, sha, dir)
		Expect(err).NotTo(HaveOccurred())
		image := s.image + ":e2e-" + sha[:12]
		if _, err := run(ctx, commandTimeout, "docker", "image", "inspect", image); err != nil {
			_, err = run(ctx, buildTimeout, "docker", "build", "-q", "-t", image, dir)
			Expect(err).NotTo(HaveOccurred())
		}
		loadIfMissing(ctx, image)
		imageTags[s.image] = image
		_, _ = fmt.Fprintf(GinkgoWriter, "%s at %s: %s\n", s.image, sha, image)
	}
}

func installGrafanaOperator(ctx context.Context) {
	_, err := kubectl(ctx, "apply", "--server-side", "--force-conflicts", "-f", grafanaOperatorManifest)
	Expect(err).NotTo(HaveOccurred())
	_, err = kubectlWait(ctx, crdTimeout, "wait", "--for=condition=Established",
		"crd/grafanas.grafana.integreatly.org", "crd/grafanadashboards.grafana.integreatly.org",
		"crd/grafanadatasources.grafana.integreatly.org", "crd/grafanafolders.grafana.integreatly.org")
	Expect(err).NotTo(HaveOccurred())
	_, err = kubectlWait(ctx, restartTimeout, "-n", grafanaOperatorNS, "rollout", "status",
		"deployment/grafana-operator-controller-manager")
	Expect(err).NotTo(HaveOccurred())
}

// installStack applies the stack with Dex's configuration and waits until
// Grafana answers the admin.
func installStack(ctx context.Context) {
	var all strings.Builder
	Expect(fs.WalkDir(stack, "stack", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := stack.ReadFile(path)
		all.WriteString("---\n")
		all.Write(b)
		return err
	})).To(Succeed())
	manifests := filepath.Join(workDir, "stack.yaml")
	Expect(writeFile(manifests, []byte(all.String()))).To(Succeed())
	// The namespace and the CRD first: Dex's Secret goes into the one, and
	// the Tenants are of the other.
	_, err := kubectl(ctx, "apply", "-f", "test/e2e/stack/00-namespace.yaml", "-f", "test/e2e/stack/10-tenant-crd.yaml")
	Expect(err).NotTo(HaveOccurred())
	_, err = kubectlWait(ctx, crdTimeout, "wait", "--for=condition=Established", "crd/tenants.tenantoperator.stakater.com")
	Expect(err).NotTo(HaveOccurred())
	configHash := writeDexConfig(ctx)
	_, err = kubectl(ctx, "apply", "-f", manifests)
	Expect(err).NotTo(HaveOccurred())
	// Dex reads its configuration only at start: a changed one rolls it.
	patch := fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"e2e/config-hash":%q}}}}}`, configHash)
	_, err = kubectl(ctx, "-n", ns, "patch", "deployment", "dex", "--type=merge", "-p", patch)
	Expect(err).NotTo(HaveOccurred())
	for _, d := range []string{"dex", "echo"} {
		_, err := kubectlWait(ctx, restartTimeout, "-n", ns, "rollout", "status", "deployment/"+d)
		Expect(err).NotTo(HaveOccurred())
	}
	_, err = kubectlWait(ctx, restartTimeout, "-n", ns, "wait", "--for=condition=GrafanaReady", "grafana/"+grafanaName)
	Expect(err).NotTo(HaveOccurred())

	creds := &corev1.Secret{}
	Eventually(func() error {
		return k8s.Get(ctx, client.ObjectKey{Namespace: ns, Name: grafanaName + "-admin-credentials"}, creds)
	}).WithContext(ctx).Should(Succeed())
	admin = newAdminAPI(string(creds.Data["GF_SECURITY_ADMIN_USER"]), string(creds.Data["GF_SECURITY_ADMIN_PASSWORD"]))
	Eventually(func() error {
		_, err := admin.orgs(ctx)
		return err
	}).WithContext(ctx).WithTimeout(restartTimeout).Should(Succeed(), "Grafana answers the admin")
}

// keptSecret returns the value of key in Secret name, and makes the Secret
// with a random value the first time: a kept cluster keeps its values, so
// nothing restarts for them on the next run.
func keptSecret(ctx context.Context, name, key string) string {
	GinkgoHelper()
	s := &corev1.Secret{}
	err := k8s.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, s)
	if err == nil && len(s.Data[key]) > 0 {
		return string(s.Data[key])
	}
	Expect(client.IgnoreNotFound(err)).To(Succeed())
	value := randomHex(24)
	s = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}, StringData: map[string]string{key: value}}
	Expect(k8s.Create(ctx, s)).To(Succeed())
	return value
}

// writeDexConfig writes Dex's configuration, with every person of the
// fixture, into the Secret dex-config, and returns its hash.
func writeDexConfig(ctx context.Context) string {
	GinkgoHelper()
	password = keptSecret(ctx, "e2e-dex-password", "password")
	clientSecret := keptSecret(ctx, "grafana-oauth", "client-secret")
	config := dexConfig(clientSecret, bcryptHash(password))
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "dex-config"}}
	_, err := createOrUpdate(ctx, s, func() { s.StringData = map[string]string{"config.yaml": config} })
	Expect(err).NotTo(HaveOccurred())
	sum := sha256.Sum256([]byte(config))
	return hex.EncodeToString(sum[:8])
}

func deployTOv2(ctx context.Context) {
	overlay := filepath.Join(workDir, "tov2-deploy")
	image := imageTags[tov2Source.image]
	name, tag, _ := strings.Cut(image, ":")
	kustomization := fmt.Sprintf(`apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: %s
namePrefix: template-operator-v2-
resources: [../tov2/config/crd, ../tov2/config/rbac, ../tov2/config/manager]
images:
  - {name: ghcr.io/stakater/template-operator-v2, newName: %s, newTag: %s}
patches:
  - target: {kind: Deployment}
    patch: |
      - {op: add, path: /spec/template/spec/containers/0/imagePullPolicy, value: IfNotPresent}
`, tov2NS, name, tag)
	Expect(writeFile(filepath.Join(overlay, "kustomization.yaml"), []byte(kustomization))).To(Succeed())
	applyKustomization(ctx, overlay)
	waitForLeader(ctx, tov2NS, tov2App)
}

func deployOperator(ctx context.Context) {
	overlay := filepath.Join(workDir, "operator-deploy")
	image := imageTags[operatorSource.image]
	name, tag, _ := strings.Cut(image, ":")
	var flags strings.Builder
	for _, f := range operatorFlags {
		fmt.Fprintf(&flags, "      - {op: add, path: /spec/template/spec/containers/0/args/-, value: %q}\n", f)
	}
	kustomization := fmt.Sprintf(`apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources: [../operator/config/default]
images:
  - {name: controller, newName: %s, newTag: %s}
patches:
  - target: {kind: Deployment, name: %s}
    patch: |
      - {op: add, path: /spec/template/spec/containers/0/imagePullPolicy, value: IfNotPresent}
%s`, name, tag, operatorApp, flags.String())
	Expect(writeFile(filepath.Join(overlay, "kustomization.yaml"), []byte(kustomization))).To(Succeed())
	applyKustomization(ctx, overlay)
	waitForLeader(ctx, operatorNS, operatorApp)
}

// applyKustomization builds a kustomization with kubectl and applies it.
func applyKustomization(ctx context.Context, dir string) {
	GinkgoHelper()
	out, err := kubectl(ctx, "kustomize", dir)
	Expect(err).NotTo(HaveOccurred())
	manifests := filepath.Join(dir, "all.yaml")
	Expect(writeFile(manifests, []byte(out))).To(Succeed())
	_, err = kubectl(ctx, "apply", "--server-side", "--force-conflicts", "-f", manifests)
	Expect(err).NotTo(HaveOccurred())
}

// waitForLeader waits until the Deployment has rolled out and its one
// running pod holds a leader election lease in its namespace. A new pod
// waits for the old one's lease to expire, 15 to 30s: neither operator
// releases it on exit.
func waitForLeader(ctx context.Context, namespace, deployment string) {
	GinkgoHelper()
	_, err := kubectlWait(ctx, restartTimeout, "-n", namespace, "rollout", "status", "deployment/"+deployment)
	Expect(err).NotTo(HaveOccurred())
	Eventually(func(g Gomega) {
		pods := &corev1.PodList{}
		g.Expect(k8s.List(ctx, pods, client.InNamespace(namespace),
			client.MatchingLabels{"control-plane": "controller-manager"})).To(Succeed())
		var live []string
		for _, p := range pods.Items {
			if p.DeletionTimestamp == nil && p.Status.Phase == corev1.PodRunning {
				live = append(live, p.Name)
			}
		}
		g.Expect(live).To(HaveLen(1), "running pods of %s", deployment)
		leases := &coordinationv1.LeaseList{}
		g.Expect(k8s.List(ctx, leases, client.InNamespace(namespace))).To(Succeed())
		holders := make([]string, 0, len(leases.Items))
		for _, l := range leases.Items {
			holders = append(holders, ptr.Deref(l.Spec.HolderIdentity, ""))
		}
		g.Expect(holders).To(ContainElement(HavePrefix(live[0]+"_")), "the lease holders in %s", namespace)
	}).WithContext(ctx).WithTimeout(restartTimeout).Should(Succeed())
}

// helmUpgrade installs or upgrades the chart from this checkout with
// values-e2e.yaml and then the extra values files, as a user does.
func helmUpgrade(ctx context.Context, extraValues ...string) {
	GinkgoHelper()
	args := []string{"upgrade", "--install", release, "charts/grafana-config-mto-bootstrap",
		"--namespace", ns, "--timeout", helmWaitTimeout.String(), "-f", "test/e2e/values-e2e.yaml"}
	for _, v := range extraValues {
		args = append(args, "-f", v)
	}
	_, err := helm(ctx, args...)
	Expect(err).NotTo(HaveOccurred())
}

// valuesFile writes values into a file of the run and returns its path.
func valuesFile(name, values string) string {
	GinkgoHelper()
	path := filepath.Join(workDir, name+".yaml")
	Expect(writeFile(path, []byte(values))).To(Succeed())
	return path
}

// applyTenants makes the start tenants and removes what an interrupted run on
// a kept cluster left: the tenants specs add and the upstream resources specs
// made.
func applyTenants(ctx context.Context) {
	for _, t := range startTenants {
		apply(ctx, tenant(t))
	}
	for _, t := range []string{lateTenant, quickTenant} {
		deleteAndWait(ctx, tenant(t))
	}
	for _, kind := range []string{"GrafanaDashboard", "GrafanaFolder", "GrafanaDatasource"} {
		items, err := list(ctx, upstreamGroup, kind, ns, client.MatchingLabels{tempLabel: "true"})
		Expect(err).NotTo(HaveOccurred())
		for i := range items {
			deleteAndWait(ctx, &items[i])
		}
	}
}

// createOrUpdate creates obj, or reads it and writes change into it.
func createOrUpdate(ctx context.Context, obj client.Object, change func()) (bool, error) {
	err := get(ctx, obj)
	if apierrors.IsNotFound(err) {
		change()
		return true, k8s.Create(ctx, obj)
	}
	if err != nil {
		return false, err
	}
	change()
	return false, k8s.Update(ctx, obj)
}

// The diagnostics of a failed spec go to E2E_DIAGNOSTICS_DIR, by default
// test/e2e/diagnostics (git ignores it), one directory per spec.
var _ = ReportAfterEach(func(ctx SpecContext, report SpecReport) {
	if !report.Failed() || k8s == nil {
		return
	}
	dir := filepath.Join(diagnosticsDir(), safeName(report.FullText()))
	collectDiagnostics(ctx, dir)
	_, _ = fmt.Fprintf(GinkgoWriter, "diagnostics of the failed spec are in %s\n", dir)
}, NodeTimeout(5*time.Minute))

// diagnosticsDir is where the diagnostics of failed specs go.
func diagnosticsDir() string {
	return envOr("E2E_DIAGNOSTICS_DIR", filepath.Join(projectDir(), "test", "e2e", "diagnostics"))
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func safeName(s string) string {
	s = unsafeChars.ReplaceAllString(s, "_")
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

// collectDiagnostics writes both operators' logs, every rendered resource,
// the events and what Grafana holds. It never fails: a missing piece is
// written as the error that kept it out.
func collectDiagnostics(ctx context.Context, dir string) {
	save := func(name, out string, err error) {
		if err != nil {
			out += "\n# error: " + err.Error()
		}
		if err := writeFile(filepath.Join(dir, name), []byte(out)); err != nil {
			_, _ = fmt.Fprintf(GinkgoWriter, "writing the diagnostics file %s: %v\n", name, err)
		}
	}
	for _, d := range []struct{ file, ns, app string }{
		{"operator", operatorNS, operatorApp}, {"template-operator", tov2NS, tov2App},
		{"grafana-operator", grafanaOperatorNS, "grafana-operator-controller-manager"},
		{"grafana", ns, grafanaName + "-deployment"},
	} {
		out, err := kubectl(ctx, "-n", d.ns, "logs", "deployment/"+d.app, "--all-containers", "--tail=-1")
		save(d.file+".log", out, err)
		out, err = kubectl(ctx, "-n", d.ns, "logs", "deployment/"+d.app, "--all-containers", "--previous")
		save(d.file+"-previous.log", out, err)
	}
	kinds := "tenants,templates.templates.v2.stakater.com,templateinstances.templates.v2.stakater.com," +
		"grafanaorganizations,grafanassosettings,grafanaorgdatasources,grafanaorgfolders,grafanaorgdashboards," +
		"grafanaaggregatedviews,grafanas,grafanadatasources,grafanadashboards,grafanafolders,configmaps,serviceaccounts," +
		"persistentvolumeclaims"
	out, err := kubectl(ctx, "get", kinds, "-A", "-o", "yaml")
	save("resources.yaml", out, err)
	out, err = kubectl(ctx, "-n", operatorNS, "get", "configmaps", "-l", "grafana.stakater.com/purge-record",
		"-o", "yaml")
	save("purge-records.yaml", out, err)
	out, err = helm(ctx, "get", "values", release, "--namespace", ns, "--all")
	save("helm-values.yaml", out, err)
	out, err = kubectl(ctx, "get", "events", "-A", "--sort-by=.lastTimestamp")
	save("events.txt", out, err)
	out, err = kubectl(ctx, "get", "pods", "-A", "-o", "wide")
	save("pods.txt", out, err)
	out, err = kubectl(ctx, "-n", ns, "describe", "pods")
	save("describe-pods.txt", out, err)
	if admin != nil {
		save("grafana.txt", grafanaSnapshot(ctx), nil)
	}
}

// grafanaSnapshot prints every organization with its data sources, folders,
// dashboards and members, and the SSO settings. Secure values are never in
// what Grafana answers.
func grafanaSnapshot(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var b strings.Builder
	orgs, err := admin.orgs(ctx)
	fmt.Fprintf(&b, "organizations: %+v (error: %v)\n", orgs, err)
	for _, o := range orgs {
		ds, err := admin.datasources(ctx, o.ID)
		fmt.Fprintf(&b, "\norg %d %q\n  datasources: %+v (error: %v)\n", o.ID, o.Name, ds, err)
		paths, err := admin.dashboardPaths(ctx, o.ID, "")
		fmt.Fprintf(&b, "  dashboards: %q (error: %v)\n", paths, err)
		var users []map[string]any
		err = admin.do(ctx, "GET", fmt.Sprintf("/api/orgs/%d/users", o.ID), 0, nil, &users)
		fmt.Fprintf(&b, "  users: %v (error: %v)\n", users, err)
	}
	var sso map[string]any
	err = admin.do(ctx, "GET", "/api/v1/sso-settings/generic_oauth", 0, nil, &sso)
	if settings, ok := sso["settings"].(map[string]any); ok {
		delete(settings, "clientSecret")
		fmt.Fprintf(&b, "\nsso generic_oauth: %v (error: %v)\n", settings, err)
	}
	return b.String()
}
