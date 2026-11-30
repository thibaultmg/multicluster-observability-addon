// Copyright (c) Red Hat, Inc.
// Copyright Contributors to the Open Cluster Management project
// Licensed under the Apache License 2.0

package metricsvalidation

import (
	"context"
	"testing"

	prometheusv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	cooprometheusv1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1"
	cooprometheusv1alpha1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1alpha1"
	"github.com/stolostron/multicluster-observability-addon/internal/metrics/validation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	addonv1beta1 "open-cluster-management.io/api/addon/v1beta1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestIsMetricsConfigRef(t *testing.T) {
	tests := []struct {
		name     string
		ref      addonv1beta1.ConfigReference
		expected bool
	}{
		{
			name: "rhobs ScrapeConfig",
			ref: addonv1beta1.ConfigReference{
				ConfigGroupResource: addonv1beta1.ConfigGroupResource{
					Group:    cooprometheusv1alpha1.SchemeGroupVersion.Group,
					Resource: cooprometheusv1alpha1.ScrapeConfigName,
				},
			},
			expected: true,
		},
		{
			name: "rhobs PrometheusRule",
			ref: addonv1beta1.ConfigReference{
				ConfigGroupResource: addonv1beta1.ConfigGroupResource{
					Group:    cooprometheusv1.SchemeGroupVersion.Group,
					Resource: prometheusv1.PrometheusRuleName,
				},
			},
			expected: true,
		},
		{
			name: "coreos PrometheusRule",
			ref: addonv1beta1.ConfigReference{
				ConfigGroupResource: addonv1beta1.ConfigGroupResource{
					Group:    prometheusv1.SchemeGroupVersion.Group,
					Resource: prometheusv1.PrometheusRuleName,
				},
			},
			expected: true,
		},
		{
			name: "ConfigMap",
			ref: addonv1beta1.ConfigReference{
				ConfigGroupResource: addonv1beta1.ConfigGroupResource{
					Group:    "",
					Resource: "configmaps",
				},
			},
			expected: false,
		},
		{
			name: "PrometheusAgent",
			ref: addonv1beta1.ConfigReference{
				ConfigGroupResource: addonv1beta1.ConfigGroupResource{
					Group:    cooprometheusv1alpha1.SchemeGroupVersion.Group,
					Resource: cooprometheusv1alpha1.PrometheusAgentName,
				},
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, IsMetricsConfigRef(tt.ref))
		})
	}
}

func TestEvaluateMCAOCondition(t *testing.T) {
	t.Run("no config references returns True and referenced=false", func(t *testing.T) {
		mcao := &addonv1beta1.ManagedClusterAddOn{}
		cond, referenced := EvaluateMCAOCondition(mcao, nil)

		assert.False(t, referenced)
		assert.Equal(t, MetricsConfigurationValidConditionType, cond.Type)
		assert.Equal(t, metav1.ConditionTrue, cond.Status)
		assert.Equal(t, ReasonAllConfigurationsValid, cond.Reason)
	})

	t.Run("non-metrics config references returns True and referenced=false", func(t *testing.T) {
		mcao := &addonv1beta1.ManagedClusterAddOn{
			Status: addonv1beta1.ManagedClusterAddOnStatus{
				ConfigReferences: []addonv1beta1.ConfigReference{
					{
						ConfigGroupResource: addonv1beta1.ConfigGroupResource{
							Group:    "",
							Resource: "configmaps",
						},
						DesiredConfig: &addonv1beta1.ConfigSpecHash{
							ConfigReferent: addonv1beta1.ConfigReferent{
								Namespace: "default",
								Name:      "some-cm",
							},
						},
					},
				},
			},
		}
		cond, referenced := EvaluateMCAOCondition(mcao, nil)

		assert.False(t, referenced)
		assert.Equal(t, metav1.ConditionTrue, cond.Status)
		assert.Equal(t, ReasonAllConfigurationsValid, cond.Reason)
	})

	t.Run("all referenced metrics configs valid returns True and referenced=true", func(t *testing.T) {
		mcao := &addonv1beta1.ManagedClusterAddOn{
			Status: addonv1beta1.ManagedClusterAddOnStatus{
				ConfigReferences: []addonv1beta1.ConfigReference{
					{
						ConfigGroupResource: addonv1beta1.ConfigGroupResource{
							Group:    cooprometheusv1alpha1.SchemeGroupVersion.Group,
							Resource: cooprometheusv1alpha1.ScrapeConfigName,
						},
						DesiredConfig: &addonv1beta1.ConfigSpecHash{
							ConfigReferent: addonv1beta1.ConfigReferent{
								Namespace: "open-cluster-management-observability",
								Name:      "sc-1",
							},
						},
					},
				},
			},
		}

		states := map[ConfigKey]ConfigValidationState{
			{
				Group:     cooprometheusv1alpha1.SchemeGroupVersion.Group,
				Resource:  cooprometheusv1alpha1.ScrapeConfigName,
				Namespace: "open-cluster-management-observability",
				Name:      "sc-1",
			}: {
				Result: validation.Result{},
			},
		}

		cond, referenced := EvaluateMCAOCondition(mcao, states)
		assert.True(t, referenced)
		assert.Equal(t, metav1.ConditionTrue, cond.Status)
		assert.Equal(t, ReasonAllConfigurationsValid, cond.Reason)
	})

	t.Run("invalid config returns False with detailed message", func(t *testing.T) {
		mcao := &addonv1beta1.ManagedClusterAddOn{
			Status: addonv1beta1.ManagedClusterAddOnStatus{
				ConfigReferences: []addonv1beta1.ConfigReference{
					{
						ConfigGroupResource: addonv1beta1.ConfigGroupResource{
							Group:    cooprometheusv1alpha1.SchemeGroupVersion.Group,
							Resource: cooprometheusv1alpha1.ScrapeConfigName,
						},
						DesiredConfig: &addonv1beta1.ConfigSpecHash{
							ConfigReferent: addonv1beta1.ConfigReferent{
								Namespace: "open-cluster-management-observability",
								Name:      "sc-bad",
							},
						},
					},
					{
						ConfigGroupResource: addonv1beta1.ConfigGroupResource{
							Group:    cooprometheusv1alpha1.SchemeGroupVersion.Group,
							Resource: cooprometheusv1alpha1.ScrapeConfigName,
						},
						DesiredConfig: &addonv1beta1.ConfigSpecHash{
							ConfigReferent: addonv1beta1.ConfigReferent{
								Namespace: "open-cluster-management-observability",
								Name:      "sc-good",
							},
						},
					},
				},
			},
		}

		states := map[ConfigKey]ConfigValidationState{
			{
				Group:     cooprometheusv1alpha1.SchemeGroupVersion.Group,
				Resource:  cooprometheusv1alpha1.ScrapeConfigName,
				Namespace: "open-cluster-management-observability",
				Name:      "sc-good",
			}: {
				Result: validation.Result{},
			},
			{
				Group:     cooprometheusv1alpha1.SchemeGroupVersion.Group,
				Resource:  cooprometheusv1alpha1.ScrapeConfigName,
				Namespace: "open-cluster-management-observability",
				Name:      "sc-bad",
			}: {
				Key: ConfigKey{
					Group:     cooprometheusv1alpha1.SchemeGroupVersion.Group,
					Resource:  cooprometheusv1alpha1.ScrapeConfigName,
					Namespace: "open-cluster-management-observability",
					Name:      "sc-bad",
				},
				Result: validation.Result{
					Issues: []validation.Issue{
						{
							FieldPath: "spec.scrapeInterval",
							Reason:    "InvalidDuration",
							Message:   "cannot parse duration",
						},
					},
				},
			},
		}

		cond, referenced := EvaluateMCAOCondition(mcao, states)
		assert.True(t, referenced)
		assert.Equal(t, metav1.ConditionFalse, cond.Status)
		assert.Equal(t, ReasonInvalidConfigurations, cond.Reason)
		assert.Equal(t, "1 of 2 metrics configuration resources are invalid: scrapeconfigs/sc-bad (spec.scrapeInterval: InvalidDuration)", cond.Message)
	})
}

