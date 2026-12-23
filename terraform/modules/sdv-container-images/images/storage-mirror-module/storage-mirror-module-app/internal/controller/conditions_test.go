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
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/dispatch"
	"storage-mirror-module/internal/volume"
)

// setterProblems checks the source files: every condition of the config is set with SetConfigCondition, with a type and
// reason that can be read from the source and that have a public message. It returns the pairs that are set.
func setterProblems(files []*ast.File) (pairs map[string]bool, problems []string) {
	consts := map[string]string{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			if v, ok := n.(*ast.ValueSpec); ok {
				for i, name := range v.Names {
					if i < len(v.Values) {
						if lit, ok := v.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							consts[name.Name], _ = strconv.Unquote(lit.Value)
						}
					}
				}
			}
			return true
		})
	}
	name := func(e ast.Expr) string {
		switch e := e.(type) {
		case *ast.Ident:
			return e.Name
		case *ast.SelectorExpr:
			return e.Sel.Name
		}
		return ""
	}
	value := func(e ast.Expr) (string, bool) {
		if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			s, err := strconv.Unquote(lit.Value)
			return s, err == nil
		}
		s, ok := consts[name(e)]
		return s, ok
	}
	pairs = map[string]bool{}
	for _, f := range files {
		for _, d := range f.Decls {
			in := ""
			if fn, ok := d.(*ast.FuncDecl); ok {
				in = fn.Name.Name
			}
			ast.Inspect(d, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					switch name(n.Fun) {
					case "SetStatusCondition":
						// setCondition is the setter of the StorageMirror status.
						if in != "SetConfigCondition" && in != "setCondition" {
							problems = append(problems, in+" sets a condition without SetConfigCondition")
						}
					case "SetConfigCondition":
						t, okType := value(n.Args[1])
						reason, okReason := value(n.Args[3])
						if !okType || !okReason {
							problems = append(problems, in+" sets a condition with a type or reason that is not a literal or constant")
							return true
						}
						pairs[t+"/"+reason] = true
						if conditionMessages[t][reason] == "" {
							problems = append(problems, in+" sets "+t+"/"+reason+", which has no public message in conditionMessages")
						}
					}
				case *ast.AssignStmt:
					for _, l := range n.Lhs {
						if s, ok := l.(*ast.SelectorExpr); ok && s.Sel.Name == "Conditions" && in != "publicStatus" {
							problems = append(problems, in+" replaces a list of conditions")
						}
					}
				}
				return true
			})
		}
	}
	return pairs, problems
}

func TestEveryConditionHasAPublicMessage(t *testing.T) {
	var files []*ast.File
	for _, dir := range []string{"..", "../../cmd"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			files = append(files, f)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	pairs, problems := setterProblems(files)
	for _, p := range problems {
		t.Error(p)
	}
	for conditionType, reasons := range conditionMessages {
		for reason, msg := range reasons {
			if !pairs[conditionType+"/"+reason] {
				t.Errorf("%s/%s has a message but is never set", conditionType, reason)
			}
			if !strings.HasSuffix(msg, ".") {
				t.Errorf("%s/%s: %q is not a sentence", conditionType, reason, msg)
			}
		}
	}
}

// TestSetterProblems proves that the check above finds what it is for.
func TestSetterProblems(t *testing.T) {
	for body, want := range map[string]string{
		`SetConfigCondition(st, "VolumeReady", s, "Ready", 1)`:                     "",
		`controller.SetConfigCondition(st, "VolumeReady", s, reasonKnown, 1)`:      "",
		`SetConfigCondition(st, "VolumeReady", s, "Melted", 1)`:                    "has no public message",
		`SetConfigCondition(st, "NewType", s, "Ready", 1)`:                         "has no public message",
		`SetConfigCondition(st, "VolumeReady", s, reasonNew, 1)`:                   "has no public message",
		`SetConfigCondition(st, "VolumeReady", s, err.Error(), 1)`:                 "not a literal or constant",
		`meta.SetStatusCondition(&st.Conditions, metav1.Condition{Type: "Other"})`: "without SetConfigCondition",
		`st.Conditions = append(st.Conditions, c)`:                                 "replaces a list",
	} {
		src := "package x\nconst reasonKnown = \"Destroyed\"\nconst reasonNew = \"Melted\"\nfunc f() { " + body + " }\n"
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, problems := setterProblems([]*ast.File{f})
		if got := strings.Join(problems, "; "); want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", body, got, want)
		}
	}
}

