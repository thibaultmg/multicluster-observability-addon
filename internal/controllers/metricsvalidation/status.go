// Copyright (c) Red Hat, Inc.
// Copyright Contributors to the Open Cluster Management project
// Licensed under the Apache License 2.0

package metricsvalidation

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	prometheusv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	cooprometheusv1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1"
	cooprometheusv1alpha1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1alpha1"
	"github.com/stolostron/multicluster-observability-addon/internal/metrics/validation"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// setConfigResourceCondition sets or updates a condition in conditions slice.
// Returns true if the condition was modified or added (excluding LastTransitionTime).
// If status, reason, message, and observedGeneration are unchanged, returns false and preserves LastTransitionTime.
func setConfigResourceCondition(conditions *[]cooprometheusv1.ConfigResourceCondition, newCondition cooprometheusv1.ConfigResourceCondition) bool {
	if conditions == nil {
		return false
	}
	for i := range *conditions {
		existing := &(*conditions)[i]
		if existing.Type == newCondition.Type {
			if existing.Status == newCondition.Status &&
				existing.Reason == newCondition.Reason &&
				existing.Message == newCondition.Message &&
				existing.ObservedGeneration == newCondition.ObservedGeneration {
				return false
			}
			existing.Status = newCondition.Status
			existing.Reason = newCondition.Reason
			existing.Message = newCondition.Message
			existing.ObservedGeneration = newCondition.ObservedGeneration
			existing.LastTransitionTime = newCondition.LastTransitionTime
			return true
		}
	}
	*conditions = append(*conditions, newCondition)
	return true
}

// setCoreOSConfigResourceCondition is the equivalent for prometheusv1.ConfigResourceCondition.
func setCoreOSConfigResourceCondition(conditions *[]prometheusv1.ConfigResourceCondition, newCondition prometheusv1.ConfigResourceCondition) bool {
	if conditions == nil {
		return false
	}
	for i := range *conditions {
		existing := &(*conditions)[i]
		if existing.Type == newCondition.Type {
			if existing.Status == newCondition.Status &&
				existing.Reason == newCondition.Reason &&
				existing.Message == newCondition.Message &&
				existing.ObservedGeneration == newCondition.ObservedGeneration {
				return false
			}
			existing.Status = newCondition.Status
			existing.Reason = newCondition.Reason
			existing.Message = newCondition.Message
			existing.ObservedGeneration = newCondition.ObservedGeneration
			existing.LastTransitionTime = newCondition.LastTransitionTime
			return true
		}
	}
	*conditions = append(*conditions, newCondition)
	return true
}

// BuildDesiredBindings constructs the desired slice of cooprometheusv1.WorkloadBinding for ScrapeConfig.
func BuildDesiredBindings(
	existingBindings []cooprometheusv1.WorkloadBinding,
	agents []types.NamespacedName,
	res validation.Result,
	generation int64,
) []cooprometheusv1.WorkloadBinding {
	if len(agents) == 0 {
		return nil
	}

	existingMap := make(map[string][]cooprometheusv1.ConfigResourceCondition, len(existingBindings))
	for _, b := range existingBindings {
		key := fmt.Sprintf("%s/%s/%s/%s", b.Group, b.Resource, b.Namespace, b.Name)
		existingMap[key] = b.Conditions
	}

	var condStatus cooprometheusv1.ConditionStatus
	var reason, message string
	if res.Valid() {
		condStatus = cooprometheusv1.ConditionTrue
		reason = "AllChecksPassed"
		message = "Configuration is syntactically valid"
	} else {
		condStatus = cooprometheusv1.ConditionFalse
		reason = res.Reason()
		message = res.Message(1024)
	}

	now := metav1.Now()
	desired := make([]cooprometheusv1.WorkloadBinding, 0, len(agents))

	for _, agent := range agents {
		key := fmt.Sprintf("monitoring.rhobs/prometheusagents/%s/%s", agent.Namespace, agent.Name)
		conds := slices.Clone(existingMap[key])

		targetCond := cooprometheusv1.ConfigResourceCondition{
			Type:               "Accepted",
			Status:             condStatus,
			LastTransitionTime: now,
			Reason:             reason,
			Message:            message,
			ObservedGeneration: generation,
		}

		setConfigResourceCondition(&conds, targetCond)

		desired = append(desired, cooprometheusv1.WorkloadBinding{
			Group:      "monitoring.rhobs",
			Resource:   "prometheusagents",
			Namespace:  agent.Namespace,
			Name:       agent.Name,
			Conditions: conds,
		})
	}

	slices.SortFunc(desired, func(a, b cooprometheusv1.WorkloadBinding) int {
		return cmp.Or(
			cmp.Compare(a.Group, b.Group),
			cmp.Compare(a.Resource, b.Resource),
			cmp.Compare(a.Namespace, b.Namespace),
			cmp.Compare(a.Name, b.Name),
		)
	})

	return desired
}

