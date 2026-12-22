//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"sort"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// dashboardByName returns the row of upstreamDashboards called name.
func dashboardByName(name string) upstreamDashboard {
	for _, d := range upstreamDashboards {
		if d.name == name {
			return d
		}
	}
	panic("no upstream dashboard " + name + " in the fixture")
}

// orgHasDashboard reports whether organization orgID has a dashboard titled
// title, managed or made by hand.
func orgHasDashboard(ctx context.Context, orgID int64, title string) (bool, error) {
	hits, err := admin.dashboards(ctx, orgID, "")
	if err != nil {
		return false, err
	}
	for _, h := range hits {
		if h.Title == title {
			return true, nil
		}
	}
	return false, nil
}

// folderByTitle returns the top-level folder of organization orgID titled
// title, and whether it is there.
func folderByTitle(ctx context.Context, orgID int64, title string) (Folder, bool, error) {
	all, err := admin.folders(ctx, orgID)
	if err != nil {
		return Folder{}, false, err
	}
	for _, f := range all {
		if f.Title == title {
			return f, true, nil
		}
	}
	return Folder{}, false, nil
}

// rolePermissions prints a folder's own role permissions, sorted, as
// "Role:permission" (1 View, 2 Edit, 4 Admin).
func rolePermissions(perms []FolderPermission) []string {
	var out []string
	for _, p := range perms {
		if !p.Inherited && p.Role != "" {
			out = append(out, fmt.Sprintf("%s:%d", p.Role, p.Permission))
		}
	}
	sort.Strings(out)
	return out
}

