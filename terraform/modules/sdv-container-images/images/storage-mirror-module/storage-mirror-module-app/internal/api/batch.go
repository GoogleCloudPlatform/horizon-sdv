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

package api

import (
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/controller"
)

// States of a batch and results of its mirrors.
const (
	batchRunning   = "running"
	batchSucceeded = "succeeded"
	batchFailed    = "failed"
)

// BatchAnswer is the answer to a batch sync. Results has the details; Items has the names and request ids only. BatchID is
// absent when no mirror could record the batch.
type BatchAnswer struct {
	BatchID string       `json:"batchId,omitempty"`
	Items   []BatchItem  `json:"items"`
	Results []SyncResult `json:"results"`
}

// BatchItem is one mirror of a batch sync; it has no request id when its sync was refused.
type BatchItem struct {
	Name      string `json:"name"`
	RequestID string `json:"requestId,omitempty"`
}

// BatchView is the state of one batch sync, computed from the mirrors.
type BatchView struct {
	BatchID     string         `json:"batchId"`
	RequestedAt string         `json:"requestedAt"`
	Aggregate   BatchAggregate `json:"aggregate"`
	Mirrors     []BatchMirror  `json:"mirrors"`
}

// BatchAggregate counts the mirrors of a batch. Total is Running + Succeeded + Failed. State is running while a mirror
// waits or runs, then failed if one failed, else succeeded.
type BatchAggregate struct {
	State     string `json:"state"`
	Total     int    `json:"total"`
	Running   int    `json:"running"`
	Succeeded int    `json:"succeeded"`
	Failed    int    `json:"failed"`
	// Missing is the part of Failed without an entry in Mirrors: unknown names, mirrors that were deleted since and
	// requests that could not be recorded.
	Missing int `json:"missing"`
}

// BatchMirror is one mirror of a batch. Result is empty while the mirror waits or runs.
type BatchMirror struct {
	Name      string `json:"name"`
	RequestID string `json:"requestId,omitempty"`
	RunID     string `json:"runId,omitempty"`
	Phase     string `json:"phase"`
	Result    string `json:"result,omitempty"`
	Message   string `json:"message,omitempty"`
}

func (s *Server) batchSync(w http.ResponseWriter, r *http.Request) {
	var req struct {
		All     bool      `json:"all"`
		Mirrors []string  `json:"mirrors"`
		Kinds   *[]string `json:"kinds"`
		SyncOptions
	}
	opts, ok := decodeSync(w, r, &req, &req.SyncOptions)
	if !ok {
		return
	}
	var kinds []string
	if req.Kinds != nil {
		for _, k := range *req.Kinds {
			kinds = append(kinds, strings.ToLower(k))
		}
		if err := controller.ValidateKinds(kinds); err != nil {
			writeErr(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if !req.All {
			writeErr(w, http.StatusUnprocessableEntity, "kinds: only together with all")
			return
		}
	}
	if s.volumeRefused(w, r, "") {
		return
	}
	var names []string
	if req.All {
		var list smv1.StorageMirrorList
		if err := s.reader().List(r.Context(), &list, client.InNamespace(s.Namespace)); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		names = controller.SelectMirrors(list.Items, kinds)
	} else {
		for _, n := range req.Mirrors {
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		msg := "no mirrors selected; set all or mirrors"
		if req.All {
			msg = "no mirrors selected; there is no active mirror of these kinds"
		}
		writeErr(w, http.StatusUnprocessableEntity, msg)
		return
	}
	batch := controller.NewBatch(len(names), s.now())
	var ans BatchAnswer
	for _, n := range names {
		res, _, inBatch := s.requestBatchSync(r, n, opts, batch)
		ans.Items = append(ans.Items, BatchItem{Name: n, RequestID: res.RequestID})
		ans.Results = append(ans.Results, res)
		if inBatch {
			ans.BatchID = batch.ID
		}
	}
	writeJSON(w, http.StatusAccepted, ans)
}

// getBatch answers from the parts the mirrors keep. A batch is complete or unknown: when a mirror has dropped batches as
// old as this one, parts may be gone and the answer is 404.
func (s *Server) getBatch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("batchId")
	var list smv1.StorageMirrorList
	if err := s.live().List(r.Context(), &list, client.InNamespace(s.Namespace)); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	v, ok := batchView(id, list.Items, s.now())
	if !ok {
		writeErr(w, http.StatusNotFound, "batch not found or expired")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func batchView(id string, mirrors []smv1.StorageMirror, now time.Time) (BatchView, bool) {
	v := BatchView{BatchID: id, Mirrors: []BatchMirror{}}
	agg := &v.Aggregate
	var at time.Time
	size := 0
	for i := range mirrors {
		b, ok := controller.MemberOf(&mirrors[i], id)
		if !ok {
			continue
		}
		controller.ExpireWait(&b, now)
		at, size = b.RequestedAt.Time, max(size, int(b.Size))
		m := BatchMirror{Name: mirrors[i].Name, RequestID: b.RequestID, RunID: b.WorkflowName, Phase: b.Phase, Message: b.Message}
		switch {
		case controller.BatchOpen(b.Phase):
			agg.Running++
		case b.Phase == smv1.BatchSucceeded:
			agg.Succeeded++
			m.Result = batchSucceeded
		default:
			agg.Failed++
			m.Result = batchFailed
		}
		v.Mirrors = append(v.Mirrors, m)
	}
	if len(v.Mirrors) == 0 {
		return v, false
	}
	agg.Total = max(size, len(v.Mirrors))
	agg.Missing = agg.Total - len(v.Mirrors)
	if agg.Missing > 0 {
		for i := range mirrors {
			if d := mirrors[i].Status.BatchesDroppedUntil; d != nil && !d.Time.Before(at) {
				return v, false
			}
		}
	}
	agg.Failed += agg.Missing
	switch {
	case agg.Running > 0:
		agg.State = batchRunning
	case agg.Failed > 0:
		agg.State = batchFailed
	default:
		agg.State = batchSucceeded
	}
	v.RequestedAt = at.UTC().Format(time.RFC3339)
	sort.Slice(v.Mirrors, func(i, j int) bool { return v.Mirrors[i].Name < v.Mirrors[j].Name })
	return v, true
}
