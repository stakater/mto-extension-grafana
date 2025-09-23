package grafanaextension

import (
	"context"
	"fmt"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/reconcilers"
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

func (r *OrganisationsReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.GrafanaExtension, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("Organisations")

	grafana := &grafanav1beta1.Grafana{}
	grafana, err := findGrafanaInstance(r.client, cr)
	if grafana == nil || err != nil {
		log.V(1).Error(err, "failed to find Grafana resource, there is no reason to continue")
		return metav1.ConditionFalse, err
	}

	credentials := &corev1.Secret{}
	if err := r.client.Get(ctx, client.ObjectKey{Namespace: grafana.Namespace, Name: grafana.Name + "-admin-credentials"}, credentials); err != nil {
		return metav1.ConditionFalse, err
	}
	if len(credentials.Data) == 0 && len(credentials.StringData) == 0 {
		err := fmt.Errorf("empty Grafana admin credentials")
		return metav1.ConditionFalse, err
	}
	r.apiClient = api.NewHTTPClient(
		grafana.Status.AdminURL,
		string(credentials.Data["GF_SECURITY_ADMIN_USER"]),
		string(credentials.Data["GF_SECURITY_ADMIN_PASSWORD"]),
	)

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
