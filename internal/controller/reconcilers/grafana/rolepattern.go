package grafana

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/template"
	"unicode"

	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

const rolePatternSeparator = "||"

// probeTenant validates each alternative once at compile time, so a bad
// pattern is reported once per reconcile rather than once per tenant.
// Alternatives must therefore render for any tenant name.
const probeTenant = "probe"

// Grafana splits org_mapping on commas and whitespace, parses a leading "["
// as JSON, strips double quotes, splits entries on unescaped colons and treats
// "*" as a wildcard; braces and pipes are template or separator residue.
const groupReservedChars = "{}|,:\"[]*"

// The admin pattern is embedded verbatim in a single-quoted JMESPath literal:
// quotes and backslashes break it, braces and pipes are unrendered template syntax.
const adminReservedChars = "'{}|\\"

var (
	errReservedGroupChar = errors.New("group contains a reserved character")
	errEmptyGroup        = errors.New("role pattern rendered to an empty group")
	errTrailingBackslash = errors.New("group ends with a backslash")
)

var rolePatternFuncs = template.FuncMap{
	"upper": strings.ToUpper,
	"lower": strings.ToLower,
}

// rolePatternSet is one role's compiled alternatives.
type rolePatternSet struct {
	role string
	alts []*template.Template
}

// splitRolePattern returns the trimmed, non-empty alternatives of pattern.
func splitRolePattern(pattern string) []string {
	var parts []string
	for part := range strings.SplitSeq(pattern, rolePatternSeparator) {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}

// splitAdminPattern drops alternatives that would break the role_attribute_path
// literal, so one typo cannot lock out every login.
func splitAdminPattern(ctx context.Context, pattern string) []string {
	log := logf.FromContext(ctx)
	parts := splitRolePattern(pattern)
	safe := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.ContainsAny(part, adminReservedChars) {
			log.Error(fmt.Errorf("%w: %q", errReservedGroupChar, part),
				"dropping invalid admin pattern alternative", "alternative", part)
			continue
		}
		safe = append(safe, part)
	}
	return safe
}

// compileRolePattern parses and probe-renders each alternative once. Broken
// alternatives are logged and dropped so they never reach org_mapping as a
// dead literal that would silently deny the role.
func compileRolePattern(ctx context.Context, role, pattern string) rolePatternSet {
	log := logf.FromContext(ctx)
	set := rolePatternSet{role: role}
	for _, alt := range splitRolePattern(pattern) {
		t, err := template.New(role).Funcs(rolePatternFuncs).Parse(alt)
		if err == nil {
			_, err = renderGroup(t, probeTenant, role)
		}
		if err != nil {
			log.Error(err, "dropping invalid role pattern alternative", "role", role, "alternative", alt)
			continue
		}
		set.alts = append(set.alts, t)
	}
	return set
}

// render returns one group per alternative. Identical renders are emitted
// once; otherwise the deny tie-break would blank that group for the org.
func (s rolePatternSet) render(ctx context.Context, tenant string) []string {
	log := logf.FromContext(ctx)
	groups := make([]string, 0, len(s.alts))
	for _, t := range s.alts {
		group, err := renderGroup(t, tenant, s.role)
		if err != nil {
			log.Error(err, "skipping role pattern alternative", "role", s.role, "tenant", tenant)
			continue
		}
		if slices.Contains(groups, group) {
			log.V(1).Info("role pattern alternatives render to the same group; emitted once",
				"role", s.role, "tenant", tenant, "group", group)
			continue
		}
		groups = append(groups, group)
	}
	return groups
}

func renderGroup(t *template.Template, tenant, role string) (string, error) {
	var b strings.Builder
	if err := t.Execute(&b, utils.NewRoleMappingTemplate(tenant, role)); err != nil {
		return "", fmt.Errorf("rendering role pattern: %w", err)
	}
	group := strings.TrimSpace(b.String())
	if group == "" {
		return "", errEmptyGroup
	}
	if strings.HasSuffix(group, "\\") {
		return "", fmt.Errorf("%w: %q", errTrailingBackslash, group)
	}
	for i, r := range group {
		if r == ':' && i > 0 && group[i-1] == '\\' {
			continue // Grafana's escape for a literal colon
		}
		if unicode.IsSpace(r) || strings.ContainsRune(groupReservedChars, r) {
			return "", fmt.Errorf("%w: %q in %q", errReservedGroupChar, r, group)
		}
	}
	return group, nil
}
