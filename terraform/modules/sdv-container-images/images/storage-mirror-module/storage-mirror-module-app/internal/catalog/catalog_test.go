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

package catalog

import (
	"context"
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// jenkinsMetadata is what utils.sh insert_new_mirror_metadata_entry and update_mirror_metadata_value write.
const jenkinsMetadata = `horizon-mirrors:
  my-mirror:
    name: my-mirror
    type: repo
    manifest_url: https://android.googlesource.com/platform/manifest
    manifest_ref: android-16.0.0_r3
    manifest_file: default.xml
    repo_sync_jobs: "4"
    status: ready
    last_successful_sync_time: "Wed Nov 25 03:12:44 UTC 2026"
    created_by: jane.doe
  kernel:
    name: kernel
    type: git
    repository_url: https://example.com/kernel.git
    repo_sync_jobs: 3
    status: ""
`

func TestParseJenkinsCatalog(t *testing.T) {
	s, err := Parse([]byte(jenkinsMetadata), "horizon-mirrors")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Names(); len(got) != 2 || got[0] != "kernel" || got[1] != "my-mirror" {
		t.Fatalf("names %v", got)
	}
	m := s.Entries["my-mirror"]
	if m["repo_sync_jobs"] != "4" || m["status"] != "ready" || m["created_by"] != "jane.doe" {
		t.Fatalf("entry %v", m)
	}
	if s.Entries["kernel"]["repo_sync_jobs"] != "3" || s.Entries["kernel"]["status"] != "" {
		t.Fatalf("numbers and empty strings must read as strings: %v", s.Entries["kernel"])
	}
}

func TestParseEmptyAndWrongRoot(t *testing.T) {
	s, err := Parse([]byte("horizon-mirrors: {}\n"), "horizon-mirrors")
	if err != nil || len(s.Entries) != 0 {
		t.Fatalf("empty catalog: %v %v", err, s)
	}
	s, err = Parse([]byte(jenkinsMetadata), "other-root")
	if err != nil || len(s.Entries) != 0 {
		t.Fatal("other root key must be empty")
	}
	if _, err := Parse([]byte("a: [unclosed"), "x"); err == nil {
		t.Fatal("invalid yaml must fail")
	}
}

func TestStoreRetriesOnConflict(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 500, time.UTC)
	key := client.ObjectKey{Namespace: "horizon", Name: ConfigMapName}
	write := func(t *testing.T, c client.Client, content string, at time.Time) {
		t.Helper()
		var cm corev1.ConfigMap
		if err := c.Get(ctx, key, &cm); err != nil {
			t.Fatal(err)
		}
		cm.Data = map[string]string{KeyMetadata: content, KeyReportedAt: at.UTC().Format(time.RFC3339)}
		if err := c.Update(ctx, &cm); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		// before runs ahead of each update with the number of the attempt.
		before   func(t *testing.T, c client.Client, attempt int)
		want     string
		attempts int
		conflict bool
	}{
		"no conflict": {func(*testing.T, client.Client, int) {}, "mine", 1, false},
		"two older writers": {func(t *testing.T, c client.Client, n int) {
			if n < 3 {
				write(t, c, "other", now.Add(-time.Minute))
			}
		}, "mine", 3, false},
		"newer writer": {func(t *testing.T, c client.Client, _ int) { write(t, c, "newer", now.Add(time.Minute)) }, "newer", 1, false},
		"always":       {func(t *testing.T, c client.Client, _ int) { write(t, c, "other", now) }, "other", 4, true},
	} {
		t.Run(name, func(t *testing.T) {
			base := fake.NewClientBuilder().WithObjects(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}}).Build()
			attempts := 0
			c := interceptor.NewClient(base, interceptor.Funcs{Update: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.UpdateOption) error {
				attempts++
				tc.before(t, base, attempts)
				return c.Update(ctx, o, opts...)
			}})
			err := Store(ctx, c, c, "horizon", []byte("mine"), nil, now)
			var cm corev1.ConfigMap
			if gerr := base.Get(ctx, key, &cm); gerr != nil {
				t.Fatal(gerr)
			}
			if cm.Data[KeyMetadata] != tc.want || attempts != tc.attempts || apierrors.IsConflict(err) != tc.conflict || (err != nil) != tc.conflict {
				t.Fatalf("stored %q after %d attempts: %v", cm.Data[KeyMetadata], attempts, err)
			}
		})
	}
}

// TestStoreDoesNotRestoreDeletedCatalog: the volume destroy removes the ConfigMap between a conflict and the retry.
func TestStoreDoesNotRestoreDeletedCatalog(t *testing.T) {
	ctx := context.Background()
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: ConfigMapName, Namespace: "horizon"}}
	base := fake.NewClientBuilder().WithObjects(cm).Build()
	c := interceptor.NewClient(base, interceptor.Funcs{Update: func(ctx context.Context, c client.WithWatch, _ client.Object, _ ...client.UpdateOption) error {
		if err := c.Delete(ctx, cm.DeepCopy()); err != nil {
			t.Fatal(err)
		}
		return apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, ConfigMapName, errors.New("changed"))
	}})
	if err := Store(ctx, c, c, "horizon", []byte("mine"), nil, time.Now()); !apierrors.IsConflict(err) {
		t.Fatalf("got %v", err)
	}
	if err := base.Get(ctx, client.ObjectKeyFromObject(cm), &corev1.ConfigMap{}); !apierrors.IsNotFound(err) {
		t.Fatalf("catalog restored: %v", err)
	}
}
