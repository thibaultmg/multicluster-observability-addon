// Copyright (c) Red Hat, Inc.
// Copyright Contributors to the Open Cluster Management project
// Licensed under the Apache License 2.0

package metricsvalidation

import (
	"context"
	"testing"
	"time"

	prometheusv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	cooprometheusv1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1"
	cooprometheusv1alpha1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1alpha1"
	"github.com/stolostron/multicluster-observability-addon/internal/metrics/validation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestSetConfigResourceCondition(t *testing.T) {
	t.Run("nil conditions slice returns false", func(t *testing.T) {
		cond := cooprometheusv1.ConfigResourceCondition{Type: "Accepted", Status: cooprometheusv1.ConditionTrue}
		assert.False(t, setConfigResourceCondition(nil, cond))
	})

	t.Run("appends condition to empty slice", func(t *testing.T) {
		var conds []cooprometheusv1.ConfigResourceCondition
		cond := cooprometheusv1.ConfigResourceCondition{
			Type:               "Accepted",
			Status:             cooprometheusv1.ConditionTrue,
			Reason:             "Valid",
			Message:            "ok",
			ObservedGeneration: 1,
			LastTransitionTime: metav1.Now(),
		}
		updated := setConfigResourceCondition(&conds, cond)
		assert.True(t, updated)
		require.Len(t, conds, 1)
		assert.Equal(t, cond, conds[0])
	})

	t.Run("updates existing condition when status changes", func(t *testing.T) {
		t1 := metav1.NewTime(time.Now().Add(-1 * time.Hour))
		t2 := metav1.Now()
		conds := []cooprometheusv1.ConfigResourceCondition{
			{
				Type:               "Accepted",
				Status:             cooprometheusv1.ConditionFalse,
				Reason:             "InvalidRegex",
				Message:            "bad regex",
				ObservedGeneration: 1,
				LastTransitionTime: t1,
			},
		}

		newCond := cooprometheusv1.ConfigResourceCondition{
			Type:               "Accepted",
			Status:             cooprometheusv1.ConditionTrue,
			Reason:             "AllChecksPassed",
			Message:            "all good",
			ObservedGeneration: 2,
			LastTransitionTime: t2,
		}

		updated := setConfigResourceCondition(&conds, newCond)
		assert.True(t, updated)
		require.Len(t, conds, 1)
		assert.Equal(t, cooprometheusv1.ConditionTrue, conds[0].Status)
		assert.Equal(t, "AllChecksPassed", conds[0].Reason)
		assert.Equal(t, int64(2), conds[0].ObservedGeneration)
		assert.Equal(t, t2, conds[0].LastTransitionTime)
	})

	t.Run("returns false and preserves transition time when unchanged", func(t *testing.T) {
		t1 := metav1.NewTime(time.Now().Add(-1 * time.Hour))
		t2 := metav1.Now()
		conds := []cooprometheusv1.ConfigResourceCondition{
			{
				Type:               "Accepted",
				Status:             cooprometheusv1.ConditionTrue,
				Reason:             "AllChecksPassed",
				Message:            "all good",
				ObservedGeneration: 1,
				LastTransitionTime: t1,
			},
		}

		sameCond := cooprometheusv1.ConfigResourceCondition{
			Type:               "Accepted",
			Status:             cooprometheusv1.ConditionTrue,
			Reason:             "AllChecksPassed",
			Message:            "all good",
			ObservedGeneration: 1,
			LastTransitionTime: t2, // should NOT overwrite t1
		}

		updated := setConfigResourceCondition(&conds, sameCond)
		assert.False(t, updated)
		require.Len(t, conds, 1)
		assert.Equal(t, t1, conds[0].LastTransitionTime)
	})
}

