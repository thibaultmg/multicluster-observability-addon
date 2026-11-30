// Copyright (c) Red Hat, Inc.
// Copyright Contributors to the Open Cluster Management project
// Licensed under the Apache License 2.0

package resource

import (
	"cmp"
	"fmt"
	"slices"

	cooprometheusv1alpha1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1alpha1"
	addoncfg "github.com/stolostron/multicluster-observability-addon/internal/addon/config"
	"github.com/stolostron/multicluster-observability-addon/internal/metrics/config"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	addonv1beta1 "open-cluster-management.io/api/addon/v1beta1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// AgentsForConfig resolves which PrometheusAgents cover a given configuration object
// (ScrapeConfig or PrometheusRule) based on its component label, MCO-managed vs user-defined
// ownership, and placement references.
// Returns a sorted, deduplicated slice of agent NamespacedNames.
func AgentsForConfig(
	cmao *addonv1beta1.ClusterManagementAddOn,
	agents []cooprometheusv1alpha1.PrometheusAgent,
	obj client.Object,
	mcoUID types.UID,
) ([]types.NamespacedName, error) {
	if cmao == nil || obj == nil {
		return nil, nil
	}

	isUWL, ok := collectorFlavour(obj)
	if !ok {
		return nil, nil
	}

	var targetPlacements []addonv1beta1.PlacementRef
	mcoManaged := len(mcoUID) > 0 && metav1.IsControlledBy(obj, &metav1.ObjectMeta{UID: mcoUID})

	if mcoManaged {
		for _, p := range cmao.Spec.InstallStrategy.Placements {
			targetPlacements = append(targetPlacements, p.PlacementRef)
		}
	} else if obj.GetLabels()[addoncfg.PartOfK8sLabelKey] == addoncfg.Name {
		refs, err := generatePlacementRefs(obj.GetAnnotations()[addoncfg.PlacementAnnotationKey])
		if err != nil {
			return nil, fmt.Errorf("failed to generate placement refs for %s: %w", obj.GetName(), err)
		}
		targetPlacements = refs
	} else {
		// Neither MCO-managed nor user-defined MCOA resource
		return nil, nil
	}

	if len(targetPlacements) == 0 {
		return nil, nil
	}

	idx, err := newAgentIndex(cmao, agents, isUWL)
	if err != nil {
		return nil, fmt.Errorf("failed to build agent index: %w", err)
	}

	seen := make(map[types.NamespacedName]struct{})
	var resolved []types.NamespacedName

	for _, placement := range targetPlacements {
		matched := idx.agentsForPlacement(placement)
		for _, agent := range matched {
			nn := types.NamespacedName{
				Namespace: agent.Namespace,
				Name:      agent.Name,
			}
			if _, exists := seen[nn]; !exists {
				seen[nn] = struct{}{}
				resolved = append(resolved, nn)
			}
		}
	}

	slices.SortFunc(resolved, func(a, b types.NamespacedName) int {
		return cmp.Or(
			cmp.Compare(a.Namespace, b.Namespace),
			cmp.Compare(a.Name, b.Name),
		)
	})

	return resolved, nil
}

// collectorFlavour returns isUWL, recognized based on the component label.
func collectorFlavour(obj client.Object) (bool, bool) {
	labels := obj.GetLabels()
	if labels == nil {
		return false, false
	}
	component := labels[addoncfg.ComponentK8sLabelKey]
	switch component {
	case config.PlatformMetricsCollectorApp:
		return false, true
	case config.UserWorkloadMetricsCollectorApp,
		config.EtcdHcpUserWorkloadPrometheusMatchLabels[addoncfg.ComponentK8sLabelKey],
		config.ApiserverHcpUserWorkloadPrometheusMatchLabels[addoncfg.ComponentK8sLabelKey]:
		return true, true
	default:
		return false, false
	}
}
