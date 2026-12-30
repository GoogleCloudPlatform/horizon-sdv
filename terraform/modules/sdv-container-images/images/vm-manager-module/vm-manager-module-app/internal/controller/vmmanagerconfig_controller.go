// Copyright (c) 2026 Accenture, All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//         http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package controller contains the reconcilers of the VM Manager API.
package controller

import (
	"context"
	"errors"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	vmv1alpha1 "vm-manager-module/api/v1alpha1"
)

const (
	reasonSettingsAccepted = "SettingsAccepted"
	reasonInvalidSettings  = "InvalidSettings"
)

// VMManagerConfigReconciler checks the settings of the module and reports the result in the status.
type VMManagerConfigReconciler struct {
	client.Client
}

// SetupWithManager registers the reconciler.
func (r *VMManagerConfigReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).For(&vmv1alpha1.VMManagerConfig{}).Complete(r)
}

// Reconcile handles the VMManagerConfig named "default" and ignores every other one.
func (r *VMManagerConfigReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if req.Name != vmv1alpha1.VMManagerConfigName {
		return ctrl.Result{}, nil
	}
	var config vmv1alpha1.VMManagerConfig
	if err := r.Get(ctx, req.NamespacedName, &config); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !config.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	base := config.DeepCopy()
	ready := metav1.Condition{
		Type:               vmv1alpha1.ConditionReady,
		Status:             metav1.ConditionTrue,
		Reason:             reasonSettingsAccepted,
		Message:            "The settings are valid",
		ObservedGeneration: config.Generation,
	}
	config.Status.Phase = vmv1alpha1.ConfigPhaseReady
	if err := validateConfig(&config.Spec); err != nil {
		ready.Status = metav1.ConditionFalse
		ready.Reason = reasonInvalidSettings
		ready.Message = err.Error()
		config.Status.Phase = vmv1alpha1.ConfigPhaseDegraded
	}
	config.Status.ObservedGeneration = config.Generation
	meta.SetStatusCondition(&config.Status.Conditions, ready)

	if equality.Semantic.DeepEqual(base.Status, config.Status) {
		return ctrl.Result{}, nil
	}
	if err := r.Status().Patch(ctx, &config, client.MergeFrom(base)); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	log.FromContext(ctx).Info("status updated", "phase", config.Status.Phase, "generation", config.Generation, "message", ready.Message)
	return ctrl.Result{}, nil
}

const (
	minMaxLifetime    = 5 * time.Minute
	maxMaxLifetime    = 72 * time.Hour
	minMaxRunDuration = 5 * time.Minute
	maxMaxRunDuration = 24 * time.Hour
)

// validateConfig repeats the duration rules of the CRD, so that an object stored under an older CRD is reported
// as Degraded and never used. It returns every violation, not only the first.
func validateConfig(spec *vmv1alpha1.VMManagerConfigSpec) error {
	var errs []error
	parsed := make(map[string]time.Duration, 6)
	for _, f := range []struct {
		field     string
		value     vmv1alpha1.Duration
		allowZero bool
		min       time.Duration
		max       time.Duration
	}{
		{field: "defaults.maxLifetime", value: spec.Defaults.MaxLifetime, min: minMaxLifetime, max: maxMaxLifetime},
		{field: "defaults.maxRunDuration", value: spec.Defaults.MaxRunDuration, min: minMaxRunDuration, max: maxMaxRunDuration},
		{field: "defaults.idleTimeout", value: spec.Defaults.IdleTimeout, allowZero: true},
		{field: "defaults.commandTimeout", value: spec.Defaults.CommandTimeout},
		{field: "garbageCollection.interval", value: spec.GarbageCollection.Interval},
		{field: "garbageCollection.orphanGrace", value: spec.GarbageCollection.OrphanGrace},
	} {
		d, err := time.ParseDuration(string(f.value))
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("spec.%s: %q is not a duration", f.field, f.value))
		case d < 0, d == 0 && !f.allowZero:
			errs = append(errs, fmt.Errorf("spec.%s: %q must be longer than 0s", f.field, f.value))
		case f.min > 0 && (d < f.min || d > f.max):
			errs = append(errs, fmt.Errorf("spec.%s: %q must be from %s to %s", f.field, f.value, f.min, f.max))
		default:
			parsed[f.field] = d
		}
	}
	if maxLife, okLife := parsed["defaults.maxLifetime"]; okLife {
		if maxRun, okRun := parsed["defaults.maxRunDuration"]; okRun && maxRun > maxLife {
			errs = append(errs, fmt.Errorf("spec.defaults.maxRunDuration (%s) must not exceed spec.defaults.maxLifetime (%s)", maxRun, maxLife))
		}
	}
	return errors.Join(errs...)
}
