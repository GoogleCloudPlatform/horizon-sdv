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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/dispatch"
)

// A batch has no object of its own: every mirror keeps its part in status.batches. For a new request the part is first
// written as an annotation in the patch that records the request, and copied to the status from there. The reconciler
// changes a part in the same status write that starts, ends or closes the request it follows.

const (
	// AnnotationSyncBatch is the batch of the pending request and the id of that request (JSON, batchNote).
	AnnotationSyncBatch = "storagemirror.horizon-sdv.io/sync-batch"

	// maxBatches bounds status.batches of a mirror. Finished batches make room first.
	maxBatches = 100

	// batchStartLimit is how long a batch waits for a mirror without a Workflow. A scheduled batch counts from its tick,
	// which may be an hour old after a restart.
	batchStartLimit = 2 * time.Hour
)

// Batch identifies one batch sync. The zero value is no batch.
type Batch struct {
	ID string
	// Size is the number of mirrors the batch was requested for.
	Size int
	At   time.Time
}

// NewBatch returns a batch with a random id.
func NewBatch(size int, now time.Time) Batch {
	return Batch{ID: dispatch.NewRequestID(), Size: size, At: now}
}

// scheduledBatchID is the same for every attempt to serve a tick, so a repeated tick finds its batch.
func scheduledBatchID(tick time.Time) string {
	sum := sha256.Sum256([]byte("scheduleAll " + tick.UTC().Format(time.RFC3339)))
	return hex.EncodeToString(sum[:12])
}

type batchNote struct {
	For  string      `json:"for"`
	ID   string      `json:"id"`
	Size int32       `json:"size"`
	At   metav1.Time `json:"at"`
}

// batchAnnotation is empty without a batch, which removes the annotation of an earlier request.
func batchAnnotation(requestID string, b Batch) string {
	if b.ID == "" {
		return ""
	}
	v, _ := json.Marshal(batchNote{For: requestID, ID: b.ID, Size: int32(b.Size), At: metav1.NewTime(b.At)})
	return string(v)
}

// noteFor returns the batch note of the request, if the mirror carries one.
func noteFor(m *smv1.StorageMirror, requestID string) (batchNote, bool) {
	var n batchNote
	v := m.Annotations[AnnotationSyncBatch]
	if v == "" || json.Unmarshal([]byte(v), &n) != nil || requestID == "" || n.For != requestID || n.ID == "" {
		return batchNote{}, false
	}
	return n, true
}

func newMember(b Batch, phase, message string) smv1.BatchMember {
	return smv1.BatchMember{BatchID: b.ID, RequestedAt: metav1.NewTime(b.At).Rfc3339Copy(), Size: int32(b.Size), Phase: phase, Message: message}
}

func findMember(st *smv1.StorageMirrorStatus, batchID string) *smv1.BatchMember {
	for i := range st.Batches {
		if batchID != "" && st.Batches[i].BatchID == batchID {
			return &st.Batches[i]
		}
	}
	return nil
}

// MemberOf returns the part of the mirror in a batch, also right after the request, when only the annotation has it.
func MemberOf(m *smv1.StorageMirror, batchID string) (smv1.BatchMember, bool) {
	st := m.Status.DeepCopy()
	adoptBatch(m, st)
	if b := findMember(st, batchID); b != nil {
		return *b, true
	}
	return smv1.BatchMember{}, false
}

// BatchOpen reports a batch phase that will still change.
func BatchOpen(phase string) bool { return phase == smv1.BatchPending || phase == smv1.BatchRunning }

// ExpireWait ends the wait of a batch for a mirror that got no Workflow in time, so that a batch cannot stay open for ever
// (the events webhook is down, or the controller has no config). It is applied when a batch is read: the request itself
// stays pending, and a run that starts later decides again.
func ExpireWait(b *smv1.BatchMember, now time.Time) {
	if b.Phase != smv1.BatchPending || b.WorkflowName != "" || now.Sub(b.RequestedAt.Time) <= batchStartLimit {
		return
	}
	why := fmt.Sprintf("no run was started within %s", batchStartLimit)
	if b.Message != "" {
		why += "; " + b.Message
	}
	b.Phase, b.Message = smv1.BatchNotRun, why
}

func addMember(st *smv1.StorageMirrorStatus, b smv1.BatchMember) {
	if findMember(st, b.BatchID) != nil {
		return
	}
	st.Batches = append([]smv1.BatchMember{b}, st.Batches...)
	for len(st.Batches) > maxBatches {
		drop := len(st.Batches) - 1
		for i := drop; i > 0; i-- {
			if !BatchOpen(st.Batches[i].Phase) {
				drop = i
				break
			}
		}
		if at := st.Batches[drop].RequestedAt; st.BatchesDroppedUntil == nil || st.BatchesDroppedUntil.Before(&at) {
			st.BatchesDroppedUntil = &at
		}
		st.Batches = slices.Delete(st.Batches, drop, drop+1)
	}
}

// adoptBatch copies the batch of the current request from its annotation to the status.
func adoptBatch(m *smv1.StorageMirror, st *smv1.StorageMirrorStatus) {
	id := m.Annotations[AnnotationSyncRequestID]
	n, ok := noteFor(m, id)
	if !ok || st.BatchesDroppedUntil != nil && !st.BatchesDroppedUntil.Before(&n.At) {
		return
	}
	b := newMember(Batch{ID: n.ID, Size: int(n.Size), At: n.At.Time}, smv1.BatchPending, "")
	b.RequestID = id
	addMember(st, b)
}

