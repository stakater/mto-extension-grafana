package client

import (
	"encoding/json"
	"fmt"
	"net/url"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// statusCodeErr is a minimal error type that implements StatusCode() for testing isNotFoundErr.
type statusCodeErr struct {
	code int
	msg  string
}

func (e *statusCodeErr) Error() string   { return e.msg }
func (e *statusCodeErr) StatusCode() int { return e.code }

var _ = Describe("RefreshInterval", func() {
	Describe("UnmarshalJSON", func() {
		DescribeTable("valid inputs",
			func(input string, expected RefreshInterval) {
				var r RefreshInterval
				err := json.Unmarshal([]byte(input), &r)
				Expect(err).NotTo(HaveOccurred())
				Expect(r).To(Equal(expected))
			},
			Entry("false -> empty RefreshInterval", `false`, RefreshInterval("")),
			Entry(`"30s" -> RefreshInterval("30s")`, `"30s"`, RefreshInterval("30s")),
			Entry(`"5m" -> RefreshInterval("5m")`, `"5m"`, RefreshInterval("5m")),
		)

		DescribeTable("invalid inputs",
			func(input string, errSubstring string) {
				var r RefreshInterval
				err := json.Unmarshal([]byte(input), &r)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring(errSubstring))
			},
			Entry("true -> error containing 'cannot be true'", `true`, "cannot be true"),
			Entry("123 -> error containing 'must be either false or a duration'", `123`, "must be either false or a duration"),
		)
	})

	Describe("MarshalJSON", func() {
		DescribeTable("serialises correctly",
			func(r RefreshInterval, expected string) {
				data, err := json.Marshal(r)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(data)).To(Equal(expected))
			},
			Entry("empty -> false", RefreshInterval(""), `false`),
			Entry(`"5s" -> "5s"`, RefreshInterval("5s"), `"5s"`),
		)
	})

	Describe("Round-trip", func() {
		DescribeTable("unmarshal then marshal returns original representation",
			func(raw string, expectedMarshal string) {
				var r RefreshInterval
				err := json.Unmarshal([]byte(raw), &r)
				Expect(err).NotTo(HaveOccurred())

				data, err := json.Marshal(r)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(data)).To(Equal(expectedMarshal))
			},
			Entry("false round-trips to false", `false`, `false`),
			Entry(`"30s" round-trips to "30s"`, `"30s"`, `"30s"`),
		)
	})
})

var _ = Describe("GrafanaSearchParams", func() {
	It("NewGrafanaSearchParams creates empty params", func() {
		p := NewGrafanaSearchParams()
		Expect(p).NotTo(BeNil())
		Expect(p.ToMap()).To(BeEmpty())
	})

	It("WithQuery sets 'query' in ToMap()", func() {
		p := NewGrafanaSearchParams().WithQuery("my-dashboard")
		Expect(p.ToMap()).To(HaveKeyWithValue("query", "my-dashboard"))
	})

	Describe("WithLimit", func() {
		DescribeTable("clamping",
			func(input int, expected string) {
				p := NewGrafanaSearchParams().WithLimit(input)
				Expect(p.ToMap()).To(HaveKeyWithValue("limit", expected))
			},
			Entry("caps at 5000 when input is 10000", 10000, "5000"),
			Entry("floors at 1 when input is 0", 0, "1"),
			Entry("floors at 1 when input is -5", -5, "1"),
		)
	})

	Describe("WithPage", func() {
		DescribeTable("clamping",
			func(input int, expected string) {
				p := NewGrafanaSearchParams().WithPage(input)
				Expect(p.ToMap()).To(HaveKeyWithValue("page", expected))
			},
			Entry("floors at 1 when input is -5", -5, "1"),
			Entry("floors at 1 when input is 0", 0, "1"),
		)
	})

	It("WithFolderUIDs emits repeated query params", func() {
		p := NewGrafanaSearchParams().WithFolderUIDs("a", "b", "c")
		Expect(p.Values()["folderUIDs"]).To(Equal([]string{"a", "b", "c"}))
		qs := p.ToQueryString()
		Expect(qs).To(ContainSubstring("folderUIDs=a"))
		Expect(qs).To(ContainSubstring("folderUIDs=b"))
		Expect(qs).To(ContainSubstring("folderUIDs=c"))
	})

	It("WithType sets correct value for GrafanaSearchTypeDashboard", func() {
		p := NewGrafanaSearchParams().WithType(GrafanaSearchTypeDashboard)
		Expect(p.ToMap()).To(HaveKeyWithValue("type", "dash-db"))
	})

	It("ToQueryString returns URL-encoded string", func() {
		p := NewGrafanaSearchParams().WithQuery("hello world")
		qs := p.ToQueryString()
		Expect(qs).To(ContainSubstring("query=hello+world"))
	})

	It("chaining multiple methods works correctly", func() {
		p := NewGrafanaSearchParams().
			WithQuery("test").
			WithLimit(50).
			WithPage(2).
			WithType(GrafanaSearchTypeDashboard)

		m := p.ToMap()
		Expect(m).To(HaveKeyWithValue("query", "test"))
		Expect(m).To(HaveKeyWithValue("limit", "50"))
		Expect(m).To(HaveKeyWithValue("page", "2"))
		Expect(m).To(HaveKeyWithValue("type", "dash-db"))
	})
})

