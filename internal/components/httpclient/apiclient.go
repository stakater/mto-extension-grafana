package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	//"net/http/httptest"
	"strings"

	"github.com/go-logr/logr"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

type Client interface {
	Request(method httpVerb, path string, body any, object any, want2xx bool) error
}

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

type httpClient struct {
	base     string
	hc       *http.Client
	username string
	password string
	log      logr.Logger
}

func NewHTTPClient(baseUrl, username, password string) *httpClient {
	return &httpClient{
		base:     strings.TrimRight(baseUrl, "/"),
		hc:       &http.Client{},
		log:      logf.Log.WithName("httpClient"),
		username: username,
		password: password,
	}
}

func (c *httpClient) authReq(method, path string, body any) (*http.Request, error) {
	req, err := c.req(method, path, body)
	if err != nil {
		c.log.Error(err, "failed to create request")
		return nil, err
	}

	req.SetBasicAuth(c.username, c.password)
	c.log.Info("set basic auth", "user", c.username)
	return req, nil
}

func (c *httpClient) req(method, path string, body any) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.log.Error(err, "failed to marshal body")
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(context.TODO(), method, c.base+path, r)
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
	c.log.Info("Doing request", "url", req.URL.String(), "method", req.Method, "headers", req.Header, "body", req.Body)
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	c.log.Info("Got response", "status", resp.Status, "headers", resp.Header, "body", resp.Body)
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
		return nil, fmt.Errorf("HttpClient %s %s: %s", req.Method, req.URL.Path, strings.TrimSpace(string(b)))
	}
	return b, nil
}

func (c *httpClient) Request(method httpVerb, path string, body any, object any, want2xx bool) error {
	var (
		req  *http.Request
		err  error
		data []byte
	)
	if c.username == "" || c.password == "" {
		req, err = c.authReq(string(method), path, body)
	} else {
		req, err = c.authReq(string(method), path, body)
	}
	if err != nil {
		return err
	}

	data, err = c.do(req, want2xx)
	if err != nil {
		return err
	}
	if object != nil {
		err = json.Unmarshal(data, object)
		if err != nil {
			return err
		}
	}
	return nil
}
