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
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/dispatch"
)

var quick = dispatch.RunOptions{GC: smv1.GCNone, SyncTimeout: "45m0s"}

// optionsConfig has a gc default and optionsMirror a timeout of its own, so an override differs from both.
func optionsConfig() *smv1.StorageMirrorConfig {
	cfg := config()
	cfg.Spec.Retention.GC = smv1.GCAggressive
	return cfg
}

func optionsMirror() *smv1.StorageMirror {
	m := mirror()
	m.Spec.SyncTimeout = "10h"
	return m
}

// wantRuns compares gc/syncTimeout of every dispatch so far.
func (k *tracker) wantRuns(want ...string) {
	k.t.Helper()
	got := []string{}
	for _, r := range k.d.reqs {
		got = append(got, r.Params["gc"]+"/"+r.Params["syncTimeout"])
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		k.t.Fatalf("dispatched %v, want %v", got, want)
	}
}

// wantStored checks whether the mirror still carries option annotations.
func (k *tracker) wantStored(want bool) {
	k.t.Helper()
	a := k.mirror().Annotations
	for _, key := range []string{AnnotationSyncOptionsFor, AnnotationSyncGC, AnnotationSyncTimeout} {
		if _, ok := a[key]; ok != want {
			k.t.Fatalf("%s stored: %v, want %v (%v)", key, ok, want, a)
		}
	}
}

func (k *tracker) edit(change func(*smv1.StorageMirror)) {
	k.t.Helper()
	m := k.mirror()
	if m.Annotations == nil {
		m.Annotations = map[string]string{}
	}
	change(&m)
	if err := k.c.Update(context.Background(), &m); err != nil {
		k.t.Fatal(err)
	}
}

const (
	defaults   = "Aggressive/10h"
	overridden = "None/45m0s"
)

func TestOptionsApplyToOneRequest(t *testing.T) {
	k := newTracker(t, interceptor.Funcs{}, optionsConfig(), optionsMirror(), created())
	k.step(0)
	k.opts = quick
	id := k.request().RequestID
	k.wantStored(true)
	k.d.hook = func(dispatch.Request) error { return errors.New("down") }
	k.step(0)
	k.restart()
	k.step(dispatchBackoffMin)
	k.wantStored(true)
	k.d.hook = nil
	k.restart()
	k.step(2 * dispatchBackoffMin)
	k.wantIDs(id, id, id)
	k.wantRuns(overridden, overridden, overridden)
	k.run("sync-1", dispatch.TemplateSync, id, "Running")
	k.step(time.Second)
	k.wantStored(false)
	if err := k.c.Delete(context.Background(), workflow("sync-1", "", "", "", "", k.now)); err != nil {
		t.Fatal(err)
	}
	k.run("sync-1b", dispatch.TemplateSync, id, "Succeeded")
	k.step(time.Second)

	k.opts = dispatch.RunOptions{}
	k.request()
	k.step(time.Second)
	k.wantRuns(overridden, overridden, overridden, defaults)
}

func TestOptionsSurviveACrashDuringTheDispatch(t *testing.T) {
	dead := false
	k := newTracker(t, interceptor.Funcs{SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
		if dead {
			return errors.New("process died")
		}
		return c.SubResource(sub).Update(ctx, obj, opts...)
	}}, optionsConfig(), optionsMirror(), created())
	k.step(0)
	k.opts = quick
	k.request()
	k.d.hook = func(dispatch.Request) error { dead = true; return nil }
	if _, err := k.reconcile(); err == nil {
		t.Fatal("the outcome was saved")
	}
	dead, k.d.hook = false, nil
	k.restart()
	k.step(time.Minute)
	k.wantStored(true)
	k.step(pendingRequestTTL)
	k.wantRuns(overridden, overridden)
}

