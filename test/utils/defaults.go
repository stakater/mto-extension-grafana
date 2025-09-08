package utils

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	grafanav1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

func CreateConfigMap(name types.NamespacedName, data map[string]string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
		},
		Data: data,
	}
}

func CreateSecret(name types.NamespacedName, data map[string][]byte) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
		},
		Data: data,
	}
}

func CreateGrafanaExtension(name types.NamespacedName, patchFns ...func(*grafanav1alpha1.GrafanaExtension)) *grafanav1alpha1.GrafanaExtension {
	ge := &grafanav1alpha1.GrafanaExtension{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
		},
		Spec: grafanav1alpha1.GrafanaExtensionSpec{
			Server: grafanav1alpha1.ServerSpec{
				Url:       "http://fake-grafana:3000",
				Namespace: "telemetry",
				AuthSecretRef: grafanav1alpha1.SecretRef{
					Name: "grafana-instance-admin-credentials",
				},
			},
			Sso: grafanav1alpha1.SsoSpec{
				Mode: grafanav1alpha1.ClusterModeDisabled,
				//ClusterRef: grafanav1alpha1.ClusterRef{
				//	Name: "dummy-cluster-ref",
				//},
				//SecretRef: grafanav1alpha1.SecretRef{
				//	Name: "dummy-sso-secret",
				//},
				RoleResolution: grafanav1alpha1.RoleResolution{
					Claim: "roles",
					Patterns: []grafanav1alpha1.RolePattern{
						{
							Role:  grafanav1alpha1.TenantOwner,
							Match: "tenant-{{ .tenant }}-owners",
						},
						{
							Role:  grafanav1alpha1.TenantEditor,
							Match: "tenant-{{ .tenant }}-editors",
						},
						{
							Role:  grafanav1alpha1.TenantViewer,
							Match: "tenant-{{ .tenant }}-viewers",
						},
					},
				},
			},
			TenantRoleMapping: grafanav1alpha1.TenantRoleMappingEntry{
				Owner:  grafanav1alpha1.GrafanaAdmin,
				Editor: grafanav1alpha1.GrafanaEditor,
				Viewer: grafanav1alpha1.GrafanaViewer,
			},
			Scaffolding: grafanav1alpha1.ScaffoldingSpec{
				Mode: grafanav1alpha1.ScaffoldingModeOnAnnotation,
			},
			DeletionPolicy: grafanav1alpha1.DeletionPolicyDelete,
		},
	}
	for _, fn := range patchFns {
		fn(ge)
	}
	return ge
}
