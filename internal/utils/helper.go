package utils

import (
	"context"
	"fmt"

	"sigs.k8s.io/controller-runtime/pkg/client"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
)

func GetSsoDetails(c client.Client, ctx context.Context, ext *extv1alpha1.GrafanaExtension) (*extv1alpha1.Inline, error) {
	var (
		o   *extv1alpha1.Inline
		err error
	)

	switch ext.Spec.Sso.Mode {
	case extv1alpha1.ClusterModeSecret:
		secret := corev1.Secret{}
		if err := c.Get(ctx, client.ObjectKey{Namespace: ext.Namespace, Name: ext.Spec.Sso.SecretRef.Name}, &secret); err != nil {
			return nil, err
		}
		o = &extv1alpha1.Inline{
			Issuer:       string(secret.Data["Issuer"]),
			ClientID:     string(secret.Data["ClientID"]),
			ClientSecret: string(secret.Data["ClientSecret"]),
			RedirectURI:  string(secret.Data["RedirectURI"]),
		}
	case extv1alpha1.ClusterModeInline:
		o = &ext.Spec.Sso.Idp
	case extv1alpha1.ClusterModeDisabled:
		o = &extv1alpha1.Inline{}
	default:
		err = fmt.Errorf("unknown mode: %s", ext.Spec.Sso.Mode)
	}
	return o, err
}