func TestPublicConditions(t *testing.T) {
	at := metav1.NewTime(now)
	got := PublicConditions([]metav1.Condition{
		{Type: "VolumeReady", Reason: "InstanceNotReady", Message: "googleapi: Error 403", Status: metav1.ConditionFalse, ObservedGeneration: 3, LastTransitionTime: at},
		{Type: "VolumeReady", Reason: "FromTheFuture", Message: "10.1.2.3"},
		{Type: "Other", Reason: "Ready", Message: "projects/p"},
	})
	if c := got[0]; c.Message != conditionMessages["VolumeReady"]["InstanceNotReady"] || c.Status != metav1.ConditionFalse || c.ObservedGeneration != 3 || c.LastTransitionTime != at {
		t.Fatalf("%+v", c)
	}
	if got[1].Message != unknownCondition || got[2].Message != unknownCondition {
		t.Fatalf("no fallback: %+v", got[1:])
	}
}

// volumeFixture reconciles the config with a Filestore instance that the test controls.
type volumeFixture struct {
	t      *testing.T
	c      client.Client
	r      *ConfigReconciler
	d      *fakeDispatcher
	events *events.FakeRecorder
	now    time.Time
}

func newVolumeFixture(t *testing.T, funcs interceptor.Funcs, objs ...client.Object) *volumeFixture {
	t.Helper()
	f := &volumeFixture{t: t, d: &fakeDispatcher{}, events: events.NewFakeRecorder(50), now: now}
	f.c = fake.NewClientBuilder().WithScheme(testScheme()).WithObjects(objs...).WithInterceptorFuncs(funcs).
		WithStatusSubresource(&smv1.StorageMirrorConfig{}).Build()
	f.r = &ConfigReconciler{Client: f.c, Namespace: "horizon", WorkflowNamespace: "workflows", ProjectID: "proj-1", Dispatcher: f.d,
		Recorder: f.events, Now: func() time.Time { return f.now }}
	return f
}

// step reconciles once and returns the stored config.
func (f *volumeFixture) step(after time.Duration) *smv1.StorageMirrorConfig {
	f.t.Helper()
	f.now = f.now.Add(after)
	key := client.ObjectKey{Namespace: "horizon", Name: "default"}
	_, _ = f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key})
	cfg := &smv1.StorageMirrorConfig{}
	if err := f.c.Get(context.Background(), key, cfg); err != nil {
		f.t.Fatal(err)
	}
	return cfg
}

func (f *volumeFixture) instance(change func(*unstructured.Unstructured)) {
	f.t.Helper()
	fs := &unstructured.Unstructured{}
	fs.SetGroupVersionKind(volume.FilestoreGVK)
	if err := f.c.Get(context.Background(), client.ObjectKey{Namespace: "horizon", Name: volume.FilestoreInstanceName}, fs); err != nil {
		f.t.Fatal(err)
	}
	change(fs)
	if err := f.c.Update(context.Background(), fs); err != nil {
		f.t.Fatal(err)
	}
}

func (f *volumeFixture) wantEvents(want ...string) {
	f.t.Helper()
	var got []string
	for len(f.events.Events) > 0 {
		got = append(got, <-f.events.Events)
	}
	if len(got) != len(want) {
		f.t.Fatalf("events %q, want %q", got, want)
	}
	for i := range want {
		if !strings.Contains(got[i], want[i]) {
			f.t.Fatalf("event %q, want %q", got[i], want[i])
		}
	}
}

func (f *volumeFixture) wantCondition(cfg *smv1.StorageMirrorConfig, conditionType, reason string) {
	f.t.Helper()
	c := meta.FindStatusCondition(cfg.Status.Conditions, conditionType)
	if c == nil || c.Reason != reason || c.Message != conditionMessages[conditionType][reason] {
		f.t.Fatalf("%s: %+v, want %s with its public message", conditionType, c, reason)
	}
}

func kccReady(status, reason, message string) func(*unstructured.Unstructured) {
	return func(u *unstructured.Unstructured) {
		_ = unstructured.SetNestedSlice(u.Object, []interface{}{map[string]interface{}{"type": "Ready", "status": status, "reason": reason, "message": message}}, "status", "conditions")
		_ = unstructured.SetNestedSlice(u.Object, []interface{}{map[string]interface{}{"ipAddresses": []interface{}{"10.9.9.9"}}}, "status", "observedState", "networks")
	}
}

