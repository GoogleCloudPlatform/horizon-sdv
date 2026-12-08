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
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"mtk-connect-module/internal/mtk"
)

func TestParseOfflineGrace(t *testing.T) {
	d, err := ParseOfflineGrace("")
	if err != nil || d != 2*time.Hour {
		t.Fatalf("default grace %s %v", d, err)
	}
	d, err = ParseOfflineGrace("30m")
	if err != nil || d != 30*time.Minute {
		t.Fatalf("parsed %s %v", d, err)
	}
	if _, err := ParseOfflineGrace("nope"); err == nil {
		t.Fatal("expected an error")
	}
}

type sweepAPI struct {
	agents  []mtk.Agent
	deleted []string
	regs    []string
}

func (s *sweepAPI) ListAgents(context.Context) ([]mtk.Agent, error) { return s.agents, nil }
func (s *sweepAPI) DeleteAgent(_ context.Context, id string) error {
	s.deleted = append(s.deleted, id)
	return nil
}
func (s *sweepAPI) DeleteRegistration(_ context.Context, name string) error {
	s.regs = append(s.regs, name)
	return nil
}

// flakyReg fails the first DeleteRegistration calls, then delegates.
type flakyReg struct {
	sweepAPI
	fail int
}

func (s *flakyReg) DeleteRegistration(ctx context.Context, name string) error {
	if s.fail > 0 {
		s.fail--
		return errors.New("temporary")
	}
	return s.sweepAPI.DeleteRegistration(ctx, name)
}

func orphanScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	listGVK := schema.GroupVersionKind{Group: TestbenchGVK.Group, Version: TestbenchGVK.Version, Kind: KindTestbench + "List"}
	s.AddKnownTypeWithName(TestbenchGVK, &unstructured.Unstructured{})
	s.AddKnownTypeWithName(listGVK, &unstructured.UnstructuredList{})
	_ = corev1.AddToScheme(s)
	return s
}

// withLifetime sets spec.maxLifetime, which is what puts a testbench under the offline rule.
func withLifetime(u *unstructured.Unstructured, lifetime string) *unstructured.Unstructured {
	_ = unstructured.SetNestedField(u.Object, lifetime, "spec", "maxLifetime")
	return u
}

// failingSweepAPI fails ListAgents when listErr is set, and DeleteAgent for the ids in failAgents.
type failingSweepAPI struct {
	sweepAPI
	listErr    error
	failAgents map[string]bool
}

func (s *failingSweepAPI) ListAgents(ctx context.Context) ([]mtk.Agent, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.sweepAPI.ListAgents(ctx)
}

func (s *failingSweepAPI) DeleteAgent(ctx context.Context, id string) error {
	if s.failAgents[id] {
		return errors.New("refused " + id)
	}
	return s.sweepAPI.DeleteAgent(ctx, id)
}

