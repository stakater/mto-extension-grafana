package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Grafana Client Context Handling", func() {

	Describe("Pre-cancelled context", func() {
		It("should return a context canceled error when the context is already cancelled", func() {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(map[string]string{"database": "ok"})
			}))
			defer server.Close()

			cli := NewHTTPClient(server.URL, "admin", "admin")

			ctx, cancel := context.WithCancel(context.Background())
			cancel() // cancel immediately before calling

			_, err := cli.GetHealth(ctx)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("context canceled"))
		})
	})

	Describe("Tight timeout with slow server", func() {
		It("should return an error when the server is slower than the context deadline", func() {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				time.Sleep(2 * time.Second)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(map[string]string{"database": "ok"})
			}))
			defer server.Close()

			cli := NewHTTPClient(server.URL, "admin", "admin")

			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()

			_, err := cli.GetHealth(ctx)
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("Normal context with fast server", func() {
		It("should succeed when the server responds quickly with a valid health payload", func() {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(map[string]string{"database": "ok"})
			}))
			defer server.Close()

			cli := NewHTTPClient(server.URL, "admin", "admin")

			ctx := context.Background()
			health, err := cli.GetHealth(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(health).NotTo(BeNil())
			Expect(health.Database).To(Equal("ok"))
		})
	})
})
