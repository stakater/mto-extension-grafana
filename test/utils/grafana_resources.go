package utils

import (
	"context"
	"time"

	gink "github.com/onsi/ginkgo/v2"
	gomega "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1 "k8s.io/api/core/v1"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var (
	namespace = "telemetry"
	instance  = "grafana-instance"
	admin     = "admin"
	password  = "admin123"
)

func CreateGrafanaResource(k8sClient client.Client, ctx context.Context) error {
	gink.By("creating namespace for Grafana")
	// we need to create a namespace in the cluster
	ns := corev1.Namespace{
		ObjectMeta: v1.ObjectMeta{
			Name: namespace,
		},
	}
	err := k8sClient.Create(ctx, &ns)
	if err != nil && !errors.IsAlreadyExists(err) {
		return err
	}

	gink.By("creating Grafana Admin Credentials Secret for GrafanaExtension")
	// Server auth secret
	serverSecret := CreateSecret(
		types.NamespacedName{
			Name:      instance + "-admin-credentials",
			Namespace: namespace,
		},
		map[string][]byte{
			"username": []byte(admin),
			"password": []byte(password),
		},
	)
	err = k8sClient.Create(ctx, serverSecret)
	if err != nil && !errors.IsAlreadyExists(err) {
		return err
	}

	return nil
}

func DeleteGrafanaResource(k8sClient client.Client, ctx context.Context) {
	gink.By("deleting Grafana Admin Credentials Secret for GrafanaExtension")

	secretName := types.NamespacedName{
		Name:      instance + "-admin-credentials",
		Namespace: namespace,
	}
	// Server auth secret
	serverSecret := &corev1.Secret{}
	err := k8sClient.Get(ctx, secretName, serverSecret)
	if err == nil {
		gomega.Eventually(func() error {
			return k8sClient.Delete(ctx, serverSecret)
		}).
			WithTimeout(30 * time.Second).
			WithPolling(2 * time.Second).
			Should(gomega.Succeed())
	}

	gink.By("deleting namespace for Grafana")

	ns := &corev1.Namespace{}
	err = k8sClient.Get(ctx, types.NamespacedName{Name: namespace}, ns)
	if err == nil {
		gomega.Eventually(func() error {
			return k8sClient.Delete(ctx, ns)
		}).
			WithTimeout(30 * time.Second).
			WithPolling(2 * time.Second).
			Should(gomega.Succeed())
	}
}

func CleanupGrafanaResources(k8sClient client.Client, ctx context.Context) {
	DeleteGrafanaResource(k8sClient, ctx)
}

func GetGrafanaNamespace() string {
	return namespace
}

func GetGrafanaInstanceName() string {
	return instance
}
