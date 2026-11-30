// Copyright (c) Red Hat, Inc.
// Copyright Contributors to the Open Cluster Management project
// Licensed under the Apache License 2.0

package metricsvalidation

import (
	"context"
	"testing"

	"github.com/go-logr/logr"
	prometheusv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	cooprometheusv1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1"
	cooprometheusv1alpha1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1alpha1"
	addoncfg "github.com/stolostron/multicluster-observability-addon/internal/addon/config"
	"github.com/stolostron/multicluster-observability-addon/internal/metrics/config"
	"github.com/stolostron/multicluster-observability-addon/internal/metrics/validation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	addonv1beta1 "open-cluster-management.io/api/addon/v1beta1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type fakeCapabilityChecker struct {
	capabilities map[string]bool
	invalidated  map[string]bool
}

func (f *fakeCapabilityChecker) HasBindingsStatus(_ context.Context, crdName string) bool {
	if f.capabilities == nil {
		return false
	}
	return f.capabilities[crdName]
}

func (f *fakeCapabilityChecker) Invalidate(crdName string) {
	if f.invalidated == nil {
		f.invalidated = make(map[string]bool)
	}
	f.invalidated[crdName] = true
}

func setupScheme(t *testing.T) *runtime.Scheme {
	s := runtime.NewScheme()
	require.NoError(t, cooprometheusv1alpha1.AddToScheme(s))
	require.NoError(t, prometheusv1.AddToScheme(s))
	require.NoError(t, addonv1beta1.AddToScheme(s))
	return s
}

func TestReconcile_ValidScrapeConfig(t *testing.T) {
	ctx := context.Background()
	scheme := setupScheme(t)

	isController := true
	mcoUID := types.UID("mco-1234")
	cmaoUID := types.UID("cmao-1234")

	cmao := &addonv1beta1.ClusterManagementAddOn{
		ObjectMeta: metav1.ObjectMeta{
			Name: addoncfg.Name,
			UID:  cmaoUID,
			OwnerReferences: []metav1.OwnerReference{
				{
					UID:        mcoUID,
					Controller: &isController,
				},
			},
		},
		Spec: addonv1beta1.ClusterManagementAddOnSpec{
			InstallStrategy: addonv1beta1.InstallStrategy{
				Placements: []addonv1beta1.PlacementStrategy{
					{
						PlacementRef: addonv1beta1.PlacementRef{
							Namespace: "ns1",
							Name:      "placement-1",
						},
					},
				},
			},
		},
	}

	agent := &cooprometheusv1alpha1.PrometheusAgent{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "platform",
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
					UID:        cmaoUID,
					Controller: &isController,
				},
			},
		},
	}

	sc := &cooprometheusv1alpha1.ScrapeConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "valid-sc",
			Namespace:  config.HubInstallNamespace,
			Generation: 1,
			Labels: map[string]string{
				addoncfg.PartOfK8sLabelKey:    addoncfg.Name,
				addoncfg.ComponentK8sLabelKey: config.PlatformMetricsCollectorApp,
			},
			OwnerReferences: []metav1.OwnerReference{
				{
					UID:        mcoUID,
					Controller: &isController,
				},
			},
		},
		Spec: cooprometheusv1alpha1.ScrapeConfigSpec{
			RelabelConfigs: []cooprometheusv1.RelabelConfig{
				{
					Action: "keep",
					Regex:  "foo.*",
				},
			},
		},
	}

	mcao := &addonv1beta1.ManagedClusterAddOn{
		ObjectMeta: metav1.ObjectMeta{
			Name:      addoncfg.Name,
			Namespace: "cluster1",
		},
		Status: addonv1beta1.ManagedClusterAddOnStatus{
			ConfigReferences: []addonv1beta1.ConfigReference{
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
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&cooprometheusv1alpha1.ScrapeConfig{}, &addonv1beta1.ManagedClusterAddOn{}).
		WithObjects(cmao, agent, sc, mcao).
		Build()

	r := &MetricsValidationReconciler{
		Client: fakeClient,
		Log:    logr.Discard(),
		Scheme: scheme,
		CapabilityChecker: &fakeCapabilityChecker{
			capabilities: map[string]bool{
				ScrapeConfigCRDName: true,
			},
		},
		configStates: make(map[ConfigKey]ConfigValidationState),
	}

	req := ctrl.Request{
		NamespacedName: types.NamespacedName{
			Namespace: config.HubInstallNamespace,
			Name:      "valid-sc",
		},
	}

	result, err := r.Reconcile(ctx, req)
	require.NoError(t, err)
	assert.False(t, result.Requeue)

	// Verify ScrapeConfig status bindings
	var updatedSC cooprometheusv1alpha1.ScrapeConfig
	require.NoError(t, fakeClient.Get(ctx, req.NamespacedName, &updatedSC))
	require.Len(t, updatedSC.Status.Bindings, 1)
	assert.Equal(t, cooprometheusv1.ConditionTrue, updatedSC.Status.Bindings[0].Conditions[0].Status)
	assert.Equal(t, "AllChecksPassed", updatedSC.Status.Bindings[0].Conditions[0].Reason)

	// Verify MCAO condition
	var updatedMCAO addonv1beta1.ManagedClusterAddOn
	require.NoError(t, fakeClient.Get(ctx, types.NamespacedName{Namespace: "cluster1", Name: addoncfg.Name}, &updatedMCAO))
	require.Len(t, updatedMCAO.Status.Conditions, 1)
	assert.Equal(t, MetricsConfigurationValidConditionType, updatedMCAO.Status.Conditions[0].Type)
	assert.Equal(t, metav1.ConditionTrue, updatedMCAO.Status.Conditions[0].Status)
	assert.Equal(t, ReasonAllConfigurationsValid, updatedMCAO.Status.Conditions[0].Reason)
}

func TestReconcile_InvalidScrapeConfig(t *testing.T) {
	ctx := context.Background()
	scheme := setupScheme(t)

	isController := true
	mcoUID := types.UID("mco-1234")
	cmaoUID := types.UID("cmao-1234")

	cmao := &addonv1beta1.ClusterManagementAddOn{
		ObjectMeta: metav1.ObjectMeta{
			Name: addoncfg.Name,
			UID:  cmaoUID,
			OwnerReferences: []metav1.OwnerReference{
				{
					UID:        mcoUID,
					Controller: &isController,
				},
			},
		},
		Spec: addonv1beta1.ClusterManagementAddOnSpec{
			InstallStrategy: addonv1beta1.InstallStrategy{
				Placements: []addonv1beta1.PlacementStrategy{
					{
						PlacementRef: addonv1beta1.PlacementRef{
							Namespace: "ns1",
							Name:      "placement-1",
						},
					},
				},
			},
		},
	}

	agent := &cooprometheusv1alpha1.PrometheusAgent{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "platform",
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
					UID:        cmaoUID,
					Controller: &isController,
				},
			},
		},
	}

	sc := &cooprometheusv1alpha1.ScrapeConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "bad-sc",
			Namespace:  config.HubInstallNamespace,
			Generation: 1,
			Labels: map[string]string{
				addoncfg.PartOfK8sLabelKey:    addoncfg.Name,
				addoncfg.ComponentK8sLabelKey: config.PlatformMetricsCollectorApp,
			},
			OwnerReferences: []metav1.OwnerReference{
				{
					UID:        mcoUID,
					Controller: &isController,
				},
			},
		},
		Spec: cooprometheusv1alpha1.ScrapeConfigSpec{
			RelabelConfigs: []cooprometheusv1.RelabelConfig{
				{
					Action: "keep",
					Regex:  "[a-z", // invalid regex!
				},
			},
		},
	}

	mcao := &addonv1beta1.ManagedClusterAddOn{
		ObjectMeta: metav1.ObjectMeta{
			Name:      addoncfg.Name,
			Namespace: "cluster1",
		},
		Status: addonv1beta1.ManagedClusterAddOnStatus{
			ConfigReferences: []addonv1beta1.ConfigReference{
				{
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
				},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&cooprometheusv1alpha1.ScrapeConfig{}, &addonv1beta1.ManagedClusterAddOn{}).
		WithObjects(cmao, agent, sc, mcao).
		Build()

	r := &MetricsValidationReconciler{
		Client: fakeClient,
		Log:    logr.Discard(),
		Scheme: scheme,
		CapabilityChecker: &fakeCapabilityChecker{
			capabilities: map[string]bool{
				ScrapeConfigCRDName: true,
			},
		},
		configStates: make(map[ConfigKey]ConfigValidationState),
	}

	req := ctrl.Request{
		NamespacedName: types.NamespacedName{
			Namespace: config.HubInstallNamespace,
			Name:      "bad-sc",
		},
	}

	result, err := r.Reconcile(ctx, req)
	require.NoError(t, err)
	assert.False(t, result.Requeue)

	// Verify ScrapeConfig status bindings has Accepted: False
	var updatedSC cooprometheusv1alpha1.ScrapeConfig
	require.NoError(t, fakeClient.Get(ctx, req.NamespacedName, &updatedSC))
	require.Len(t, updatedSC.Status.Bindings, 1)
	assert.Equal(t, cooprometheusv1.ConditionFalse, updatedSC.Status.Bindings[0].Conditions[0].Status)
	assert.Equal(t, "InvalidRelabelRegex", updatedSC.Status.Bindings[0].Conditions[0].Reason)

	// Verify MCAO condition is False
	var updatedMCAO addonv1beta1.ManagedClusterAddOn
	require.NoError(t, fakeClient.Get(ctx, types.NamespacedName{Namespace: "cluster1", Name: addoncfg.Name}, &updatedMCAO))
	require.Len(t, updatedMCAO.Status.Conditions, 1)
	assert.Equal(t, MetricsConfigurationValidConditionType, updatedMCAO.Status.Conditions[0].Type)
	assert.Equal(t, metav1.ConditionFalse, updatedMCAO.Status.Conditions[0].Status)
	assert.Equal(t, ReasonInvalidConfigurations, updatedMCAO.Status.Conditions[0].Reason)
	assert.Contains(t, updatedMCAO.Status.Conditions[0].Message, "scrapeconfigs/bad-sc")
}

func TestReconcile_ValidPrometheusRule(t *testing.T) {
	ctx := context.Background()
	scheme := setupScheme(t)

	isController := true
	mcoUID := types.UID("mco-1234")
	cmaoUID := types.UID("cmao-1234")

	cmao := &addonv1beta1.ClusterManagementAddOn{
		ObjectMeta: metav1.ObjectMeta{
			Name: addoncfg.Name,
			UID:  cmaoUID,
			OwnerReferences: []metav1.OwnerReference{
				{
					UID:        mcoUID,
					Controller: &isController,
				},
			},
		},
		Spec: addonv1beta1.ClusterManagementAddOnSpec{
			InstallStrategy: addonv1beta1.InstallStrategy{
				Placements: []addonv1beta1.PlacementStrategy{
					{
						PlacementRef: addonv1beta1.PlacementRef{
							Namespace: "ns1",
							Name:      "placement-1",
						},
					},
				},
			},
		},
	}

	agent := &cooprometheusv1alpha1.PrometheusAgent{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "platform",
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
					UID:        cmaoUID,
					Controller: &isController,
				},
			},
		},
	}

	rule := &prometheusv1.PrometheusRule{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "valid-rule",
			Namespace:  config.HubInstallNamespace,
			Generation: 1,
			Labels: map[string]string{
				addoncfg.PartOfK8sLabelKey:    addoncfg.Name,
				addoncfg.ComponentK8sLabelKey: config.PlatformMetricsCollectorApp,
			},
			OwnerReferences: []metav1.OwnerReference{
				{
					UID:        mcoUID,
					Controller: &isController,
				},
			},
		},
		Spec: prometheusv1.PrometheusRuleSpec{
			Groups: []prometheusv1.RuleGroup{
				{
					Name: "test-group",
					Rules: []prometheusv1.Rule{
						{
							Alert: "HighCPU",
							Expr:  intstr.FromString(`node_cpu_utilization > 0.9`),
						},
					},
				},
			},
		},
	}

	mcao := &addonv1beta1.ManagedClusterAddOn{
		ObjectMeta: metav1.ObjectMeta{
			Name:      addoncfg.Name,
			Namespace: "cluster1",
		},
		Status: addonv1beta1.ManagedClusterAddOnStatus{
			ConfigReferences: []addonv1beta1.ConfigReference{
				{
					ConfigGroupResource: addonv1beta1.ConfigGroupResource{
						Group:    prometheusv1.SchemeGroupVersion.Group,
						Resource: prometheusv1.PrometheusRuleName,
					},
					DesiredConfig: &addonv1beta1.ConfigSpecHash{
						ConfigReferent: addonv1beta1.ConfigReferent{
							Namespace: config.HubInstallNamespace,
							Name:      "valid-rule",
						},
					},
				},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&prometheusv1.PrometheusRule{}, &addonv1beta1.ManagedClusterAddOn{}).
		WithObjects(cmao, agent, rule, mcao).
		Build()

	r := &MetricsValidationReconciler{
		Client: fakeClient,
		Log:    logr.Discard(),
		Scheme: scheme,
		CapabilityChecker: &fakeCapabilityChecker{
			capabilities: map[string]bool{
				PrometheusRuleCoreOSCRD: true,
			},
		},
		configStates: make(map[ConfigKey]ConfigValidationState),
	}

	req := ctrl.Request{
		NamespacedName: types.NamespacedName{
			Namespace: config.HubInstallNamespace,
			Name:      "valid-rule",
		},
	}

	result, err := r.Reconcile(ctx, req)
	require.NoError(t, err)
	assert.False(t, result.Requeue)

	// Verify PrometheusRule status bindings
	var updatedRule prometheusv1.PrometheusRule
	require.NoError(t, fakeClient.Get(ctx, req.NamespacedName, &updatedRule))
	require.Len(t, updatedRule.Status.Bindings, 1)
	assert.Equal(t, prometheusv1.ConditionTrue, updatedRule.Status.Bindings[0].Conditions[0].Status)

	// Verify MCAO condition
	var updatedMCAO addonv1beta1.ManagedClusterAddOn
	require.NoError(t, fakeClient.Get(ctx, types.NamespacedName{Namespace: "cluster1", Name: addoncfg.Name}, &updatedMCAO))
	require.Len(t, updatedMCAO.Status.Conditions, 1)
	assert.Equal(t, metav1.ConditionTrue, updatedMCAO.Status.Conditions[0].Status)
}

func TestReconcile_CapabilityFalse_SkipsStatusUpdate(t *testing.T) {
	ctx := context.Background()
	scheme := setupScheme(t)

	isController := true
	mcoUID := types.UID("mco-1234")

	cmao := &addonv1beta1.ClusterManagementAddOn{
		ObjectMeta: metav1.ObjectMeta{
			Name: addoncfg.Name,
			OwnerReferences: []metav1.OwnerReference{
				{
					UID:        mcoUID,
					Controller: &isController,
				},
			},
		},
	}

	sc := &cooprometheusv1alpha1.ScrapeConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "sc-no-crd-support",
			Namespace:  config.HubInstallNamespace,
			Generation: 1,
			Labels: map[string]string{
				addoncfg.PartOfK8sLabelKey: addoncfg.Name,
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&cooprometheusv1alpha1.ScrapeConfig{}).
		WithObjects(cmao, sc).
		Build()

	r := &MetricsValidationReconciler{
		Client: fakeClient,
		Log:    logr.Discard(),
		Scheme: scheme,
		CapabilityChecker: &fakeCapabilityChecker{
			capabilities: map[string]bool{
				ScrapeConfigCRDName: false, // CRD lacks bindings property
			},
		},
		configStates: make(map[ConfigKey]ConfigValidationState),
	}

	req := ctrl.Request{
		NamespacedName: types.NamespacedName{
			Namespace: config.HubInstallNamespace,
			Name:      "sc-no-crd-support",
		},
	}

	result, err := r.Reconcile(ctx, req)
	require.NoError(t, err)
	assert.False(t, result.Requeue)

	// Status should NOT have been updated
	var updatedSC cooprometheusv1alpha1.ScrapeConfig
	require.NoError(t, fakeClient.Get(ctx, req.NamespacedName, &updatedSC))
	assert.Empty(t, updatedSC.Status.Bindings)
}

func TestReconcile_DeletedResource_CleansUp(t *testing.T) {
	ctx := context.Background()
	scheme := setupScheme(t)

	mcao := &addonv1beta1.ManagedClusterAddOn{
		ObjectMeta: metav1.ObjectMeta{
			Name:      addoncfg.Name,
			Namespace: "cluster1",
		},
		Status: addonv1beta1.ManagedClusterAddOnStatus{
			ConfigReferences: []addonv1beta1.ConfigReference{
				{
					ConfigGroupResource: addonv1beta1.ConfigGroupResource{
						Group:    cooprometheusv1alpha1.SchemeGroupVersion.Group,
						Resource: cooprometheusv1alpha1.ScrapeConfigName,
					},
					DesiredConfig: &addonv1beta1.ConfigSpecHash{
						ConfigReferent: addonv1beta1.ConfigReferent{
							Namespace: config.HubInstallNamespace,
							Name:      "deleted-sc",
						},
					},
				},
			},
		},
	}

	fakeClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&addonv1beta1.ManagedClusterAddOn{}).
		WithObjects(mcao).
		Build()

	key := ConfigKey{
		Group:     cooprometheusv1alpha1.SchemeGroupVersion.Group,
		Resource:  cooprometheusv1alpha1.ScrapeConfigName,
		Namespace: config.HubInstallNamespace,
		Name:      "deleted-sc",
	}

	r := &MetricsValidationReconciler{
		Client: fakeClient,
		Log:    logr.Discard(),
		Scheme: scheme,
		configStates: map[ConfigKey]ConfigValidationState{
			key: {
				Key: key,
				Result: validation.Result{
					Issues: []validation.Issue{
						{Reason: "OldIssue"},
					},
				},
			},
		},
	}

	req := ctrl.Request{
		NamespacedName: types.NamespacedName{
			Namespace: config.HubInstallNamespace,
			Name:      "deleted-sc",
		},
	}

	result, err := r.Reconcile(ctx, req)
	require.NoError(t, err)
	assert.False(t, result.Requeue)

	// Memory state should be cleared
	r.mu.RLock()
	_, found := r.configStates[key]
	r.mu.RUnlock()
	assert.False(t, found)

	// MCAO condition should be True now since no invalid config remains
	var updatedMCAO addonv1beta1.ManagedClusterAddOn
	require.NoError(t, fakeClient.Get(ctx, types.NamespacedName{Namespace: "cluster1", Name: addoncfg.Name}, &updatedMCAO))
	require.Len(t, updatedMCAO.Status.Conditions, 1)
	assert.Equal(t, metav1.ConditionTrue, updatedMCAO.Status.Conditions[0].Status)
}
