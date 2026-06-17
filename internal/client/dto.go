package client

import (
	"encoding/json"
	"fmt"
	"time"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/simplejson"
)

// RefreshInterval represents a Grafana dashboard refresh interval
// which can be either false (no refresh) or a duration string like "5s", "1m"
type RefreshInterval string

// UnmarshalJSON implements json.Unmarshaler to handle both boolean false and string values
func (r *RefreshInterval) UnmarshalJSON(data []byte) error {
	// Try to unmarshal as boolean first
	var boolVal bool
	if err := json.Unmarshal(data, &boolVal); err == nil {
		if boolVal {
			return fmt.Errorf("refresh interval cannot be true, only false or a duration string")
		}
		*r = ""
		return nil
	}

	// Try to unmarshal as string
	var stringVal string
	if err := json.Unmarshal(data, &stringVal); err == nil {
		*r = RefreshInterval(stringVal)
		return nil
	}

	return fmt.Errorf("refresh interval must be either false or a duration string")
}

// MarshalJSON implements json.Marshaler
func (r RefreshInterval) MarshalJSON() ([]byte, error) {
	if r == "" {
		return json.Marshal(false)
	}
	return json.Marshal(string(r))
}

// String returns the string representation
func (r RefreshInterval) String() string {
	return string(r)
}

// IsEmpty returns true if no refresh is set
func (r RefreshInterval) IsEmpty() bool {
	return r == ""
}

