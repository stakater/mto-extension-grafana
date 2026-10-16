/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package grafana

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
)

// TenantReaderServiceAccountPrefix starts the name of every reader
// ServiceAccount: grafana-reader-<tenant>. The tenant-readers chart uses the
// same names.
const TenantReaderServiceAccountPrefix = "grafana-reader-"

// Kubernetes fills a new token Secret within about a second. The stage waits
// this long for the Secrets it has just created, so the reconcile that creates
// a token Secret (when the setting is turned on, or for a new reader
// ServiceAccount) already has its token.
const (
	defaultTokenWait = 5 * time.Second
	defaultTokenPoll = 200 * time.Millisecond
)

// tenantReaderLabels mark the token Secrets this stage creates. The stage lists
// only Secrets with these labels, so it never adopts an unlabelled Secret; it
// replaces a labelled one that does not belong to the reader.
var tenantReaderLabels = map[string]string{
	"app.kubernetes.io/managed-by": "mto-extension-grafana",
	"app.kubernetes.io/component":  "tenant-reader",
}

// TenantReadersReconciler gives the reader ServiceAccount of each tenant a
// token Secret, and records the tokens in the reconcile vars for the data
// source stages. The tenant-readers chart creates the ServiceAccounts, and the
// ClusterRoles and ClusterRoleBindings that limit them to one tenant, through
// template-operator-v2.
type TenantReadersReconciler struct {
	client    client.Client
	apiReader client.Reader
	namespace string
	// tokenWait bounds the wait for new token Secrets; tokenPoll is the read
	// interval during that wait.
	tokenWait time.Duration
	tokenPoll time.Duration
}

// NewTenantReadersReconciler returns the TenantReaders stage. The readers live
// in deps.OperatorNamespace.
func NewTenantReadersReconciler(deps reconcilers.ReconcilerDeps) reconcilers.OperatorReconciler {
	return &TenantReadersReconciler{
		client:    deps.Client,
		apiReader: deps.APIReader,
		namespace: deps.OperatorNamespace,
		tokenWait: defaultTokenWait,
		tokenPoll: defaultTokenPoll,
	}
}

func tenantReaderServiceAccountName(tenant string) string {
	return TenantReaderServiceAccountPrefix + tenant
}

func tenantReaderSecretName(tenant string) string {
	return TenantReaderServiceAccountPrefix + tenant + "-token"
}

// Reconcile records the token of every tenant whose reader is ready. A tenant
// without a token is a tenant error and makes the condition False, but does
// not stop the pipeline: the data source stages must still run to remove the
// shared token from that tenant's data sources. A wrong setup (no namespace)
// and a failed list of the tenants or the reader objects return an error,
// which stops the pipeline.
func (r *TenantReadersReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, _ *runtime.Scheme, _ ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("TenantReaders")

	// Off: create nothing, and keep the token Secrets that exist. Turning the
	// feature off must not cut a data source off from the token it still holds.
	if cr == nil || !cr.Spec.TenantReadersEnabled() {
		return metav1.ConditionTrue, nil
	}
	if r.namespace == "" {
		return metav1.ConditionFalse, errors.New("tenant readers: the operator namespace is unknown; set the POD_NAMESPACE environment variable")
	}

	tenants, err := getTenants(ctx, r.client)
	if err != nil {
		return metav1.ConditionFalse, fmt.Errorf("listing tenants for tenant readers: %w", err)
	}
	serviceAccounts, secrets, err := r.listExisting(ctx)
	if err != nil {
		return metav1.ConditionFalse, err
	}

	tenantErrs := map[string]error{}
	var created []string
	for i := range tenants.Items {
		tenant := tenants.Items[i].Name
		saName := tenantReaderServiceAccountName(tenant)
		sa := serviceAccounts[saName]
		if sa == nil {
			err := fmt.Errorf("%w: ServiceAccount %s/%s not found; the tenant-readers chart creates it through template-operator-v2",
				ErrTenantReaderNotReady, r.namespace, saName)
			log.Error(err, "tenant reader ServiceAccount missing; its data sources get no token", "tenant", tenant)
			tenantErrs[tenant] = err
			continue
		}
		token, fresh, err := r.ensureTokenSecret(ctx, secrets[tenantReaderSecretName(tenant)], tenant, sa.UID)
		switch {
		case err != nil:
			log.Error(err, "failed to reconcile tenant reader token Secret; its data sources get no token", "tenant", tenant)
			tenantErrs[tenant] = err
		case token != "":
			vars.SetTenantReaderToken(tenant, token)
		case fresh:
			created = append(created, tenant)
		default:
			// An old Secret that is still empty: the token controller has not
			// filled it, and this reconcile does not wait for it.
			err := fmt.Errorf("%w: Secret %s/%s has no token", ErrTenantReaderNotReady, r.namespace, tenantReaderSecretName(tenant))
			log.Error(err, "tenant reader token Secret is empty; its data sources get no token", "tenant", tenant)
			tenantErrs[tenant] = err
		}
	}

	// One deadline for all new Secrets: the token controller fills them in
	// parallel, so the total wait stays within tokenWait.
	deadline := time.Now().Add(r.tokenWait)
	for _, tenant := range created {
		token, err := r.waitForToken(ctx, tenant, serviceAccounts[tenantReaderServiceAccountName(tenant)].UID, deadline)
		if err != nil {
			log.Error(err, "tenant reader token not filled in time; its data sources get no token", "tenant", tenant)
			tenantErrs[tenant] = err
			continue
		}
		vars.SetTenantReaderToken(tenant, token)
	}

	if len(tenantErrs) == 0 {
		return metav1.ConditionTrue, nil
	}
	for tenant, err := range tenantErrs {
		vars.RecordTenantError(tenant, fmt.Errorf("%w; the tenant has no token", err))
	}
	return metav1.ConditionFalse, nil
}

