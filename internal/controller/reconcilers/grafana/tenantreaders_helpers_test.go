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

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// newReaderTestClient returns a fake client with tenant-a and tenant-b and
// their reader ServiceAccounts, as the tenant-readers chart creates them.
func newReaderTestClient() client.Client {
	return crfake.NewClientBuilder().WithScheme(readerTestScheme()).WithObjects(
		readerTestTenant("tenant-a", "uid-a"),
		readerTestTenant("tenant-b", "uid-b"),
		readerTestServiceAccount(readerTestNamespace, "tenant-a", "sa-uid-a"),
		readerTestServiceAccount(readerTestNamespace, "tenant-b", "sa-uid-b"),
	).Build()
}

// instantTokenClient fills a token Secret when it is created, as the
// Kubernetes token controller does a moment later.
type instantTokenClient struct {
	client.Client
}

func (c instantTokenClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	if secret, ok := obj.(*corev1.Secret); ok && secret.Type == corev1.SecretTypeServiceAccountToken {
		secret.Data = map[string][]byte{corev1.ServiceAccountTokenKey: []byte("tok-" + secret.Annotations[corev1.ServiceAccountNameKey])}
	}
	return c.Client.Create(ctx, obj, opts...)
}

// slowTokenClient returns a token Secret filled only from the third read on,
// and counts the reads.
type slowTokenClient struct {
	client.Client
	secretGets int
}

func (c *slowTokenClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if err := c.Client.Get(ctx, key, obj, opts...); err != nil {
		return err
	}
	if secret, ok := obj.(*corev1.Secret); ok {
		c.secretGets++
		if c.secretGets >= 3 {
			secret.Data = map[string][]byte{corev1.ServiceAccountTokenKey: []byte("late-token")}
		}
	}
	return nil
}
