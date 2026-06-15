package httpclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-logr/logr"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

type Client interface {
	// Existing method
	Request(ctx context.Context, method httpVerb, path string, body any, object any, want2xx bool) error
	// New: same as Request, but merges extra headers into the request (e.g., X-Grafana-Org-Id)
	RequestWithHeaders(ctx context.Context, method httpVerb, path string, body any, object any, want2xx bool, headers map[string]string) error
	RequestWithOrgID(ctx context.Context, method httpVerb, path string, orgID int64, body any, object any, want2xx bool) error
}

// HTTPError is returned by Request* when the response is non-2xx and the
// caller asked for 2xx. It exposes StatusCode() so callers can match without
// string parsing.
type HTTPError struct {
	Method string
	Path   string
	Status int
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("HttpClient %s %s: status %d", e.Method, e.Path, e.Status)
}

// StatusCode lets callers use errors.As to extract the HTTP status without
// substring matching on the error string.
func (e *HTTPError) StatusCode() int { return e.Status }

// ---- HTTP verbs ----

// HTTP verbs used in requests.
type httpVerb string

const (
	// GET is used to retrieve data from the server.
	GET httpVerb = "GET"
	// POST is used to send data to the server.
	POST httpVerb = "POST"
	// PUT is used to update existing data on the server.
	PUT httpVerb = "PUT"
	// DELETE is used to remove data from the server.
	DELETE httpVerb = "DELETE"
	// PATCH is used to partially update existing data on the server.
	PATCH httpVerb = "PATCH"
)

// ---- HTTP client (Grafana HTTP API) ----

// maskString masks sensitive information in logs with enhanced security
func maskString(s string) string {
	if s == "" {
		return "<empty>"
	}
	if len(s) <= 4 {
		return "****"
	}
	return s[:2] + "****" + s[len(s)-2:]
}

type httpClient struct {
	base     string
	hc       *http.Client
	username string
	password string
	log      logr.Logger
}

func NewHTTPClient(baseUrl, username, password string) *httpClient {
	// Enhanced security configuration
	transport := &http.Transport{
		TLSHandshakeTimeout:   10 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		// Enhanced TLS security
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: false,            // Always verify TLS
			MinVersion:         tls.VersionTLS12, // Minimum TLS 1.2
		},
	}

	return &httpClient{
		base: strings.TrimRight(baseUrl, "/"),
		hc: &http.Client{
			Timeout:   30 * time.Second,
			Transport: transport,
		},
		log:      logf.Log.WithName("httpClient"),
		username: username,
		password: password,
	}
}

func (c *httpClient) authReq(ctx context.Context, method, path string, body any) (*http.Request, error) {
	req, err := c.req(ctx, method, path, body)
	if err != nil {
		c.log.Error(err, "failed to create request")
		return nil, err
	}

	req.SetBasicAuth(c.username, c.password)
	c.log.V(1).Info("authentication configured", "user", maskString(c.username))
	return req, nil
}

func (c *httpClient) req(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.log.Error(err, "failed to marshal body")
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, r)
	if err != nil {
		c.log.Error(err, "failed to create request", "method", method, "base", c.base, "path", path)
		return nil, err
	}

	req.Close = true
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (c *httpClient) do(req *http.Request, want2xx bool) ([]byte, error) {
	start := time.Now()
	c.log.V(1).Info("Executing request", "url", req.URL.String(), "method", req.Method)

	resp, err := c.hc.Do(req)
	duration := time.Since(start)

	if err != nil {
		c.log.Error(err, "HTTP request failed", "duration", duration, "url", req.URL.String())
		return nil, err
	}

	c.log.V(1).Info("Received response", "status", resp.Status, "contentLength", resp.ContentLength, "duration", duration)

	defer func() {
		if err := resp.Body.Close(); err != nil {
			c.log.Error(err, "http response body close")
		}
	}()

	b, err := io.ReadAll(resp.Body)
	if err != nil {
		c.log.Error(err, "failed to read response body", "method", req.Method, "base", c.base, "path", req.URL.Path)
		return nil, err
	}

	if want2xx && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		// Don't log the full response body as it might contain sensitive data
		c.log.Error(fmt.Errorf("HTTP error"), "HTTP request failed", "method", req.Method, "path", req.URL.Path, "status", resp.StatusCode)
		return nil, &HTTPError{Method: req.Method, Path: req.URL.Path, Status: resp.StatusCode}
	}

	return b, nil
}

func (c *httpClient) Request(ctx context.Context, method httpVerb, path string, body any, object any, want2xx bool) error {
	return c.RequestWithHeaders(ctx, method, path, body, object, want2xx, nil)
}

func (c *httpClient) RequestWithOrgID(ctx context.Context, method httpVerb, path string, orgID int64, body any, object any, want2xx bool) error {
	headers := map[string]string{"X-Grafana-Org-Id": strconv.FormatInt(orgID, 10)}
	return c.RequestWithHeaders(ctx, method, path, body, object, want2xx, headers)
}

// Headers passed here (e.g., "X-Grafana-Org-Id") will override any same-named defaults.
func (c *httpClient) RequestWithHeaders(
	ctx context.Context,
	method httpVerb,
	path string,
	body any,
	object any,
	want2xx bool,
	headers map[string]string,
) error {
	req, err := c.authReq(ctx, string(method), path, body)
	if err != nil {
		return err
	}

	// Merge extra headers (if any)
	for k, v := range headers {
		// normalize common header keys if you like; left as-is to avoid surprises
		req.Header.Set(k, v)
	}

	data, err := c.do(req, want2xx)
	if err != nil {
		return err
	}
	if object != nil {
		if err := json.Unmarshal(data, object); err != nil {
			return err
		}
	}
	return nil
}

// ----- convenience helpers (optional) -----

// WithOrgHeader builds a header map for scoping a call to a specific Grafana organization.
func WithOrgHeader(orgID int) map[string]string {
	return map[string]string{"X-Grafana-Org-Id": strconv.Itoa(orgID)}
}
