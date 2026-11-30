// Copyright (c) Red Hat, Inc.
// Copyright Contributors to the Open Cluster Management project
// Licensed under the Apache License 2.0

package integration

import (
	"context"
	"testing"
	"time"

	"github.com/go-logr/logr/testr"
	cooprometheusv1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1"
	cooprometheusv1alpha1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1alpha1"
	addoncfg "github.com/stolostron/multicluster-observability-addon/internal/addon/config"
	"github.com/stolostron/multicluster-observability-addon/internal/controllers/metricsvalidation"
	"github.com/stolostron/multicluster-observability-addon/internal/metrics/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	crdClientSet "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	addonv1beta1 "open-cluster-management.io/api/addon/v1beta1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

func TestConfigValidation_Integration(t *testing.T) {
	testEnv := SetupTestEnv(t)
	ctx := t.Context()

	crdClient, err := crdClientSet.NewForConfig(testEnv.Cfg)
	require.NoError(t, err)

	disableNameValidation := true
	mgr, err := ctrl.NewManager(testEnv.Cfg, ctrl.Options{
		Scheme: testEnv.Scheme,
		Cache:  addoncfg.GetCacheOptions(),
		Metrics: metricsserver.Options{
			BindAddress: "0",
		},
		Controller: ctrlconfig.Controller{
			SkipNameValidation: &disableNameValidation,
		},
	})
	require.NoError(t, err)

	require.NoError(t, metricsvalidation.SetupWithManager(mgr, testr.New(t), crdClient))

	mgrCtx, cancelMgr := context.WithCancel(ctx)
	mgrErrCh := make(chan error, 1)
	go func() {
		mgrErrCh <- mgr.Start(mgrCtx)
	}()

	t.Cleanup(func() {
		cancelMgr()
		select {
		case mgrErr := <-mgrErrCh:
			assert.NoError(t, mgrErr, "controller manager exited with unexpected error")
		case <-time.After(5 * time.Second):
			t.Error("timed out waiting for controller manager to shutdown")
		}
	})

	// Ensure hub namespace exists
	hubNs := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: config.HubInstallNamespace}}
	if err := testEnv.K8sClient.Create(ctx, hubNs); err != nil && !apierrors.IsAlreadyExists(err) {
		require.NoError(t, err)
	}

	clusterNs := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "cluster-1"}}
	if err := testEnv.K8sClient.Create(ctx, clusterNs); err != nil && !apierrors.IsAlreadyExists(err) {
		require.NoError(t, err)
	}

	// Create CMAO
	cmao := &addonv1beta1.ClusterManagementAddOn{
		ObjectMeta: metav1.ObjectMeta{
			Name: addoncfg.Name,
		},
		Spec: addonv1beta1.ClusterManagementAddOnSpec{
			InstallStrategy: addonv1beta1.InstallStrategy{
				Type: addonv1beta1.AddonInstallStrategyManual,
				Placements: []addonv1beta1.PlacementStrategy{
					{
						PlacementRef: addonv1beta1.PlacementRef{
							Namespace: "cluster-1",
							Name:      "placement-1",
						},
					},
				},
			},
		},
	}
	require.NoError(t, testEnv.K8sClient.Create(ctx, cmao))

	isController := true
	// Create PrometheusAgent
	agent := &cooprometheusv1alpha1.PrometheusAgent{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "platform",
			Namespace: config.HubInstallNamespace,
			Labels: map[string]string{
				addoncfg.ComponentK8sLabelKey: config.PlatformMetricsCollectorApp,
				addoncfg.ManagedByK8sLabelKey: addoncfg.Name,
			},
			Annotations: map[string]string{
				addoncfg.PlacementAnnotationKey: "cluster-1/placement-1",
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
	require.NoError(t, testEnv.K8sClient.Create(ctx, agent))

	// Create ManagedClusterAddOn
	mcao := &addonv1beta1.ManagedClusterAddOn{
		ObjectMeta: metav1.ObjectMeta{
			Name:      addoncfg.Name,
			Namespace: "cluster-1",
		},
		Spec: addonv1beta1.ManagedClusterAddOnSpec{},
	}
	require.NoError(t, testEnv.K8sClient.Create(ctx, mcao))

	t.Run("Valid ScrapeConfig is Accepted and MCAO condition is True", func(t *testing.T) {
		mcaoKey := types.NamespacedName{Namespace: "cluster-1", Name: addoncfg.Name}
		require.NoError(t, testEnv.K8sClient.Get(ctx, mcaoKey, mcao))
		mcao.Status.ConfigReferences = []addonv1beta1.ConfigReference{
			{
				ConfigGroupResource: addonv1beta1.ConfigGroupResource{
					Group:    cooprometheusv1alpha1.SchemeGroupVersion.Group,
					Resource: cooprometheusv1alpha1.ScrapeConfigName,
				},
				DesiredConfig: &addonv1beta1.ConfigSpecHash{
					ConfigReferent: addonv1beta1.ConfigReferent{
						Namespace: config.HubInstallNamespace,
						Name:      "valid-sc",
					},
				},
			},
		}
		require.NoError(t, testEnv.K8sClient.Status().Update(ctx, mcao))

		sc := &cooprometheusv1alpha1.ScrapeConfig{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "valid-sc",
				Namespace: config.HubInstallNamespace,
				Labels: map[string]string{
					addoncfg.PartOfK8sLabelKey:    addoncfg.Name,
					addoncfg.ComponentK8sLabelKey: config.PlatformMetricsCollectorApp,
				},
				Annotations: map[string]string{
					addoncfg.PlacementAnnotationKey: "cluster-1/placement-1",
				},
			},
			Spec: cooprometheusv1alpha1.ScrapeConfigSpec{
				RelabelConfigs: []cooprometheusv1.RelabelConfig{
					{
						Action: "keep",
						Regex:  "valid.*",
					},
				},
			},
		}
		require.NoError(t, testEnv.K8sClient.Create(ctx, sc))

		// Wait for ScrapeConfig status bindings to be populated
		scKey := types.NamespacedName{Namespace: config.HubInstallNamespace, Name: "valid-sc"}
		err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
			var fetched cooprometheusv1alpha1.ScrapeConfig
			if err := testEnv.K8sClient.Get(ctx, scKey, &fetched); err != nil {
				return false, client.IgnoreNotFound(err)
			}
			if len(fetched.Status.Bindings) > 0 && len(fetched.Status.Bindings[0].Conditions) > 0 {
				cond := fetched.Status.Bindings[0].Conditions[0]
				return cond.Type == "Accepted" && cond.Status == cooprometheusv1.ConditionTrue, nil
			}
			return false, nil
		})
		require.NoError(t, err, "timed out waiting for ScrapeConfig Accepted=True status binding")

		// Wait for MCAO MetricsConfigurationValid condition to be True
		err = wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
			var fetched addonv1beta1.ManagedClusterAddOn
			if err := testEnv.K8sClient.Get(ctx, mcaoKey, &fetched); err != nil {
				return false, client.IgnoreNotFound(err)
			}
			for _, cond := range fetched.Status.Conditions {
				if cond.Type == metricsvalidation.MetricsConfigurationValidConditionType {
					return cond.Status == metav1.ConditionTrue && cond.Reason == metricsvalidation.ReasonAllConfigurationsValid, nil
				}
			}
			return false, nil
		})
		require.NoError(t, err, "timed out waiting for MCAO MetricsConfigurationValid=True condition")
	})

	t.Run("Invalid ScrapeConfig gets Accepted=False and MCAO condition reflects failure", func(t *testing.T) {
		mcaoKey := types.NamespacedName{Namespace: "cluster-1", Name: addoncfg.Name}
		require.NoError(t, testEnv.K8sClient.Get(ctx, mcaoKey, mcao))
		mcao.Status.ConfigReferences = append(mcao.Status.ConfigReferences, addonv1beta1.ConfigReference{
			ConfigGroupResource: addonv1beta1.ConfigGroupResource{
				Group:    cooprometheusv1alpha1.SchemeGroupVersion.Group,
				Resource: cooprometheusv1alpha1.ScrapeConfigName,
			},
			DesiredConfig: &addonv1beta1.ConfigSpecHash{
				ConfigReferent: addonv1beta1.ConfigReferent{
					Namespace: config.HubInstallNamespace,
					Name:      "bad-sc",
				},
			},
		})
		require.NoError(t, testEnv.K8sClient.Status().Update(ctx, mcao))

		badSC := &cooprometheusv1alpha1.ScrapeConfig{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "bad-sc",
				Namespace: config.HubInstallNamespace,
				Labels: map[string]string{
					addoncfg.PartOfK8sLabelKey:    addoncfg.Name,
					addoncfg.ComponentK8sLabelKey: config.PlatformMetricsCollectorApp,
				},
				Annotations: map[string]string{
					addoncfg.PlacementAnnotationKey: "cluster-1/placement-1",
				},
			},
			Spec: cooprometheusv1alpha1.ScrapeConfigSpec{
				RelabelConfigs: []cooprometheusv1.RelabelConfig{
					{
						Action: "keep",
						Regex:  "[bad-regex", // invalid regex syntax
					},
				},
			},
		}
		require.NoError(t, testEnv.K8sClient.Create(ctx, badSC))

		// Wait for ScrapeConfig status bindings to show Accepted=False with InvalidRelabelRegex
		badSCKey := types.NamespacedName{Namespace: config.HubInstallNamespace, Name: "bad-sc"}
		err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
			var fetched cooprometheusv1alpha1.ScrapeConfig
			if err := testEnv.K8sClient.Get(ctx, badSCKey, &fetched); err != nil {
				return false, client.IgnoreNotFound(err)
			}
			if len(fetched.Status.Bindings) > 0 && len(fetched.Status.Bindings[0].Conditions) > 0 {
				cond := fetched.Status.Bindings[0].Conditions[0]
				return cond.Type == "Accepted" && cond.Status == cooprometheusv1.ConditionFalse && cond.Reason == "InvalidRelabelRegex", nil
			}
			return false, nil
		})
		require.NoError(t, err, "timed out waiting for ScrapeConfig Accepted=False status binding")

		// Wait for MCAO MetricsConfigurationValid condition to become False
		err = wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 10*time.Second, true, func(ctx context.Context) (bool, error) {
			var fetched addonv1beta1.ManagedClusterAddOn
			if err := testEnv.K8sClient.Get(ctx, mcaoKey, &fetched); err != nil {
				return false, client.IgnoreNotFound(err)
			}
			for _, cond := range fetched.Status.Conditions {
				if cond.Type == metricsvalidation.MetricsConfigurationValidConditionType {
					return cond.Status == metav1.ConditionFalse && cond.Reason == metricsvalidation.ReasonInvalidConfigurations, nil
				}
			}
			return false, nil
		})
		require.NoError(t, err, "timed out waiting for MCAO MetricsConfigurationValid=False condition")
	})
}
