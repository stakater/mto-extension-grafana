// test/utils/fake_grafana.go
package utils

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"

	grafana "github.com/stakater-ab/mto-extension-grafana/pkg/grafana"
)

// FakeGrafana simulates a minimal Grafana API for e2e tests.
type FakeGrafana struct {
	Server *httptest.Server

	mu          sync.Mutex
	orgs        map[int64]string // orgID -> name
	orgCounter  int64
	datasources map[int64]string
	dashboards  map[string]string
}

// NewFakeGrafana creates and starts the fake Grafana server.
func NewFakeGrafana() *FakeGrafana {
	fg := &FakeGrafana{
		orgs:        make(map[int64]string),
		orgCounter:  int64(1),
		datasources: make(map[int64]string),
		dashboards:  make(map[string]string),
	}

	mux := http.NewServeMux()

	// ---- Orgs ----
	mux.HandleFunc("/api/orgs", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			fg.mu.Lock()
			defer fg.mu.Unlock()
			var res []grafana.OrganisationCreateResponse
			for id, name := range fg.orgs {
				res = append(res, grafana.OrganisationCreateResponse{
					ID:      id,
					Message: name,
				})
			}
			_ = json.NewEncoder(w).Encode(res)

		case http.MethodPost:
			var req grafana.OrganisationCreateRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "invalid body", http.StatusBadRequest)
				return
			}
			fg.mu.Lock()
			defer fg.mu.Unlock()
			id := fg.orgCounter
			fg.orgCounter++
			fg.orgs[id] = req.Name
			_ = json.NewEncoder(w).Encode(grafana.OrganisationCreateResponse{
				ID:      id,
				Message: req.Name,
			})

		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	// ---- Datasources ----
	mux.HandleFunc("/api/datasources", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			fg.mu.Lock()
			defer fg.mu.Unlock()
			var res []grafana.Datasource
			for id, name := range fg.datasources {
				res = append(res, grafana.Datasource{
					ID:   id,
					Name: name,
				})
			}
			_ = json.NewEncoder(w).Encode(res)

		case http.MethodPost:
			var req grafana.Datasource
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "invalid body", http.StatusBadRequest)
				return
			}
			fg.mu.Lock()
			defer fg.mu.Unlock()
			id := int64(len(fg.datasources) + 1)
			fg.datasources[id] = req.Name
			_ = json.NewEncoder(w).Encode(grafana.Datasource{
				ID:   id,
				Name: req.Name,
			})

		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	// ---- Dashboards (simplified, keyed by uid) ----
	mux.HandleFunc("/api/dashboards/db", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			// For now, accept anything and return success
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"success"}`))
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	fg.Server = httptest.NewServer(mux)
	return fg
}

// URL returns the base URL of the fake Grafana instance.
func (fg *FakeGrafana) URL() string {
	return fg.Server.URL
}

// Shutdown stops the fake server.
func (fg *FakeGrafana) Shutdown() {
	fg.Server.Close()
}

// HasOrg returns true if an org with the given name exists.
func (fg *FakeGrafana) HasOrg(name string) bool {
	fg.mu.Lock()
	defer fg.mu.Unlock()
	for _, n := range fg.orgs {
		if n == name {
			return true
		}
	}
	return false
}

// OrgIDByName returns the ID of the org with the given name, or -1 if not found.
func (fg *FakeGrafana) OrgIDByName(name string) int64 {
	fg.mu.Lock()
	defer fg.mu.Unlock()
	for id, n := range fg.orgs {
		if n == name {
			return id
		}
	}
	return -1
}

// HasDatasource returns true if a datasource with the given name exists.
func (fg *FakeGrafana) HasDatasource(name string) bool {
	fg.mu.Lock()
	defer fg.mu.Unlock()
	for _, n := range fg.datasources {
		if n == name {
			return true
		}
	}
	return false
}