func sweepBenchExists(t *testing.T, c client.Client, name string) (*unstructured.Unstructured, bool) {
	t.Helper()
	got := &unstructured.Unstructured{}
	got.SetGroupVersionKind(TestbenchGVK)
	err := c.Get(context.Background(), client.ObjectKey{Namespace: tbNS, Name: name}, got)
	if apierrors.IsNotFound(err) {
		return nil, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return got, true
}

func orphanBench(name, registration string, ann map[string]string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(TestbenchGVK)
	u.SetNamespace(tbNS)
	u.SetName(name)
	u.SetAnnotations(ann)
	if registration != "" {
		_ = unstructured.SetNestedField(u.Object, registration, "status", "registration")
	}
	return u
}

// hzReg returns a registration shaped like registrationFor: hz- + 16 lowercase hex digits.
func hzReg(tag string) string {
	return registrationFor("test", tag, tag)
}

func TestIsHorizonRegistration(t *testing.T) {
	if !isHorizonRegistration(hzReg("ok")) {
		t.Fatal("controller-shaped registration must match")
	}
	for _, name := range []string{
		"",
		"other-vendor",
		"hz-",
		"hz-short",
		"hz-notahexxxxxxxxx",   // 16 chars, not all hex
		"hz-aaaaaaaaaaaaaaa",   // 15 hex
		"hz-aaaaaaaaaaaaaaaaa", // 17 hex
		"hz-AAAAAAAAAAAAAAAA",  // uppercase
		"HZ-aaaaaaaaaaaaaaaa",
	} {
		if isHorizonRegistration(name) {
			t.Fatalf("%q must not match", name)
		}
	}
}

func newSweeper(t *testing.T, now time.Time, grace time.Duration, objs ...client.Object) (*OrphanSweeper, client.Client) {
	t.Helper()
	c := fake.NewClientBuilder().WithScheme(orphanScheme()).WithObjects(objs...).Build()
	return &OrphanSweeper{
		Client:          c,
		Direct:          c,
		WatchNamespaces: []string{tbNS},
		Grace:           grace,
		Now:             func() time.Time { return now },
	}, c
}

func TestSweepDeletesHzAgentWithNoTestbench(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	kept, orphan := hzReg("kept"), hzReg("orphan")
	s, _ := newSweeper(t, now, 15*time.Minute, orphanBench("bench-a", kept, nil))
	api := &sweepAPI{agents: []mtk.Agent{
		{ID: "orphan", Registration: orphan, Online: false},
		{ID: "foreign", Registration: "other-vendor", Online: false},
		{ID: "loose-prefix", Registration: "hz-short", Online: false},
		{ID: "kept", Registration: kept, Online: true},
	}}
	if err := s.Sweep(context.Background(), api); err != nil {
		t.Fatal(err)
	}
	if len(api.deleted) != 1 || api.deleted[0] != "orphan" {
		t.Fatalf("deleted %#v", api.deleted)
	}
	if len(api.regs) != 1 || api.regs[0] != orphan {
		t.Fatalf("registrations %#v", api.regs)
	}
}

func TestSweepMarksOfflineThenDeletesAfterGrace(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	off := hzReg("off")
	bench := withLifetime(orphanBench("bench-a", off, nil), "12h")
	s, c := newSweeper(t, now, 15*time.Minute, bench)
	api := &sweepAPI{agents: []mtk.Agent{{ID: "a", Registration: off, Online: false}}}
	if err := s.Sweep(context.Background(), api); err != nil {
		t.Fatal(err)
	}
	if len(api.deleted) != 0 {
		t.Fatalf("deleted on first sight %#v", api.deleted)
	}
	got := &unstructured.Unstructured{}
	got.SetGroupVersionKind(TestbenchGVK)
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: tbNS, Name: "bench-a"}, got); err != nil {
		t.Fatal(err)
	}
	if got.GetAnnotations()[AnnotationOfflineSince] != now.Format(time.RFC3339) {
		t.Fatalf("annotation %q", got.GetAnnotations()[AnnotationOfflineSince])
	}

	later := now.Add(15 * time.Minute)
	s.Now = func() time.Time { return later }
	if err := s.Sweep(context.Background(), api); err != nil {
		t.Fatal(err)
	}
	err := c.Get(context.Background(), client.ObjectKey{Namespace: tbNS, Name: "bench-a"}, got)
	if !apierrors.IsNotFound(err) {
		t.Fatalf("testbench still present: %v", err)
	}
}

func TestSweepClearsOfflineWhenTheAgentReturns(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	back := hzReg("back")
	bench := orphanBench("bench-a", back, map[string]string{AnnotationOfflineSince: now.Add(-time.Hour).Format(time.RFC3339)})
	s, c := newSweeper(t, now, 15*time.Minute, bench)
	api := &sweepAPI{agents: []mtk.Agent{{ID: "a", Registration: back, Online: true}}}
	if err := s.Sweep(context.Background(), api); err != nil {
		t.Fatal(err)
	}
	got := &unstructured.Unstructured{}
	got.SetGroupVersionKind(TestbenchGVK)
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: tbNS, Name: "bench-a"}, got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got.GetAnnotations()[AnnotationOfflineSince]; ok {
		t.Fatal("offline annotation still set")
	}
	if len(api.deleted) != 0 {
		t.Fatalf("deleted %#v", api.deleted)
	}
}

