package render

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

const (
	libPath          = "../lib.sh"
	kindGrafanaFile  = "../kind/manifests/grafana.yaml"
	grafanaOrgPinned = "grafana_org_pinned"
	pinned           = "yes"
	notPinned        = "no"
)

func libFunc(t *testing.T, fn, input string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "bash", "-c", `source "$1" && "$2"`, "bash", libPath, fn)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf("%s: %v: %s", fn, err, exitErr.Stderr)
		}
		t.Fatalf("%s (needs bash and jq): %v", fn, err)
	}
	return strings.TrimSpace(string(out))
}

func grafanaWithHeaders(headers string) string {
	return `{"spec": {"client": {"headers": ` + headers + `}}}`
}

func TestGrafanaOrgPinned(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		grafana string
		want    string
	}{
		{name: "empty_resource", grafana: `{}`, want: notPinned},
		{name: "null_headers", grafana: grafanaWithHeaders(`null`), want: notPinned},
		{name: "other_headers_only", grafana: grafanaWithHeaders(`{"X-Custom": "1"}`), want: notPinned},
		{name: "main_organization", grafana: grafanaWithHeaders(`{"X-Grafana-Org-Id": "1"}`), want: pinned},
		{name: "lower_case_name", grafana: grafanaWithHeaders(`{"x-grafana-org-id": "1"}`), want: pinned},
		{name: "another_organization", grafana: grafanaWithHeaders(`{"X-Grafana-Org-Id": "2"}`), want: notPinned},
		{name: "value_with_a_space", grafana: grafanaWithHeaders(`{"X-Grafana-Org-Id": " 1"}`), want: notPinned},
		{
			name:    "two_spellings_both_main",
			grafana: grafanaWithHeaders(`{"X-Grafana-Org-Id": "1", "x-grafana-org-id": "1"}`),
			want:    pinned,
		},
		{
			name:    "two_spellings_lower_case_other",
			grafana: grafanaWithHeaders(`{"X-Grafana-Org-Id": "1", "x-grafana-org-id": "2"}`),
			want:    notPinned,
		},
		{
			name:    "two_spellings_upper_case_other",
			grafana: grafanaWithHeaders(`{"X-Grafana-Org-Id": "2", "x-grafana-org-id": "1"}`),
			want:    notPinned,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := libFunc(t, grafanaOrgPinned, tc.grafana); got != tc.want {
				t.Fatalf("%s = %q, want %q", grafanaOrgPinned, got, tc.want)
			}
		})
	}
}

func TestKindDemoGrafanaIsPinnedToTheMainOrganization(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile(kindGrafanaFile)
	if err != nil {
		t.Fatalf("reading %s: %v", kindGrafanaFile, err)
	}
	var grafana []byte
	for _, doc := range strings.Split(string(b), "\n---") {
		obj := map[string]any{}
		if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
			t.Fatalf("%s: %v", kindGrafanaFile, err)
		}
		if obj["kind"] == "Grafana" {
			if grafana, err = json.Marshal(obj); err != nil {
				t.Fatalf("marshal: %v", err)
			}
		}
	}
	if grafana == nil {
		t.Fatalf("%s has no Grafana", kindGrafanaFile)
	}
	if got := libFunc(t, grafanaOrgPinned, string(grafana)); got != pinned {
		t.Fatalf("the kind demo's Grafana: %s = %q, want %q", grafanaOrgPinned, got, pinned)
	}
}