// settleBatches brings the batches of the mirror in step with its runs. A batch that follows neither a run nor a request
// that can still get one is closed as NotRun; if its run shows up after all, the run decides again.
func settleBatches(m *smv1.StorageMirror, runs []Run, st *smv1.StorageMirrorStatus, now time.Time) {
	cur := *m
	cur.Status = *st
	waits := func(id string) bool {
		return id != "" && (PendingRequest(&cur) == id || waitsForDispatch(&cur, id) ||
			st.Dispatch != nil && st.Dispatch.RequestID == id && awaitsRun(m, st, now))
	}
	for i := range st.Batches {
		b := &st.Batches[i]
		switch {
		case b.Phase == smv1.BatchSucceeded || b.Phase == smv1.BatchFailed || b.Phase == smv1.BatchError:
		case followRun(b, runs, st):
		case !BatchOpen(b.Phase):
		case waits(b.RequestID):
			b.Phase, b.WorkflowName, b.Message = smv1.BatchPending, "", ""
			if d := st.Dispatch; d != nil && d.RequestID == b.RequestID && d.State == smv1.DispatchFailed {
				b.Message = "the run could not be started yet; the controller tries again"
			}
		default:
			b.Phase, b.Message = smv1.BatchNotRun, "the run disappeared before its result was recorded"
		}
	}
}

// followRun takes the phase of the run of b: the Workflow, or the history if the Workflow is gone already. The run seen
// before wins over another one with the same request id.
func followRun(b *smv1.BatchMember, runs []Run, st *smv1.StorageMirrorStatus) bool {
	var found *smv1.RunStatus
	look := func(r smv1.RunStatus) {
		switch {
		case found != nil && found.WorkflowName == b.WorkflowName && r.WorkflowName != b.WorkflowName:
		case b.WorkflowName != "" && b.WorkflowName == r.WorkflowName, b.RequestID != "" && b.RequestID == r.RequestID:
			found = &r
		}
	}
	for _, h := range st.History {
		look(h)
	}
	if st.LastRun != nil {
		look(*st.LastRun)
	}
	if st.CurrentRun != nil {
		look(*st.CurrentRun)
	}
	for _, run := range runs {
		look(runStatus(run))
	}
	if found == nil {
		return false
	}
	b.WorkflowName, b.Phase, b.Message = found.WorkflowName, found.Phase, ""
	switch b.Phase {
	case smv1.BatchPending, smv1.BatchRunning, smv1.BatchSucceeded:
	case smv1.BatchError:
		b.Message = truncate(found.Message, 256)
	default:
		b.Phase, b.Message = smv1.BatchFailed, truncate(found.Message, 256)
	}
	return true
}

// closeBatches ends the batches that follow a request which gets no run.
func closeBatches(st *smv1.StorageMirrorStatus, requestID, message string) {
	for i := range st.Batches {
		if b := &st.Batches[i]; requestID != "" && b.RequestID == requestID && BatchOpen(b.Phase) {
			b.Phase, b.Message = smv1.BatchNotRun, truncate(message, 256)
		}
	}
}

// moveBatches lets the batches of a folded request follow the run or request it joined.
func moveBatches(st *smv1.StorageMirrorStatus, requestID string) {
	to, run := st.PendingRequestID, ""
	switch {
	case st.CurrentRun != nil:
		to, run = st.CurrentRun.RequestID, st.CurrentRun.WorkflowName
	case st.Dispatch != nil:
		to = st.Dispatch.RequestID
	}
	for i := range st.Batches {
		if b := &st.Batches[i]; requestID != "" && b.RequestID == requestID && BatchOpen(b.Phase) {
			b.RequestID, b.WorkflowName = to, run
			if st.CurrentRun != nil {
				b.Phase = st.CurrentRun.Phase
			}
		}
	}
}

// recordMember adds the mirror to a batch that does not start a run on it. The write is bound to the version that was
// read, so the run or request it follows was still open.
func recordMember(ctx context.Context, c client.Client, m *smv1.StorageMirror, b smv1.BatchMember) error {
	old := m.DeepCopy()
	if BatchOpen(b.Phase) {
		followRun(&b, nil, &m.Status)
	}
	addMember(&m.Status, b)
	return c.Status().Patch(ctx, m, client.MergeFromWithOptions(old, client.MergeFromWithOptimisticLock{}))
}

// SelectMirrors names the mirrors a sync of all mirrors covers, sorted: not suspended, not being deleted and of one of the
// kinds (repo, git; none given: every kind).
func SelectMirrors(mirrors []smv1.StorageMirror, kinds []string) []string {
	var names []string
	for i := range mirrors {
		m := &mirrors[i]
		if m.Spec.Suspend || !m.DeletionTimestamp.IsZero() || len(kinds) > 0 && !slices.Contains(kinds, strings.ToLower(m.Spec.Kind)) {
			continue
		}
		names = append(names, m.Name)
	}
	slices.Sort(names)
	return names
}

// ValidateKinds checks a kinds filter that was given.
func ValidateKinds(kinds []string) error {
	for _, k := range kinds {
		if k != "repo" && k != "git" {
			return fmt.Errorf("kinds: must be repo or git")
		}
	}
	if len(kinds) == 0 {
		return fmt.Errorf("kinds: must name repo or git")
	}
	return nil
}