func TestSweepKeepsAgentBeforeStatusIsWritten(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	bench := orphanBench("bench-a", "", nil)
	bench.SetUID("39a7ee5c-ab09-4ff1-a0f4-74dac3bd7884")
	reg := registrationFor(tbNS, bench.GetName(), string(bench.GetUID()))
	s, _ := newSweeper(t, now, 2*time.Hour, bench)
	api := &sweepAPI{agents: []mtk.Agent{{ID: "new", Registration: reg, Online: false}}}
	if err := s.Sweep(context.Background(), api); err != nil {
		t.Fatal(err)
	}
	if len(api.deleted) != 0 {
		t.Fatalf("deleted an agent whose testbench has not written status yet: %#v", api.deleted)
	}
}

func TestSweepRetriesRegistrationDeleteAfterTheAgentIsGone(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	orphan := hzReg("orphan")
	s, _ := newSweeper(t, now, 2*time.Hour)
	api := &flakyReg{
		sweepAPI: sweepAPI{agents: []mtk.Agent{{ID: "orphan", Registration: orphan, Online: false}}},
		fail:     1,
	}
	if err := s.Sweep(context.Background(), api); err == nil {
		t.Fatal("expected the registration delete to fail")
	}
	if len(api.deleted) != 1 || api.deleted[0] != "orphan" {
		t.Fatalf("agent delete %#v", api.deleted)
	}
	api.agents = nil
	if err := s.Sweep(context.Background(), api); err != nil {
		t.Fatal(err)
	}
	if len(api.regs) != 1 || api.regs[0] != orphan {
		t.Fatalf("registrations %#v", api.regs)
	}
}

func TestSweepKeepsAnOfflineTestbenchWithoutMaxLifetime(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	// Offline since yesterday, far past the grace, and no spec.maxLifetime.
	old := map[string]string{AnnotationOfflineSince: now.Add(-24 * time.Hour).Format(time.RFC3339)}
	portal, marked := hzReg("portal"), hzReg("marked")
	s, c := newSweeper(t, now, 15*time.Minute,
		orphanBench("portal-bench", portal, nil),
		orphanBench("portal-bench-marked", marked, old),
	)
	api := &sweepAPI{agents: []mtk.Agent{
		{ID: "a", Registration: portal, Online: false},
		{ID: "b", Registration: marked, Online: false},
	}}
	for i := 0; i < 2; i++ {
		if err := s.Sweep(context.Background(), api); err != nil {
			t.Fatal(err)
		}
		s.Now = func() time.Time { return now.Add(48 * time.Hour) }
	}
	got, ok := sweepBenchExists(t, c, "portal-bench")
	if !ok {
		t.Fatal("a testbench without spec.maxLifetime was deleted because its agent is offline")
	}
	if _, marked := got.GetAnnotations()[AnnotationOfflineSince]; marked {
		t.Error("a testbench without spec.maxLifetime must not be marked offline")
	}
	if _, ok := sweepBenchExists(t, c, "portal-bench-marked"); !ok {
		t.Fatal("a testbench without spec.maxLifetime was deleted because of an old offline mark")
	}
	if len(api.deleted) != 0 {
		t.Fatalf("deleted agents %#v", api.deleted)
	}
}

func TestSweepRecordsAnEventWhenItDeletesAnOfflineTestbench(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	old := map[string]string{AnnotationOfflineSince: now.Add(-3 * time.Hour).Format(time.RFC3339)}
	ci := hzReg("ci")
	s, c := newSweeper(t, now, 2*time.Hour, withLifetime(orphanBench("ci-bench", ci, old), "12h"))
	api := &sweepAPI{agents: []mtk.Agent{{ID: "a", Registration: ci, Online: false}}}
	if err := s.Sweep(context.Background(), api); err != nil {
		t.Fatal(err)
	}
	if _, ok := sweepBenchExists(t, c, "ci-bench"); ok {
		t.Fatal("the testbench is still present")
	}
	var events corev1.EventList
	if err := c.List(context.Background(), &events, client.InNamespace(tbNS)); err != nil {
		t.Fatal(err)
	}
	if len(events.Items) != 1 || events.Items[0].Reason != "AgentOffline" || events.Items[0].InvolvedObject.Name != "ci-bench" {
		t.Fatalf("events %#v", events.Items)
	}
	if !strings.Contains(events.Items[0].Message, "2h0m0s") {
		t.Errorf("event message %q does not state the grace", events.Items[0].Message)
	}
}

