// Copyright (c) Red Hat, Inc.
// Copyright Contributors to the Open Cluster Management project
// Licensed under the Apache License 2.0

package metricsvalidation

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/go-logr/logr"
	prometheusv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	cooprometheusv1alpha1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1alpha1"
	addoncfg "github.com/stolostron/multicluster-observability-addon/internal/addon/config"
	"github.com/stolostron/multicluster-observability-addon/internal/addon/metrics"
	"github.com/stolostron/multicluster-observability-addon/internal/metrics/config"
	"github.com/stolostron/multicluster-observability-addon/internal/metrics/resource"
	"github.com/stolostron/multicluster-observability-addon/internal/metrics/validation"
	crdClientSet "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	addonv1beta1 "open-cluster-management.io/api/addon/v1beta1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// SetupWithManager sets up the MetricsValidationReconciler with the manager.
func SetupWithManager(mgr ctrl.Manager, logger logr.Logger, crdClient crdClientSet.Interface) error {
	l := logger.WithName("metricsvalidation")

	r := &MetricsValidationReconciler{
		Client:            mgr.GetClient(),
		Log:               l.WithName("controller"),
		Scheme:            mgr.GetScheme(),
		CapabilityChecker: NewCRDCapabilityChecker(crdClient, l, 10*time.Minute),
		configStates:      make(map[ConfigKey]ConfigValidationState),
	}

	specChanged := predicate.Or(
		predicate.GenerationChangedPredicate{},
		predicate.LabelChangedPredicate{},
		predicate.AnnotationChangedPredicate{},
	)

	mcoaRelevant := predicate.NewPredicateFuncs(func(obj client.Object) bool {
		labels := obj.GetLabels()
		if labels == nil {
			return false
		}
		comp := labels[addoncfg.ComponentK8sLabelKey]
		if comp != config.PlatformMetricsCollectorApp &&
			comp != config.UserWorkloadMetricsCollectorApp &&
			comp != config.EtcdHcpUserWorkloadPrometheusMatchLabels[addoncfg.ComponentK8sLabelKey] &&
			comp != config.ApiserverHcpUserWorkloadPrometheusMatchLabels[addoncfg.ComponentK8sLabelKey] {
			return false
		}
		if labels[addoncfg.PartOfK8sLabelKey] == addoncfg.Name {
			return true
		}
		return len(obj.GetOwnerReferences()) > 0
	})

	cmaoPredicate := predicate.NewPredicateFuncs(func(obj client.Object) bool {
		return obj.GetName() == addoncfg.Name
	})

	conditionDriftPredicate := predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			oldMCAO, ok1 := e.ObjectOld.(*addonv1beta1.ManagedClusterAddOn)
			newMCAO, ok2 := e.ObjectNew.(*addonv1beta1.ManagedClusterAddOn)
			if !ok1 || !ok2 {
				return false
			}
			if newMCAO.GetName() != addoncfg.Name {
				return false
			}
			oldCond := meta.FindStatusCondition(oldMCAO.Status.Conditions, MetricsConfigurationValidConditionType)
			newCond := meta.FindStatusCondition(newMCAO.Status.Conditions, MetricsConfigurationValidConditionType)
			if oldCond != nil && newCond == nil {
				return true
			}
			return !equality.Semantic.DeepEqual(oldMCAO.Status.ConfigReferences, newMCAO.Status.ConfigReferences)
		},
		CreateFunc: func(e event.CreateEvent) bool {
			return e.Object.GetName() == addoncfg.Name
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return false
		},
	}

	return ctrl.NewControllerManagedBy(mgr).
		Named("metrics-config-validation").
		For(&cooprometheusv1alpha1.ScrapeConfig{}, builder.WithPredicates(specChanged, mcoaRelevant)).
		Watches(&prometheusv1.PrometheusRule{}, &handler.EnqueueRequestForObject{}, builder.WithPredicates(specChanged, mcoaRelevant)).
		Watches(&cooprometheusv1alpha1.PrometheusAgent{}, handler.EnqueueRequestsFromMapFunc(r.enqueueConfigsForAgent())).
		Watches(&addonv1beta1.ClusterManagementAddOn{}, handler.EnqueueRequestsFromMapFunc(r.enqueueAllConfigs()), builder.WithPredicates(cmaoPredicate)).
		Watches(&addonv1beta1.ManagedClusterAddOn{}, handler.EnqueueRequestsFromMapFunc(r.enqueueAllConfigs()), builder.WithPredicates(conditionDriftPredicate)).
		Complete(r)
}

