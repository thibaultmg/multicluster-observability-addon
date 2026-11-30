// Copyright (c) Red Hat, Inc.
// Copyright Contributors to the Open Cluster Management project
// Licensed under the Apache License 2.0

package metricsvalidation

import (
	"context"
	"sync"
	"time"

	"github.com/go-logr/logr"
	crdClientSet "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	ScrapeConfigCRDName     = "scrapeconfigs.monitoring.rhobs"
	PrometheusRuleRhobsCRD  = "prometheusrules.monitoring.rhobs"
	PrometheusRuleCoreOSCRD = "prometheusrules.monitoring.coreos.com"
)

// CapabilityChecker probes whether a CRD supports status.bindings.
type CapabilityChecker interface {
	HasBindingsStatus(ctx context.Context, crdName string) bool
	Invalidate(crdName string)
}

type crdCapabilityCacheEntry struct {
	supported bool
	checkedAt time.Time
}

// CRDCapabilityChecker implements CapabilityChecker with caching and TTL.
type CRDCapabilityChecker struct {
	client crdClientSet.Interface
	logger logr.Logger
	cache  map[string]crdCapabilityCacheEntry
	mu     sync.RWMutex
	ttl    time.Duration
}

func NewCRDCapabilityChecker(client crdClientSet.Interface, logger logr.Logger, ttl time.Duration) *CRDCapabilityChecker {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &CRDCapabilityChecker{
		client: client,
		logger: logger.WithName("crd-capability"),
		cache:  make(map[string]crdCapabilityCacheEntry),
		ttl:    ttl,
	}
}

func (c *CRDCapabilityChecker) Invalidate(crdName string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.cache, crdName)
}

func (c *CRDCapabilityChecker) HasBindingsStatus(ctx context.Context, crdName string) bool {
	if c == nil || c.client == nil {
		return false
	}

	c.mu.RLock()
	entry, ok := c.cache[crdName]
	c.mu.RUnlock()

	if ok && time.Since(entry.checkedAt) < c.ttl {
		return entry.supported
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if entry, ok := c.cache[crdName]; ok && time.Since(entry.checkedAt) < c.ttl {
		return entry.supported
	}

	supported := c.probeCRD(ctx, crdName)
	c.cache[crdName] = crdCapabilityCacheEntry{
		supported: supported,
		checkedAt: time.Now(),
	}
	return supported
}

func (c *CRDCapabilityChecker) probeCRD(ctx context.Context, crdName string) bool {
	crd, err := c.client.ApiextensionsV1().CustomResourceDefinitions().Get(ctx, crdName, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			c.logger.V(1).Info("failed to probe CRD capability", "crd", crdName, "error", err)
		}
		return false
	}

	for _, v := range crd.Spec.Versions {
		if !v.Served {
			continue
		}
		if v.Subresources == nil || v.Subresources.Status == nil {
			continue
		}
		if v.Schema == nil || v.Schema.OpenAPIV3Schema == nil {
			continue
		}
		statusProp, ok := v.Schema.OpenAPIV3Schema.Properties["status"]
		if !ok {
			continue
		}
		if _, ok := statusProp.Properties["bindings"]; ok {
			return true
		}
	}
	return false
}
