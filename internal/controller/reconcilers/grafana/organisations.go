package grafana

import (
	"context"
	"errors"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

type OrganisationsReconciler struct {
	client    client.Client
	apiClient api.Client
}

func NewOrganisationsReconciler(client client.Client) reconcilers.OperatorReconciler {
	return &OrganisationsReconciler{
		client: client,
	}
}

// todo: note no reconciliation of drift beyond create/delete
func (r *OrganisationsReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("Organisations")

	if mtoList, err := getTenants(ctx, r.client); err == nil && mtoList != nil {
		for _, tenant := range mtoList.Items {
			if ns := getPrimaryTenantNamespace(tenant); ns != "" {
				vars.SetTenantNamespace(tenant.Name, ns)
			}
		}
	}

	if err := getApiClient(ctx, r.client, cr, &r.apiClient); err != nil {
		log.Error(err, "failed to get API client")
		return metav1.ConditionFalse, err
	}
	// avoid nil deref if getApiClient returned nil err but didn't set the client
	if r.apiClient == nil {
		err := fmt.Errorf("api client is nil after getApiClient; cannot proceed")
		log.Error(err, "invalid api client")
		return metav1.ConditionFalse, err
	}

	mappings, err := getTenantsAndOrgs(ctx, r.client, r.apiClient)
	if err != nil {
		log.Error(err, "failed to get tenants and organizations")
		return metav1.ConditionFalse, err
	}
	vars.Organisations = mappings

	// --- Create Organizations in Grafana for each Tenant ---
	// Snapshot the slice so DelOrg doesn't corrupt the range.
	snapshot := make([]*extv1alpha1.TenantOrg, len(mappings))
	copy(snapshot, mappings)

	var errs []error
	for _, mapping := range snapshot {
		if mapping.Status == extv1alpha1.TenantOrgStatusDelete {
			resp, err := r.apiClient.DeleteOrganization(ctx, mapping.OrgID)
			if err != nil {
				log.Error(err, "failed to delete organization", "orgId", mapping.OrgID)
				vars.RecordTenantError(mapping.Name, err)
				errs = append(errs, fmt.Errorf("delete org %s: %w", mapping.Name, err))
				continue
			}
			if resp.Message != "" {
				log.V(1).Info("organization deleted", "orgId", mapping.OrgID, "message", resp.Message)
			}
			vars.DelOrg(mapping)
			continue
		}
		if mapping.Status == extv1alpha1.TenantOrgStatusActive {
			vars.MarkTenantSynced(mapping.Name, time.Now())
			continue
		}
		orgPayload := map[string]any{"name": mapping.Name}
		resp, err := r.apiClient.CreateOrganization(ctx, orgPayload)
		if err != nil {
			vars.RecordTenantError(mapping.Name, err)
			errs = append(errs, fmt.Errorf("create org %s: %w", mapping.Name, err))
			continue
		}
		orgId, err := resp.OrgId.Int64()
		if err != nil {
			log.Error(err, "failed to convert organization ID to int64", "orgId", resp.OrgId)
			vars.RecordTenantError(mapping.Name, err)
			errs = append(errs, fmt.Errorf("org %s: convert orgID: %w", mapping.Name, err))
			continue
		}
		orgIdInt := int(orgId)
		vars.UpdateOrg(extv1alpha1.NewTenantOrgStatus(mapping.Name, orgIdInt, extv1alpha1.TenantOrgStatusActive))
		vars.MarkTenantSynced(mapping.Name, time.Now())
		log.V(1).Info("organization created", "orgId", orgIdInt, "name", mapping.Name)
	}

	// Remove failed orgs (still in Create status with OrgID=0) from vars.Organisations.
	// Later stages (datasources, dashboards) iterate vars.Organisations and use OrgID64.
	// Leaving a failed org with OrgID64=0 would cause upserts into Grafana's main org.
	activeOrgs := make([]*extv1alpha1.TenantOrg, 0, len(vars.Organisations))
	for _, org := range vars.Organisations {
		if org.Status == extv1alpha1.TenantOrgStatusActive && org.OrgID64 > 0 {
			activeOrgs = append(activeOrgs, org)
		}
	}
	vars.Organisations = activeOrgs

	if len(errs) > 0 && len(activeOrgs) == 0 {
		// ALL orgs failed — no point proceeding to later stages
		return metav1.ConditionFalse, errors.Join(errs...)
	}
	// At least some orgs are Active. Return success so the controller
	// proceeds to GrafanaConfig → Datasources → Dashboards for them.
	return metav1.ConditionTrue, nil
}
