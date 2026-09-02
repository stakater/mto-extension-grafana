package grafana

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"text/template"

	"regexp"

	"github.com/spyzhov/ajson"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

// MirrorUIDPrefix tags every operator-managed mirror UID. Used both when
// constructing UIDs and when scoping orphan cleanup.
const MirrorUIDPrefix = "m-"

// AggregatedViewOrgNamePrefix names operator-managed aggregated-view orgs.
// The OrganisationsReconciler delete sweep skips orgs with this prefix.
const AggregatedViewOrgNamePrefix = "Aggregate View — "

// AggregatedViewRole is the default role every owner gets in their
// aggregated-view org when UseMinTenantRole is off. Viewer is deliberate:
// it prevents an Admin owner from inviting other users (which would leak
// cross-tenant content) and removes the footgun of editing mirrors that
// self-heal on the next reconcile. When UseMinTenantRole is on, this is
// the floor — anything below Viewer is clamped here.
const AggregatedViewRole = "Viewer"

// aggregatedViewRoleFor decides the owner's role in their aggregated-view
// org. With useMinTenantRole=false, every owner is the static default
// (Viewer). With useMinTenantRole=true, the role is the MIN of their
// tenant roles (Admin > Editor > Viewer) — preserving the most restrictive
// tenant's intent while still granting Editor in the aggregated view when
// every tenant allows it.
func aggregatedViewRoleFor(tenantRoles []string, useMinTenantRole bool) string {
	if !useMinTenantRole || len(tenantRoles) == 0 {
		return AggregatedViewRole
	}
	// Pick the lowest-ranked known role. Unknown roles are treated as
	// Viewer-equivalent (rank 1) so a malformed membership doesn't
	// silently grant Admin.
	minRank := 4
	minRole := AggregatedViewRole
	for _, r := range tenantRoles {
		rk, normalized := grafanaRoleRank(r)
		if rk < minRank {
			minRank = rk
			minRole = normalized
		}
	}
	return minRole
}

// grafanaRoleRank ranks Grafana org roles: Admin > Editor > Viewer.
// Unknown roles map to Viewer-equivalent so they can't promote a user above
// the most restrictive known role in a MIN computation.
func grafanaRoleRank(role string) (int, string) {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "admin":
		return 3, "Admin"
	case "editor":
		return 2, "Editor"
	default:
		return 1, "Viewer"
	}
}

// grafanaUIDMaxLen is Grafana's hard limit on dashboard/datasource UIDs.
const grafanaUIDMaxLen = 40

// aggregatedViewStatusEqualExceptTime compares two AggregatedViewStatus values
// ignoring LastSyncTime. Used to suppress status churn — if nothing else
// changed, callers reuse the prior timestamp instead of writing a new one.
func aggregatedViewStatusEqualExceptTime(a, b extv1alpha1.AggregatedViewStatus) bool {
	if a.Login != b.Login || a.UserID != b.UserID ||
		a.OrgName != b.OrgName || a.OrgID != b.OrgID ||
		a.Phase != b.Phase || a.Error != b.Error ||
		a.DashboardCount != b.DashboardCount ||
		a.DatasourceCount != b.DatasourceCount ||
		a.SharedDashboardCount != b.SharedDashboardCount ||
		a.SharedAuthoredCount != b.SharedAuthoredCount ||
		a.GitOpsViewCount != b.GitOpsViewCount {
		return false
	}
	if len(a.Tenants) != len(b.Tenants) {
		return false
	}
	for i, t := range a.Tenants {
		if t != b.Tenants[i] {
			return false
		}
	}
	if !stringSlicesEqual(a.SharedWithheld, b.SharedWithheld) ||
		!stringSlicesEqual(a.GitOpsViewWithheld, b.GitOpsViewWithheld) ||
		!stringSlicesEqual(a.GitOpsViewScopes, b.GitOpsViewScopes) {
		return false
	}
	return true
}