type GrafanaHealth struct {
	Database string `json:"database,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Version  string `json:"version,omitempty"`
}

type GrafanaErrorResponse struct {

	// Error An optional detailed description of the actual error. Only included if running in developer mode.
	Error string `json:"error,omitempty"`

	// a human readable version of the error
	// Required: true
	Message *string `json:"message"`

	// Status An optional status to denote the cause of the error.
	//
	// For example, a 412 Precondition Failed error may include additional information of why that error happened.
	Status string `json:"status,omitempty"`
}

type GrafanaDashboard struct {
	Dashboard GrafanaDashboardDetail `json:"dashboard,omitempty"`
	Meta      GrafanaDashboardMeta   `json:"meta,omitempty"`
}

// GrafanaDashboardFull is the raw, full-fidelity dashboard payload from
// /api/dashboards/uid/{uid}. Unlike GrafanaDashboard, the Dashboard field is
// RawMessage so panels/templating/queries survive an unmarshal-marshal cycle.
// Used when mirroring manually-created dashboards into aggregated-view orgs.
type GrafanaDashboardFull struct {
	Dashboard json.RawMessage      `json:"dashboard,omitempty"`
	Meta      GrafanaDashboardMeta `json:"meta,omitempty"`
}

type GrafanaDashboardDetail struct {
	ID            int             `json:"id,omitempty"`
	UID           string          `json:"uid,omitempty"`
	Title         string          `json:"title,omitempty"`
	Tags          []string        `json:"tags,omitempty"`
	Timezone      string          `json:"timezone,omitempty"`
	SchemaVersion int             `json:"schemaVersion,omitempty"`
	Refresh       RefreshInterval `json:"refresh,omitempty"`
	// More fields can be added as needed
}

type GrafanaDashboardMeta struct {
	IsStarred bool   `json:"isStarred,omitempty"`
	Url       string `json:"url,omitempty"`
	FolderID  int    `json:"folderId,omitempty"`
	FolderUID string `json:"folderUid,omitempty"`
	Slug      string `json:"slug,omitempty"` // deprecated in Grafana v5.0
}

type GrafanaDashboardRequest struct {
	Dashboard    *simplejson.Json `json:"dashboard" binding:"Required"`
	UserID       int64            `json:"userId" xorm:"user_id"`
	Overwrite    bool             `json:"overwrite"`
	Message      string           `json:"message"`
	OrgID        int64            `json:"-" xorm:"org_id"`
	RestoredFrom int              `json:"-"`
	PluginID     string           `json:"-" xorm:"plugin_id"`
	APIVersion   string           `json:"-" xorm:"api_version"`

	// Deprecated: use FolderUID instead
	FolderID  int64  `json:"folderId" xorm:"folder_id"`
	FolderUID string `json:"folderUid" xorm:"folder_uid"`
	IsFolder  bool   `json:"isFolder"`

	UpdatedAt time.Time
}

type GrafanaDashboardResponse struct {
	Id      int    `json:"id,omitempty"`
	Uid     string `json:"uid,omitempty"`
	Url     string `json:"url,omitempty"`
	Status  string `json:"status,omitempty"`
	Version int    `json:"version,omitempty"`
	Slug    string `json:"slug,omitempty"` // deprecated in Grafana v5.0
}

type GrafanaPermissions struct {
	ID             int                               `json:"id,omitempty"`
	DashboardID    int                               `json:"dashboardId,omitempty"`
	Created        time.Time                         `json:"created,omitempty"`
	Updated        time.Time                         `json:"updated,omitempty"`
	UserID         int                               `json:"userId,omitempty"`
	UserLogin      string                            `json:"userLogin,omitempty"`
	UserEmail      string                            `json:"userEmail,omitempty"`
	TeamID         int                               `json:"teamId,omitempty"`
	Team           string                            `json:"team,omitempty"`
	Role           extv1alpha1.GrafanaRoleType       `json:"role,omitempty"`
	Permission     extv1alpha1.GrafanaPermissionType `json:"permission,omitempty"`
	PermissionName string                            `json:"permissionName,omitempty"`
	Uid            string                            `json:"uid,omitempty"`
	Title          string                            `json:"title,omitempty"`
	Slug           string                            `json:"slug,omitempty"`
	IsFolder       bool                              `json:"isFolder,omitempty"`
	Url            string                            `json:"url,omitempty"`
}

type GrafanaPermission struct {
	Role       extv1alpha1.GrafanaRoleType       `json:"role,omitempty"`
	Permission extv1alpha1.GrafanaPermissionType `json:"permission,omitempty"`
	TeamId     int                               `json:"teamId,omitempty"`
	UserId     int                               `json:"userId,omitempty"`
}

type GrafanaPermissionRequest struct {
	Items []*GrafanaPermission `json:"items" binding:"Required"`
}

type GrafanaSearchResult struct {
	Id          int               `json:"id,omitempty"`
	UID         string            `json:"uid,omitempty"`
	OrgId       int               `json:"orgId,omitempty"`
	Title       string            `json:"title,omitempty"`
	Url         string            `json:"url,omitempty"`
	Slug        string            `json:"slug,omitempty"`
	Type        GrafanaSearchType `json:"type,omitempty"`
	Tags        []string          `json:"tags,omitempty"`
	IsStarred   bool              `json:"isStarred,omitempty"`
	URI         string            `json:"uri,omitempty"` // deprecated in Grafana v5.0
	FolderID    int               `json:"folderId,omitempty"`
	FolderUID   string            `json:"folderUid,omitempty"`
	FolderTitle string            `json:"folderTitle,omitempty"`
	FolderURL   string            `json:"folderUrl,omitempty"`
	SortMeta    int               `json:"sortMeta,omitempty"`
	IsDeleted   bool              `json:"isDeleted,omitempty"`
}

type GrafanaDataSource struct {
	Name            string            `json:"name"`
	Type            string            `json:"type" binding:"Required"`
	Access          string            `json:"access" binding:"Required"`
	URL             string            `json:"url"`
	User            string            `json:"user"`
	Database        string            `json:"database"`
	BasicAuth       bool              `json:"basicAuth"`
	BasicAuthUser   string            `json:"basicAuthUser"`
	WithCredentials bool              `json:"withCredentials"`
	IsDefault       bool              `json:"isDefault"`
	JsonData        *simplejson.Json  `json:"jsonData"`
	SecureJsonData  map[string]string `json:"secureJsonData"`
	UID             string            `json:"uid"`
	// swagger:ignore
	APIVersion string `json:"apiVersion,omitempty"`
	// swagger:ignore
	IsPrunable bool `json:"-"`

	OrgID    int64 `json:"-"`
	UserID   int64 `json:"-"`
	ReadOnly bool  `json:"-"`
	// EncryptedSecureJsonData map[string][]byte `json:"-"`
	// UpdateSecretFn          UpdateSecretFn    `json:"-"`
}

type GrafanaDataSourceResponse struct {
	Datasource GrafanaDataSource `json:"datasource"`
	Message    string            `json:"message,omitempty"`
	OrgId      int               `json:"orgId,omitempty"`
	Id         int               `json:"id,omitempty"`
}

type GrafanaOrganization struct {
	Id      int            `json:"id,omitempty"`
	Name    string         `json:"name,omitempty"`
	Address map[string]any `json:"address,omitempty"`
}

type GrafanaOrganizationResponse struct {
	//OrgId   int    `json:"orgId,omitempty"`
	OrgId   json.Number `json:"orgId,omitempty"`
	Message string      `json:"message,omitempty"`
}

type GrafanaDefaultResponse struct {
	Id      int    `json:"id,omitempty"`
	Message string `json:"message,omitempty"`
	Title   string `json:"title,omitempty"`
}

type GrafanaSsoSettings struct {
	Id       string         `json:"id,omitempty"`
	Provider string         `json:"provider,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
	Source   string         `json:"source,omitempty"`
}

