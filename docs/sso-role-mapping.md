# SSO Role Mapping

## The Issue

Users were getting incorrect roles when logging into Grafana via SSO. The highest role from any group was being applied to ALL organizations instead of per-org roles.

### Problem Observed

```
┌────────┬───────────────────┬─────────────────┬───────────────────┐
│  User  │      Groups       │    Expected     │      Actual       │
├────────┼───────────────────┼─────────────────┼───────────────────┤
│ User 1 │ viewers + owners  │ Viewer + Admin  │ ✓ Correct         │
├────────┼───────────────────┼─────────────────┼───────────────────┤
│ User 2 │ owners + editors  │ Admin + Editor  │ ✗ Admin + Admin   │
├────────┼───────────────────┼─────────────────┼───────────────────┤
│ User 3 │ editors + viewers │ Editor + Viewer │ ✗ Editor + Editor │
└────────┴───────────────────┴─────────────────┴───────────────────┘
```

The pattern: the **higher role** is being applied to both orgs for Users 2 and 3.

### Root Cause

Grafana uses two settings for role assignment:

1. **`orgMapping`** - Maps groups to orgs with roles: `group:orgID:role`
2. **`roleAttributePath`** - JMESPath expression returning a SINGLE role

When both are set, Grafana uses the **HIGHEST** role between them for each org.

The `roleAttributePath` expression evaluates left-to-right and returns the **FIRST** match.

**For User 1** (viewers + owners):
- `roleAttributePath` evaluates to `'viewer'` (first match: demo-1-viewers)
- orgMapping: Viewer for demo-1, Admin for demo-2
- Result: `max(viewer, viewer)=Viewer`, `max(viewer, admin)=Admin` ✓

**For User 2** (owners + editors):
- `roleAttributePath` evaluates to `'admin'` (first match: demo-1-owners)
- orgMapping: Admin for demo-1, Editor for demo-2
- Result: `max(admin, admin)=Admin`, `max(admin, editor)=Admin` ✗

**For User 3** (editors + viewers):
- `roleAttributePath` evaluates to `'editor'` (first match: demo-1-editors)
- orgMapping: Editor for demo-1, Viewer for demo-2
- Result: `max(editor, editor)=Editor`, `max(editor, viewer)=Editor` ✗

### Why User 1 Worked

User 1's first matching group was `viewers` which returns the lowest role `'viewer'`. Since `viewer` is lower than or equal to all their orgMapping roles, the orgMapping roles took effect.

For Users 2 and 3, their first matching group returned a higher role that overrode the lower roles from orgMapping.

## The Fix

**File:** `internal/controller/reconcilers/grafana/grafanaconfig.go`

**Change:** `buildRoleAttributePath()` now only includes cluster-admin patterns, not tenant roles. Tenant roles are handled solely by `orgMapping`.

**Before:**
```go
// Cluster-admin patterns
exprs = append(exprs, looper(adminEntry.Pattern, adminEntry.GrafanaRole)...)

// Tenant patterns (CAUSED THE ISSUE)
for _, ten := range mtoList.Items {
    exprs = append(exprs, looper(ownerPat, ownerEntry.GrafanaRole)...)
    exprs = append(exprs, looper(editorPat, editorEntry.GrafanaRole)...)
    exprs = append(exprs, looper(viewerPat, viewerEntry.GrafanaRole)...)
}
```

**After:**
```go
// Only cluster-admin patterns
// Tenant roles are handled by orgMapping which specifies role per org
adminEntry := ext.Spec.TenantRoleMapping.Admin
exprs = append(exprs, looper(adminEntry.Pattern, adminEntry.GrafanaRole)...)

// Fallback for users who don't match any pattern
fallback := r.getFallbackRole(ext)
```

## Current Behavior

### roleAttributePath

Only contains cluster-admin detection:

```
contains(groups, 'clusteradmin') && 'grafanaadmin' ||
contains(groups, 'cluster-admin') && 'grafanaadmin' ||
'None'
```

### orgMapping

Handles all tenant roles:

```
tenant-demo-1-owners:9:Admin,
tenant-demo-1-editors:9:Editor,
tenant-demo-1-viewers:9:Viewer,
tenant-demo-2-owners:10:Admin,
tenant-demo-2-editors:10:Editor,
tenant-demo-2-viewers:10:Viewer
```

### Regular Tenant Users

1. `roleAttributePath` returns `'None'` (no cluster-admin match)
2. `orgMapping` assigns per-org roles
3. Final role = `max(None, orgMapping)` = **orgMapping role**

Now Users 2 and 3 get correct per-org roles.

### GrafanaAdmin Users

Users with `clusteradmin` or `cluster-admin` group:

1. `roleAttributePath` returns `'grafanaadmin'`
2. User becomes **Grafana Server Administrator**
3. Has full access to ALL organizations and server settings

**GrafanaAdmin capabilities:**
- Access all organizations
- Create/delete organizations
- Manage all users
- Change server settings
- Access admin APIs

## Role Hierarchy

```
GrafanaAdmin  (server-wide admin, not org-specific)
     │
   Admin      (org-level, full control within org)
     │
   Editor     (org-level, can edit dashboards/alerts)
     │
   Viewer     (org-level, read-only access)
     │
   None       (no access, login denied if roleAttributeStrict=true)
```
