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
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/catalog"
)

var dnsLabelInvalid = regexp.MustCompile(`[^a-z0-9-]+`)

// CRName maps a catalog directory to a DNS-1123 label (Jenkins allowed any directory name).
func CRName(dir string) string {
	n := dnsLabelInvalid.ReplaceAllString(strings.ToLower(dir), "-")
	n = strings.Trim(n, "-")
	if len(n) > 63 {
		n = strings.TrimRight(n[:63], "-")
	}
	if n == "" {
		n = "mirror"
	}
	return n
}

// MirrorFromEntry builds a Retain StorageMirror for an unmanaged catalog entry.
func MirrorFromEntry(dir string, e catalog.Entry, namespace string) *smv1.StorageMirror {
	m := &smv1.StorageMirror{
		ObjectMeta: metav1.ObjectMeta{
			Name:        CRName(dir),
			Namespace:   namespace,
			Labels:      map[string]string{},
			Annotations: map[string]string{AnnotationImportedStatus: e["status"]},
		},
		Spec: smv1.StorageMirrorSpec{Directory: dir, DeletionPolicy: smv1.DeletionPolicyRetain, LFS: smv1.LFSInherit, Schedule: smv1.ScheduleInherit},
	}
	if e["created_by"] != "" {
		m.Annotations[smv1.AnnotationCreatedBy] = e["created_by"]
	}
	if e["type"] == "git" {
		m.Spec.Kind = smv1.KindGit
		m.Spec.Git = &smv1.GitSpec{URL: e["repository_url"], Branches: splitCSV(e["branches"])}
	} else {
		m.Spec.Kind = smv1.KindRepo
		jobs, err := strconv.ParseInt(e["repo_sync_jobs"], 10, 32)
		if err != nil || jobs < 1 {
			jobs = 0
		}
		m.Spec.Repo = &smv1.RepoSpec{ManifestURL: e["manifest_url"], ManifestRef: e["manifest_ref"], ManifestFile: e["manifest_file"], SyncJobs: int32(jobs)}
	}
	m.Labels[smv1.LabelKind] = strings.ToLower(m.Spec.Kind)
	return m
}

// Reasons of ImportSkip.
const (
	SkipAlreadyManaged  = "AlreadyManaged"
	SkipDeleting        = "Deleting"
	SkipNotInCatalog    = "NotInCatalog"
	SkipNoRepositoryURL = "NoRepositoryURL"
	SkipInvalid         = "Invalid"
)

// ImportSkip is a selected directory that got no new mirror. Name is the mirror that has the directory.
type ImportSkip struct {
	Directory string `json:"directory"`
	Name      string `json:"name,omitempty"`
	Reason    string `json:"reason"`
}

// ImportConflict is a mirror name that several directories map to.
type ImportConflict struct {
	CRName      string   `json:"crName"`
	Directories []string `json:"directories"`
}

// ImportResult is the outcome of Import. Imported holds mirror names.
type ImportResult struct {
	Imported  []string         `json:"imported"`
	Skipped   []ImportSkip     `json:"skipped"`
	Conflicts []ImportConflict `json:"conflicts,omitempty"`
}