// stringSlicesEqual compares two string slices element-wise. Every status slice
// compared by aggregatedViewStatusEqualExceptTime must go through this: a slice
// left out of that comparison is invisible to it, so its changes are treated as
// "nothing changed" and never written to the status subresource.
func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// AggregatedViewOrgName returns the aggregated-view org name for a Grafana
// user login. Empty login returns "" — callers should skip those users.
func AggregatedViewOrgName(login string) string {
	login = strings.TrimSpace(login)
	if login == "" {
		return ""
	}
	return AggregatedViewOrgNamePrefix + login
}

// IsAggregatedViewOrgName reports whether name was produced by AggregatedViewOrgName.
func IsAggregatedViewOrgName(name string) bool {
	return strings.HasPrefix(name, AggregatedViewOrgNamePrefix)
}

// deriveMirrorUID returns a deterministic ≤40-char UID for a mirror of
// (memberTenant, baseUID). Form: "m-<tenantShort>-<hash8>-<baseUID>",
// truncated to fit. The hash8 prefix (32 bits of SHA-256(tenant:baseUID))
// is the uniqueness anchor — truncating the trailing baseUID does not lose
// collision resistance.
func deriveMirrorUID(memberTenant, baseUID string) string {
	tenantShort := memberTenant
	if len(tenantShort) > 8 {
		tenantShort = tenantShort[:8]
	}
	sum := sha256.Sum256([]byte(memberTenant + ":" + baseUID))
	hash8 := hex.EncodeToString(sum[:])[:8]

	uid := fmt.Sprintf("%s%s-%s-%s", MirrorUIDPrefix, tenantShort, hash8, baseUID)
	if len(uid) > grafanaUIDMaxLen {
		return uid[:grafanaUIDMaxLen]
	}
	return uid
}

// UnionMirrorUIDPrefix tags the cross-tenant ("all tenants in the view") union
// datasource mirror. It is itself MirrorUIDPrefix-prefixed, so isMirrorUID
// recognizes it and the existing orphan cleanup manages it.
const UnionMirrorUIDPrefix = MirrorUIDPrefix + "u-"

// deriveUnionMirrorUID returns a deterministic ≤40-char UID for the union
// (cross-tenant) mirror of a base datasource. Form: "m-u-<hash8>-<baseUID>",
// truncated to fit. A distinct salt ("union|") from deriveMirrorUID guarantees
// the union UID can never collide with a per-tenant mirror UID — even for a
// tenant literally named "u" or "union".
func deriveUnionMirrorUID(baseUID string) string {
	sum := sha256.Sum256([]byte("union|" + baseUID))
	hash8 := hex.EncodeToString(sum[:])[:8]
	uid := fmt.Sprintf("%s%s-%s", UnionMirrorUIDPrefix, hash8, baseUID)
	if len(uid) > grafanaUIDMaxLen {
		return uid[:grafanaUIDMaxLen]
	}
	return uid
}

// SharedMirrorUIDPrefix tags copies of user-authored (ClickOps) dashboards
// propagated between aggregate-view orgs. It is itself MirrorUIDPrefix-prefixed
// so isMirrorUID recognizes it and the existing orphan cleanup manages it.
//
// Known class ambiguity (accepted): a tenant literally named "s" produces
// per-tenant mirror UIDs of the same shape. The distinct salt prevents actual
// UID collisions, and every prefix-scoped check must stay deletion-EXEMPTING —
// misclassification may only ever over-protect.
const SharedMirrorUIDPrefix = MirrorUIDPrefix + "s-"

// deriveSharedMirrorUID returns a deterministic ≤40-char UID for the copy of a
// user-authored dashboard shared from one aggregate view into others. Form:
// "m-s-<hash8>-<sourceUID>", truncated to fit. The salt ("shared|") is
// distinct from the per-tenant ("<tenant>:") and union ("union|") salts, so a
// shared-copy UID can never collide with either class.
func deriveSharedMirrorUID(authorLogin, sourceUID string) string {
	sum := sha256.Sum256([]byte("shared|" + authorLogin + ":" + sourceUID))
	hash8 := hex.EncodeToString(sum[:])[:8]
	uid := fmt.Sprintf("%s%s-%s", SharedMirrorUIDPrefix, hash8, sourceUID)
	if len(uid) > grafanaUIDMaxLen {
		return uid[:grafanaUIDMaxLen]
	}
	return uid
}