// BuildDesiredCoreOSBindings constructs the desired slice of prometheusv1.WorkloadBinding for CoreOS PrometheusRule.
func BuildDesiredCoreOSBindings(
	existingBindings []prometheusv1.WorkloadBinding,
	agents []types.NamespacedName,
	res validation.Result,
	generation int64,
	group string,
) []prometheusv1.WorkloadBinding {
	if len(agents) == 0 {
		return nil
	}

	existingMap := make(map[string][]prometheusv1.ConfigResourceCondition, len(existingBindings))
	for _, b := range existingBindings {
		key := fmt.Sprintf("%s/%s/%s/%s", b.Group, b.Resource, b.Namespace, b.Name)
		existingMap[key] = b.Conditions
	}

	var condStatus prometheusv1.ConditionStatus
	var reason, message string
	if res.Valid() {
		condStatus = prometheusv1.ConditionTrue
		reason = "AllChecksPassed"
		message = "Configuration is syntactically valid"
	} else {
		condStatus = prometheusv1.ConditionFalse
		reason = res.Reason()
		message = res.Message(1024)
	}

	now := metav1.Now()
	desired := make([]prometheusv1.WorkloadBinding, 0, len(agents))

	for _, agent := range agents {
		key := fmt.Sprintf("%s/prometheusagents/%s/%s", group, agent.Namespace, agent.Name)
		conds := slices.Clone(existingMap[key])

		targetCond := prometheusv1.ConfigResourceCondition{
			Type:               "Accepted",
			Status:             condStatus,
			LastTransitionTime: now,
			Reason:             reason,
			Message:            message,
			ObservedGeneration: generation,
		}

		setCoreOSConfigResourceCondition(&conds, targetCond)

		desired = append(desired, prometheusv1.WorkloadBinding{
			Group:      group,
			Resource:   "prometheusagents",
			Namespace:  agent.Namespace,
			Name:       agent.Name,
			Conditions: conds,
		})
	}

	slices.SortFunc(desired, func(a, b prometheusv1.WorkloadBinding) int {
		return cmp.Or(
			cmp.Compare(a.Group, b.Group),
			cmp.Compare(a.Resource, b.Resource),
			cmp.Compare(a.Namespace, b.Namespace),
			cmp.Compare(a.Name, b.Name),
		)
	})

	return desired
}

// UpdateScrapeConfigStatus updates the bindings on ScrapeConfig status subresource.
// Returns (updated bool, err error).
func UpdateScrapeConfigStatus(
	ctx context.Context,
	k8s client.Client,
	sc *cooprometheusv1alpha1.ScrapeConfig,
	res validation.Result,
	agents []types.NamespacedName,
) (bool, error) {
	desired := BuildDesiredBindings(sc.Status.Bindings, agents, res, sc.GetGeneration())
	if equality.Semantic.DeepEqual(sc.Status.Bindings, desired) {
		return false, nil
	}

	patch := client.MergeFrom(sc.DeepCopy())
	sc.Status.Bindings = desired
	if err := k8s.Status().Patch(ctx, sc, patch); err != nil {
		return false, err
	}
	return true, nil
}

// UpdatePrometheusRuleStatus updates the bindings on PrometheusRule status subresource.
// Returns (updated bool, err error).
func UpdatePrometheusRuleStatus(
	ctx context.Context,
	k8s client.Client,
	rule *prometheusv1.PrometheusRule,
	res validation.Result,
	agents []types.NamespacedName,
	group string,
) (bool, error) {
	desired := BuildDesiredCoreOSBindings(rule.Status.Bindings, agents, res, rule.GetGeneration(), group)
	if equality.Semantic.DeepEqual(rule.Status.Bindings, desired) {
		return false, nil
	}

	patch := client.MergeFrom(rule.DeepCopy())
	rule.Status.Bindings = desired
	if err := k8s.Status().Patch(ctx, rule, patch); err != nil {
		return false, err
	}
	return true, nil
}
