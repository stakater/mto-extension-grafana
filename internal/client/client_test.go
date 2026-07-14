package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestClient(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Grafana Client Suite")
}

var _ = Describe("Grafana Client", func() {
	var (
		server *httptest.Server
		client Client
	)

	BeforeEach(func() {
		// Create a test HTTP server
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/health":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"status": "ok",
				})

			case "/api/orgs":
				switch r.Method {
				case http.MethodGet:
					orgs := []*GrafanaOrganization{
						{Id: 1, Name: "Main Org."},
						{Id: 2, Name: "Test Org"},
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(orgs)

				case http.MethodPost:
					response := GrafanaOrganizationResponse{
						OrgId:   json.Number("3"),
						Message: "Organization created",
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusCreated)
					_ = json.NewEncoder(w).Encode(response)

				default:
					w.WriteHeader(http.StatusMethodNotAllowed)
				}

			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))

		// Create a client with the test server URL
		client = NewHTTPClient(server.URL, "admin", "admin")
	})

	AfterEach(func() {
		server.Close()
	})

	Describe("GrafanaOrganization", func() {
		It("should marshal and unmarshal correctly", func() {
			org := GrafanaOrganization{
				Id:   42,
				Name: "Test Organization",
			}

			data, err := json.Marshal(org)
			Expect(err).NotTo(HaveOccurred())

			var unmarshaled GrafanaOrganization
			err = json.Unmarshal(data, &unmarshaled)
			Expect(err).NotTo(HaveOccurred())
			Expect(unmarshaled.Id).To(Equal(42))
			Expect(unmarshaled.Name).To(Equal("Test Organization"))
		})
	})

	Describe("GrafanaOrganizationResponse", func() {
		It("should handle json.Number for OrgId", func() {
			response := GrafanaOrganizationResponse{
				OrgId:   json.Number("456"),
				Message: "Success",
			}

			data, err := json.Marshal(response)
			Expect(err).NotTo(HaveOccurred())

			var unmarshaled GrafanaOrganizationResponse
			err = json.Unmarshal(data, &unmarshaled)
			Expect(err).NotTo(HaveOccurred())
			Expect(unmarshaled.OrgId).To(Equal(json.Number("456")))
			Expect(unmarshaled.Message).To(Equal("Success"))
		})
	})

	Describe("Client Operations", func() {
		It("should be able to make health check requests", func() {
			ctx := context.Background()
			health, err := client.GetHealth(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(health).NotTo(BeNil())
		})

		It("should be able to fetch organizations", func() {
			ctx := context.Background()
			orgs, err := client.GetAllOrganizations(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(orgs).To(HaveLen(2))
			Expect(orgs[0].Name).To(Equal("Main Org."))
		})
	})
})

var _ = Describe("GetAllOrganizations pagination", func() {
	It("fetches every page, not just the first 1000", func() {
		// /api/orgs `page` is 0-indexed on Grafana 12.x: page 0 is the first
		// page. GetAllOrganizations must start at page 0 — starting at page 1
		// would skip the first (and, for ≤1000 orgs, only) page entirely.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var orgs []*GrafanaOrganization
			switch r.URL.Query().Get("page") {
			case "0":
				orgs = make([]*GrafanaOrganization, 1000) // full first page → client must fetch more
				for i := range orgs {
					orgs[i] = &GrafanaOrganization{Id: i + 1, Name: fmt.Sprintf("org-%d", i+1)}
				}
			case "1":
				orgs = []*GrafanaOrganization{{Id: 1001, Name: "org-1001"}} // short page → stop
			default:
				orgs = []*GrafanaOrganization{}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(orgs)
		}))
		defer srv.Close()

		client := NewHTTPClient(srv.URL, "admin", "admin")
		orgs, err := client.GetAllOrganizations(context.Background())
		Expect(err).NotTo(HaveOccurred())
		Expect(orgs).To(HaveLen(1001), "must page past the first 1000 orgs")
		Expect(orgs[1000].Name).To(Equal("org-1001"))
	})

	It("terminates (no infinite loop) when the server ignores page and repeats the first page", func() {
		// A full page returning the SAME 1000 orgs on every page would loop forever
		// without the de-dup/no-progress guard.
		full := make([]*GrafanaOrganization, 1000)
		for i := range full {
			full[i] = &GrafanaOrganization{Id: i + 1, Name: fmt.Sprintf("org-%d", i+1)}
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(full) // identical every request, ignores page
		}))
		defer srv.Close()

		client := NewHTTPClient(srv.URL, "admin", "admin")
		orgs, err := client.GetAllOrganizations(context.Background())
		Expect(err).NotTo(HaveOccurred())
		Expect(orgs).To(HaveLen(1000), "de-dup guard stops after the repeated page; no hang, no duplicates")
	})
})

var _ = Describe("GetAllUsers pagination", func() {
	It("terminates (no infinite loop) when the server ignores page and repeats the first page", func() {
		full := make([]*GrafanaUser, 1000)
		for i := range full {
			full[i] = &GrafanaUser{ID: int64(i + 1), Login: fmt.Sprintf("u-%d", i+1)}
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(full) // identical every request, ignores page
		}))
		defer srv.Close()

		client := NewHTTPClient(srv.URL, "admin", "admin")
		users, err := client.GetAllUsers(context.Background())
		Expect(err).NotTo(HaveOccurred())
		Expect(users).To(HaveLen(1000), "de-dup guard stops after the repeated page; no hang, no duplicates")
	})
})
