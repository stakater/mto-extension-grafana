package utils

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var (
	ctx = context.Background()
)

func CreateNamespace(k8sClient client.Client, name string) {
	By("creating namespace '" + name + "'")

	resource := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
		},
	}
	Expect(k8sClient.Create(ctx, resource)).Should(Succeed())
}

func CreateConfigMap(k8sClient client.Client, name types.NamespacedName, data map[string]string) {
	By("creating config map in '" + name.Namespace + "' with name '" + name.Name + "' containing the configuration supplied")
	resource := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
		},
		Data: data,
	}
	Expect(k8sClient.Create(ctx, resource)).Should(Succeed())
}

func CreateSecret(k8sClient client.Client, name types.NamespacedName, data map[string][]byte) {
	By("creating secret in '" + name.Namespace + "' with name '" + name.Name + "' containing the configuration supplied")

	resource := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
		},
		Data: data,
	}
	Expect(k8sClient.Create(ctx, resource)).Should(Succeed())
}