// listExisting reads from the API server, not the cache: the manager's Secret
// cache holds only SSO Secrets, so a token Secret is never in it, and a read
// from the API server also sees a ServiceAccount that template-operator-v2 has
// just created. It returns the reader ServiceAccounts and the labelled token
// Secrets, by name.
func (r *TenantReadersReconciler) listExisting(ctx context.Context) (map[string]*corev1.ServiceAccount, map[string]*corev1.Secret, error) {
	// The ServiceAccounts have the chart's labels, not this operator's
	// managed-by label, so they are matched by name.
	sas := &corev1.ServiceAccountList{}
	if err := r.apiReader.List(ctx, sas, client.InNamespace(r.namespace)); err != nil {
		return nil, nil, fmt.Errorf("listing tenant reader ServiceAccounts in %s: %w", r.namespace, err)
	}
	secrets := &corev1.SecretList{}
	if err := r.apiReader.List(ctx, secrets, client.InNamespace(r.namespace), client.MatchingLabels(tenantReaderLabels)); err != nil {
		return nil, nil, fmt.Errorf("listing tenant reader Secrets in %s: %w", r.namespace, err)
	}

	serviceAccounts := make(map[string]*corev1.ServiceAccount)
	for i := range sas.Items {
		if strings.HasPrefix(sas.Items[i].Name, TenantReaderServiceAccountPrefix) {
			serviceAccounts[sas.Items[i].Name] = &sas.Items[i]
		}
	}
	byName := make(map[string]*corev1.Secret, len(secrets.Items))
	for i := range secrets.Items {
		byName[secrets.Items[i].Name] = &secrets.Items[i]
	}
	return serviceAccounts, byName, nil
}