// MetricsValidationReconciler reconciles configuration resource validation and status reporting.
type MetricsValidationReconciler struct {
	client.Client
	Log               logr.Logger
	Scheme            *runtime.Scheme
	CapabilityChecker CapabilityChecker

	mu           sync.RWMutex
	configStates map[ConfigKey]ConfigValidationState
}

func (r *MetricsValidationReconciler) enqueueConfigsForAgent() handler.MapFunc {
	return r.enqueueAllConfigs()
}

func (r *MetricsValidationReconciler) enqueueAllConfigs() handler.MapFunc {
	return func(ctx context.Context, _ client.Object) []reconcile.Request {
		var reqs []reconcile.Request

		var scList cooprometheusv1alpha1.ScrapeConfigList
		if err := r.List(ctx, &scList, client.InNamespace(config.HubInstallNamespace)); err == nil {
			for i := range scList.Items {
				reqs = append(reqs, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Namespace: scList.Items[i].Namespace,
						Name:      scList.Items[i].Name,
					},
				})
			}
		}

		var prList prometheusv1.PrometheusRuleList
		if err := r.List(ctx, &prList, client.InNamespace(config.HubInstallNamespace)); err == nil {
			for i := range prList.Items {
				reqs = append(reqs, reconcile.Request{
					NamespacedName: types.NamespacedName{
						Namespace: prList.Items[i].Namespace,
						Name:      prList.Items[i].Name,
					},
				})
			}
		}

		return reqs
	}
}

// Reconcile handles validation and status updates for ScrapeConfig and PrometheusRule resources.
func (r *MetricsValidationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	r.Log.V(2).Info("validating metrics configuration resource", "namespacedName", req.NamespacedName)

	cmao := &addonv1beta1.ClusterManagementAddOn{}
	var mcoUID types.UID
	if err := r.Get(ctx, types.NamespacedName{Name: addoncfg.Name}, cmao); err == nil {
		if controller := metav1.GetControllerOfNoCopy(cmao); controller != nil {
			mcoUID = controller.UID
		}
	} else if !apierrors.IsNotFound(err) {
		return ctrl.Result{}, fmt.Errorf("failed to get ClusterManagementAddOn: %w", err)
	} else {
		cmao = nil
	}

	var agents cooprometheusv1alpha1.PrometheusAgentList
	if err := r.List(ctx, &agents, client.InNamespace(config.HubInstallNamespace)); err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to list PrometheusAgents: %w", err)
	}

	var mcaoList addonv1beta1.ManagedClusterAddOnList
	if err := r.List(ctx, &mcaoList); err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to list ManagedClusterAddOns: %w", err)
	}

	// 1. Try ScrapeConfig
	var sc cooprometheusv1alpha1.ScrapeConfig
	scErr := r.Get(ctx, req.NamespacedName, &sc)
	if scErr == nil {
		if err := r.reconcileScrapeConfig(ctx, &sc, cmao, agents.Items, mcoUID, mcaoList.Items); err != nil {
			return ctrl.Result{}, err
		}
	} else if !apierrors.IsNotFound(scErr) {
		return ctrl.Result{}, fmt.Errorf("failed to get ScrapeConfig: %w", scErr)
	}

	// 2. Try PrometheusRule
	var pr prometheusv1.PrometheusRule
	prErr := r.Get(ctx, req.NamespacedName, &pr)
	if prErr == nil {
		if err := r.reconcilePrometheusRule(ctx, &pr, cmao, agents.Items, mcoUID, mcaoList.Items); err != nil {
			return ctrl.Result{}, err
		}
	} else if !apierrors.IsNotFound(prErr) {
		return ctrl.Result{}, fmt.Errorf("failed to get PrometheusRule: %w", prErr)
	}

	// If both returned NotFound, the resource was deleted
	if apierrors.IsNotFound(scErr) && apierrors.IsNotFound(prErr) {
		r.cleanupDeletedResource(ctx, req.NamespacedName, mcaoList.Items)
	}

	return ctrl.Result{RequeueAfter: 10 * time.Minute}, nil
}