func TestUpdateMCAORollup(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	require.NoError(t, addonv1beta1.AddToScheme(scheme))

	mcao := &addonv1beta1.ManagedClusterAddOn{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "multicluster-observability-addon",
			Namespace:  "cluster-1",
			Generation: 2,
		},
	}

	client := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&addonv1beta1.ManagedClusterAddOn{}).
		WithObjects(mcao).
		Build()

	cond := metav1.Condition{
		Type:               MetricsConfigurationValidConditionType,
		Status:             metav1.ConditionTrue,
		Reason:             ReasonAllConfigurationsValid,
		Message:            "All metrics configuration resources are valid",
		LastTransitionTime: metav1.Now(),
	}

	// First update should write
	updated, err := UpdateMCAORollup(ctx, client, mcao, cond)
	require.NoError(t, err)
	assert.True(t, updated)
	assert.Len(t, mcao.Status.Conditions, 1)
	assert.Equal(t, int64(2), mcao.Status.Conditions[0].ObservedGeneration)

	// Second identical update should be no-op
	updated, err = UpdateMCAORollup(ctx, client, mcao, cond)
	require.NoError(t, err)
	assert.False(t, updated)
}

func TestFindMCAOsReferencingConfig(t *testing.T) {
	mcaos := []addonv1beta1.ManagedClusterAddOn{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "mcao-1", Namespace: "cluster-1"},
			Status: addonv1beta1.ManagedClusterAddOnStatus{
				ConfigReferences: []addonv1beta1.ConfigReference{
					{
						ConfigGroupResource: addonv1beta1.ConfigGroupResource{
							Group:    cooprometheusv1alpha1.SchemeGroupVersion.Group,
							Resource: cooprometheusv1alpha1.ScrapeConfigName,
						},
						DesiredConfig: &addonv1beta1.ConfigSpecHash{
							ConfigReferent: addonv1beta1.ConfigReferent{
								Namespace: "open-cluster-management-observability",
								Name:      "sc-target",
							},
						},
					},
				},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "mcao-2", Namespace: "cluster-2"},
			Status: addonv1beta1.ManagedClusterAddOnStatus{
				ConfigReferences: []addonv1beta1.ConfigReference{
					{
						ConfigGroupResource: addonv1beta1.ConfigGroupResource{
							Group:    cooprometheusv1alpha1.SchemeGroupVersion.Group,
							Resource: cooprometheusv1alpha1.ScrapeConfigName,
						},
						DesiredConfig: &addonv1beta1.ConfigSpecHash{
							ConfigReferent: addonv1beta1.ConfigReferent{
								Namespace: "open-cluster-management-observability",
								Name:      "sc-other",
							},
						},
					},
				},
			},
		},
	}

	target := types.NamespacedName{
		Namespace: "open-cluster-management-observability",
		Name:      "sc-target",
	}

	matches := FindMCAOsReferencingConfig(mcaos, target, cooprometheusv1alpha1.ScrapeConfigName)
	require.Len(t, matches, 1)
	assert.Equal(t, "mcao-1", matches[0].Name)
}