type GrafanaAdminStats struct {
	Users       int `json:"users,omitempty"`
	Orgs        int `json:"orgs,omitempty"`
	Dashboards  int `json:"dashboards,omitempty"`
	Snapshots   int `json:"snapshots,omitempty"`
	Tags        int `json:"tags,omitempty"`
	Datasources int `json:"datasources,omitempty"`
	Playlists   int `json:"playlists,omitempty"`
	Stars       int `json:"stars,omitempty"`
	Alerts      int `json:"alerts,omitempty"`
	ActiveUsers int `json:"activeUsers,omitempty"`
}

type GrafanaFolder struct {
	ID    int    `json:"id,omitempty"`
	UID   string `json:"uid,omitempty"`
	Title string `json:"title,omitempty"`
	// The parent folder UID.
	ParentUID string    `json:"parentUid,omitempty"`
	URL       string    `json:"url,omitempty"`
	HasACL    bool      `json:"hasAcl,omitempty"`
	CanSave   bool      `json:"canSave,omitempty"`
	CanEdit   bool      `json:"canEdit,omitempty"`
	CanAdmin  bool      `json:"canAdmin,omitempty"`
	CreatedBy string    `json:"createdBy,omitempty"`
	Created   time.Time `json:"created,omitempty"`
	UpdatedBy string    `json:"updatedBy,omitempty"`
	Updated   time.Time `json:"updated,omitempty"`
	Version   int       `json:"version,omitempty"`
	// An array with the whole tree hierarchy, starting
	// from the root going down up to the parent folder.
	Parents []*GrafanaFolder `json:"parents,omitempty"`
	// Only on update
	Overwrite bool `json:"overwrite,omitempty"`
}

type GrafanaFolderReference struct {
	// Deprecated: use UID instead
	ID        int    `json:"id,omitempty"`
	UID       string `json:"uid,omitempty"`
	Title     string `json:"title,omitempty"`
	ParentUID string `json:"parentUid,omitempty"`
}

// --- Users ---

type GrafanaUser struct {
	ID            int64    `json:"id"`
	Login         string   `json:"login"`
	Email         string   `json:"email,omitempty"`
	Name          string   `json:"name,omitempty"`
	IsAdmin       bool     `json:"isAdmin,omitempty"`
	IsDisabled    bool     `json:"isDisabled,omitempty"`
	AuthLabels    []string `json:"authLabels,omitempty"`
	LastSeenAtAge string   `json:"lastSeenAtAge,omitempty"`
	// OrgID is the user's default org. Only populated by /api/users/{id}
	// (single-user GET); the list endpoint omits it.
	OrgID int64 `json:"orgId,omitempty"`
}

type GrafanaUserOrgMembership struct {
	OrgID int64  `json:"orgId"`
	Name  string `json:"name"`
	Role  string `json:"role"` // Viewer | Editor | Admin
}