// ensureTokenSecret returns the token of the tenant's token Secret, and
// creates the Secret when it is missing (created is then true, and the token
// is still empty).
func (r *TenantReadersReconciler) ensureTokenSecret(ctx context.Context, current *corev1.Secret, tenant string, saUID types.UID) (token string, created bool, err error) {
	name := tenantReaderSecretName(tenant)
	saName := tenantReaderServiceAccountName(tenant)

	// A token Secret's type cannot change, and a token of another
	// ServiceAccount must never reach this tenant's data sources: replace it.
	// That includes a ServiceAccount with the same name that was deleted: its
	// Secret can still exist, because Kubernetes deletes it later.
	replaced := false
	if current != nil && !belongsToReader(current, saName, saUID) {
		if err := r.client.Delete(ctx, current); client.IgnoreNotFound(err) != nil {
			return "", false, fmt.Errorf("deleting mismatched token Secret %s/%s: %w", r.namespace, name, err)
		}
		current, replaced = nil, true
	}
	if current != nil {
		return string(current.Data[corev1.ServiceAccountTokenKey]), false, nil
	}

	labels := make(map[string]string, len(tenantReaderLabels))
	for k, v := range tenantReaderLabels {
		labels[k] = v
	}
	// No owner reference: Kubernetes deletes a token Secret when its
	// ServiceAccount goes, and the chart deletes the ServiceAccount with the
	// tenant.
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   r.namespace,
			Labels:      labels,
			Annotations: map[string]string{corev1.ServiceAccountNameKey: saName},
		},
		Type: corev1.SecretTypeServiceAccountToken,
	}
	if err := r.client.Create(ctx, secret); err != nil {
		if apierrors.IsAlreadyExists(err) && replaced {
			// The Secret deleted above still exists, for example because a
			// finalizer holds it.
			return "", false, fmt.Errorf("%w: the replaced token Secret %s/%s is still being deleted; the operator creates the new one in a later reconcile", ErrTenantReaderNotReady, r.namespace, name)
		}
		if apierrors.IsAlreadyExists(err) {
			// listExisting reads only labelled Secrets, so the Secret that holds
			// the name has no tenant-reader labels.
			return "", false, fmt.Errorf("creating token Secret %s/%s: a Secret without the tenant-reader labels holds this name; delete it, or add the labels app.kubernetes.io/managed-by=mto-extension-grafana and app.kubernetes.io/component=tenant-reader: %w", r.namespace, name, err)
		}
		return "", false, fmt.Errorf("creating token Secret %s/%s: %w", r.namespace, name, err)
	}
	return "", true, nil
}

// belongsToReader reports whether a token Secret holds a token of the reader
// ServiceAccount saName: its type and ServiceAccount are right, and Kubernetes
// did not fill it for an earlier ServiceAccount with the same name. A token of
// another ServiceAccount must never reach this tenant's data sources.
func belongsToReader(secret *corev1.Secret, saName string, saUID types.UID) bool {
	return secret.Type == corev1.SecretTypeServiceAccountToken &&
		secret.Annotations[corev1.ServiceAccountNameKey] == saName &&
		!staleServiceAccountUID(secret, saUID)
}

// staleServiceAccountUID reports a token Secret that Kubernetes filled for an
// earlier ServiceAccount with the same name. An unknown UID on either side
// (an unfilled Secret) is not stale.
func staleServiceAccountUID(secret *corev1.Secret, saUID types.UID) bool {
	secretUID := secret.Annotations[corev1.ServiceAccountUIDKey]
	return saUID != "" && secretUID != "" && secretUID != string(saUID)
}

// waitForToken reads a just-created token Secret until Kubernetes fills it or
// the deadline passes. It checks again that the Secret belongs to the reader:
// the Secret can be replaced while the operator waits.
func (r *TenantReadersReconciler) waitForToken(ctx context.Context, tenant string, saUID types.UID, deadline time.Time) (string, error) {
	key := client.ObjectKey{Namespace: r.namespace, Name: tenantReaderSecretName(tenant)}
	saName := tenantReaderServiceAccountName(tenant)
	for {
		secret := &corev1.Secret{}
		if err := r.apiReader.Get(ctx, key, secret); err != nil {
			if apierrors.IsNotFound(err) {
				return "", fmt.Errorf("%w: token Secret %s was deleted; Kubernetes deletes a token Secret whose ServiceAccount is missing", ErrTenantReaderNotReady, key)
			}
			return "", fmt.Errorf("reading token Secret %s: %w", key, err)
		}
		if !belongsToReader(secret, saName, saUID) {
			return "", fmt.Errorf("%w: token Secret %s changed while the operator waited, and does not belong to ServiceAccount %s", ErrTenantReaderNotReady, key, saName)
		}
		if token := string(secret.Data[corev1.ServiceAccountTokenKey]); token != "" {
			return token, nil
		}
		if !time.Now().Before(deadline) {
			return "", fmt.Errorf("%w: Secret %s has no token after %s", ErrTenantReaderNotReady, key, r.tokenWait)
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("waiting for token Secret %s: %w", key, ctx.Err())
		case <-time.After(r.tokenPoll):
		}
	}
}