func TestCreateOptionsApplyToTheFirstRunOnly(t *testing.T) {
	m := optionsMirror()
	m.Annotations[AnnotationSyncRequestID] = "req-create"
	for key, v := range OptionAnnotations("req-create", quick) {
		m.Annotations[key] = v
	}
	k := newTracker(t, interceptor.Funcs{}, optionsConfig(), m)
	k.step(0)
	// The event was lost: the create run is sent again after 2 minutes, with its options.
	k.step(pendingRequestTTL + time.Second)
	k.wantIDs("req-create", "req-create")
	k.wantRuns(overridden, overridden)
	k.run("create-1", dispatch.TemplateCreate, "req-create", "Succeeded")
	k.step(time.Second)
	k.wantStored(false)
	k.request()
	k.step(time.Second)
	k.wantRuns(overridden, overridden, defaults)
}

// TestCreateOptionsWaitForAValidConfig: a create run refused for a missing default starts once the config has it, and is
// then still the first run.
func TestCreateOptionsWaitForAValidConfig(t *testing.T) {
	m := optionsMirror()
	m.Spec.Repo = nil
	m.Annotations[AnnotationSyncRequestID] = "req-create"
	for key, v := range OptionAnnotations("req-create", quick) {
		m.Annotations[key] = v
	}
	cfg := optionsConfig()
	url := cfg.Spec.Defaults.Repo.ManifestURL
	cfg.Spec.Defaults.Repo.ManifestURL = ""
	k := newTracker(t, interceptor.Funcs{}, cfg, m)
	if got, _ := k.step(0); reason(got) != reasonInvalidSpec || got.Status.PendingRequestID != "" {
		t.Fatalf("status %+v", got.Status)
	}
	k.wantStored(true)
	var cur smv1.StorageMirrorConfig
	if err := k.c.Get(context.Background(), client.ObjectKeyFromObject(cfg), &cur); err != nil {
		t.Fatal(err)
	}
	cur.Spec.Defaults.Repo.ManifestURL = url
	if err := k.c.Update(context.Background(), &cur); err != nil {
		t.Fatal(err)
	}
	k.step(time.Minute)
	k.wantRuns(overridden)
}

func TestOptionsAreDroppedWithTheirRequest(t *testing.T) {
	down := func(dispatch.Request) error { return errors.New("down") }
	for name, tc := range map[string]struct {
		end    func(k *tracker)
		reason string
	}{
		"folded": {func(k *tracker) { k.run("other-1", dispatch.TemplateSync, "other", "Running") }, "Folded"},
		"suspended": {func(k *tracker) {
			k.edit(func(m *smv1.StorageMirror) { m.Spec.Suspend = true })
		}, "Suspended"},
		"withdrawn": {func(k *tracker) {
			k.edit(func(m *smv1.StorageMirror) { delete(m.Annotations, smv1.AnnotationSyncRequestedAt) })
		}, "Folded"},
		"deleted": {func(k *tracker) {
			k.edit(func(m *smv1.StorageMirror) { m.Spec.DeletionPolicy = smv1.DeletionPolicyDelete })
			m := k.mirror()
			if err := k.c.Delete(context.Background(), &m); err != nil {
				k.t.Fatal(err)
			}
		}, "DispatchFailed"},
	} {
		t.Run(name, func(t *testing.T) {
			k := newTracker(t, interceptor.Funcs{}, optionsConfig(), optionsMirror(), created())
			k.step(0)
			k.opts = quick
			k.request()
			k.d.hook = down
			k.step(0)
			k.wantStored(true)
			tc.end(k)
			m, _ := k.step(time.Second)
			k.wantStored(false)
			if reason(m) != tc.reason {
				t.Fatalf("reason %s, want %s", reason(m), tc.reason)
			}
			msg := meta.FindStatusCondition(m.Status.Conditions, conditionDispatched).Message
			if name == "folded" && !strings.Contains(msg, "; not applied: gc, syncTimeout") {
				t.Fatalf("message %q", msg)
			}
		})
	}
	t.Run("not started", func(t *testing.T) {
		k := newTracker(t, interceptor.Funcs{}, optionsConfig(), optionsMirror(), created())
		k.step(0)
		k.opts = quick
		k.request()
		k.step(0)
		k.wantStored(true)
		if m, _ := k.step(pendingRequestTTL + time.Second); reason(m) != reasonNotStarted {
			t.Fatalf("reason %s", reason(m))
		}
		k.wantStored(false)
	})
}

