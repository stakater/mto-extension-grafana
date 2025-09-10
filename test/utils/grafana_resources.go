package utils

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	grafanav1beta5 "github.com/grafana/grafana-operator/v5/api/v1beta1"
)

/*
const (
	GrafanaURL                    = "http://fake-grafana:3000"
	GrafanaNamespace              = "telemetry"
	GrafanaInstanceName           = "grafana-instance"
	GrafanaAdminCredentialsSecret = GrafanaInstanceName + "-admin-credentials"
	GrafanaAdminUser              = "admin"
	GrafanaAdminPassword          = "admin123"
)
*/

func ptrToBool(b bool) *bool {
	return &b
}

func ptrToInt32(i int32) *int32 {
	return &i
}

func CreateGrafana(name types.NamespacedName, patchFns ...func(*grafanav1beta5.Grafana)) *grafanav1beta5.Grafana {
	ge := &grafanav1beta5.Grafana{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
		},
		Spec: grafanav1beta5.GrafanaSpec{
			Config: CreateGrafanaSpecConfig(),
			//Ingress: CreateGrafanaSpecIngress(),
			Route:          CreateGrafanaSpecRoute(),
			Service:        CreateGrafanaSpecService(),
			Deployment:     CreateGrafanaSpecDeployment(),
			ServiceAccount: CreateGrafanaSpecServiceAccount(),
			Client:         CreateGrafanaSpecClient(),
		},
	}
	for _, fn := range patchFns {
		fn(ge)
	}
	return ge
}

func CreateGrafanaSpecConfig() map[string]map[string]string {
	return map[string]map[string]string{
		"auth.generic_oauth": {
			"enabled": "true",
			"name":    "SSO",
		},
	}
}

func CreateGrafanaSpecRoute() *grafanav1beta5.RouteOpenshiftV1 {
	return &grafanav1beta5.RouteOpenshiftV1{
		ObjectMeta: grafanav1beta5.ObjectMeta{},
		Spec: &grafanav1beta5.RouteOpenShiftV1Spec{
			Port: &grafanav1beta5.RoutePort{
				TargetPort: intstr.FromString("grafana-instance-service"),
			},
			TLS: &grafanav1beta5.OpenshiftTLSConfig{
				Termination: "edge",
			},
			To: &grafanav1beta5.RouteTargetReference{
				Kind:   "Service",
				Name:   "grafana-service",
				Weight: ptrToInt32(100),
			},
			WildcardPolicy: "None",
		},
	}
}

func CreateGrafanaSpecService() *grafanav1beta5.ServiceV1 {
	return &grafanav1beta5.ServiceV1{
		ObjectMeta: grafanav1beta5.ObjectMeta{
			Annotations: map[string]string{
				"service.beta.openshift.io/serving-cert-secret-name": "grafana-tls",
			},
		},
		Spec: &corev1.ServiceSpec{
			Ports: []corev1.ServicePort{
				{
					Name:       "http",
					Port:       3000,
					Protocol:   corev1.ProtocolTCP,
					TargetPort: intstr.FromString("grafana-http"),
				},
			},
		},
	}
}

func CreateGrafanaSpecDeployment() *grafanav1beta5.DeploymentV1 {
	return &grafanav1beta5.DeploymentV1{
		Spec: &grafanav1beta5.DeploymentV1Spec{
			Template: &grafanav1beta5.DeploymentV1PodTemplateSpec{
				Spec: &grafanav1beta5.PodSpec{
					Containers: []grafanav1beta5.Container{
						{
							Name: "grafana",
						},
					},
				},
			},
		},
	}
}

func CreateGrafanaSpecServiceAccount() *grafanav1beta5.ServiceAccountV1 {
	return &grafanav1beta5.ServiceAccountV1{
		ObjectMeta: grafanav1beta5.ObjectMeta{
			Annotations: map[string]string{
				"serviceaccounts.openshift.io/oauth-redirectreference.primary": "{\"kind\":\"OAuthRedirectReference\",\"apiVersion\":\"v1\",\"reference\":{\"kind\":\"Route\",\"name\":\"grafana-instance-route\"}}",
			},
		},
	}
}

func CreateGrafanaSpecClient() *grafanav1beta5.GrafanaClient {
	return &grafanav1beta5.GrafanaClient{
		PreferIngress: ptrToBool(false),
	}
}

func DeleteGrafanaInstance(k8sClient client.Client) {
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
