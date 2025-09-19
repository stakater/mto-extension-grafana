package utils

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// GetProjectDir will return the directory where the project is
func GetProjectDir() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return wd, err
	}
	wd = strings.ReplaceAll(wd, "/internal/utils", "")
	return wd, nil
}

// GetManifestsDir will return the directory where the manifests are located
func GetManifestsDir() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return wd, err
	}
	wd = strings.ReplaceAll(wd, "/internal/utils", "")
	wd = filepath.Join(wd, "/test/manifests")
	return wd, nil
}

func CreateNamespace(k8sClient client.Client, name string) error {
	resource := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
		},
	}
	return k8sClient.Create(context.TODO(), resource)
}

func DeleteNamespace(k8sClient client.Client, name string) error {
	// Server auth secret
	resource := &corev1.Namespace{}
	typeNamespacedName := types.NamespacedName{
		Name: name,
	}

	err := k8sClient.Get(context.TODO(), typeNamespacedName, resource)
	if err != nil {
		return err
	}
	return k8sClient.Delete(context.TODO(), resource)
}

func CreateConfigMap(k8sClient client.Client, name types.NamespacedName, data map[string]string) error {
	resource := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
		},
		Data: data,
	}
	return k8sClient.Create(context.TODO(), resource)
}

func DeleteConfigMap(k8sClient client.Client, name types.NamespacedName) error {
	configMap := &corev1.ConfigMap{}
	err := k8sClient.Get(context.TODO(), name, configMap)
	if err != nil {
		return err
	}
	return k8sClient.Delete(context.TODO(), configMap)
}

func CreateSecret(k8sClient client.Client, name types.NamespacedName, data map[string][]byte) error {
	resource := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
		},
		Data: data,
	}
	return k8sClient.Create(context.TODO(), resource)
}

func DeleteSecret(k8sClient client.Client, name types.NamespacedName) error {
	// Server auth secret
	serverSecret := &corev1.Secret{}
	err := k8sClient.Get(context.TODO(), name, serverSecret)
	if err != nil {
		return err
	}
	return k8sClient.Delete(context.TODO(), serverSecret)
}

func GetValueFromSecretKey(ctx context.Context, ref *corev1.SecretKeySelector, c client.Client, namespace string) ([]byte, error) {
	if ref == nil {
		return nil, errors.New("empty secret key selector")
	}

	secret := &corev1.Secret{}
	selector := client.ObjectKey{
		Name:      ref.Name,
		Namespace: namespace,
	}

	err := c.Get(ctx, selector, secret)
	if err != nil {
		return nil, err
	}

	if secret.Data == nil {
		return nil, fmt.Errorf("empty credential secret: %v/%v", namespace, ref.Name)
	}

	if val, ok := secret.Data[ref.Key]; ok {
		return val, nil
	}

	return nil, fmt.Errorf("credentials not found in secret: %v/%v", namespace, ref.Name)
}
