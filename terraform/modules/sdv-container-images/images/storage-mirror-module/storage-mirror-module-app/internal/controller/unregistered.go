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
	"encoding/json"
	"slices"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/catalog"
)

// AnnotationUnregistered on the catalog ConfigMap is the lasting copy of status.unregisteredDirectories, a JSON list. A
// module disable deletes the StorageMirrorConfig with its status; the ConfigMap is not a chart resource and stays.
const AnnotationUnregistered = "storagemirror.horizon-sdv.io/unregistered-directories"

// unregisteredList is the list with its two copies.
type unregisteredList struct {
	cm   *corev1.ConfigMap // nil before the first catalog report
	dirs []string
	// saved: the ConfigMap has the list. Without it the status counts.
	saved bool
}

func readUnregistered(ctx context.Context, live client.Reader, namespace string, cfg *smv1.StorageMirrorConfig) (unregisteredList, error) {
	u := unregisteredList{dirs: slices.Clone(cfg.Status.UnregisteredDirectories)}
	var cm corev1.ConfigMap
	if err := live.Get(ctx, client.ObjectKey{Namespace: namespace, Name: catalog.ConfigMapName}, &cm); err != nil {
		return u, client.IgnoreNotFound(err)
	}
	u.cm = &cm
	var saved []string
	if v, ok := cm.Annotations[AnnotationUnregistered]; ok && json.Unmarshal([]byte(v), &saved) == nil {
		u.dirs, u.saved = saved, true
	}
	return u, nil
}

// save writes the list to the ConfigMap, if there is one.
func (u unregisteredList) save(ctx context.Context, c client.Client, next []string) error {
	if u.cm == nil || slices.Equal(next, u.dirs) && (u.saved || len(next) == 0) {
		return nil
	}
	b, err := json.Marshal(append([]string{}, next...))
	if err != nil {
		return err
	}
	patch := client.MergeFromWithOptions(u.cm.DeepCopy(), client.MergeFromWithOptimisticLock{})
	if u.cm.Annotations == nil {
		u.cm.Annotations = map[string]string{}
	}
	u.cm.Annotations[AnnotationUnregistered] = string(b)
	return c.Patch(ctx, u.cm, patch)
}

// MarkUnregistered records a directory whose mirror is deleted without purge, so that adoptExisting does not bring the
// mirror back. A volume that is destroyed, or about to be, has no directories to adopt.
func MarkUnregistered(ctx context.Context, live client.Reader, c client.Client, namespace, dir string) error {
	return editUnregistered(ctx, live, c, namespace, func(cfg *smv1.StorageMirrorConfig, dirs []string) []string {
		if VolumeRefusal(cfg) != "" || slices.Contains(dirs, dir) {
			return dirs
		}
		dirs = append(dirs, dir)
		slices.Sort(dirs)
		return dirs
	})
}

// ClearUnregistered removes directories that are managed again or whose data is gone.
func ClearUnregistered(ctx context.Context, live client.Reader, c client.Client, namespace string, remove ...string) error {
	return editUnregistered(ctx, live, c, namespace, func(_ *smv1.StorageMirrorConfig, dirs []string) []string {
		return slices.DeleteFunc(dirs, func(d string) bool { return slices.Contains(remove, d) })
	})
}

// editUnregistered writes the ConfigMap first and then the status, each bound to the version that was read.
// ConfigReconciler.writeStatus takes over the list of the ConfigMap. Without a StorageMirrorConfig (module being
// disabled) only the ConfigMap is written.
func editUnregistered(ctx context.Context, live client.Reader, c client.Client, namespace string, edit func(*smv1.StorageMirrorConfig, []string) []string) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var cfg smv1.StorageMirrorConfig
		if err := live.Get(ctx, client.ObjectKey{Namespace: namespace, Name: smv1.ConfigName}, &cfg); client.IgnoreNotFound(err) != nil {
			return err
		}
		u, err := readUnregistered(ctx, live, namespace, &cfg)
		if err != nil {
			return err
		}
		next := edit(&cfg, slices.Clone(u.dirs))
		if err := u.save(ctx, c, next); err != nil {
			return err
		}
		if cfg.Name == "" || slices.Equal(next, cfg.Status.UnregisteredDirectories) {
			return nil
		}
		patch := client.MergeFromWithOptions(cfg.DeepCopy(), client.MergeFromWithOptimisticLock{})
		cfg.Status.UnregisteredDirectories = next
		return c.Status().Patch(ctx, &cfg, patch)
	})
}