func TestSetCoreOSConfigResourceCondition(t *testing.T) {
	t.Run("nil conditions slice returns false", func(t *testing.T) {
		cond := prometheusv1.ConfigResourceCondition{Type: "Accepted", Status: prometheusv1.ConditionTrue}
		assert.False(t, setCoreOSConfigResourceCondition(nil, cond))
	})

	t.Run("appends condition to empty slice", func(t *testing.T) {
		var conds []prometheusv1.ConfigResourceCondition
		cond := prometheusv1.ConfigResourceCondition{
			Type:               "Accepted",
			Status:             prometheusv1.ConditionTrue,
			Reason:             "Valid",
			Message:            "ok",
			ObservedGeneration: 1,
			LastTransitionTime: metav1.Now(),
		}
		updated := setCoreOSConfigResourceCondition(&conds, cond)
		assert.True(t, updated)
		require.Len(t, conds, 1)
		assert.Equal(t, cond, conds[0])
	})

	t.Run("returns false and preserves transition time when unchanged", func(t *testing.T) {
		t1 := metav1.NewTime(time.Now().Add(-1 * time.Hour))
		t2 := metav1.Now()
		conds := []prometheusv1.ConfigResourceCondition{
			{
				Type:               "Accepted",
				Status:             prometheusv1.ConditionTrue,
				Reason:             "AllChecksPassed",
				Message:            "all good",
				ObservedGeneration: 1,
				LastTransitionTime: t1,
			},
		}

		sameCond := prometheusv1.ConfigResourceCondition{
			Type:               "Accepted",
			Status:             prometheusv1.ConditionTrue,
			Reason:             "AllChecksPassed",
			Message:            "all good",
			ObservedGeneration: 1,
			LastTransitionTime: t2,
		}

		updated := setCoreOSConfigResourceCondition(&conds, sameCond)
		assert.False(t, updated)
		assert.Equal(t, t1, conds[0].LastTransitionTime)
	})
}

func TestBuildDesiredBindings(t *testing.T) {
	t.Run("empty agents returns nil", func(t *testing.T) {
		bindings := BuildDesiredBindings(nil, nil, validation.Result{}, 1)
		assert.Nil(t, bindings)
	})

	t.Run("builds valid bindings sorted alphabetically", func(t *testing.T) {
		agents := []types.NamespacedName{
			{Namespace: "ns-b", Name: "agent-2"},
			{Namespace: "ns-a", Name: "agent-1"},
		}

		bindings := BuildDesiredBindings(nil, agents, validation.Result{}, 5)
		require.Len(t, bindings, 2)

		assert.Equal(t, "ns-a", bindings[0].Namespace)
		assert.Equal(t, "agent-1", bindings[0].Name)
		assert.Equal(t, "monitoring.rhobs", bindings[0].Group)
		assert.Equal(t, "prometheusagents", bindings[0].Resource)
		require.Len(t, bindings[0].Conditions, 1)
		assert.Equal(t, cooprometheusv1.ConditionType("Accepted"), bindings[0].Conditions[0].Type)
		assert.Equal(t, cooprometheusv1.ConditionTrue, bindings[0].Conditions[0].Status)
		assert.Equal(t, "AllChecksPassed", bindings[0].Conditions[0].Reason)
		assert.Equal(t, "Configuration is syntactically valid", bindings[0].Conditions[0].Message)
		assert.Equal(t, int64(5), bindings[0].Conditions[0].ObservedGeneration)

		assert.Equal(t, "ns-b", bindings[1].Namespace)
		assert.Equal(t, "agent-2", bindings[1].Name)
	})

	t.Run("builds invalid bindings with issue reason and message", func(t *testing.T) {
		agents := []types.NamespacedName{
			{Namespace: "ns-a", Name: "agent-1"},
		}

		res := validation.Result{
			Issues: []validation.Issue{
				{
					FieldPath: "spec.scrapeInterval",
					Reason:    "InvalidDuration",
					Message:   "cannot parse duration",
				},
			},
		}

		bindings := BuildDesiredBindings(nil, agents, res, 2)
		require.Len(t, bindings, 1)
		require.Len(t, bindings[0].Conditions, 1)
		assert.Equal(t, cooprometheusv1.ConditionFalse, bindings[0].Conditions[0].Status)
		assert.Equal(t, "InvalidDuration", bindings[0].Conditions[0].Reason)
		assert.Contains(t, bindings[0].Conditions[0].Message, "spec.scrapeInterval: cannot parse duration")
	})

	t.Run("preserves existing condition timestamp when unchanged", func(t *testing.T) {
		past := metav1.NewTime(time.Now().Add(-2 * time.Hour))
		existing := []cooprometheusv1.WorkloadBinding{
			{
				Group:     "monitoring.rhobs",
				Resource:  "prometheusagents",
				Namespace: "ns-a",
				Name:      "agent-1",
				Conditions: []cooprometheusv1.ConfigResourceCondition{
					{
						Type:               "Accepted",
						Status:             cooprometheusv1.ConditionTrue,
						Reason:             "AllChecksPassed",
						Message:            "Configuration is syntactically valid",
						ObservedGeneration: 1,
						LastTransitionTime: past,
					},
				},
			},
		}

		agents := []types.NamespacedName{
			{Namespace: "ns-a", Name: "agent-1"},
		}

		bindings := BuildDesiredBindings(existing, agents, validation.Result{}, 1)
		require.Len(t, bindings, 1)
		require.Len(t, bindings[0].Conditions, 1)
		assert.Equal(t, past, bindings[0].Conditions[0].LastTransitionTime)
	})
}