func (r *MetricsValidationReconciler) reconcileScrapeConfig(
	ctx context.Context,
	sc *cooprometheusv1alpha1.ScrapeConfig,
	cmao *addonv1beta1.ClusterManagementAddOn,
	agents []cooprometheusv1alpha1.PrometheusAgent,
	mcoUID types.UID,
	mcaoList []addonv1beta1.ManagedClusterAddOn,
) error {
	res := validation.ValidateScrapeConfigSpec(&sc.Spec)
	key := ConfigKey{
		Group:     cooprometheusv1alpha1.SchemeGroupVersion.Group,
		Resource:  cooprometheusv1alpha1.ScrapeConfigName,
		Namespace: sc.Namespace,
		Name:      sc.Name,
	}

	r.recordConfigState(key, res)

	hasCapability := r.CapabilityChecker != nil && r.CapabilityChecker.HasBindingsStatus(ctx, ScrapeConfigCRDName)
	if hasCapability {
		targetAgents, err := resource.AgentsForConfig(cmao, agents, sc, mcoUID)
		if err != nil {
			r.Log.Error(err, "failed to resolve agents for ScrapeConfig", "name", sc.Name)
		} else {
			updated, patchErr := UpdateScrapeConfigStatus(ctx, r.Client, sc, res, targetAgents)
			if patchErr != nil {
				if apierrors.IsNotFound(patchErr) || apierrors.IsInvalid(patchErr) {
					r.CapabilityChecker.Invalidate(ScrapeConfigCRDName)
				}
				return fmt.Errorf("failed to patch ScrapeConfig status: %w", patchErr)
			}
			if !updated {
				metrics.ConfigValidationStatusWritesSkippedTotal.WithLabelValues(key.Group, key.Resource, "no_change").Inc()
			}
		}
	} else {
		metrics.ConfigValidationStatusWritesSkippedTotal.WithLabelValues(key.Group, key.Resource, "unsupported_crd").Inc()
	}

	return r.updateMatchingMCAOs(ctx, types.NamespacedName{Namespace: sc.Namespace, Name: sc.Name}, cooprometheusv1alpha1.ScrapeConfigName, mcaoList)
}

