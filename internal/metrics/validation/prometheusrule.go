// Copyright (c) Red Hat, Inc.
// Copyright Contributors to the Open Cluster Management project
// Licensed under the Apache License 2.0

package validation

import (
	"errors"
	"fmt"

	prometheusv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/rulefmt"
	cooprometheusv1 "github.com/rhobs/obo-prometheus-operator/pkg/apis/monitoring/v1"
	sigYaml "sigs.k8s.io/yaml"
)

// ValidatePrometheusRuleSpec validates a prometheus-operator PrometheusRuleSpec.
func ValidatePrometheusRuleSpec(spec *prometheusv1.PrometheusRuleSpec) Result {
	if spec == nil {
		return Result{}
	}
	return validateRuleYAML(spec)
}

// ValidateCOOPrometheusRuleSpec validates a COO PrometheusRuleSpec.
func ValidateCOOPrometheusRuleSpec(spec *cooprometheusv1.PrometheusRuleSpec) Result {
	if spec == nil {
		return Result{}
	}
	return validateRuleYAML(spec)
}

func validateRuleYAML(spec any) Result {
	// Gotcha 3: Marshal with sigs.k8s.io/yaml to preserve json-to-yaml tag mapping
	b, err := sigYaml.Marshal(spec)
	if err != nil {
		return newResult([]Issue{{
			FieldPath: "spec",
			Reason:    "MalformedRuleSpec",
			Message:   err.Error(),
		}})
	}

	// Gotcha 2: rulefmt.Parse with ignoreUnknownFields=true (avoids PartialResponseStrategy false positive)
	_, errs := rulefmt.Parse(b, true, model.UTF8Validation)
	if len(errs) == 0 {
		return Result{}
	}

	var issues []Issue
	for _, err := range errs {
		var rErr *rulefmt.Error
		if errors.As(err, &rErr) {
			fieldPath := "spec.groups"
			if rErr.Group != "" {
				if rErr.Rule > 0 {
					// rErr.Rule is 1-indexed in Prometheus rulefmt
					fieldPath = fmt.Sprintf("spec.groups[%s].rules[%d]", rErr.Group, rErr.Rule-1)
				} else {
					fieldPath = fmt.Sprintf("spec.groups[%s]", rErr.Group)
				}
			}
			issues = append(issues, Issue{
				FieldPath: fieldPath,
				Reason:    "InvalidRule",
				Message:   rErr.Error(),
			})
		} else {
			// Gotcha 4: Non-*rulefmt.Error (e.g. document-level decode errors or group duplicate errors)
			issues = append(issues, Issue{
				FieldPath: "spec.groups",
				Reason:    "MalformedRuleSpec",
				Message:   err.Error(),
			})
		}
	}

	return newResult(issues)
}