func TestBuildDesiredCoreOSBindings(t *testing.T) {
	agents := []types.NamespacedName{
		{Namespace: "ns-a", Name: "agent-1"},
	}

	bindings := BuildDesiredCoreOSBindings(nil, agents, validation.Result{}, 3, "monitoring.coreos.com")
	require.Len(t, bindings, 1)
	assert.Equal(t, "monitoring.coreos.com", bindings[0].Group)
	assert.Equal(t, "prometheusagents", bindings[0].Resource)
	assert.Equal(t, prometheusv1.ConditionTrue, bindings[0].Conditions[0].Status)
	assert.Equal(t, int64(3), bindings[0].Conditions[0].ObservedGeneration)
}

func TestUpdateScrapeConfigStatus(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	require.NoError(t, cooprometheusv1alpha1.AddToScheme(scheme))

	sc := &cooprometheusv1alpha1.ScrapeConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-sc",
			Namespace:  "test-ns",
			Generation: 1,
		},
	}

	client := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&cooprometheusv1alpha1.ScrapeConfig{}).
		WithObjects(sc).
		Build()

	agents := []types.NamespacedName{
		{Namespace: "cluster1", Name: "agent-1"},
	}

	// First update should write status
	updated, err := UpdateScrapeConfigStatus(ctx, client, sc, validation.Result{}, agents)
	require.NoError(t, err)
	assert.True(t, updated)
	require.Len(t, sc.Status.Bindings, 1)
	assert.Equal(t, cooprometheusv1.ConditionTrue, sc.Status.Bindings[0].Conditions[0].Status)

	// Second update with same state should be a no-op
	updated, err = UpdateScrapeConfigStatus(ctx, client, sc, validation.Result{}, agents)
	require.NoError(t, err)
	assert.False(t, updated)
}

func TestUpdatePrometheusRuleStatus(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	require.NoError(t, prometheusv1.AddToScheme(scheme))

	rule := &prometheusv1.PrometheusRule{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-rule",
			Namespace:  "test-ns",
			Generation: 1,
		},
	}

	client := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&prometheusv1.PrometheusRule{}).
		WithObjects(rule).
		Build()

	agents := []types.NamespacedName{
		{Namespace: "cluster1", Name: "agent-1"},
	}

	// First update should write status
	updated, err := UpdatePrometheusRuleStatus(ctx, client, rule, validation.Result{}, agents, "monitoring.rhobs")
	require.NoError(t, err)
	assert.True(t, updated)
	require.Len(t, rule.Status.Bindings, 1)
	assert.Equal(t, prometheusv1.ConditionTrue, rule.Status.Bindings[0].Conditions[0].Status)

	// Second update with same state should be a no-op
	updated, err = UpdatePrometheusRuleStatus(ctx, client, rule, validation.Result{}, agents, "monitoring.rhobs")
	require.NoError(t, err)
	assert.False(t, updated)
}