func (r *MetricsValidationReconciler) reconcilePrometheusRule(
	ctx context.Context,
	pr *prometheusv1.PrometheusRule,
	cmao *addonv1beta1.ClusterManagementAddOn,
	agents []cooprometheusv1alpha1.PrometheusAgent,
	mcoUID types.UID,
	mcaoList []addonv1beta1.ManagedClusterAddOn,
) error {
	res := validation.ValidatePrometheusRuleSpec(&pr.Spec)
	group := prometheusv1.SchemeGroupVersion.Group
	key := ConfigKey{
		Group:     group,
		Resource:  prometheusv1.PrometheusRuleName,
		Namespace: pr.Namespace,
		Name:      pr.Name,
	}

	r.recordConfigState(key, res)

	crdName := PrometheusRuleCoreOSCRD
	if r.CapabilityChecker != nil && r.CapabilityChecker.HasBindingsStatus(ctx, PrometheusRuleRhobsCRD) {
		crdName = PrometheusRuleRhobsCRD
		group = "monitoring.rhobs"
	}

	hasCapability := r.CapabilityChecker != nil && r.CapabilityChecker.HasBindingsStatus(ctx, crdName)
	if hasCapability {
		targetAgents, err := resource.AgentsForConfig(cmao, agents, pr, mcoUID)
		if err != nil {
			r.Log.Error(err, "failed to resolve agents for PrometheusRule", "name", pr.Name)
		} else {
			updated, patchErr := UpdatePrometheusRuleStatus(ctx, r.Client, pr, res, targetAgents, group)
			if patchErr != nil {
				if apierrors.IsNotFound(patchErr) || apierrors.IsInvalid(patchErr) {
					r.CapabilityChecker.Invalidate(crdName)
				}
				return fmt.Errorf("failed to patch PrometheusRule status: %w", patchErr)
			}
			if !updated {
				metrics.ConfigValidationStatusWritesSkippedTotal.WithLabelValues(key.Group, key.Resource, "no_change").Inc()
			}
		}
	} else {
		metrics.ConfigValidationStatusWritesSkippedTotal.WithLabelValues(key.Group, key.Resource, "unsupported_crd").Inc()
	}

	return r.updateMatchingMCAOs(ctx, types.NamespacedName{Namespace: pr.Namespace, Name: pr.Name}, prometheusv1.PrometheusRuleName, mcaoList)
}

func (r *MetricsValidationReconciler) updateMatchingMCAOs(
	ctx context.Context,
	target types.NamespacedName,
	resourceName string,
	mcaoList []addonv1beta1.ManagedClusterAddOn,
) error {
	matching := FindMCAOsReferencingConfig(mcaoList, target, resourceName)
	states := r.snapshotConfigStates()

	for _, mcao := range matching {
		cond, _ := EvaluateMCAOCondition(mcao, states)
		if _, err := UpdateMCAORollup(ctx, r.Client, mcao, cond); err != nil {
			r.Log.Error(err, "failed to update MCAO rollup condition", "mcaoNamespace", mcao.Namespace, "mcaoName", mcao.Name)
		}
	}
	return nil
}

func (r *MetricsValidationReconciler) cleanupDeletedResource(
	ctx context.Context,
	nn types.NamespacedName,
	mcaoList []addonv1beta1.ManagedClusterAddOn,
) {
	r.mu.Lock()
	for k := range r.configStates {
		if k.Namespace == nn.Namespace && k.Name == nn.Name {
			delete(r.configStates, k)
		}
	}
	r.mu.Unlock()
	r.updateGauges()

	states := r.snapshotConfigStates()
	for i := range mcaoList {
		mcao := &mcaoList[i]
		cond, _ := EvaluateMCAOCondition(mcao, states)
		if _, err := UpdateMCAORollup(ctx, r.Client, mcao, cond); err != nil {
			r.Log.Error(err, "failed to update MCAO rollup condition after resource deletion", "mcaoNamespace", mcao.Namespace, "mcaoName", mcao.Name)
		}
	}
}

func (r *MetricsValidationReconciler) recordConfigState(key ConfigKey, res validation.Result) {
	r.mu.Lock()
	r.configStates[key] = ConfigValidationState{
		Key:    key,
		Result: res,
	}
	r.mu.Unlock()
	r.updateGauges()
}

func (r *MetricsValidationReconciler) snapshotConfigStates() map[ConfigKey]ConfigValidationState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	snapshot := make(map[ConfigKey]ConfigValidationState, len(r.configStates))
	for k, v := range r.configStates {
		snapshot[k] = v
	}
	return snapshot
}

func (r *MetricsValidationReconciler) updateGauges() {
	r.mu.RLock()
	counts := make(map[struct{ group, resource, result string }]int)
	for _, state := range r.configStates {
		resStr := "valid"
		if !state.Result.Valid() {
			resStr = "invalid"
		}
		counts[struct{ group, resource, result string }{state.Key.Group, state.Key.Resource, resStr}]++
	}
	r.mu.RUnlock()

	for k, count := range counts {
		metrics.ConfigValidationResources.WithLabelValues(k.group, k.resource, k.result).Set(float64(count))
	}
}