func isSharedMirrorUID(uid string) bool { return strings.HasPrefix(uid, SharedMirrorUIDPrefix) }

// GitOpsViewUIDPrefix tags copies of GitOps-defined ("mto.grafana/aggregate-view")
// dashboards pushed into aggregate-view orgs. It is itself MirrorUIDPrefix-prefixed
// so isMirrorUID recognizes it and the existing orphan cleanup manages it.
//
// Known class ambiguity (accepted, same as the m-s- class): a tenant literally
// named "g" produces per-tenant mirror UIDs of the same shape. The distinct salt
// prevents actual UID collisions, and every prefix-scoped check must stay
// deletion-EXEMPTING — misclassification may only ever over-protect.
const GitOpsViewUIDPrefix = MirrorUIDPrefix + "g-"

// deriveGitOpsViewUID returns a deterministic ≤40-char UID for the copy of a
// GitOps-defined view dashboard. Form: "m-g-<hash8>-<baseUID>", truncated to
// fit. The salt ("gitopsview|") is distinct from the per-tenant ("<tenant>:"),
// union ("union|"), and shared ("shared|") salts, so a view-dashboard UID can
// never collide with any other class.
func deriveGitOpsViewUID(baseUID string) string {
	sum := sha256.Sum256([]byte("gitopsview|" + baseUID))
	hash8 := hex.EncodeToString(sum[:])[:8]
	uid := fmt.Sprintf("%s%s-%s", GitOpsViewUIDPrefix, hash8, baseUID)
	if len(uid) > grafanaUIDMaxLen {
		return uid[:grafanaUIDMaxLen]
	}
	return uid
}

// isGitOpsViewUID reports whether uid belongs to the GitOps view-dashboard class.
func isGitOpsViewUID(uid string) bool { return strings.HasPrefix(uid, GitOpsViewUIDPrefix) }

// deriveGitOpsViewFolderUID returns the UID of the folder GitOps view dashboards
// are placed in, derived from its TITLE so two dashboards naming the same folder
// share one, and two naming different folders get their own. It reuses the m-f-
// top-folder class (distinct salt from deriveMirrorFolderUID and
// deriveSharedFolderUID) so the existing folder orphan cleanup — including the
// child-before-parent ordering — manages it with zero changes.
func deriveGitOpsViewFolderUID(title string) string {
	sum := sha256.Sum256([]byte("gitopsviewfolder|" + title))
	hash := hex.EncodeToString(sum[:])
	candidate := fmt.Sprintf("%sf-%s", MirrorUIDPrefix, hash[:32])
	if len(candidate) > grafanaUIDMaxLen {
		candidate = candidate[:grafanaUIDMaxLen]
	}
	return candidate
}

// deriveSharedFolderUID returns the per-author "Shared — <login>" folder UID
// in recipients' orgs. It reuses the m-f- top-folder class (distinct salt from
// deriveMirrorFolderUID) so the existing folder orphan cleanup — including the
// child-before-parent ordering — manages it with zero changes.
func deriveSharedFolderUID(authorLogin string) string {
	sum := sha256.Sum256([]byte("sharedfolder|" + authorLogin))
	hash := hex.EncodeToString(sum[:])
	candidate := fmt.Sprintf("%sf-%s", MirrorUIDPrefix, hash[:32])
	if len(candidate) > grafanaUIDMaxLen {
		candidate = candidate[:grafanaUIDMaxLen]
	}
	return candidate
}