// TestLeftOverOptionsAreNotUsed: the options name their request, so they stay unused even when removing them failed.
func TestLeftOverOptionsAreNotUsed(t *testing.T) {
	leftOver := func(m *smv1.StorageMirror) {
		for key, v := range OptionAnnotations("old", quick) {
			m.Annotations[key] = v
		}
	}
	setup := func(t *testing.T, cfg *smv1.StorageMirrorConfig) *tracker {
		k := newTracker(t, interceptor.Funcs{}, cfg, optionsMirror(), created())
		k.step(0)
		k.edit(leftOver)
		return k
	}
	t.Run("next request", func(t *testing.T) {
		k := setup(t, optionsConfig())
		k.opts = dispatch.RunOptions{GC: smv1.GCAuto}
		k.request()
		k.step(0)
		k.wantRuns("Auto/10h")
	})
	t.Run("scheduled run", func(t *testing.T) {
		cfg := optionsConfig()
		cfg.Spec.Schedules = []smv1.ScheduleSpec{{Name: "often", Cron: "* * * * *"}}
		k := setup(t, cfg)
		s := &Scheduler{Client: k.c, Namespace: "horizon", Now: func() time.Time { return k.now }}
		k.now = k.now.Add(time.Minute)
		if err := s.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		k.wantStored(false)
		k.step(0)
		k.wantRuns(defaults)
	})
	t.Run("request by hand with an id", func(t *testing.T) {
		k := setup(t, optionsConfig())
		k.edit(func(m *smv1.StorageMirror) {
			m.Annotations[smv1.AnnotationSyncRequestedAt] = "by hand"
			m.Annotations[AnnotationSyncRequestID] = "mine"
		})
		k.step(0)
		k.wantIDs("mine")
		k.wantRuns(defaults)
		k.wantStored(false)
	})
	t.Run("request by hand without an id", func(t *testing.T) {
		k := newTracker(t, interceptor.Funcs{}, optionsConfig(), optionsMirror(), created())
		k.step(0)
		k.opts = quick
		id := k.request().RequestID
		k.d.hook = func(dispatch.Request) error { return errors.New("down") }
		k.step(0)
		k.d.hook = nil
		k.edit(func(m *smv1.StorageMirror) { m.Annotations[smv1.AnnotationSyncRequestedAt] = "by hand" })
		k.step(time.Second)
		if len(k.d.ids) != 2 || k.d.ids[1] == id {
			t.Fatalf("dispatched %v", k.d.ids)
		}
		k.wantRuns(overridden, defaults)
		k.wantStored(false)
	})
}

func TestJoinedRequestKeepsItsOptions(t *testing.T) {
	k := newTracker(t, interceptor.Funcs{}, optionsConfig(), optionsMirror(), created())
	k.step(0)
	k.opts = quick
	id := k.request().RequestID
	for _, tc := range []struct {
		opts dispatch.RunOptions
		want string
	}{
		{dispatch.RunOptions{}, "[]"},
		{quick, "[]"},
		{dispatch.RunOptions{GC: smv1.GCNone}, "[]"},
		{dispatch.RunOptions{GC: smv1.GCAggressive, SyncTimeout: "45m0s"}, "[gc]"},
		{dispatch.RunOptions{GC: smv1.GCAuto, SyncTimeout: "1h0m0s"}, "[gc syncTimeout]"},
	} {
		k.opts = tc.opts
		if ans := k.request(); ans.RequestID != id || !ans.Joined || fmt.Sprint(ans.NotApplied) != tc.want {
			t.Fatalf("%+v: %+v, want %s", tc.opts, ans, tc.want)
		}
	}
	k.step(0)
	k.wantRuns(overridden)

	k.run("sync-1", dispatch.TemplateSync, id, "Running")
	k.step(time.Second)
	k.opts = quick
	if ans := k.request(); ans.RunID != "sync-1" || fmt.Sprint(ans.NotApplied) != "[gc syncTimeout]" {
		t.Fatalf("active run: %+v", ans)
	}
	k.wantStored(false)
}
