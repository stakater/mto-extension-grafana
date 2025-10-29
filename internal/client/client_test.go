package client

import (
	"context"
	"encoding/json"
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
