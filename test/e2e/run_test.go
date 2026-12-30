//go:build e2e

package e2e

import (
	"testing"
	"time"
)

// TestRunEndsTheWholeCommand runs without a cluster: make test-e2e-unit.
func TestRunEndsTheWholeCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		command string
	}{
		{name: "ends_a_pipeline_whose_children_hold_the_output", command: "sleep 60 | cat"},
		{name: "ends_a_background_child_that_holds_the_output", command: "sleep 60 & wait"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			_, err := run(t.Context(), time.Second, "bash", "-c", tc.command)
			took := time.Since(start)
			if err == nil {
				t.Fatalf("run(%q) = nil, want the timeout's error", tc.command)
			}
			// Without the group kill, Wait waits for waitDelay or for sleep.
			if took >= waitDelay {
				t.Fatalf("run(%q) took %s, want it to end at its 1s timeout", tc.command, took.Round(time.Millisecond))
			}
		})
	}
}

// TestJWTClaims runs without a cluster: make test-e2e-unit.
func TestJWTClaims(t *testing.T) {
	t.Parallel()
	// {"alg":"none"} . {"sub":"system:serviceaccount:ns:r","aud":["a","b"]} . sig
	const token = "eyJhbGciOiJub25lIn0." +
		"eyJzdWIiOiJzeXN0ZW06c2VydmljZWFjY291bnQ6bnM6ciIsImF1ZCI6WyJhIiwiYiJdfQ.c2ln"
	tests := []struct {
		name    string
		header  string
		wantSub string
		wantAud []string
		wantErr bool
	}{
		{name: "reads_sub_and_aud_of_a_bearer_token", header: "Bearer " + token,
			wantSub: "system:serviceaccount:ns:r", wantAud: []string{"a", "b"}},
		{name: "refuses_a_header_without_bearer", header: token, wantErr: true},
		{name: "refuses_an_empty_header", header: "", wantErr: true},
		{name: "refuses_a_token_of_two_parts", header: "Bearer a.b", wantErr: true},
		{name: "refuses_a_payload_that_is_no_base64", header: "Bearer a.!!.c", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := bearerClaims(tc.header)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("bearerClaims(%q) = %+v, want an error", tc.header, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("bearerClaims(%q): %v", tc.header, err)
			}
			if got.Subject != tc.wantSub || len(got.Audience) != len(tc.wantAud) {
				t.Fatalf("bearerClaims(%q) = %+v, want sub %q and aud %v", tc.header, got, tc.wantSub, tc.wantAud)
			}
			for i := range tc.wantAud {
				if got.Audience[i] != tc.wantAud[i] {
					t.Fatalf("bearerClaims(%q) = %+v, want aud %v", tc.header, got, tc.wantAud)
				}
			}
		})
	}
}
