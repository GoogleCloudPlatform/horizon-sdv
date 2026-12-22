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

package controller

import (
	"context"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/log"

	smv1 "storage-mirror-module/api/v1alpha1"
)

const (
	// eventRepeat: the same problem is reported again while it lasts, because Events expire (one hour by default).
	eventRepeat = 30 * time.Minute
	// eventMinGap: a problem whose text changes on every attempt (request ids) is not reported more often. It is longer
	// than the 6 minutes in which the Event recorder folds Events with the same reason and drops the newer text.
	eventMinGap = 10 * time.Minute
	// eventNoteLimit is below the 1024 bytes the Events API accepts.
	eventNoteLimit = 1000
)

const (
	seeEvents = " An administrator finds the cause in the events of StorageMirrorConfig default."
	// unknownCondition is the public message of a type or reason without an entry in conditionMessages.
	unknownCondition = "No description is available for this state." + seeEvents
)

// conditionMessages holds the public message of every condition of the StorageMirrorConfig, by type and reason. API
// clients see these texts, so they name no project, address or error text of Config Connector, Kubernetes or Google Cloud.
var conditionMessages = map[string]map[string]string{
	"VolumeReady": {
		"Ready":            "The volume is ready.",
		"Provisioning":     "The volume is being created. This can take several minutes.",
		"InstanceNotReady": "The Filestore instance is not ready: it is still being created or changed, or the last change failed." + seeEvents,
		"InstanceError":    "The Filestore instance could not be read, created or changed. The controller tries again." + seeEvents,
		"Destroying":       "The volume is being destroyed.",
		"Destroyed":        "The volume was destroyed. Recreate it to use mirrors again.",
	},
	conditionDestroying: {
		stepStopRuns:       "The volume is being destroyed: active runs are being stopped.",
		stepDeleteClaims:   "The volume is being destroyed: its claims are being deleted. This waits for the pods that use the volume, also those of builds.",
		stepDeleteVolumes:  "The volume is being destroyed: its PersistentVolumes are being deleted.",
		stepReleaseMirrors: "The volume is being destroyed: the mirrors and the catalog are being removed.",
		stepSetPolicy:      "The volume is being destroyed: the Filestore instance is being released for deletion.",
		stepDeleteInstance: "The volume is being destroyed: the Filestore instance is being deleted. This can take several minutes.",
	},
	conditionDestroyFailed: {
		stepStopRuns:              "The active runs could not be stopped. The controller tries again." + seeEvents,
		stepDeleteClaims:          "The claims on the volume could not be deleted. The controller tries again." + seeEvents,
		stepDeleteVolumes:         "The PersistentVolumes could not be deleted. The controller tries again." + seeEvents,
		stepReleaseMirrors:        "The mirrors or the catalog could not be removed. The controller tries again." + seeEvents,
		stepSetPolicy:             "The Filestore instance could not be released for deletion. The controller tries again." + seeEvents,
		stepDeleteInstance:        "The Filestore instance could not be deleted. The controller tries again." + seeEvents,
		reasonDestroyNotAllowed:   "The destroy is paused: mirror.volume.allowDestroy is no longer true in Git. Set it to true to finish the destroy.",
		reasonDestroyNotConfirmed: "The destroy is paused: it was not confirmed for the instance that is configured now. Nothing more is deleted until the destroy is requested again with the name of the instance.",
		RefusedInUse:              "The destroy is paused: PersistentVolumes that do not belong to the module use the instance. It goes on when they are removed." + seeEvents,
		RefusedOtherInstance:      "The destroy is paused: the FilestoreInstance stands for another instance than the configured one. Correct mirror.volume in Git." + seeEvents,
	},
	"ConsumersReady": {
		"Bound":                "The claims on the volume are in place.",
		"JenkinsClaimConflict": "A claim with the name of a module claim exists and does not belong to the module. It was left unchanged." + seeEvents,
		"Error":                "The claims on the volume could not be created or updated. The controller tries again." + seeEvents,
	},
	"ResizeAccepted": {
		"Steady":         "The Filestore instance is configured with the requested capacity.",
		"Resizing":       "The capacity is being increased.",
		"ResizeRejected": "The requested capacity was refused: the volume cannot shrink, and only certain sizes are allowed." + seeEvents,
	},
	"VolumeInitialized": {
		"CatalogReported": "The volume is initialized.",
		"Pending":         "The volume is being initialized.",
	},
	"SchedulesValid": {
		"Valid":           "The schedules are valid.",
		"InvalidSchedule": "A schedule has a cron expression or time zone that is not valid, or it never fires." + seeEvents,
	},
	conditionScheduleAll: {
		"Valid":           "The schedule for all mirrors is valid.",
		"Disabled":        "The schedule for all mirrors is switched off.",
		"InvalidSchedule": "The schedule for all mirrors is not valid, so it starts nothing." + seeEvents,
	},
}

// PublicMessage returns the fixed message of a StorageMirrorConfig condition.
func PublicMessage(conditionType, reason string) string {
	if msg, ok := conditionMessages[conditionType][reason]; ok {
		return msg
	}
	return unknownCondition
}

// PublicConditions returns the conditions with their public messages only. The status can still hold the texts of an
// earlier version or of a later one.
func PublicConditions(conditions []metav1.Condition) []metav1.Condition {
	var out []metav1.Condition
	for _, c := range conditions {
		c.Message = PublicMessage(c.Type, c.Reason)
		out = append(out, c)
	}
	return out
}

// SetConfigCondition is the only way to set a condition of the StorageMirrorConfig. Type and reason must be literals or
// constants with an entry in conditionMessages (TestEveryConditionHasAPublicMessage). Raw errors go to report.
func SetConfigCondition(st *smv1.StorageMirrorConfigStatus, conditionType string, status metav1.ConditionStatus, reason string, gen int64) {
	meta.SetStatusCondition(&st.Conditions, metav1.Condition{Type: conditionType, Status: status, Reason: reason,
		Message: PublicMessage(conditionType, reason), ObservedGeneration: gen})
}

// reportedProblem is the last report of one condition type and reason.
type reportedProblem struct {
	at     time.Time
	detail string // text of the last Event
	logged string // text of the last log line
}

// report writes the raw text behind the current reason of a condition to the log and to an Event on the config. A
// reconcile that finds the same problem again adds nothing until eventRepeat has passed.
func (r *ConfigReconciler) report(ctx context.Context, cfg *smv1.StorageMirrorConfig, st *smv1.StorageMirrorConfigStatus, conditionType, detail string) {
	c := meta.FindStatusCondition(st.Conditions, conditionType)
	if c == nil {
		return
	}
	now := r.now()
	key := conditionType + "/" + c.Reason

	r.reportMu.Lock()
	last, seen := r.reported[key]
	age := now.Sub(last.at)
	send := !seen || age >= eventRepeat || age >= eventMinGap && detail != last.detail
	write := send || detail != last.logged
	last.logged = detail
	if send {
		last.at, last.detail = now, detail
	}
	if r.reported == nil {
		r.reported = map[string]reportedProblem{}
	}
	r.reported[key] = last
	r.reportMu.Unlock()

	if write {
		log.FromContext(ctx).Info("volume problem", "condition", conditionType, "reason", c.Reason, "detail", detail)
	}
	if send && r.Recorder != nil {
		r.Recorder.Eventf(cfg, nil, corev1.EventTypeWarning, c.Reason, conditionType, "%s", strings.ToValidUTF8(truncate(detail, eventNoteLimit), ""))
	}
}
