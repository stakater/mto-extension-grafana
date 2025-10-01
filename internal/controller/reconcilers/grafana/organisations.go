package grafana

import (
	"context"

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

func (r *OrganisationsReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("Organisations")

	if err := getApiClient(r.client, cr, &r.apiClient); err != nil {
		log.Error(err, "failed to get API client")
		return metav1.ConditionFalse, err
	}

	mtoList, err := getTenants(r.client)
	if err != nil {
		return metav1.ConditionFalse, err
	}

	// --- Create Organizations in Grafana for each Tenant ---
	for _, tenant := range mtoList.Items {
		orgPayload := map[string]any{
			"name": tenant.Name,
		}
		err := r.apiClient.CreateOrganization(orgPayload)
		if err != nil {
			return metav1.ConditionFalse, err
		}
	}

	return metav1.ConditionTrue, nil
}
