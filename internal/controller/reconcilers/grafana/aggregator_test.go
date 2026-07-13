/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package grafana

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spyzhov/ajson"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

var _ = Describe("aggregator helpers", Label("unit"), Label("aggregator"), func() {

	Describe("deriveMirrorUID", func() {
		It("produces deterministic UIDs", func() {
			uid1 := deriveMirrorUID("tenantA", "prom-x")
			uid2 := deriveMirrorUID("tenantA", "prom-x")
			Expect(uid1).To(Equal(uid2))
		})

		It("differs across tenants for the same baseUID", func() {
			Expect(deriveMirrorUID("tenantA", "prom-x")).
				NotTo(Equal(deriveMirrorUID("tenantB", "prom-x")))
		})

		It("differs across baseUIDs for the same tenant", func() {
			Expect(deriveMirrorUID("tenantA", "prom-x")).
				NotTo(Equal(deriveMirrorUID("tenantA", "prom-y")))
		})

		It("starts with the mirror prefix", func() {
			Expect(deriveMirrorUID("tenantA", "prom-x")).To(HavePrefix(MirrorUIDPrefix))
		})

		It("stays within 40 characters even for long baseUIDs", func() {
			long := strings.Repeat("x", 60)
			uid := deriveMirrorUID("verylongtenantname", long)
			Expect(len(uid)).To(BeNumerically("<=", grafanaUIDMaxLen))
		})

		It("keeps uniqueness across truncated long baseUIDs via the hash anchor", func() {
			// Two baseUIDs that share an arbitrarily long common prefix —
			// the only differentiating bytes fall AFTER the 40-char cap. The
			// hash8 segment must keep the result unique.
			common := strings.Repeat("a", 50)
			a := deriveMirrorUID("tenantA", common+"-X")
			b := deriveMirrorUID("tenantA", common+"-Y")
			Expect(a).NotTo(Equal(b), "hash8 must keep truncated UIDs unique")
			Expect(len(a)).To(Equal(grafanaUIDMaxLen))
			Expect(len(b)).To(Equal(grafanaUIDMaxLen))
		})

		It("isMirrorUID returns true for its own outputs", func() {
			Expect(isMirrorUID(deriveMirrorUID("t", "u"))).To(BeTrue())
			Expect(isMirrorUID("u")).To(BeFalse())
			Expect(isMirrorUID("")).To(BeFalse())
		})
	})

	Describe("deriveTenantDatasourceUID / tenantDatasourceBaseUID", func() {
		const (
			base     = "loki-datasource"                   // 15
			longName = "studiestod-omstallningsstudiestod" // 33 -> natural 49 > 40
		)

		It("returns the natural <base>-<tenant> form when it fits", func() {
			Expect(deriveTenantDatasourceUID("loki", "sos")).To(Equal("loki-sos"))
		})

		It("is a no-op at exactly 40 characters (existing UIDs unchanged on upgrade)", func() {
			b := strings.Repeat("a", 38) // 38 + "-" + "t" = 40
			Expect(deriveTenantDatasourceUID(b, "t")).To(Equal(b + "-t"))
			Expect(len(deriveTenantDatasourceUID(b, "t"))).To(Equal(grafanaUIDMaxLen))
		})

		It("compresses to ≤40 chars when base+tenant overflow", func() {
			uid := deriveTenantDatasourceUID(base, longName)
			Expect(len(uid)).To(Equal(grafanaUIDMaxLen))
			Expect(uid).NotTo(HaveSuffix("-" + longName))
		})

		It("is deterministic and unique per (base, tenant) via the hash anchor", func() {
			long := strings.Repeat("z", 50)
			Expect(deriveTenantDatasourceUID(long, "sos")).To(Equal(deriveTenantDatasourceUID(long, "sos")))
			Expect(deriveTenantDatasourceUID(long+"A", "sos")).
				NotTo(Equal(deriveTenantDatasourceUID(long+"B", "sos")))
		})

		It("recovers the base UID from a natural clone", func() {
			b, ok := tenantDatasourceBaseUID("loki-sos", "sos", map[string]string{"loki": "loki"})
			Expect(ok).To(BeTrue())
			Expect(b).To(Equal("loki"))
		})

		It("recovers the base UID from a compressed clone (long tenant)", func() {
			known := map[string]string{base: "loki"}
			scoped := deriveTenantDatasourceUID(base, longName)
			got, ok := tenantDatasourceBaseUID(scoped, longName, known)
			Expect(ok).To(BeTrue())
			Expect(got).To(Equal(base))
		})

		It("treats a raw (not-yet-scoped) base UID as itself", func() {
			b, ok := tenantDatasourceBaseUID("loki", "sos", map[string]string{"loki": "loki"})
			Expect(ok).To(BeTrue())
			Expect(b).To(Equal("loki"), "raw base returns base == uidStr")
		})

		It("returns false for a UID that is neither a base nor a clone", func() {
			_, ok := tenantDatasourceBaseUID("prometheus-other", "sos", map[string]string{"loki": "loki"})
			Expect(ok).To(BeFalse())
		})

		It("round-trips: derive -> recover -> derive is stable", func() {
			known := map[string]string{base: "loki"}
			scoped := deriveTenantDatasourceUID(base, longName)
			recovered, ok := tenantDatasourceBaseUID(scoped, longName, known)
			Expect(ok).To(BeTrue())
			Expect(deriveTenantDatasourceUID(recovered, longName)).To(Equal(scoped))
		})
	})

	Describe("deriveMirrorFolderUID", func() {
		It("produces deterministic ≤40-char UIDs", func() {
			uid := deriveMirrorFolderUID("tenantA")
			Expect(uid).To(HavePrefix(MirrorUIDPrefix))
			Expect(len(uid)).To(BeNumerically("<=", grafanaUIDMaxLen))
			Expect(deriveMirrorFolderUID("tenantA")).To(Equal(uid))
		})

		It("differs per tenant", func() {
			Expect(deriveMirrorFolderUID("tenantA")).
				NotTo(Equal(deriveMirrorFolderUID("tenantB")))
		})

		It("top-level UID is distinct from a sub-folder UID for any source", func() {
			Expect(deriveMirrorFolderUID("tenantA")).
				NotTo(Equal(deriveMirrorSubFolderUID("tenantA", "src-folder")))
		})

		It("sub-folder UIDs differ by source folder UID", func() {
			Expect(deriveMirrorSubFolderUID("tenantA", "folder-1")).
				NotTo(Equal(deriveMirrorSubFolderUID("tenantA", "folder-2")))
		})
	})

	Describe("renderFolderTitle", func() {
		It("substitutes {{ .Tenant }}", func() {
			out, err := renderFolderTitle("[{{ .Tenant }}] ", "tenantA")
			Expect(err).ToNot(HaveOccurred())
			Expect(out).To(Equal("[tenantA] "))
		})

		It("returns empty for empty template", func() {
			out, err := renderFolderTitle("", "tenantA")
			Expect(err).ToNot(HaveOccurred())
			Expect(out).To(BeEmpty())
		})

		It("errors on unknown variable", func() {
			_, err := renderFolderTitle("{{ .Unknown }}", "tenantA")
			Expect(err).To(HaveOccurred())
		})

		It("errors on malformed template", func() {
			_, err := renderFolderTitle("{{ .Tenant", "tenantA")
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("rewriteDashboardDatasourceUIDsForMirror", func() {
		const promType = "prometheus"
		var vars *extv1alpha1.OperatorReconcileVars

		BeforeEach(func() {
			vars = &extv1alpha1.OperatorReconcileVars{
				Datasources: map[string]string{
					"prom-x": promType,
					"loki-x": "loki",
				},
			}
		})

		parseAndRewrite := func(jsonStr, member string) *ajson.Node {
			root, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).ToNot(HaveOccurred())
			Expect(rewriteDashboardDatasourceUIDsForMirror(root, vars, member)).To(Succeed())
			return root
		}

		It("rewrites panel.datasource.uid from base UID", func() {
			root := parseAndRewrite(`{
				"panels": [
					{"datasource": {"type": "prometheus", "uid": "prom-x"}}
				]
			}`, "tenantA")
			panel, _ := root.MustKey("panels").GetIndex(0)
			ds, _ := panel.GetKey("datasource")
			uidNode, _ := ds.GetKey("uid")
			uid, _ := uidNode.GetString()
			Expect(uid).To(Equal(deriveMirrorUID("tenantA", "prom-x")))
		})

		It("rewrites tenant-suffixed datasource UIDs (post-changeTenant input)", func() {
			root := parseAndRewrite(`{
				"panels": [
					{"datasource": {"type": "prometheus", "uid": "prom-x-tenantA"}}
				]
			}`, "tenantA")
			panel, _ := root.MustKey("panels").GetIndex(0)
			ds, _ := panel.GetKey("datasource")
			uidNode, _ := ds.GetKey("uid")
			uid, _ := uidNode.GetString()
			Expect(uid).To(Equal(deriveMirrorUID("tenantA", "prom-x")))
		})

		It("rewrites targets[].datasource.uid", func() {
			root := parseAndRewrite(`{
				"panels": [
					{"targets": [{"datasource": {"type": "prometheus", "uid": "prom-x"}}]}
				]
			}`, "tenantA")
			panel, _ := root.MustKey("panels").GetIndex(0)
			target, _ := panel.MustKey("targets").GetIndex(0)
			ds, _ := target.GetKey("datasource")
			uidNode, _ := ds.GetKey("uid")
			uid, _ := uidNode.GetString()
			Expect(uid).To(Equal(deriveMirrorUID("tenantA", "prom-x")))
		})

		It("rewrites nested row panels", func() {
			root := parseAndRewrite(`{
				"panels": [
					{"type": "row", "panels": [
						{"datasource": {"type": "loki", "uid": "loki-x"}}
					]}
				]
			}`, "tenantA")
			row, _ := root.MustKey("panels").GetIndex(0)
			nested, _ := row.MustKey("panels").GetIndex(0)
			ds, _ := nested.GetKey("datasource")
			uidNode, _ := ds.GetKey("uid")
			uid, _ := uidNode.GetString()
			Expect(uid).To(Equal(deriveMirrorUID("tenantA", "loki-x")))
		})

		It("rewrites templating.list[].datasource.uid", func() {
			root := parseAndRewrite(`{
				"templating": {
					"list": [{"datasource": {"type": "prometheus", "uid": "prom-x"}}]
				}
			}`, "tenantA")
			item, _ := root.MustKey("templating").MustKey("list").GetIndex(0)
			ds, _ := item.GetKey("datasource")
			uidNode, _ := ds.GetKey("uid")
			uid, _ := uidNode.GetString()
			Expect(uid).To(Equal(deriveMirrorUID("tenantA", "prom-x")))
		})

		It("rewrites annotations.list[].datasource.uid", func() {
			root := parseAndRewrite(`{
				"annotations": {
					"list": [{"datasource": {"type": "prometheus", "uid": "prom-x"}}]
				}
			}`, "tenantA")
			item, _ := root.MustKey("annotations").MustKey("list").GetIndex(0)
			ds, _ := item.GetKey("datasource")
			uidNode, _ := ds.GetKey("uid")
			uid, _ := uidNode.GetString()
			Expect(uid).To(Equal(deriveMirrorUID("tenantA", "prom-x")))
		})

		It("leaves unmanaged datasource UIDs alone", func() {
			root := parseAndRewrite(`{
				"panels": [
					{"datasource": {"type": "prometheus", "uid": "unknown-ds"}}
				]
			}`, "tenantA")
			panel, _ := root.MustKey("panels").GetIndex(0)
			ds, _ := panel.GetKey("datasource")
			uidNode, _ := ds.GetKey("uid")
			uid, _ := uidNode.GetString()
			Expect(uid).To(Equal("unknown-ds"))
		})

		It("skips string-form datasource refs", func() {
			root := parseAndRewrite(`{
				"panels": [
					{"datasource": "Prometheus"}
				]
			}`, "tenantA")
			panel, _ := root.MustKey("panels").GetIndex(0)
			ds, _ := panel.GetKey("datasource")
			Expect(ds.Type()).To(Equal(ajson.String))
		})

		It("is idempotent — re-running on a mirror UID leaves it unchanged", func() {
			first := parseAndRewrite(`{
				"panels": [
					{"datasource": {"type": "prometheus", "uid": "prom-x"}}
				]
			}`, "tenantA")
			// Re-marshal and re-rewrite — should be a no-op since UID already has m- prefix.
			bytes, err := ajson.Marshal(first)
			Expect(err).ToNot(HaveOccurred())
			second, err := ajson.Unmarshal(bytes)
			Expect(err).ToNot(HaveOccurred())
			Expect(rewriteDashboardDatasourceUIDsForMirror(second, vars, "tenantA")).To(Succeed())
			panel, _ := second.MustKey("panels").GetIndex(0)
			ds, _ := panel.GetKey("datasource")
			uidNode, _ := ds.GetKey("uid")
			uid, _ := uidNode.GetString()
			Expect(uid).To(Equal(deriveMirrorUID("tenantA", "prom-x")))
		})

		It("rewrites a base datasource whose UID starts with the mirror prefix", func() {
			// Regression: a user may legitimately name a datasource "m-prom". The
			// rewrite must not mistake that base UID for an already-mirrored one and
			// skip it — doing so left the panel pointing at a UID absent from the
			// aggregate org, silently breaking the panel.
			vars.Datasources["m-prom"] = promType
			root := parseAndRewrite(`{
				"panels": [
					{"datasource": {"type": "prometheus", "uid": "m-prom"}}
				]
			}`, "tenantA")
			panel, _ := root.MustKey("panels").GetIndex(0)
			ds, _ := panel.GetKey("datasource")
			uidNode, _ := ds.GetKey("uid")
			uid, _ := uidNode.GetString()
			Expect(uid).To(Equal(deriveMirrorUID("tenantA", "m-prom")))
		})

		It("rewrites a tenant-scoped clone of an m--prefixed base datasource", func() {
			vars.Datasources["m-prom"] = promType
			root := parseAndRewrite(`{
				"panels": [
					{"datasource": {"type": "prometheus", "uid": "m-prom-tenantA"}}
				]
			}`, "tenantA")
			panel, _ := root.MustKey("panels").GetIndex(0)
			ds, _ := panel.GetKey("datasource")
			uidNode, _ := ds.GetKey("uid")
			uid, _ := uidNode.GetString()
			Expect(uid).To(Equal(deriveMirrorUID("tenantA", "m-prom")))
		})
	})

	Describe("shouldDeleteOrphanDS", func() {
		It("deletes tenant-suffixed UIDs not in protected set", func() {
			Expect(shouldDeleteOrphanDS("prom-x-tenantA", "tenantA", nil)).To(BeTrue())
		})
		It("preserves protected tenant-suffixed UIDs", func() {
			protected := map[string]struct{}{"prom-x-tenantA": {}}
			Expect(shouldDeleteOrphanDS("prom-x-tenantA", "tenantA", protected)).To(BeFalse())
		})
		It("preserves non-suffixed UIDs in tenant orgs", func() {
			Expect(shouldDeleteOrphanDS("prom-x", "tenantA", nil)).To(BeFalse())
		})
	})

	Describe("AggregatedViewRole", func() {
		It("is Viewer — the default floor for aggregated-view ownership", func() {
			// Default policy (UseMinTenantRole=false): prevents privilege
			// escalation by keeping every owner at Viewer. Editor-equivalent
			// access (e.g., Explore for traces) is only unlocked via the
			// opt-in UseMinTenantRole policy.
			Expect(AggregatedViewRole).To(Equal("Viewer"))
		})
	})

	Describe("aggregatedViewRoleFor", func() {
		It("returns the static default (Viewer) when useMinTenantRole is off", func() {
			Expect(aggregatedViewRoleFor([]string{"Admin", "Editor"}, false)).To(Equal("Viewer"))
		})
		It("returns Viewer when tenantRoles is empty regardless of flag", func() {
			Expect(aggregatedViewRoleFor(nil, true)).To(Equal("Viewer"))
			Expect(aggregatedViewRoleFor([]string{}, true)).To(Equal("Viewer"))
		})
		It("returns Editor when all tenants are Editor", func() {
			Expect(aggregatedViewRoleFor([]string{"Editor", "Editor"}, true)).To(Equal("Editor"))
		})
		It("returns Editor when tenants are Admin + Editor (MIN clamps Admin)", func() {
			Expect(aggregatedViewRoleFor([]string{"Admin", "Editor"}, true)).To(Equal("Editor"))
		})
		It("returns Viewer when any tenant is Viewer", func() {
			Expect(aggregatedViewRoleFor([]string{"Admin", "Viewer"}, true)).To(Equal("Viewer"))
			Expect(aggregatedViewRoleFor([]string{"Editor", "Viewer"}, true)).To(Equal("Viewer"))
		})
		It("returns Admin when every tenant is Admin", func() {
			Expect(aggregatedViewRoleFor([]string{"Admin", "Admin"}, true)).To(Equal("Admin"))
		})
		It("treats unknown roles as Viewer-equivalent (safety)", func() {
			// An unfamiliar role string must not accidentally promote — it
			// gets clamped to Viewer so the MIN computation stays safe.
			Expect(aggregatedViewRoleFor([]string{"Admin", "SomeFutureRole"}, true)).To(Equal("Viewer"))
		})
		It("is case-insensitive and trims whitespace", func() {
			Expect(aggregatedViewRoleFor([]string{" admin ", "EDITOR"}, true)).To(Equal("Editor"))
		})
	})

	Describe("AggregatedViewOrgName / IsAggregatedViewOrgName", func() {
		It("round-trips a login", func() {
			name := AggregatedViewOrgName("alice")
			Expect(name).To(Equal("Aggregate View — alice"))
			Expect(IsAggregatedViewOrgName(name)).To(BeTrue())
		})
		It("returns empty for empty login", func() {
			Expect(AggregatedViewOrgName("")).To(BeEmpty())
			Expect(AggregatedViewOrgName("   ")).To(BeEmpty())
		})
		It("recognises only its own prefix", func() {
			Expect(IsAggregatedViewOrgName("Main Org.")).To(BeFalse())
			Expect(IsAggregatedViewOrgName("agg-a")).To(BeFalse())
		})
	})
})
