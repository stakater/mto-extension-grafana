package grafana

import (
	"encoding/json"
)

//region Organisation

type OrganisationAddress struct {
	Address1 string `json:"address1,omitempty"`
	Address2 string `json:"address2,omitempty"`
	City     string `json:"city,omitempty"`
	ZipCode  string `json:"zipCode,omitempty"`
	State    string `json:"state,omitempty"`
	Country  string `json:"country,omitempty"`
}

type Organisation struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`

	Address OrganisationAddress `json:"address,omitempty"`
}

type OrganisationCreateResponse struct {
	ID      int64  `json:"id,omitempty"`
	Message string `json:"message,omitempty"`
}

type OrganisationCreateRequest struct {
	Name string `json:"name,omitempty"`
}

//endregion

//region Datasource

type Datasource struct {
	ID   int64  `json:"id,omitempty"`
	Name string `json:"name,omitempty"`

	// Deprecated field, it has no effect
	OrgId int64 `json:"orgId,omitempty"`

	UID         string `json:"uid,omitempty"`
	Type        string `json:"type,omitempty"`
	TypeLogoUrl string `json:"typeLogoUrl,omitempty"`
	URL         string `json:"url,omitempty"`
	Access      string `json:"access,omitempty"`
	Database    string `json:"database,omitempty"`
	User        string `json:"user,omitempty"`
	Password    string `json:"password,omitempty"`

	BasicAuth         *bool  `json:"basicAuth,omitempty"`
	BasicAuthUser     string `json:"basicAuthUser,omitempty"`
	BasicAuthPassword string `json:"basicAuthPassword,omitempty"`

	WithCredentials *bool `json:"withCredentials,omitempty"`
	IsDefault       *bool `json:"isDefault,omitempty"`

	// Whether to enable/disable editing of the datasource in Grafana UI
	Editable       *bool           `json:"editable,omitempty"`
	ReadOnly       *bool           `json:"readOnly,omitempty"`
	Version        int64           `json:"version,omitempty"`
	JSONData       json.RawMessage `json:"jsonData,omitempty"`
	SecureJSONData json.RawMessage `json:"secureJsonData,omitempty"`
}

type DatasourceCreateRequest struct {
}

type DatasourceCreateResponse struct {
	Datasource `json:"datasource,inline,omitempty"`

	ID      int64  `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	Message string `json:"message,omitempty"`
}

//endregion