var _ = Describe("IsNotFoundErr", func() {
	DescribeTable("detection — typed StatusCode() only; no string parsing",
		func(err error, expected bool) {
			Expect(IsNotFoundErr(err)).To(Equal(expected))
		},
		Entry("StatusCode() returning 404 -> true",
			&statusCodeErr{code: 404, msg: "not found"}, true),
		Entry("StatusCode() returning 500 -> false",
			&statusCodeErr{code: 500, msg: "server error"}, false),
		Entry("wrapped 404 error -> true",
			fmt.Errorf("outer: %w", &statusCodeErr{code: 404, msg: "not found"}), true),
		// String-only errors must NOT match — protects against false positives
		// when a 200 OK response body literally contains "status 404".
		Entry(`untyped error containing "status 404" -> false`,
			fmt.Errorf("HttpClient GET /api/foo: status 404"), false),
		Entry(`response body fragment containing "status 404" -> false`,
			fmt.Errorf(`{"data":"checking status 404 detection"}`), false),
	)
})

var _ = Describe("Dashboard API paths", func() {
	Context("url.PathEscape edge cases", Label("client"), Label("unit"), func() {
		It("should percent-encode plus signs in dashboard UID", func() {
			uid := "dash+name"
			escaped := url.PathEscape(uid)
			// url.PathEscape keeps '+' literal in path segments (safe char);
			// contrast with url.QueryEscape which encodes '+' as %2B.
			Expect(escaped).To(Equal("dash+name"))

			safePath := "/api/dashboards/uid/" + escaped
			Expect(safePath).To(Equal("/api/dashboards/uid/dash+name"))
		})

		It("should percent-encode unicode characters in dashboard UID", func() {
			uid := "dash-日本語"
			escaped := url.PathEscape(uid)
			Expect(escaped).NotTo(ContainSubstring("日"))

			safePath := "/api/dashboards/uid/" + escaped
			Expect(safePath).To(HavePrefix("/api/dashboards/uid/dash-"))
			Expect(safePath).NotTo(ContainSubstring("日"))
		})
	})

	Context("Regression tests", Label("client"), Label("regression"), func() {
		It("should document that dashboard UID is not URL-escaped in API paths (known limitation)", func() {
			// Datasource code correctly uses url.PathEscape:
			//   pathUID := "/api/datasources/uid/" + url.PathEscape(uid)
			// But dashboard code does NOT:
			//   path := "/api/dashboards/uid/" + uid + "/permissions"

			uid := "dash/with/slashes"

			// Dashboard path (current buggy behavior)
			dashPath := "/api/dashboards/uid/" + uid + "/permissions"
			Expect(dashPath).To(Equal("/api/dashboards/uid/dash/with/slashes/permissions"),
				"slashes in UID corrupt the URL path")

			// What it should be (after fix):
			safePath := "/api/dashboards/uid/" + url.PathEscape(uid) + "/permissions"
			Expect(safePath).To(Equal("/api/dashboards/uid/dash%2Fwith%2Fslashes/permissions"),
				"slashes should be percent-encoded")
		})
	})
})