func TestSweepGoesOnAfterAnAgentDeleteFails(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	stuck, orphan := hzReg("stuck"), hzReg("orphan")
	s, _ := newSweeper(t, now, 2*time.Hour)
	api := &failingSweepAPI{
		sweepAPI: sweepAPI{agents: []mtk.Agent{
			{ID: "stuck", Registration: stuck, Online: false},
			{ID: "orphan", Registration: orphan, Online: false},
		}},
		failAgents: map[string]bool{"stuck": true},
	}
	err := s.Sweep(context.Background(), api)
	if err == nil || !strings.Contains(err.Error(), "stuck") || !strings.Contains(err.Error(), stuck) {
		t.Fatalf("expected an error naming the agent that was refused, got %v", err)
	}
	if len(api.deleted) != 1 || api.deleted[0] != "orphan" {
		t.Fatalf("the agent after the refused one was not deleted: %#v", api.deleted)
	}
	// The registration of an agent that was not deleted stays.
	if len(api.regs) != 1 || api.regs[0] != orphan {
		t.Fatalf("registrations %#v", api.regs)
	}
}

func TestSweepGoesOnAfterATestbenchUpdateFails(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	old := map[string]string{AnnotationOfflineSince: now.Add(-3 * time.Hour).Format(time.RFC3339)}
	funcs := interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if obj.GetName() == "bench-a" {
				return errors.New("injected patch failure")
			}
			return c.Patch(ctx, obj, patch, opts...)
		},
		Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			if obj.GetName() == "bench-b" {
				return apierrors.NewNotFound(schema.GroupResource{Group: TestbenchGVK.Group, Resource: "mtkconnecttestbenches"}, obj.GetName())
			}
			return c.Delete(ctx, obj, opts...)
		},
	}
	regA, regB, regC := hzReg("a"), hzReg("b"), hzReg("c")
	c := fake.NewClientBuilder().WithScheme(orphanScheme()).WithInterceptorFuncs(funcs).WithObjects(
		withLifetime(orphanBench("bench-a", regA, nil), "12h"),
		withLifetime(orphanBench("bench-b", regB, old), "12h"),
		withLifetime(orphanBench("bench-c", regC, old), "12h"),
	).Build()
	s := &OrphanSweeper{Client: c, Direct: c, WatchNamespaces: []string{tbNS}, Grace: 2 * time.Hour, Now: func() time.Time { return now }}
	api := &sweepAPI{agents: []mtk.Agent{
		{ID: "a", Registration: regA, Online: false},
		{ID: "b", Registration: regB, Online: false},
		{ID: "c", Registration: regC, Online: false},
	}}
	err := s.Sweep(context.Background(), api)
	if err == nil || !strings.Contains(err.Error(), "injected patch failure") {
		t.Fatalf("expected the patch failure to be returned, got %v", err)
	}
	if strings.Contains(err.Error(), regB) {
		t.Errorf("a testbench that is already gone is not a failure: %v", err)
	}
	if _, ok := sweepBenchExists(t, c, "bench-c"); ok {
		t.Fatal("the sweep stopped before the last testbench")
	}
}

func TestSweepReturnsAListFailure(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	s, c := newSweeper(t, now, 15*time.Minute, withLifetime(orphanBench("bench-a", hzReg("a"), nil), "12h"))
	api := &failingSweepAPI{listErr: errors.New("mtk connect is down")}
	if err := s.Sweep(context.Background(), api); err == nil || !strings.Contains(err.Error(), "mtk connect is down") {
		t.Fatalf("expected the list failure, got %v", err)
	}
	got, ok := sweepBenchExists(t, c, "bench-a")
	if !ok {
		t.Fatal("a failed agent list must not delete a testbench")
	}
	if _, marked := got.GetAnnotations()[AnnotationOfflineSince]; marked {
		t.Error("a failed agent list must not mark a testbench offline")
	}
}
