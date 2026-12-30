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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// VMManagerConfigName is the name of the only VMManagerConfig the controller reads.
const VMManagerConfigName = "default"

// ConditionReady is True when the controller accepted the settings.
const ConditionReady = "Ready"

// Duration is a Go duration made of hours, minutes and seconds, for example 90m or 1h30m.
//
// It is a string, not a metav1.Duration: one value that does not parse would otherwise fail the decoding of
// the whole list, and the controller could not report it in the status.
//
// +kubebuilder:validation:Pattern=`^([0-9]+(h|m|s))+$`
// +kubebuilder:validation:MaxLength=32
type Duration string

// IdleAction is what happens to an idle VM.
// +kubebuilder:validation:Enum=Stop;Delete
type IdleAction string

const (
	IdleActionStop   IdleAction = "Stop"
	IdleActionDelete IdleAction = "Delete"
)

// ConfigPhase summarizes the state of the module for people. Programs read the conditions.
// +kubebuilder:validation:Enum=Ready;Degraded
type ConfigPhase string

const (
	ConfigPhaseReady    ConfigPhase = "Ready"
	ConfigPhaseDegraded ConfigPhase = "Degraded"
)

// Limits bound what the module runs at the same time.
type Limits struct {
	// MaxVMs is the highest number of VMInstances that hold a VM, in any state.
	// +kubebuilder:validation:Minimum=1
	MaxVMs int32 `json:"maxVMs"`

	// MaxConcurrentImageBuilds is the highest number of VMImage builds that run at the same time.
	// +kubebuilder:validation:Minimum=1
	MaxConcurrentImageBuilds int32 `json:"maxConcurrentImageBuilds"`

	// MaxConcurrentCommands is the highest number of VMCommands that run at the same time.
	// +kubebuilder:validation:Minimum=1
	MaxConcurrentCommands int32 `json:"maxConcurrentCommands"`
}

// Defaults apply when a VMInstance or VMCommand leaves the field out.
// +kubebuilder:validation:XValidation:rule="duration(self.maxRunDuration) <= duration(self.maxLifetime)",message="maxRunDuration must not exceed maxLifetime"
type Defaults struct {
	// MaxLifetime is the time after which a VM is deleted. From 5m to 72h.
	// +kubebuilder:validation:XValidation:rule="duration(self) >= duration('5m') && duration(self) <= duration('72h')",message="must be from 5m to 72h"
	MaxLifetime Duration `json:"maxLifetime"`

	// MaxRunDuration is the time after which a running VM is stopped. From 5m to 24h.
	// +kubebuilder:validation:XValidation:rule="duration(self) >= duration('5m') && duration(self) <= duration('24h')",message="must be from 5m to 24h"
	MaxRunDuration Duration `json:"maxRunDuration"`

	// IdleTimeout is the time without a command or heartbeat after which IdleAction applies. 0s turns the rule off.
	// +kubebuilder:validation:XValidation:rule="duration(self) >= duration('0s')",message="must be 0s or longer"
	IdleTimeout Duration `json:"idleTimeout"`

	// IdleAction is what happens to an idle VM.
	IdleAction IdleAction `json:"idleAction"`

	// CommandTimeout is the time after which a command is ended.
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="must be longer than 0s"
	CommandTimeout Duration `json:"commandTimeout"`
}

// GarbageCollection controls the search for VMs and disks that no VMInstance owns.
type GarbageCollection struct {
	// Interval is the time between two searches.
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="must be longer than 0s"
	Interval Duration `json:"interval"`

	// OrphanGrace is the age an orphan must reach before it is deleted.
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="must be longer than 0s"
	OrphanGrace Duration `json:"orphanGrace"`
}

// VMManagerConfigSpec holds the settings of the module.
type VMManagerConfigSpec struct {
	Limits            Limits            `json:"limits"`
	Defaults          Defaults          `json:"defaults"`
	GarbageCollection GarbageCollection `json:"garbageCollection"`
}

// VMManagerConfigStatus is written by the controller.
type VMManagerConfigStatus struct {
	// Phase summarizes the state of the module.
	// +optional
	Phase ConfigPhase `json:"phase,omitempty"`

	// ObservedGeneration is the generation of the spec that this status describes.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Conditions carry the reason and message behind the phase.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// VMManagerConfig holds the settings of the VM Manager module. The controller reads the object named
// "default" and ignores every other one.
//
// The CRD outlives the Argo CD Application that installs it. Deleting a CRD deletes all its objects.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:metadata:annotations="argocd.argoproj.io/sync-wave=-2"
// +kubebuilder:metadata:annotations="argocd.argoproj.io/sync-options=Prune=false,Delete=false,ServerSideApply=true"
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Max VMs",type=integer,JSONPath=`.spec.limits.maxVMs`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type VMManagerConfig struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   VMManagerConfigSpec   `json:"spec"`
	Status VMManagerConfigStatus `json:"status,omitempty"`
}

// VMManagerConfigList is a list of VMManagerConfig.
// +kubebuilder:object:root=true
type VMManagerConfigList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []VMManagerConfig `json:"items"`
}

func init() {
	SchemeBuilder.Register(&VMManagerConfig{}, &VMManagerConfigList{})
}
