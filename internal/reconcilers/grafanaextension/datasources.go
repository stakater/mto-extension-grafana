package grafanaextension

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/reconcilers"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

type DatasourcesReconciler struct {
	client    client.Client
	apiClient api.Client
}

func NewDatasourcesReconciler(client client.Client) reconcilers.OperatorReconciler {
	return &DatasourcesReconciler{
		client: client,
	}
}

func (r *DatasourcesReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.GrafanaExtension, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	_ = logf.FromContext(ctx).WithName("Datasources")

	var err error
	if r.apiClient, err = getApiClient(r.client, cr); err != nil {
		return metav1.ConditionFalse, err
	}

	datasourceList := &grafanav1beta1.GrafanaDatasourceList{}
	opts := []client.ListOption{
		client.InNamespace(cr.Spec.Server.Namespace),
		client.MatchingLabels{"meta.name": cr.Spec.Server.Name},
		//client.MatchingFields{"status.phase": "Running"},
	}
	err = r.client.List(context.TODO(), datasourceList, opts...)
	if err != nil || len(datasourceList.Items) == 0 {
		return metav1.ConditionFalse, err
	}

	//for _, dashboard := range dashboardList.Items {
	//
	//	err := r.apiClient.UpdateDatasource("", dsPayload) // "" for new datasource, or use UID for update
	//	if err != nil {
	//		log.Error(err, "failed to sync datasource in Grafana", "tenant", tenant.Name)
	//		utils.SetCondGen(ext, extv1alpha1.CondReconciled, metav1.ConditionFalse, extv1alpha1.ReasonError, fmt.Sprintf("Failed to sync datasource for tenant %s: %v", tenant.Name, err))
	//		_ = r.patchStatus(ctx, ext)
	//		return ctrl.Result{}, err
	//	}
	//}

	/*
		// Example: create a datasource for each tenant (customize as needed)
		dsPayload := map[string]any{
			"name":      fmt.Sprintf("%s-datasource", tenant.Name),
			"type":      "prometheus",
			"url":       fmt.Sprintf("http://prometheus.%s.svc:9090", tenant.Name), // adjust as needed
			"access":    "proxy",
			"isDefault": false,
		}
		err := r.apiClient.UpdateDatasource("", dsPayload) // "" for new datasource, or use UID for update
		if err != nil {
			log.Error(err, "failed to sync datasource in Grafana", "tenant", tenant.Name)
			utils.SetCondGen(ext, extv1alpha1.CondReconciled, metav1.ConditionFalse, extv1alpha1.ReasonError, fmt.Sprintf("Failed to sync datasource for tenant %s: %v", tenant.Name, err))
			_ = r.patchStatus(ctx, ext)
			return ctrl.Result{}, err
		}
	*/

	return metav1.ConditionTrue, nil
}
