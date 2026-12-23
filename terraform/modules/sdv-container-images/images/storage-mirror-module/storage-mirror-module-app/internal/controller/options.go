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

	"sigs.k8s.io/controller-runtime/pkg/client"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/dispatch"
)

// The options of a request (gc, syncTimeout) are annotations written in the same patch as its id. They name the request
// they belong to, so no other request can use them, and they are removed once that request needs them no more.
const (
	// AnnotationSyncOptionsFor is the request id the two options below belong to.
	AnnotationSyncOptionsFor = "storagemirror.horizon-sdv.io/sync-options-for"
	AnnotationSyncGC         = "storagemirror.horizon-sdv.io/sync-gc"
	AnnotationSyncTimeout    = "storagemirror.horizon-sdv.io/sync-timeout"
)

// OptionAnnotations returns the option annotations of a request. An empty value means the annotation must not exist;
// without options that is all of them.
func OptionAnnotations(id string, o dispatch.RunOptions) map[string]string {
	if o == (dispatch.RunOptions{}) {
		id = ""
	}
	return map[string]string{AnnotationSyncOptionsFor: id, AnnotationSyncGC: o.GC, AnnotationSyncTimeout: o.SyncTimeout}
}

// runOptions returns the options stored for request id.
func runOptions(m *smv1.StorageMirror, id string) dispatch.RunOptions {
	if id == "" || m.Annotations[AnnotationSyncOptionsFor] != id {
		return dispatch.RunOptions{}
	}
	return dispatch.RunOptions{GC: m.Annotations[AnnotationSyncGC], SyncTimeout: m.Annotations[AnnotationSyncTimeout]}
}

// dropOptions removes the options and the batch of a request that has its run or was closed. They stay while the request
// is pending (serveRequest marks every open request pending or closes it), and while the mirror still needs its create
// run: one that was refused as invalid starts after the config or the mirror is corrected. st must be the saved status,
// which has the batch by now.
func (r *MirrorReconciler) dropOptions(ctx context.Context, m *smv1.StorageMirror, runs []Run, st *smv1.StorageMirrorStatus) error {
	none := OptionAnnotations("", dispatch.RunOptions{})
	none[AnnotationSyncBatch] = ""
	stored := false
	for k := range none {
		_, ok := m.Annotations[k]
		stored = stored || ok
	}
	if !stored {
		return nil
	}
	id := m.Annotations[AnnotationSyncRequestID]
	_, inBatch := noteFor(m, id)
	mine := id != "" && (inBatch || m.Annotations[AnnotationSyncOptionsFor] == id)
	if mine && (st.PendingRequestID == id || needsCreate(m, runs, st)) {
		return nil
	}
	return client.IgnoreNotFound(annotate(ctx, r.Client, m, none))
}
