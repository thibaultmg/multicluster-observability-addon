// Copyright (c) Red Hat, Inc.
// Copyright Contributors to the Open Cluster Management project
// Licensed under the Apache License 2.0

package resource

import (
	"testing"

	cooprometheusv1alpha1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1alpha1"
	addoncfg "github.com/stolostron/multicluster-observability-addon/internal/addon/config"
	"github.com/stolostron/multicluster-observability-addon/internal/metrics/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	addonv1beta1 "open-cluster-management.io/api/addon/v1beta1"
)

func TestAgentsForConfig(t *testing.T) {
	mcoUID := types.UID("mco-12345")
	cmao := &addonv1beta1.ClusterManagementAddOn{
		ObjectMeta: metav1.ObjectMeta{
			Name: "observability-controller",
			UID:  types.UID("cmao-12345"),
		},
		Spec: addonv1beta1.ClusterManagementAddOnSpec{
			InstallStrategy: addonv1beta1.InstallStrategy{
				Type: addonv1beta1.AddonInstallStrategyManual,
				Placements: []addonv1beta1.PlacementStrategy{
					{
						PlacementRef: addonv1beta1.PlacementRef{
							Namespace: "ns1",
							Name:      "placement-1",
						},
					},
					{
						PlacementRef: addonv1beta1.PlacementRef{
							Namespace: "ns2",
							Name:      "placement-2",
						},
					},
				},
			},
		},
	}

	isController := true
	platformAgent1 := cooprometheusv1alpha1.PrometheusAgent{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agent-platform-1",
			Namespace: config.HubInstallNamespace,
			Labels: map[string]string{
				addoncfg.ComponentK8sLabelKey: config.PlatformMetricsCollectorApp,
				addoncfg.ManagedByK8sLabelKey: addoncfg.Name,
			},
			Annotations: map[string]string{
				addoncfg.PlacementAnnotationKey: "ns1/placement-1",
			},
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion: "addon.open-cluster-management.io/v1beta1",
					Kind:       "ClusterManagementAddOn",
					Name:       cmao.Name,
					UID:        cmao.UID,
					Controller: &isController,
				},
			},
		},
	}

	platformAgent2 := cooprometheusv1alpha1.PrometheusAgent{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agent-platform-2",
			Namespace: config.HubInstallNamespace,
			Labels: map[string]string{
				addoncfg.ComponentK8sLabelKey: config.PlatformMetricsCollectorApp,
				addoncfg.ManagedByK8sLabelKey: addoncfg.Name,
			},
			Annotations: map[string]string{
				addoncfg.PlacementAnnotationKey: "ns2/placement-2",
			},
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion: "addon.open-cluster-management.io/v1beta1",
					Kind:       "ClusterManagementAddOn",
					Name:       cmao.Name,
					UID:        cmao.UID,
					Controller: &isController,
				},
			},
		},
	}

	uwlAgent1 := cooprometheusv1alpha1.PrometheusAgent{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agent-uwl-1",
			Namespace: config.HubInstallNamespace,
			Labels: map[string]string{
				addoncfg.ComponentK8sLabelKey: config.UserWorkloadMetricsCollectorApp,
				addoncfg.PartOfK8sLabelKey:    addoncfg.Name,
			},
			Annotations: map[string]string{
				addoncfg.PlacementAnnotationKey: "ns1/placement-1",
			},
		},
	}

	allAgents := []cooprometheusv1alpha1.PrometheusAgent{platformAgent1, platformAgent2, uwlAgent1}

	t.Run("nil cmao or obj returns nil", func(t *testing.T) {
		res, err := AgentsForConfig(nil, allAgents, &platformAgent1, mcoUID)
		assert.NoError(t, err)
		assert.Nil(t, res)

		res, err = AgentsForConfig(cmao, allAgents, nil, mcoUID)
		assert.NoError(t, err)
		assert.Nil(t, res)
	})

	t.Run("unrecognized component returns nil", func(t *testing.T) {
		obj := &cooprometheusv1alpha1.ScrapeConfig{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "custom-sc",
				Namespace: config.HubInstallNamespace,
				Labels: map[string]string{
					addoncfg.ComponentK8sLabelKey: "unrecognized",
				},
			},
		}
		res, err := AgentsForConfig(cmao, allAgents, obj, mcoUID)
		assert.NoError(t, err)
		assert.Nil(t, res)
	})

	t.Run("neither MCO-managed nor part-of returns nil", func(t *testing.T) {
		obj := &cooprometheusv1alpha1.ScrapeConfig{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "custom-sc",
				Namespace: config.HubInstallNamespace,
				Labels: map[string]string{
					addoncfg.ComponentK8sLabelKey: config.PlatformMetricsCollectorApp,
				},
			},
		}
		res, err := AgentsForConfig(cmao, allAgents, obj, mcoUID)
		assert.NoError(t, err)
		assert.Nil(t, res)
	})

	t.Run("MCO-managed platform ScrapeConfig binds all platform agents across placements", func(t *testing.T) {
		isController := true
		obj := &cooprometheusv1alpha1.ScrapeConfig{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "mco-platform-sc",
				Namespace: config.HubInstallNamespace,
				Labels: map[string]string{
					addoncfg.ComponentK8sLabelKey: config.PlatformMetricsCollectorApp,
				},
				OwnerReferences: []metav1.OwnerReference{
					{
						APIVersion: "observability.open-cluster-management.io/v1beta2",
						Kind:       "MultiClusterObservability",
						Name:       "observability",
						UID:        mcoUID,
						Controller: &isController,
					},
				},
			},
		}
		res, err := AgentsForConfig(cmao, allAgents, obj, mcoUID)
		require.NoError(t, err)
		require.Len(t, res, 2)
		assert.Equal(t, types.NamespacedName{Namespace: config.HubInstallNamespace, Name: "agent-platform-1"}, res[0])
		assert.Equal(t, types.NamespacedName{Namespace: config.HubInstallNamespace, Name: "agent-platform-2"}, res[1])
	})

	t.Run("user-defined UWL config binds targeted placement agents only", func(t *testing.T) {
		obj := &cooprometheusv1alpha1.ScrapeConfig{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "user-uwl-sc",
				Namespace: config.HubInstallNamespace,
				Labels: map[string]string{
					addoncfg.ComponentK8sLabelKey: config.UserWorkloadMetricsCollectorApp,
					addoncfg.PartOfK8sLabelKey:    addoncfg.Name,
				},
				Annotations: map[string]string{
					addoncfg.PlacementAnnotationKey: "ns1/placement-1",
				},
			},
		}
		res, err := AgentsForConfig(cmao, allAgents, obj, mcoUID)
		require.NoError(t, err)
		require.Len(t, res, 1)
		assert.Equal(t, types.NamespacedName{Namespace: config.HubInstallNamespace, Name: "agent-uwl-1"}, res[0])
	})

	t.Run("invalid placement annotation returns error", func(t *testing.T) {
		obj := &cooprometheusv1alpha1.ScrapeConfig{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "bad-annotation-sc",
				Namespace: config.HubInstallNamespace,
				Labels: map[string]string{
					addoncfg.ComponentK8sLabelKey: config.UserWorkloadMetricsCollectorApp,
					addoncfg.PartOfK8sLabelKey:    addoncfg.Name,
				},
				Annotations: map[string]string{
					addoncfg.PlacementAnnotationKey: "invalid-ref-format",
				},
			},
		}
		_, err := AgentsForConfig(cmao, allAgents, obj, mcoUID)
		assert.Error(t, err)
	})
}
