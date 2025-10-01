package client

import (
	"github.com/stakater-ab/mto-extension-grafana/internal/components/simplejson"
)

type GrafanaSearchType string

const (
	GrafanaSearchTypeFolder    GrafanaSearchType = "dash-folder"
	GrafanaSearchTypeDashboard GrafanaSearchType = "dash-db"
)

type GrafanaHealth struct {
	Database string `json:"database,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Version  string `json:"version,omitempty"`
}

type GrafanaBasicResponse struct {
	Message string `json:"message,omitempty"`
	OrgId   int    `json:"orgId,omitempty"`
	Id      int    `json:"id,omitempty"`
}

type GrafanaDashboard struct {
	Dashboard GrafanaDashboardDetail `json:"dashboard,omitempty"`
	Meta      GrafanaDashboardMeta   `json:"meta,omitempty"`
}

type GrafanaDashboardDetail struct {
	Id            int      `json:"id,omitempty"`
	Uid           string   `json:"uid,omitempty"`
	Title         string   `json:"title,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Timezone      string   `json:"timezone,omitempty"`
	SchemaVersion int      `json:"schemaVersion,omitempty"`
	Version       int      `json:"version,omitempty"`
	// More fields can be added as needed
}

type GrafanaDashboardMeta struct {
	IsStarred bool   `json:"isStarred,omitempty"`
	Url       string `json:"url,omitempty"`
	FolderId  int    `json:"folderId,omitempty"`
	FolderUid string `json:"folderUid,omitempty"`
	Slug      string `json:"slug,omitempty"` // deprecated in Grafana v5.0
}

type GrafanaDashboardResponse struct {
	Id      int    `json:"id,omitempty"`
	Uid     string `json:"uid,omitempty"`
	Url     string `json:"url,omitempty"`
	Status  string `json:"status,omitempty"`
	Version int    `json:"version,omitempty"`
	Slug    string `json:"slug,omitempty"` // deprecated in Grafana v5.0
}

type GrafanaSearchResult struct {
	Id          int               `json:"id,omitempty"`
	Uid         string            `json:"uid,omitempty"`
	OrgId       int               `json:"orgId,omitempty"`
	Title       string            `json:"title,omitempty"`
	Url         string            `json:"url,omitempty"`
	Slug        string            `json:"slug,omitempty"`
	Type        GrafanaSearchType `json:"type,omitempty"`
	Tags        []string          `json:"tags,omitempty"`
	IsStarred   bool              `json:"isStarred,omitempty"`
	Uri         string            `json:"uri,omitempty"` // deprecated in Grafana v5.0
	FolderId    int               `json:"folderId,omitempty"`
	FolderUid   string            `json:"folderUid,omitempty"`
	FolderTitle string            `json:"folderTitle,omitempty"`
	FolderUrl   string            `json:"folderUrl,omitempty"`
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
type GrafanaDataSource_OLD struct {
	Id                int            `json:"id,omitempty"`
	OrgID             int            `json:"orgId,omitempty"`
	UID               string         `json:"uid,omitempty"`
	Name              string         `json:"name,omitempty"`
	Type              string         `json:"type,omitempty"`
	TypeLogoUrl       string         `json:"typeLogoUrl,omitempty"`
	Access            string         `json:"access,omitempty"`
	Url               string         `json:"url,omitempty"`
	Password          string         `json:"password,omitempty"`
	User              string         `json:"user,omitempty"`
	Database          string         `json:"database,omitempty"`
	BasicAuth         bool           `json:"basicAuth,omitempty"`
	BasicAuthUser     string         `json:"basicAuthUser,omitempty"`
	BasicAuthPassword string         `json:"basicAuthPassword,omitempty"`
	WithCredentials   bool           `json:"withCredentials,omitempty"`
	IsDefault         bool           `json:"isDefault,omitempty"`
	JsonData          map[string]any `json:"jsonData"`
	SecureJsonFields  map[string]any `json:"secureJsonFields"`
	ReadOnly          bool           `json:"readOnly,omitempty"`
	Version           int            `json:"version,omitempty"`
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
