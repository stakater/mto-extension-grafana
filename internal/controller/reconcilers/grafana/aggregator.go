package grafana

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"text/template"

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
		a.DatasourceCount != b.DatasourceCount {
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
	if root == nil {
		return nil
	}
	if root.HasKey("panels") {
		panels, err := root.GetKey("panels")
		if err != nil {
			return fmt.Errorf("getting panels: %w", err)
		}
		if err := walkPanelsForMirror(panels, vars, memberTenant); err != nil {
			return err
		}
	}
	if root.HasKey("templating") {
		templating, err := root.GetKey("templating")
		if err != nil {
			return fmt.Errorf("getting templating: %w", err)
		}
		if templating.HasKey("list") {
			list, err := templating.GetKey("list")
			if err != nil {
				return fmt.Errorf("getting templating list: %w", err)
			}
			if list.Type() == ajson.Array {
				for i := 0; i < list.Size(); i++ {
					item, err := list.GetIndex(i)
					if err != nil {
						return fmt.Errorf("getting templating item %d: %w", i, err)
					}
					if err := rewriteOneDSRefForMirror(item, vars, memberTenant); err != nil {
						return err
					}
				}
			}
		}
	}
	if root.HasKey("annotations") {
		annotations, err := root.GetKey("annotations")
		if err != nil {
			return fmt.Errorf("getting annotations: %w", err)
		}
		if annotations.HasKey("list") {
			list, err := annotations.GetKey("list")
			if err != nil {
				return fmt.Errorf("getting annotations list: %w", err)
			}
			if list.Type() == ajson.Array {
				for i := 0; i < list.Size(); i++ {
					item, err := list.GetIndex(i)
					if err != nil {
						return fmt.Errorf("getting annotations item %d: %w", i, err)
					}
					if err := rewriteOneDSRefForMirror(item, vars, memberTenant); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func walkPanelsForMirror(panels *ajson.Node, vars *extv1alpha1.OperatorReconcileVars, memberTenant string) error {
	if panels.Type() != ajson.Array {
		return nil
	}
	for i := 0; i < panels.Size(); i++ {
		panel, err := panels.GetIndex(i)
		if err != nil {
			return fmt.Errorf("getting panel %d: %w", i, err)
		}
		if err := rewriteOneDSRefForMirror(panel, vars, memberTenant); err != nil {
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
					if err := rewriteOneDSRefForMirror(target, vars, memberTenant); err != nil {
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
			if err := walkPanelsForMirror(nested, vars, memberTenant); err != nil {
				return err
			}
		}
	}
	return nil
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