func dashboardSpecs() {
	Describe("Dashboards and folders", func() {
		table := []any{func(ctx SpecContext, name string) {
			d := dashboardByName(name)
			for _, t := range startTenants {
				found, err := orgHasDashboard(ctx, orgID(ctx, t), d.title)
				Expect(err).NotTo(HaveOccurred())
				Expect(found).To(Equal(d.reach.has(t) && !d.viewOnly), "%s has a copy of %s", t, d.name)
			}
		}}
		for _, d := range upstreamDashboards {
			goesTo := d.reach.String()
			if d.viewOnly {
				goesTo = "no tenant organization"
			}
			table = append(table, Entry(fmt.Sprintf("%s (%s) goes to %s", d.name, d.why, goesTo), d.name))
		}
		DescribeTable("copies each eligible upstream dashboard into the organizations of the tenants it names",
			table...)

		It("puts each copy into its upstream folder, or into Default with the UID org-<id>-default",
			func(ctx SpecContext) {
				for _, t := range startTenants {
					id := orgID(ctx, t)
					Expect(admin.dashboardPaths(ctx, id, managedTag)).To(Equal(tenantDashboards(t)),
						"the dashboards of %s", t)
					f, found, err := folderByTitle(ctx, id, defaultFolder)
					Expect(err).NotTo(HaveOccurred())
					wantDefault := false
					for _, d := range upstreamDashboards {
						wantDefault = wantDefault || (d.folder == "" && !d.viewOnly && d.reach.has(t))
					}
					Expect(found).To(Equal(wantDefault), "%s has a %s folder: only where a dashboard goes", t, defaultFolder)
					if found {
						Expect(f.UID).To(Equal(fmt.Sprintf("org-%d-default", id)), "the UID of %s's %s folder", t, defaultFolder)
					}
				}
			})

		It("gives every folder it fills Viewer View and Editor Edit", func(ctx SpecContext) {
			for _, t := range startTenants {
				id := orgID(ctx, t)
				folders, err := admin.folders(ctx, id)
				Expect(err).NotTo(HaveOccurred())
				Expect(folders).NotTo(BeEmpty(), "the folders of %s", t)
				for _, f := range folders {
					perms, err := admin.folderPermissions(ctx, id, f.UID)
					Expect(err).NotTo(HaveOccurred())
					Expect(rolePermissions(perms)).To(Equal([]string{"Editor:2", "Viewer:1"}),
						"the role permissions of folder %s in %s", f.Title, t)
				}
			}
		})

		It("removes the copies when the upstream dashboard is deleted, and keeps a folder that holds a "+
			"dashboard made by hand", func(ctx SpecContext) {
			folderName, dashName := tempName("temp-folder"), tempName("temp-dash")
			folderTitle := "Temp " + folderName
			folder := folderObject(folderName, folderTitle)
			folder.SetLabels(map[string]string{tempLabel: "true"})
			create(ctx, folder)
			dash := dashboardObject(upstreamDashboard{name: dashName, uid: dashName, title: dashName, folder: folderName})
			dash.SetLabels(map[string]string{tempLabel: "true"})
			create(ctx, dash)

			By("waiting for a copy in its folder in every tenant organization")
			folderUIDs := map[string]string{}
			for _, t := range startTenants {
				id := orgID(ctx, t)
				Eventually(func(g Gomega) {
					paths, err := admin.dashboardPaths(ctx, id, managedTag)
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(paths).To(ContainElement(folderTitle + "/" + dashName))
					f, found, err := folderByTitle(ctx, id, folderTitle)
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(found).To(BeTrue())
					folderUIDs[t] = f.UID
				}).WithContext(ctx).Should(Succeed(), "the copy of %s in %s", dashName, t)
			}

			// A copy deleted before the operator records it in its status
			// may stay in Grafana (grafana-config-operator issue #19).
			By("waiting until the operator records the copies and the folders")
			for _, o := range []*unstructured.Unstructured{
				object(gcoGroup, "GrafanaOrgDashboard", ns, dashName),
				object(gcoGroup, "GrafanaOrgFolder", ns, "folder-"+folderName),
			} {
				Eventually(func(g Gomega) {
					g.Expect(get(ctx, o)).To(Succeed())
					g.Expect(readiness(*o, "Ready")).To(Equal("True"))
				}).WithContext(ctx).Should(Succeed(), "%s %s", o.GetKind(), o.GetName())
			}

			keeper := startTenants[0]
			keeperID := orgID(ctx, keeper)
			handUID := tempName("hand")
			By("making a dashboard by hand in that folder in " + keeper)
			Expect(admin.createDashboard(ctx, keeperID, handUID, "Made by hand "+handUID, folderUIDs[keeper])).To(Succeed())
			DeferCleanup(func(ctx SpecContext) {
				Expect(client404(admin.deleteFolder(ctx, keeperID, folderUIDs[keeper]))).To(Succeed())
			})

			By("deleting the upstream dashboard")
			deleteAndWait(ctx, dash)
			for _, t := range startTenants {
				id := orgID(ctx, t)
				Eventually(func() (bool, error) {
					return orgHasDashboard(ctx, id, dashName)
				}).WithContext(ctx).Should(BeFalse(), "the copy of %s in %s", dashName, t)
			}
			By("waiting until no folder resource names the folder")
			Eventually(func() (bool, error) {
				return gone(ctx, object(gcoGroup, "GrafanaOrgFolder", ns, "folder-"+folderName))
			}).WithContext(ctx).Should(BeTrue(), "GrafanaOrgFolder folder-%s", folderName)
			for _, t := range startTenants[1:] {
				id := orgID(ctx, t)
				Eventually(func() (bool, error) {
					_, found, err := folderByTitle(ctx, id, folderTitle)
					return found, err
				}).WithContext(ctx).Should(BeFalse(), "the empty folder %s in %s", folderTitle, t)
			}
			Consistently(func(g Gomega) {
				_, found, err := folderByTitle(ctx, keeperID, folderTitle)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(found).To(BeTrue(), "the folder %s in %s", folderTitle, keeper)
				g.Expect(orgHasDashboard(ctx, keeperID, "Made by hand "+handUID)).To(BeTrue())
			}).WithContext(ctx).WithTimeout(3 * resync).Should(Succeed())
		})
	})
}

// client404 treats Grafana's 404 as done: a clean-up of something already
// gone.
func client404(err error) error {
	if isNotFound(err) {
		return nil
	}
	return err
}
