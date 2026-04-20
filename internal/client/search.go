package client

import (
	"net/url"
	"strconv"
)

type GrafanaSearchType string

const (
	GrafanaSearchTypeFolder    GrafanaSearchType = "dash-folder"
	GrafanaSearchTypeDashboard GrafanaSearchType = "dash-db"
)

// GrafanaSearchParams builds query parameters for the Grafana search API.
type GrafanaSearchParams struct {
	params url.Values
}

func NewGrafanaSearchParams() *GrafanaSearchParams {
	return &GrafanaSearchParams{
		params: url.Values{},
	}
}

func (s *GrafanaSearchParams) setParam(key, value string) *GrafanaSearchParams {
	s.params.Set(key, value)
	return s
}

// Search Query
func (s *GrafanaSearchParams) WithQuery(value string) *GrafanaSearchParams {
	return s.setParam("query", value)
}

// List of tags to search for
func (s *GrafanaSearchParams) WithTag(value string) *GrafanaSearchParams {
	return s.setParam("tag", value)
}

// Type to search for, GrafanaDashboardTypeFolder (dash-folder) or GrafanaDashboardTypeDB (dash-db)
func (s *GrafanaSearchParams) WithType(value GrafanaSearchType) *GrafanaSearchParams {
	return s.setParam("type", string(value))
}

// List of dashboard id’s to search for
func (s *GrafanaSearchParams) WithDashboardIds(values ...string) *GrafanaSearchParams {
	s.params.Del("dashboardIds")
	for _, v := range values {
		s.params.Add("dashboardIds", v)
	}
	return s
}

// List of dashboard uid’s to search for
func (s *GrafanaSearchParams) WithDashboardUIDs(values ...string) *GrafanaSearchParams {
	s.params.Del("dashboardUIDs")
	for _, v := range values {
		s.params.Add("dashboardUIDs", v)
	}
	return s
}

// WithFolderUIDs sets the folder UIDs to search in.
func (s *GrafanaSearchParams) WithFolderUIDs(values ...string) *GrafanaSearchParams {
	s.params.Del("folderUIDs")
	for _, v := range values {
		s.params.Add("folderUIDs", v)
	}
	return s
}

// Flag indicating if only starred Dashboards should be returned
func (s *GrafanaSearchParams) WithStarred(value bool) *GrafanaSearchParams {
	if value {
		return s.setParam("starred", "true")
	}
	return s.setParam("starred", "false")
}

// Limit the number of returned results (max is 5000; default is 1000)
func (s *GrafanaSearchParams) WithLimit(value int) *GrafanaSearchParams {
	if value > 5000 {
		value = 5000
	}
	if value < 1 {
		value = 1
	}
	return s.setParam("limit", strconv.Itoa(value))
}

// Use this parameter to access hits beyond limit.
// Numbering starts at 1.
// This acts as page size.
// Only available in Grafana v6.2+.
func (s *GrafanaSearchParams) WithPage(value int) *GrafanaSearchParams {
	if value < 1 {
		value = 1
	}
	return s.setParam("page", strconv.Itoa(value))
}

// Values returns the underlying multi-valued parameters.
func (s *GrafanaSearchParams) Values() url.Values {
	return s.params
}

// ToMap returns a flat map of parameters (first value per key).
func (s *GrafanaSearchParams) ToMap() map[string]string {
	m := make(map[string]string, len(s.params))
	for k, vals := range s.params {
		if len(vals) > 0 {
			m[k] = vals[0]
		}
	}
	return m
}

// ToQueryString encodes all parameters for use in a URL.
func (s *GrafanaSearchParams) ToQueryString() string {
	return s.params.Encode()
}
