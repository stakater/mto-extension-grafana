package utils

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	grafanav1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

const (
	GrafanaURL                    = "http://fake-grafana:3000"
	GrafanaNamespace              = "telemetry"
	GrafanaInstanceName           = "grafana-instance"
	GrafanaAdminCredentialsSecret = GrafanaInstanceName + "-admin-credentials"
	GrafanaAdminUser              = "admin"
	GrafanaAdminPassword          = "admin123"
)

func BuildGrafanaExtension(name types.NamespacedName, patchFns ...func(*grafanav1alpha1.GrafanaExtension)) *grafanav1alpha1.GrafanaExtension {
	ge := &grafanav1alpha1.GrafanaExtension{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
		},
		Spec: grafanav1alpha1.GrafanaExtensionSpec{
			Server: grafanav1alpha1.ServerSpec{
				Url:       GrafanaURL,
				Namespace: GrafanaNamespace,
				AuthSecretRef: grafanav1alpha1.SecretRef{
					Name: GrafanaAdminCredentialsSecret,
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

func CreateGrafanaExtension(k8sClient client.Client, name types.NamespacedName, patchFns ...func(*grafanav1alpha1.GrafanaExtension)) {
	By("creating the custom resource for the Kind GrafanaExtension")
	geCheck := &grafanav1alpha1.GrafanaExtension{}
	err := k8sClient.Get(ctx, name, geCheck)
	Expect(err).ToNot(BeNil())
	Expect(errors.IsNotFound(err)).To(BeTrue())

	resource := BuildGrafanaExtension(name, patchFns...)
	Expect(k8sClient.Create(ctx, resource)).Should(Succeed())
}

func CreateGrafanaResource(k8sClient client.Client) {
	By("creating namespace for Grafana")
	// we need to create a namespace in the cluster
	CreateNamespace(k8sClient, GrafanaNamespace)

	By("creating Grafana Admin Credentials Secret for GrafanaExtension")
	// Server auth secret
	CreateSecret(
		k8sClient,
		types.NamespacedName{
			Name:      GrafanaAdminCredentialsSecret,
			Namespace: GrafanaNamespace,
		},
		map[string][]byte{
			"GF_SECURITY_ADMIN_USER":     []byte(GrafanaAdminUser),
			"GF_SECURITY_ADMIN_PASSWORD": []byte(GrafanaAdminPassword),
		},
	)
}

func DeleteGrafanaResource(k8sClient client.Client) {
	By("deleting Grafana Admin Credentials Secret for GrafanaExtension")

	secretName := types.NamespacedName{
		Name:      GrafanaAdminCredentialsSecret,
		Namespace: GrafanaNamespace,
	}
	// Server auth secret
	serverSecret := &corev1.Secret{}
	err := k8sClient.Get(ctx, secretName, serverSecret)
	if err == nil {
		Eventually(func() error {
			return k8sClient.Delete(ctx, serverSecret)
		}).
			WithTimeout(30 * time.Second).
			WithPolling(2 * time.Second).
			Should(Succeed())
	}

	By("deleting namespace for Grafana")

	ns := &corev1.Namespace{}
	err = k8sClient.Get(ctx, types.NamespacedName{Name: GrafanaNamespace}, ns)
	if err == nil {
		Eventually(func() error {
			return k8sClient.Delete(ctx, ns)
		}).
			WithTimeout(30 * time.Second).
			WithPolling(2 * time.Second).
			Should(Succeed())
	}
}

func CleanupGrafanaResources(k8sClient client.Client) {
	DeleteGrafanaResource(k8sClient)
}

func GetGrafanaNamespace() string {
	return GrafanaNamespace
}

func GetGrafanaInstanceName() string {
	return GrafanaInstanceName
}