// deriveTenantDatasourceUID returns the UID for a tenant-scoped clone of a base
// datasource in a tenant org. The natural form is "<baseUID>-<tenant>"; when that
// exceeds Grafana's UID limit it is compressed deterministically with a hash
// anchor (as deriveMirrorUID does) so long tenant names still get a valid, stable,
// collision-resistant UID. Below the limit the natural form is returned unchanged,
// so datasources created before this change keep their UID across an upgrade.
func deriveTenantDatasourceUID(baseUID, tenant string) string {
	natural := fmt.Sprintf("%s-%s", baseUID, tenant)
	if len(natural) <= grafanaUIDMaxLen {
		return natural
	}
	sum := sha256.Sum256([]byte(baseUID + ":" + tenant))
	hash8 := hex.EncodeToString(sum[:])[:8]
	suffix := "-" + hash8
	// Fill the remaining budget with the natural prefix so the UID stays
	// human-recognizable; the hash anchor guarantees uniqueness.
	return natural[:grafanaUIDMaxLen-len(suffix)] + suffix
}

// tenantDatasourceBaseUID recovers the base datasource UID from a datasource ref
// found on a dashboard in a tenant org. It matches against the known base UIDs
// (vars.Datasources) so it works whether the ref is a raw base UID, the natural
// "<base>-<tenant>" clone, or the hash-compressed clone used for long names.
// A raw base UID returns (base, true) with base == uidStr; a tenant-scoped clone
// returns the underlying base (base != uidStr). Returns ("", false) if the ref is
// not any known base datasource or a tenant clone of one.
func tenantDatasourceBaseUID(uidStr, tenant string, known map[string]string) (string, bool) {
	if len(known) == 0 {
		return "", false
	}
	// Raw base UID (ref not yet tenant-scoped).
	if _, ok := known[uidStr]; ok {
		return uidStr, true
	}
	// Natural tenant-scoped form "<base>-<tenant>".
	if strings.HasSuffix(uidStr, "-"+tenant) {
		if base := strings.TrimSuffix(uidStr, "-"+tenant); base != "" {
			if _, ok := known[base]; ok {
				return base, true
			}
		}
	}
	// Hash-compressed form (long names): recompute for each known base.
	for base := range known {
		if deriveTenantDatasourceUID(base, tenant) == uidStr {
			return base, true
		}
	}
	return "", false
}

func isMirrorUID(uid string) bool { return strings.HasPrefix(uid, MirrorUIDPrefix) }

// derivedMirrorUIDPattern matches the shape every derive*UID function produces:
// "m-", a class-or-tenant segment, then the 8-hex hash anchor. That hash always
// sits within the first 19 bytes, so truncation can never remove it.
var derivedMirrorUIDPattern = regexp.MustCompile(`^m-.+-[0-9a-f]{8}(?:-|$)`)

// looksLikeDerivedMirrorUID reports whether uid has the structure of any UID this
// operator derives. Prefer it over isMirrorUID when REFUSING input: the bare
// "m-" prefix also matches a dashboard a user named "m-my-metrics".
//
// Do NOT use it to scope deletion — cleanup must stay prefix-based, where
// misclassification may only ever over-protect.
func looksLikeDerivedMirrorUID(uid string) bool {
	return isMirrorFolderUID(uid) || derivedMirrorUIDPattern.MatchString(uid)
}
func isMirrorSubFolderUID(uid string) bool {
	return strings.HasPrefix(uid, MirrorUIDPrefix+"sf-")
}
func isMirrorFolderUID(uid string) bool {
	return strings.HasPrefix(uid, MirrorUIDPrefix+"f-") || isMirrorSubFolderUID(uid)
}

// deriveMirrorFolderUID returns the tenant's top-level mirror folder UID.
// Same value across aggregated-view orgs (folder UIDs are org-scoped), so the
// pre-built tenant bundle can be reused per user.
func deriveMirrorFolderUID(memberTenant string) string {
	sum := sha256.Sum256([]byte("folder|" + memberTenant))
	hash := hex.EncodeToString(sum[:])
	candidate := fmt.Sprintf("%sf-%s", MirrorUIDPrefix, hash[:32])
	if len(candidate) > grafanaUIDMaxLen {
		candidate = candidate[:grafanaUIDMaxLen]
	}
	return candidate
}

