/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package grafana

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

const readerChartDir = "../../../../charts/mto-extension-grafana-tenant-readers"

// chartTemplateFuncs are the sprig functions that the chart's TO v2 template
// bodies use, with sprig's own code. TO v2 renders them with text/template,
// sprig and missingkey=error. A body that starts to use another function
// fails to parse here: add it, copied from sprig.
var chartTemplateFuncs = template.FuncMap{
	"quote": func(values ...any) string {
		out := make([]string, 0, len(values))
		for _, v := range values {
			if v != nil {
				out = append(out, fmt.Sprintf("%q", fmt.Sprint(v)))
			}
		}
		return strings.Join(out, " ")
	},
	"replace": func(old, replacement, src string) string { return strings.ReplaceAll(src, old, replacement) },
	"trunc": func(c int, s string) string {
		if c < 0 && len(s)+c > 0 {
			return s[len(s)+c:]
		}
		if c >= 0 && len(s) > c {
			return s[:c]
		}
		return s
	},
	"sha256sum": func(input string) string {
		hash := sha256.Sum256([]byte(input))
		return hex.EncodeToString(hash[:])
	},
}

// renderChartBody renders a TO v2 template body of the chart as TO v2 does.
func renderChartBody(file string, parameters map[string]any) []map[string]any {
	GinkgoHelper()
	raw, err := os.ReadFile(filepath.Join(readerChartDir, "files", file))
	Expect(err).NotTo(HaveOccurred())
	tmpl, err := template.New(file).Funcs(chartTemplateFuncs).Option("missingkey=error").Parse(string(raw))
	Expect(err).NotTo(HaveOccurred())
	var out bytes.Buffer
	Expect(tmpl.Execute(&out, map[string]any{
		"parameters": parameters,
		"instance":   map[string]any{"name": "instance", "namespace": readerTestNamespace, "labels": map[string]string{}},
	})).To(Succeed())

	var docs []map[string]any
	for _, doc := range strings.Split(out.String(), "\n---\n") {
		obj := map[string]any{}
		Expect(yaml.Unmarshal([]byte(doc), &obj)).To(Succeed(), doc)
		if len(obj) > 0 {
			docs = append(docs, obj)
		}
	}
	return docs
}

// chartDefaultRules reads the rules from the chart's values.yaml, in the form
// that the parent Template gets them.
func chartDefaultRules() []any {
	GinkgoHelper()
	raw, err := os.ReadFile(filepath.Join(readerChartDir, "values.yaml"))
	Expect(err).NotTo(HaveOccurred())
	values := map[string]any{}
	Expect(yaml.Unmarshal(raw, &values)).To(Succeed())
	rules, ok := values["rules"].([]any)
	Expect(ok).To(BeTrue())
	return rules
}

func convert(in map[string]any, out any) {
	GinkgoHelper()
	raw, err := yaml.Marshal(in)
	Expect(err).NotTo(HaveOccurred())
	Expect(yaml.UnmarshalStrict(raw, out)).To(Succeed())
}

