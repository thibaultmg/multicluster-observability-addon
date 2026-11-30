// Copyright (c) Red Hat, Inc.
// Copyright Contributors to the Open Cluster Management project
// Licensed under the Apache License 2.0

package metricsvalidation

import (
	"context"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	fakecrd "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/fake"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestCRDCapabilityChecker(t *testing.T) {
	ctx := context.Background()

	validCRD := &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{
			Name: ScrapeConfigCRDName,
		},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group: "monitoring.rhobs",
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{
				{
					Name:   "v1alpha1",
					Served: true,
					Subresources: &apiextensionsv1.CustomResourceSubresources{
						Status: &apiextensionsv1.CustomResourceSubresourceStatus{},
					},
					Schema: &apiextensionsv1.CustomResourceValidation{
						OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{
							Type: "object",
							Properties: map[string]apiextensionsv1.JSONSchemaProps{
								"status": {
									Type: "object",
									Properties: map[string]apiextensionsv1.JSONSchemaProps{
										"bindings": {
											Type: "array",
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	noStatusCRD := &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{
			Name: "nostatus.monitoring.rhobs",
		},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group: "monitoring.rhobs",
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{
				{
					Name:   "v1alpha1",
					Served: true,
				},
			},
		},
	}

	fakeClient := fakecrd.NewSimpleClientset(validCRD, noStatusCRD)
	checker := NewCRDCapabilityChecker(fakeClient, logr.Discard(), 10*time.Minute)

	t.Run("returns true when CRD has status subresource and bindings property", func(t *testing.T) {
		assert.True(t, checker.HasBindingsStatus(ctx, ScrapeConfigCRDName))
	})

	t.Run("returns false when CRD lacks status subresource", func(t *testing.T) {
		assert.False(t, checker.HasBindingsStatus(ctx, "nostatus.monitoring.rhobs"))
	})

	t.Run("returns false when CRD does not exist", func(t *testing.T) {
		assert.False(t, checker.HasBindingsStatus(ctx, "nonexistent.monitoring.rhobs"))
	})

	t.Run("uses cache on repeated calls", func(t *testing.T) {
		assert.True(t, checker.HasBindingsStatus(ctx, ScrapeConfigCRDName))
		// Cache should contain entry
		checker.mu.RLock()
		entry, exists := checker.cache[ScrapeConfigCRDName]
		checker.mu.RUnlock()
		require.True(t, exists)
		assert.True(t, entry.supported)
	})

	t.Run("invalidate clears cache", func(t *testing.T) {
		checker.Invalidate(ScrapeConfigCRDName)
		checker.mu.RLock()
		_, exists := checker.cache[ScrapeConfigCRDName]
		checker.mu.RUnlock()
		assert.False(t, exists)
	})
}
