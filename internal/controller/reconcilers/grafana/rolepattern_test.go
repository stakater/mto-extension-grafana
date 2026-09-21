package grafana

import (
	"context"
	"text/template"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("role patterns", Label("unit"), Label("grafanaconfig"), func() {
	render := func(tenantName, role, pattern string) []string {
		return compileRolePattern(context.TODO(), role, pattern).render(context.TODO(), tenantName)
	}

	Context("compileRolePattern and render", func() {
		It("should resolve {{.Tenant}} and {{.Role}} in pattern", func() {
			Expect(render("my-team", "owner", "tenant-{{.Tenant}}-{{.Role}}s")).
				To(Equal([]string{"tenant-my-team-owners"}))
		})

		It("drops an alternative with invalid template syntax instead of emitting the raw pattern", func() {
			// never emit the raw pattern as a dead literal
			Expect(render("t1", "viewer", "bad-{{.Missing")).To(BeEmpty())
		})

		It("drops an alternative that fails to execute (unknown field)", func() {
			Expect(render("t1", "viewer", "tenant-{{ .Nope }}-viewers")).To(BeEmpty())
		})

		It("renders nothing for an empty pattern", func() {
			Expect(render("t1", "editor", "")).To(BeEmpty())
		})

		DescribeTable("renders functions and || alternatives; drops malformed or unsafe groups",
			func(tenantName, pattern string, expected []string) {
				result := render(tenantName, "owner", pattern)
				if expected == nil {
					Expect(result).To(BeEmpty())
					return
				}
				Expect(result).To(Equal(expected))
			},
			Entry("plain pattern renders the variables",
				"plankton", "dlg-tier2-{{ .Tenant }}-{{ .Role }}", []string{"dlg-tier2-plankton-owner"}),
			Entry("upper converts the tenant name to upper case",
				"plankton", "dlg-tier2-{{ .Tenant | upper }}-{{ .Role }}", []string{"dlg-tier2-PLANKTON-owner"}),
			Entry("lower converts the tenant name to lower case",
				"PLANKTON", "dlg-tier2-{{ .Tenant | lower }}-{{ .Role }}", []string{"dlg-tier2-plankton-owner"}),
			Entry("unknown function drops the alternative",
				"plankton", "dlg-tier2-{{ .Tenant | title }}-{{ .Role }}", nil),
			Entry("upper and plain alternatives yield two groups in order",
				"plankton", "dlg-tier2-{{ .Tenant | upper }}-{{ .Role }} || dlg-tier2-{{ .Tenant }}-{{ .Role }}",
				[]string{"dlg-tier2-PLANKTON-owner", "dlg-tier2-plankton-owner"}),
			Entry("alternatives that render identically are emitted once",
				"123", "dlg-{{ .Tenant | upper }}-{{ .Role }} || dlg-{{ .Tenant }}-{{ .Role }}", []string{"dlg-123-owner"}),
			Entry("broken alternative is dropped, valid one is kept",
				"plankton", "bad-{{ .Missing || dlg-{{ .Tenant }}-{{ .Role }}", []string{"dlg-plankton-owner"}),
			Entry("surrounding whitespace and a trailing separator are ignored",
				"plankton", "  dlg-{{ .Tenant }}-{{ .Role }}  || ", []string{"dlg-plankton-owner"}),
			Entry("static alternative is kept beside a templated one",
				"plankton", "platform-admins || dlg-{{ .Tenant }}-{{ .Role }}", []string{"platform-admins", "dlg-plankton-owner"}),
			Entry("a double pipe inside an action drops both fragments; no brace residue reaches org_mapping",
				"plankton", "dlg-{{ .Tenant || upper }}-{{ .Role }}", nil),
			Entry("a stray third pipe drops only the alternative that keeps the pipe",
				"plankton", "dlg-{{ .Tenant }}-{{ .Role }} ||| dlg-{{ .Tenant | upper }}-{{ .Role }}", []string{"dlg-plankton-owner"}),
			Entry("an alternative that renders to nothing is dropped",
				"plankton", `{{ "" }} || dlg-{{ .Tenant }}-{{ .Role }}`, []string{"dlg-plankton-owner"}),
			Entry("colon is rejected: Grafana splits entry fields on it",
				"plankton", "dlg:{{ .Tenant }}-{{ .Role }}", nil),
			Entry("escaped colon is kept: Grafana reads a backslash-colon as a literal colon",
				"plankton", `dlg\:{{ .Tenant }}-{{ .Role }}`, []string{`dlg\:plankton-owner`}),
			Entry("a backslash inside the group is kept: Grafana preserves it verbatim",
				"plankton", `domain\{{ .Tenant }}-{{ .Role }}`, []string{`domain\plankton-owner`}),
			Entry("a trailing backslash is rejected: it would escape the org_mapping separator",
				"plankton", `dlg-{{ .Tenant }}\`, nil),
			Entry("space is rejected: Grafana splits entries on it",
				"plankton", "Grafana Admins {{ .Tenant }}", nil),
			Entry("comma is rejected: Grafana splits entries on it",
				"plankton", "dlg,{{ .Tenant }}", nil),
			Entry("double quote is rejected: Grafana strips quotes from tokens",
				"plankton", `"{{ .Tenant }}"-{{ .Role }}`, nil),
			Entry("square bracket is rejected: a leading bracket makes Grafana parse a JSON list",
				"plankton", "[{{ .Tenant }}]-{{ .Role }}", nil),
			Entry("asterisk is rejected: it is Grafana's wildcard group",
				"plankton", "*", nil),
			Entry("empty pattern yields no groups",
				"plankton", "", nil),
		)
	})

	Context("renderGroup errors", func() {
		It("reports a reserved character with errReservedGroupChar", func() {
			t := template.Must(template.New("x").Parse("dlg:{{ .Tenant }}"))
			_, err := renderGroup(t, "t1", "owner")
			Expect(err).To(MatchError(errReservedGroupChar))
		})

		It("reports an alternative that renders to nothing with errEmptyGroup", func() {
			t := template.Must(template.New("x").Parse(`{{ "" }}`))
			_, err := renderGroup(t, "t1", "owner")
			Expect(err).To(MatchError(errEmptyGroup))
		})

		It("reports a trailing backslash with errTrailingBackslash", func() {
			t := template.Must(template.New("x").Parse(`{{ .Tenant }}\`))
			_, err := renderGroup(t, "t1", "owner")
			Expect(err).To(MatchError(errTrailingBackslash))
		})
	})

	Context("splitAdminPattern", func() {
		DescribeTable("keeps alternatives that are safe inside the JMESPath literal",
			func(pattern string, expected []string) {
				result := splitAdminPattern(context.TODO(), pattern)
				if expected == nil {
					Expect(result).To(BeEmpty())
					return
				}
				Expect(result).To(Equal(expected))
			},
			Entry("default alternatives are kept",
				"clusteradmin || cluster-admin", []string{"clusteradmin", "cluster-admin"}),
			Entry("whitespace and stray separators are ignored",
				" || clusteradmin ||  ", []string{"clusteradmin"}),
			Entry("template syntax is dropped: the admin pattern is never rendered",
				"{{ .Tenant | upper }}-admins || clusteradmin", []string{"clusteradmin"}),
			Entry("a single quote is dropped: it would terminate the JMESPath string",
				"O'Brien-admins || clusteradmin", []string{"clusteradmin"}),
			Entry("a backslash is dropped: it would escape inside the JMESPath string",
				`domain\admins || clusteradmin`, []string{"clusteradmin"}),
			Entry("a stray third pipe drops the alternative that keeps the pipe",
				"clusteradmin ||| cluster-admin", []string{"clusteradmin"}),
			Entry("empty pattern yields nothing",
				"", nil),
		)
	})
})
