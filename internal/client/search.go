package client

import (
	"net/url"
	"strconv"
	"strings"
)

type GrafanaSearchType string

const (
	GrafanaSearchTypeFolder    GrafanaSearchType = "dash-folder"
	GrafanaSearchTypeDashboard GrafanaSearchType = "dash-db"
)

type GrafanaSearchParams struct {
	params map[string]string
}

func NewGrafanaSearchParams() *GrafanaSearchParams {
	return &GrafanaSearchParams{
		params: make(map[string]string),
	}
}

func (s *GrafanaSearchParams) withParam(key, value string) *GrafanaSearchParams {
	s.params[key] = value
	return s
}

// Search Query
func (s *GrafanaSearchParams) WithQuery(value string) *GrafanaSearchParams {
	return s.withParam("query", value)
}

// List of tags to search for
func (s *GrafanaSearchParams) WithTag(value string) *GrafanaSearchParams {
	return s.withParam("tag", value)
}

// Type to search for, GrafanaDashboardTypeFolder (dash-folder) or GrafanaDashboardTypeDB (dash-db)
func (s *GrafanaSearchParams) WithType(value GrafanaSearchType) *GrafanaSearchParams {
	return s.withParam("type", string(value))
}

// List of dashboard id’s to search for
func (s *GrafanaSearchParams) WithDashboardIds(values ...string) *GrafanaSearchParams {
	return s.withParam("dashboardIds", strings.Join(values, ","))
}

// List of dashboard uid’s to search for
func (s *GrafanaSearchParams) WithDashboardUIDs(values ...string) *GrafanaSearchParams {
	return s.withParam("dashboardUIDs", strings.Join(values, ","))
}

// List of folder UIDs to search in
func (s *GrafanaSearchParams) WithFolderUIDs(values ...string) *GrafanaSearchParams {
	return s.withParam("folderUIDs", strings.Join(values, ","))
}

// Flag indicating if only starred Dashboards should be returned
func (s *GrafanaSearchParams) WithStarred(value bool) *GrafanaSearchParams {
	if value {
		return s.withParam("starred", "true")
	}
	return s.withParam("starred", "false")
}

// Limit the number of returned results (max is 5000; default is 1000)
func (s *GrafanaSearchParams) WithLimit(value int) *GrafanaSearchParams {
	if value > 5000 {
		value = 5000
	}
	if value < 1 {
		value = 1
	}
	return s.withParam("limit", strconv.Itoa(value))
}

// Use this parameter to access hits beyond limit.
// Numbering starts at 1.
// This acts as page size.
// Only available in Grafana v6.2+.
func (s *GrafanaSearchParams) WithPage(value int) *GrafanaSearchParams {
	if value < 1 {
		value = 1
	}
	return s.withParam("page", strconv.Itoa(value))
}

// Return parameters as map
func (s *GrafanaSearchParams) ToMap() map[string]string {
	return s.params
}

// Return parameters as query string
func (s *GrafanaSearchParams) ToQueryString() string {
	q := url.Values{}
	for k, v := range s.params {
		q.Add(k, v)
	}
	return q.Encode()
}