// deriveMirrorSubFolderUID returns the mirror UID for a source folder
// nested under the tenant's top-level container. Distinct salt from
// deriveMirrorFolderUID so the two namespaces never collide.
func deriveMirrorSubFolderUID(memberTenant, sourceFolderUID string) string {
	sum := sha256.Sum256([]byte("subfolder|" + memberTenant + "|" + sourceFolderUID))
	hash := hex.EncodeToString(sum[:])
	candidate := fmt.Sprintf("%ssf-%s", MirrorUIDPrefix, hash[:32])
	if len(candidate) > grafanaUIDMaxLen {
		candidate = candidate[:grafanaUIDMaxLen]
	}
	return candidate
}

type folderTitleData struct {
	Tenant string
}

// renderFolderTitle executes the aggregated-view FolderPrefix template.
// Unknown variables raise an error so admin typos surface loudly.
func renderFolderTitle(templateStr, memberTenant string) (string, error) {
	if templateStr == "" {
		return "", nil
	}
	tpl, err := template.New("folderPrefix").Option("missingkey=error").Parse(templateStr)
	if err != nil {
		return "", fmt.Errorf("parsing folderPrefix template %q: %w", templateStr, err)
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, folderTitleData{Tenant: memberTenant}); err != nil {
		return "", fmt.Errorf("executing folderPrefix template %q: %w", templateStr, err)
	}
	return buf.String(), nil
}

// dashboardDSRefVisitor is the single traversal contract for datasource refs
// in dashboard JSON. visitRefNode is called for every node that can carry a
// "datasource" ref — panels (incl. nested rows), panel targets, templating
// list items, annotation list items. visitPanel, when set, is additionally
// called once per panel node (e.g. libraryPanel detection). visitTemplatingItem,
// when set, REPLACES visitRefNode for templating list items — for visitors that
// treat template variables differently from plain refs (e.g. the taxonomy
// scanner exempts datasource-type variables).
type dashboardDSRefVisitor struct {
	visitRefNode        func(node *ajson.Node) error
	visitPanel          func(panel *ajson.Node) error
	visitTemplatingItem func(item *ajson.Node) error
}

// walkDashboardDSRefs is the ONE walker over a dashboard's datasource-ref
// locations, shared by the mirror UID rewriter and the shared-dashboard ref
// scanner so the two can never silently diverge on WHICH nodes are inspected.
// What each does WITH a ref intentionally differs (rewriting needs uid+type to
// write back; taxonomy classification needs only identity) — the decoders stay
// separate, the traversal does not.
func walkDashboardDSRefs(root *ajson.Node, v dashboardDSRefVisitor) error {
	if root == nil {
		return nil
	}
	if root.HasKey("panels") {
		panels, err := root.GetKey("panels")
		if err != nil {
			return fmt.Errorf("getting panels: %w", err)
		}
		if err := walkPanelNodes(panels, v); err != nil {
			return err
		}
	}
	for _, key := range []string{"templating", "annotations"} {
		items, err := listItems(root, key)
		if err != nil {
			return err
		}
		visit := v.visitRefNode
		if key == "templating" && v.visitTemplatingItem != nil {
			visit = v.visitTemplatingItem
		}
		for _, item := range items {
			if err := visit(item); err != nil {
				return err
			}
		}
	}
	return nil
}

