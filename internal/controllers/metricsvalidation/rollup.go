// Copyright (c) Red Hat, Inc.
// Copyright Contributors to the Open Cluster Management project
// Licensed under the Apache License 2.0

package metricsvalidation

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	prometheusv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	cooprometheusv1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1"
	cooprometheusv1alpha1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1alpha1"
	"github.com/stolostron/multicluster-observability-addon/internal/metrics/validation"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	addonv1beta1 "open-cluster-management.io/api/addon/v1beta1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	MetricsConfigurationValidConditionType = "MetricsConfigurationValid"
	ReasonAllConfigurationsValid           = "AllConfigurationsValid"
	ReasonInvalidConfigurations            = "InvalidConfigurations"
)

// ConfigKey identifies a configuration resource by Group, Resource, Namespace, and Name.
type ConfigKey struct {
	Group     string
	Resource  string
	Namespace string
	Name      string
}

// ConfigValidationState stores the validation result for a config resource.
type ConfigValidationState struct {
	Key    ConfigKey
	Result validation.Result
}

// IsMetricsConfigRef checks whether an AddOnConfig reference belongs to metrics configurations.
func IsMetricsConfigRef(ref addonv1beta1.ConfigReference) bool {
	if ref.Resource == cooprometheusv1alpha1.ScrapeConfigName &&
		ref.Group == cooprometheusv1alpha1.SchemeGroupVersion.Group {
		return true
	}
	if ref.Resource == prometheusv1.PrometheusRuleName &&
		(ref.Group == cooprometheusv1.SchemeGroupVersion.Group || ref.Group == prometheusv1.SchemeGroupVersion.Group) {
		return true
	}
	return false
}

// EvaluateMCAOCondition computes the desired MetricsConfigurationValid condition for an MCAO.
// Returns the condition, and whether any metrics configs were referenced.
func EvaluateMCAOCondition(
	mcao *addonv1beta1.ManagedClusterAddOn,
	configStates map[ConfigKey]ConfigValidationState,
) (metav1.Condition, bool) {
	var totalMetricsConfigs int
	var offenders []ConfigValidationState

	for _, ref := range mcao.Status.ConfigReferences {
		if !IsMetricsConfigRef(ref) || ref.DesiredConfig == nil {
			continue
		}
		totalMetricsConfigs++
		key := ConfigKey{
			Group:     ref.Group,
			Resource:  ref.Resource,
			Namespace: ref.DesiredConfig.Namespace,
			Name:      ref.DesiredConfig.Name,
		}
		state, ok := configStates[key]
		if ok && !state.Result.Valid() {
			offenders = append(offenders, state)
		}
	}

	if totalMetricsConfigs == 0 {
		return metav1.Condition{
			Type:    MetricsConfigurationValidConditionType,
			Status:  metav1.ConditionTrue,
			Reason:  ReasonAllConfigurationsValid,
			Message: "All metrics configuration resources are valid",
		}, false
	}

	if len(offenders) == 0 {
		return metav1.Condition{
			Type:    MetricsConfigurationValidConditionType,
			Status:  metav1.ConditionTrue,
			Reason:  ReasonAllConfigurationsValid,
			Message: "All metrics configuration resources are valid",
		}, true
	}

	// Sort offenders by Group, Resource, Namespace, Name for byte-stable messages
	slices.SortFunc(offenders, func(a, b ConfigValidationState) int {
		return cmp.Or(
			cmp.Compare(a.Key.Group, b.Key.Group),
			cmp.Compare(a.Key.Resource, b.Key.Resource),
			cmp.Compare(a.Key.Namespace, b.Key.Namespace),
			cmp.Compare(a.Key.Name, b.Key.Name),
		)
	})

	var offenderDetails []string
	for _, off := range offenders {
		var firstIssue string
		if len(off.Result.Issues) > 0 {
			issue := off.Result.Issues[0]
			firstIssue = fmt.Sprintf("%s: %s", issue.FieldPath, issue.Reason)
		} else {
			firstIssue = "Invalid"
		}
		offenderDetails = append(offenderDetails, fmt.Sprintf("%s/%s (%s)", off.Key.Resource, off.Key.Name, firstIssue))
	}

	detailsMsg := strings.Join(offenderDetails, "; ")
	if len(detailsMsg) > 512 {
		detailsMsg = detailsMsg[:512] + "..."
	}

	msg := fmt.Sprintf("%d of %d metrics configuration resources are invalid: %s", len(offenders), totalMetricsConfigs, detailsMsg)

	return metav1.Condition{
		Type:    MetricsConfigurationValidConditionType,
		Status:  metav1.ConditionFalse,
		Reason:  ReasonInvalidConfigurations,
		Message: msg,
	}, true
}

// UpdateMCAORollup updates the ManagedClusterAddOn condition if changed.
// Uses optimistic locking to avoid clobbering concurrent framework updates.
// Returns (updated bool, err error).
func UpdateMCAORollup(
	ctx context.Context,
	k8s client.Client,
	mcao *addonv1beta1.ManagedClusterAddOn,
	cond metav1.Condition,
) (bool, error) {
	old := mcao.DeepCopy()
	cond.ObservedGeneration = mcao.GetGeneration()

	if !meta.SetStatusCondition(&mcao.Status.Conditions, cond) {
		return false, nil
	}

	err := k8s.Status().Patch(ctx, mcao, client.MergeFromWithOptions(old, client.MergeFromWithOptimisticLock{}))
	if err != nil {
		return false, err
	}
	return true, nil
}

// FindMCAOsReferencingConfig returns all MCAOs that reference the specified config key.
func FindMCAOsReferencingConfig(
	mcaoList []addonv1beta1.ManagedClusterAddOn,
	target types.NamespacedName,
	resource string,
) []*addonv1beta1.ManagedClusterAddOn {
	var matched []*addonv1beta1.ManagedClusterAddOn
	for i := range mcaoList {
		mcao := &mcaoList[i]
		for _, ref := range mcao.Status.ConfigReferences {
			if ref.Resource == resource &&
				ref.DesiredConfig != nil &&
				ref.DesiredConfig.Namespace == target.Namespace &&
				ref.DesiredConfig.Name == target.Name {
				matched = append(matched, mcao)
				break
			}
		}
	}
	return matched
}