func TestRawErrorsGoToEventsOnly(t *testing.T) {
	f := newVolumeFixture(t, interceptor.Funcs{}, config())
	f.wantCondition(f.step(0), "VolumeReady", "Provisioning")
	f.wantEvents()

	f.instance(kccReady("False", "UpdateFailed", "googleapi: Error 403 in project proj-1, request a"))
	f.wantCondition(f.step(time.Minute), "VolumeReady", "InstanceNotReady")
	f.wantEvents("Warning InstanceNotReady Config Connector reports the Filestore instance not Ready (UpdateFailed): googleapi: Error 403 in project proj-1, request a")

	// No flood: the same text again, and a text that changes on every attempt.
	for i := 0; i < 5; i++ {
		f.step(time.Minute)
	}
	f.instance(kccReady("False", "UpdateFailed", "request b"))
	f.step(time.Minute)
	f.wantEvents()
	f.step(eventMinGap)
	f.wantEvents("request b")
	f.step(eventRepeat - time.Minute)
	f.wantEvents()
	f.step(time.Minute)
	f.wantEvents("request b")
}

func TestReportKeepsEventsShort(t *testing.T) {
	f := newVolumeFixture(t, interceptor.Funcs{}, config())
	f.step(0)
	f.instance(kccReady("False", "UpdateFailed", strings.Repeat("é", 2000)))
	f.step(0)
	// The Events API refuses a note above 1024 bytes.
	if got := strings.TrimPrefix(<-f.events.Events, "Warning InstanceNotReady "); len(got) > 1024 || !strings.Contains(got, "é") {
		t.Fatalf("event of %d bytes", len(got))
	}
}

func TestConsumerErrorsArePublicSafe(t *testing.T) {
	ready := volume.FilestoreInstance("horizon", "proj-1", config().Spec.Volume)
	kccReady("True", "UpToDate", "")(ready)
	fail := interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
		if _, ok := o.(*corev1.PersistentVolume); ok {
			return errors.New("dial tcp 10.0.0.1:443: refused")
		}
		return c.Create(ctx, o, opts...)
	}}
	f := newVolumeFixture(t, fail, config(), ready)
	f.wantCondition(f.step(0), "ConsumersReady", "Error")
	f.wantEvents("Warning Error dial tcp 10.0.0.1:443: refused")

	foreign := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "sdv-mirror-filestore-pvc", Namespace: "jenkins"}}
	f = newVolumeFixture(t, interceptor.Funcs{}, config(), ready.DeepCopy(), foreign)
	f.wantCondition(f.step(0), "ConsumersReady", "JenkinsClaimConflict")
	f.wantEvents("jenkins/sdv-mirror-filestore-pvc")
}

func TestCapacityRequestedAndActual(t *testing.T) {
	f := newVolumeFixture(t, interceptor.Funcs{}, config())
	want := func(cfg *smv1.StorageMirrorConfig, configured, actual int64) {
		t.Helper()
		if v := cfg.Status.Volume; v.CapacityGb != configured || v.ActualCapacityGb != actual {
			t.Fatalf("configured %d actual %d, want %d and %d", v.CapacityGb, v.ActualCapacityGb, configured, actual)
		}
	}
	observed := func(generation, seen int64) func(*unstructured.Unstructured) {
		return func(u *unstructured.Unstructured) {
			u.SetGeneration(generation)
			_ = unstructured.SetNestedField(u.Object, seen, "status", "observedGeneration")
		}
	}
	setSpec := func(gb int64) {
		t.Helper()
		cfg := f.step(0)
		cfg.Spec.Volume.CapacityGb = gb
		if err := f.c.Update(context.Background(), cfg); err != nil {
			t.Fatal(err)
		}
	}
	want(f.step(0), 2048, 0)
	f.instance(kccReady("True", "UpToDate", ""))
	f.instance(observed(1, 1))
	want(f.step(time.Minute), 2048, 2048)

	setSpec(2304)
	cfg := f.step(0)
	want(cfg, 2304, 2048)
	f.wantCondition(cfg, "ResizeAccepted", "Resizing")
	// Ready is still the answer to the old spec.
	f.instance(observed(2, 1))
	cfg = f.step(time.Minute)
	want(cfg, 2304, 2048)
	f.wantCondition(cfg, "ResizeAccepted", "Steady")
	f.instance(kccReady("False", "UpdateFailed", "quota"))
	f.instance(observed(2, 2))
	want(f.step(time.Minute), 2304, 2048)
	f.instance(kccReady("True", "UpToDate", ""))
	want(f.step(time.Minute), 2304, 2304)
	f.wantEvents("quota")

	setSpec(2048)
	cfg = f.step(0)
	want(cfg, 2304, 2304)
	f.wantCondition(cfg, "ResizeAccepted", "ResizeRejected")
	f.wantEvents("Warning ResizeRejected shrinking from 2304 to 2048 GiB is not supported")
}