var _ = Describe("tenant-readers chart template bodies", Label("unit"), Label("tenantreaders"), func() {
	// A tenant name that makes "mto-grafana-reader-<tenant>" longer than a
	// label value may be (63 characters).
	longTenant := strings.Repeat("t", 50)

	It("renders a reader ClusterRole and a child TemplateInstance for each tenant", func() {
		docs := renderChartBody("parent-gotemplate.tpl", map[string]any{
			"tenants": []any{
				map[string]any{"metadata": map[string]any{"name": "tenant-a"}},
				map[string]any{"metadata": map[string]any{"name": longTenant}},
			},
			"readerRules":       chartDefaultRules(),
			"childTemplateName": "mto-grafana-tenant-reader",
		})
		Expect(docs).To(HaveLen(4))

		role := &rbacv1.ClusterRole{}
		convert(docs[0], role)
		Expect(role.Name).To(Equal("mto-grafana-reader-tenant-a"))
		Expect(role.Rules).To(Equal([]rbacv1.PolicyRule{
			{APIGroups: []string{"loki.grafana.com"}, Resources: []string{"logs"}, ResourceNames: []string{"tenant-a"}, Verbs: []string{"get"}},
			{APIGroups: []string{"mimir.grafana.com"}, Resources: []string{"metrics"}, ResourceNames: []string{"tenant-a"}, Verbs: []string{"get"}},
			{APIGroups: []string{"tempo.grafana.com"}, Resources: []string{"tenant-a"}, ResourceNames: []string{"traces"}, Verbs: []string{"get"}},
		}))
		Expect(role.AggregationRule).To(BeNil())

		instance := &unstructured.Unstructured{Object: docs[1]}
		Expect(instance.GetKind()).To(Equal("TemplateInstance"))
		Expect(instance.GetName()).To(Equal("mto-grafana-reader-tenant-a"))
		Expect(instance.GetNamespace()).To(Equal(readerTestNamespace))
		ref, _, _ := unstructured.NestedString(instance.Object, "spec", "templateRef", "name")
		Expect(ref).To(Equal("mto-grafana-tenant-reader"))
		params, _, _ := unstructured.NestedSlice(instance.Object, "spec", "parameters")
		Expect(params).To(Equal([]any{map[string]any{"name": "tenant", "value": "tenant-a"}}))

		longRole := &rbacv1.ClusterRole{}
		convert(docs[2], longRole)
		Expect(longRole.Name).To(Equal("mto-grafana-reader-"+longTenant), "only the TemplateInstance name is cut")
		longInstance := &unstructured.Unstructured{Object: docs[3]}
		// TO v2 writes the TemplateInstance name into label values.
		Expect(len(longInstance.GetName())).To(BeNumerically("<=", 63))
		Expect(longInstance.GetName()).To(MatchRegexp(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`))
		Expect(longInstance.GetName()).NotTo(Equal(instance.GetName()))
	})

	It("gives two long tenant names with the same start different TemplateInstance names", func() {
		docs := renderChartBody("parent-gotemplate.tpl", map[string]any{
			"tenants": []any{
				map[string]any{"metadata": map[string]any{"name": longTenant + "-one"}},
				map[string]any{"metadata": map[string]any{"name": longTenant + "-two"}},
			},
			"readerRules":       chartDefaultRules(),
			"childTemplateName": "mto-grafana-tenant-reader",
		})
		Expect(docs).To(HaveLen(4))
		first := (&unstructured.Unstructured{Object: docs[1]}).GetName()
		second := (&unstructured.Unstructured{Object: docs[3]}).GetName()
		Expect(first).NotTo(Equal(second))
	})

	It("renders nothing for no tenants", func() {
		Expect(renderChartBody("parent-gotemplate.tpl", map[string]any{
			"tenants": []any{}, "readerRules": chartDefaultRules(), "childTemplateName": "x",
		})).To(BeEmpty())
	})

	It("renders the ServiceAccount that the operator looks for, and its binding", func() {
		docs := renderChartBody("child-gotemplate.tpl", map[string]any{"tenant": "tenant-a"})
		Expect(docs).To(HaveLen(2))

		sa := &corev1.ServiceAccount{}
		convert(docs[0], sa)
		Expect(sa.Name).To(Equal(tenantReaderServiceAccountName("tenant-a")), "the operator finds the reader by this name")
		Expect(sa.Namespace).To(Equal(readerTestNamespace))
		Expect(sa.AutomountServiceAccountToken).NotTo(BeNil())
		Expect(*sa.AutomountServiceAccountToken).To(BeFalse())

		binding := &rbacv1.ClusterRoleBinding{}
		convert(docs[1], binding)
		Expect(binding.Name).To(Equal("mto-grafana-reader-tenant-a"))
		Expect(binding.RoleRef).To(Equal(rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "mto-grafana-reader-tenant-a"}))
		// The gateways send no groups, so the subject must be the ServiceAccount.
		Expect(binding.Subjects).To(Equal([]rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: sa.Name, Namespace: readerTestNamespace}}))
	})

	It("uses only the functions listed in chartTemplateFuncs", func() {
		// Parse fails on an unknown function, so a new sprig function in a body
		// shows here, not first in a cluster.
		for _, file := range []string{"parent-gotemplate.tpl", "child-gotemplate.tpl"} {
			raw, err := os.ReadFile(filepath.Join(readerChartDir, "files", file))
			Expect(err).NotTo(HaveOccurred())
			_, err = template.New(file).Funcs(chartTemplateFuncs).Parse(string(raw))
			Expect(err).NotTo(HaveOccurred(), file)
			Expect(regexp.MustCompile(`\.Values|\.Release|\.Chart`).MatchString(string(raw))).To(BeFalse(), "a body gets no Helm objects")
		}
	})
})