// planImport sorts the selected directories (nil selects the whole catalog) into the ones to import, the ones to skip
// and the ones whose mirror name is taken by another directory.
func planImport(snap *catalog.Snapshot, mirrors []smv1.StorageMirror, names []string) ([]string, ImportResult) {
	res := ImportResult{Imported: []string{}, Skipped: []ImportSkip{}}
	byDir, byName := map[string]*smv1.StorageMirror{}, map[string]string{}
	for i := range mirrors {
		byDir[mirrors[i].DirectoryOrName()] = &mirrors[i]
		byName[mirrors[i].Name] = mirrors[i].DirectoryOrName()
	}
	if names == nil {
		names = snap.Names()
	}
	names = slices.Compact(slices.Sorted(slices.Values(names)))
	var dirs []string
	claims := map[string][]string{}
	for _, dir := range names {
		e, known := snap.Entries[dir]
		m := byDir[dir]
		switch {
		case m != nil && !m.DeletionTimestamp.IsZero():
			res.Skipped = append(res.Skipped, ImportSkip{Directory: dir, Name: m.Name, Reason: SkipDeleting})
		case m != nil:
			res.Skipped = append(res.Skipped, ImportSkip{Directory: dir, Name: m.Name, Reason: SkipAlreadyManaged})
		case !known:
			res.Skipped = append(res.Skipped, ImportSkip{Directory: dir, Reason: SkipNotInCatalog})
		case e["type"] == "git" && e["repository_url"] == "":
			res.Skipped = append(res.Skipped, ImportSkip{Directory: dir, Reason: SkipNoRepositoryURL})
		default:
			dirs = append(dirs, dir)
			claims[CRName(dir)] = append(claims[CRName(dir)], dir)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(claims)) {
		claimed := claims[name]
		if owner, ok := byName[name]; ok {
			claimed = append([]string{owner}, claimed...)
		}
		if len(claimed) > 1 {
			res.Conflicts = append(res.Conflicts, ImportConflict{CRName: name, Directories: claimed})
			dirs = slices.DeleteFunc(dirs, func(d string) bool { return CRName(d) == name })
		}
	}
	return dirs, res
}

// Import creates Retain mirrors for the selected catalog entries (nil selects all) and takes their directories off the
// unregistered list. With a name conflict it creates nothing; a conflict that appears only while it creates mirrors
// ends the import, and Imported then lists the mirrors made before.
func Import(ctx context.Context, live client.Reader, c client.Client, namespace string, snap *catalog.Snapshot, names []string, source string) (ImportResult, error) {
	var list smv1.StorageMirrorList
	if err := live.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return ImportResult{}, err
	}
	dirs, res := planImport(snap, list.Items, names)
	if len(res.Conflicts) > 0 {
		return res, nil
	}
	return createImported(ctx, live, c, namespace, snap, dirs, source, res)
}

// Adopt is the import of adoptExisting: every entry that can be imported, except the unregistered directories. A name
// conflict only leaves out the directories concerned.
func Adopt(ctx context.Context, live client.Reader, c client.Client, namespace string, snap *catalog.Snapshot) error {
	var list smv1.StorageMirrorList
	if err := live.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return err
	}
	// Read after the mirrors: a directory is on the list before its mirror is gone, so a delete in between is seen here
	// or its mirror is in the list above.
	var cfg smv1.StorageMirrorConfig
	if err := live.Get(ctx, client.ObjectKey{Namespace: namespace, Name: smv1.ConfigName}, &cfg); err != nil {
		return client.IgnoreNotFound(err)
	}
	u, err := readUnregistered(ctx, live, namespace, &cfg)
	if err != nil {
		return err
	}
	names := slices.DeleteFunc(snap.Names(), func(d string) bool { return slices.Contains(u.dirs, d) })
	dirs, plan := planImport(snap, list.Items, names)
	res, err := createImported(ctx, live, c, namespace, snap, dirs, "adoptExisting", plan)
	for _, conflict := range res.Conflicts {
		log.FromContext(ctx).Info("directories not adopted: they map to the same mirror name", "name", conflict.CRName, "directories", conflict.Directories)
	}
	return err
}

func createImported(ctx context.Context, live client.Reader, c client.Client, namespace string, snap *catalog.Snapshot, dirs []string, source string, res ImportResult) (ImportResult, error) {
	var created []string
	var failed error
	for _, dir := range dirs {
		m := MirrorFromEntry(dir, snap.Entries[dir], namespace)
		m.Annotations["storagemirror.horizon-sdv.io/imported-by"] = source
		err := c.Create(ctx, m)
		if apierrors.IsAlreadyExists(err) {
			// Created since the mirrors were listed.
			var cur smv1.StorageMirror
			if err = live.Get(ctx, client.ObjectKeyFromObject(m), &cur); err == nil {
				if cur.DirectoryOrName() != dir {
					res.Conflicts = append(res.Conflicts, ImportConflict{CRName: m.Name, Directories: []string{cur.DirectoryOrName(), dir}})
					break
				}
				res.Skipped = append(res.Skipped, ImportSkip{Directory: dir, Name: m.Name, Reason: SkipAlreadyManaged})
				continue
			}
		}
		if apierrors.IsInvalid(err) {
			log.FromContext(ctx).Info("catalog entry cannot be imported", "directory", dir, "error", err.Error())
			res.Skipped = append(res.Skipped, ImportSkip{Directory: dir, Reason: SkipInvalid})
			continue
		}
		if err != nil {
			failed = err
			break
		}
		res.Imported = append(res.Imported, m.Name)
		created = append(created, dir)
	}
	if len(created) > 0 {
		// Not fatal: the mirror reconciler clears the directory of every new mirror too.
		if err := ClearUnregistered(ctx, live, c, namespace, created...); err != nil {
			log.FromContext(ctx).Error(err, "unregistered directories not updated", "directories", created)
		}
	}
	return res, failed
}