func walkPanelNodes(panels *ajson.Node, v dashboardDSRefVisitor) error {
	if panels.Type() != ajson.Array {
		return nil
	}
	for i := 0; i < panels.Size(); i++ {
		panel, err := panels.GetIndex(i)
		if err != nil {
			return fmt.Errorf("getting panel %d: %w", i, err)
		}
		if v.visitPanel != nil {
			if err := v.visitPanel(panel); err != nil {
				return err
			}
		}
		if err := v.visitRefNode(panel); err != nil {
			return err
		}
		if panel.HasKey("targets") {
			targets, err := panel.GetKey("targets")
			if err != nil {
				return fmt.Errorf("getting panel %d targets: %w", i, err)
			}
			if targets.Type() == ajson.Array {
				for j := 0; j < targets.Size(); j++ {
					target, err := targets.GetIndex(j)
					if err != nil {
						return fmt.Errorf("getting target %d.%d: %w", i, j, err)
					}
					if err := v.visitRefNode(target); err != nil {
						return err
					}
				}
			}
		}
		if panel.HasKey("panels") {
			nested, err := panel.GetKey("panels")
			if err != nil {
				return fmt.Errorf("getting nested panels in row %d: %w", i, err)
			}
			if err := walkPanelNodes(nested, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// listItems returns root.<key>.list as a slice of nodes, or nil when absent.
func listItems(root *ajson.Node, key string) ([]*ajson.Node, error) {
	if root == nil || !root.HasKey(key) {
		return nil, nil
	}
	container, err := root.GetKey(key)
	if err != nil {
		return nil, fmt.Errorf("getting %s: %w", key, err)
	}
	if !container.HasKey("list") {
		return nil, nil
	}
	list, err := container.GetKey("list")
	if err != nil {
		return nil, fmt.Errorf("getting %s list: %w", key, err)
	}
	if list.Type() != ajson.Array {
		return nil, nil
	}
	out := make([]*ajson.Node, 0, list.Size())
	for i := 0; i < list.Size(); i++ {
		item, err := list.GetIndex(i)
		if err != nil {
			return nil, fmt.Errorf("getting %s item %d: %w", key, i, err)
		}
		out = append(out, item)
	}
	return out, nil
}

// rewriteDashboardDatasourceUIDsForMirror walks the dashboard JSON and
// rewrites datasource refs (object form only) for every managed baseUID
// in vars.Datasources to its mirror UID. Covered locations:
// panels[].datasource, panels[].targets[].datasource, nested rows under
// panels[].panels[].*, templating.list[].datasource, annotations.list[].datasource.
// String-form refs ("Prometheus") are left untouched.
func rewriteDashboardDatasourceUIDsForMirror(
	root *ajson.Node,
	vars *extv1alpha1.OperatorReconcileVars,
	memberTenant string,
) error {
	return walkDashboardDSRefs(root, dashboardDSRefVisitor{
		visitRefNode: func(node *ajson.Node) error {
			return rewriteOneDSRefForMirror(node, vars, memberTenant)
		},
	})
}

// rewriteOneDSRefForMirror rewrites node.datasource.uid in place when the
// underlying baseUID is in vars.Datasources. Idempotent; already-mirrored
// UIDs and string-form refs are left alone.
func rewriteOneDSRefForMirror(node *ajson.Node, vars *extv1alpha1.OperatorReconcileVars, memberTenant string) error {
	if !node.HasKey("datasource") {
		return nil
	}
	ds, err := node.GetKey("datasource")
	if err != nil {
		return fmt.Errorf("getting datasource: %w", err)
	}
	if ds.Type() != ajson.Object {
		return nil
	}
	if !ds.HasKey("uid") || !ds.HasKey("type") {
		return nil
	}
	uidStr, err := ds.MustKey("uid").GetString()
	if err != nil {
		return nil
	}
	if vars == nil {
		return nil
	}
	// Resolve against the known base datasources FIRST, before any prefix
	// heuristic. A ref that resolves to a base datasource must be rewritten to its
	// mirror UID even when the base UID itself starts with MirrorUIDPrefix —
	// nothing stops a user from naming a datasource "m-prometheus", and skipping
	// it would leave the panel pointing at a UID that doesn't exist in the
	// aggregate org. Resolving first is authoritative and keeps the rewrite
	// idempotent: an already-mirrored UID (m-<tenant>-<hash>-<base> or
	// m-u-<hash>-<base>) is not a known base and matches no tenant-clone form, so
	// it resolves to (,false) and is left alone.
	// uidStr may be the raw base UID or a tenant-scoped clone (natural or
	// hash-compressed form); tenantDatasourceBaseUID recovers the base either way.
	baseUID, ok := tenantDatasourceBaseUID(uidStr, memberTenant, vars.Datasources)
	if !ok {
		return nil
	}
	typeStr, err := ds.MustKey("type").GetString()
	if err != nil {
		return nil
	}
	mirrorUID := deriveMirrorUID(memberTenant, baseUID)
	return ds.SetObject(map[string]*ajson.Node{
		"type": ajson.StringNode("", typeStr),
		"uid":  ajson.StringNode("", mirrorUID),
	})
}