func TestDestroyedVolumeLeavesNoOldState(t *testing.T) {
	cfg := config()
	cfg.Annotations = map[string]string{AnnotationVolumeDestroyed: "true"}
	at := metav1.NewTime(now)
	cfg.Status.Volume = smv1.VolumeStatus{Phase: "Ready", IP: "10.9.9.9", CapacityGb: 2048, ActualCapacityGb: 2048, UsedBytes: 7}
	cfg.Status.VolumeInitRequestID, cfg.Status.VolumeInitRequestedAt = "old", &at
	SetConfigCondition(&cfg.Status, "ConsumersReady", metav1.ConditionTrue, "Bound", 1)
	SetConfigCondition(&cfg.Status, "ResizeAccepted", metav1.ConditionTrue, "Steady", 1)
	SetConfigCondition(&cfg.Status, "VolumeInitialized", metav1.ConditionTrue, "CatalogReported", 1)
	f := newVolumeFixture(t, interceptor.Funcs{}, cfg)
	got := f.step(0)
	f.wantCondition(got, "VolumeReady", "Destroyed")
	if got.Status.Volume != (smv1.VolumeStatus{Phase: "Destroyed"}) || got.Status.VolumeInitRequestID != "" || got.Status.VolumeInitRequestedAt != nil {
		t.Fatalf("%+v", got.Status)
	}
	for _, c := range got.Status.Conditions {
		if c.Type != "VolumeReady" && c.Type != "SchedulesValid" {
			t.Fatalf("stale condition %+v", c)
		}
	}
	fs := &unstructured.Unstructured{}
	fs.SetGroupVersionKind(volume.FilestoreGVK)
	if err := f.c.Get(context.Background(), client.ObjectKey{Namespace: "horizon", Name: volume.FilestoreInstanceName}, fs); err == nil {
		t.Fatal("a destroyed volume was provisioned")
	}

	// Recreated: a new instance, and volume-init without the wait of the old request.
	delete(got.Annotations, AnnotationVolumeDestroyed)
	if err := f.c.Update(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	f.wantCondition(f.step(time.Second), "VolumeReady", "Provisioning")
	f.instance(kccReady("True", "UpToDate", ""))
	f.wantCondition(f.step(time.Second), "VolumeInitialized", "Pending")
	if len(f.d.reqs) != 1 || f.d.reqs[0].Template != dispatch.TemplateVolumeInit {
		t.Fatalf("volume-init %+v", f.d.reqs)
	}
}

// TestVolumeIsReadLive: the cache of the controller still has the instance of the destroyed volume.
func TestVolumeIsReadLive(t *testing.T) {
	stale := volume.FilestoreInstance("horizon", "proj-1", config().Spec.Volume)
	kccReady("True", "UpToDate", "")(stale)
	f := newVolumeFixture(t, interceptor.Funcs{Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, o client.Object, opts ...client.GetOption) error {
		if u, ok := o.(*unstructured.Unstructured); ok && u.GetKind() == volume.FilestoreGVK.Kind {
			stale.DeepCopyInto(u)
			return nil
		}
		return c.Get(ctx, key, o, opts...)
	}}, config())
	live := fake.NewClientBuilder().WithScheme(testScheme()).WithObjects(config()).Build()
	f.r.APIReader = live
	f.wantCondition(f.step(0), "VolumeReady", "Provisioning")
	var pvs corev1.PersistentVolumeList
	if err := f.c.List(context.Background(), &pvs); err != nil || len(pvs.Items) != 0 {
		t.Fatalf("PVs with the address of the old instance: %v %+v", err, pvs.Items)
	}
}
