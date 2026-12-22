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
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/volume"
)

// VolumeRemains names the objects of the module's volume that still exist, also those that are being deleted. A new volume
// must not start before the list is empty: the controller would take over the old instance, or keep an old PV with the
// address of the old instance. live must read from the API server.
func VolumeRemains(ctx context.Context, live client.Reader, cfg *smv1.StorageMirrorConfig) ([]string, error) {
	var left []string
	inst, err := filestoreInstance(ctx, live, cfg.Namespace)
	if err != nil {
		return nil, err
	}
	if inst != nil {
		left = append(left, "FilestoreInstance "+inst.GetName())
	}
	pvs, err := ownVolumes(ctx, live, cfg)
	if err != nil {
		return nil, err
	}
	claims, err := ownClaims(ctx, live, cfg, pvs)
	if err != nil {
		return nil, err
	}
	return append(append(left, volumeNames(pvs)...), claimNames(claims)...), nil
}

// ownVolumes returns the PVs of the volume: with the module label, and not for another Filestore instance. They are found by
// label, not by consumer: the PV of a consumer that was switched off since is one of them.
func ownVolumes(ctx context.Context, live client.Reader, cfg *smv1.StorageMirrorConfig) ([]corev1.PersistentVolume, error) {
	var list corev1.PersistentVolumeList
	if err := live.List(ctx, &list, client.MatchingLabels{smv1.LabelModule: smv1.ModuleName}); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list.Items, func(pv corev1.PersistentVolume) bool { return !ownVolume(&pv, cfg) }), nil
}

func ownVolume(pv *corev1.PersistentVolume, cfg *smv1.StorageMirrorConfig) bool {
	instance := volume.InstanceOf(pv)
	return pv.Labels[smv1.LabelModule] == smv1.ModuleName && (instance == "" || instance == volume.InstanceID(cfg.Spec.Volume))
}

// ownClaims returns the claims of the volume, all with the module label: those in the namespaces of the consumers, and those
// that the given PVs of the volume are reserved for, which covers a consumer that was switched off. A claim on a PV that does
// not belong to the volume is left out.
func ownClaims(ctx context.Context, live client.Reader, cfg *smv1.StorageMirrorConfig, pvs []corev1.PersistentVolume) ([]corev1.PersistentVolumeClaim, error) {
	own := map[string]bool{}
	for _, pv := range pvs {
		own[pv.Name] = true
	}
	var found []corev1.PersistentVolumeClaim
	listed := map[string]bool{}
	for _, c := range volume.Consumers(cfg.Spec) {
		if listed[c.Namespace] {
			continue
		}
		listed[c.Namespace] = true
		var claims corev1.PersistentVolumeClaimList
		if err := live.List(ctx, &claims, client.InNamespace(c.Namespace), client.MatchingLabels{smv1.LabelModule: smv1.ModuleName}); err != nil {
			return nil, err
		}
		for _, claim := range claims.Items {
			if name := claim.Spec.VolumeName; name != "" && !own[name] {
				var pv corev1.PersistentVolume
				err := live.Get(ctx, client.ObjectKey{Name: name}, &pv)
				if err == nil && !ownVolume(&pv, cfg) {
					continue
				}
				if client.IgnoreNotFound(err) != nil {
					return nil, err
				}
			}
			found = append(found, claim)
		}
	}
	for _, pv := range pvs {
		ref := pv.Spec.ClaimRef
		if ref == nil || listed[ref.Namespace] {
			continue
		}
		var claim corev1.PersistentVolumeClaim
		err := live.Get(ctx, client.ObjectKey{Namespace: ref.Namespace, Name: ref.Name}, &claim)
		if client.IgnoreNotFound(err) != nil {
			return nil, err
		}
		if err == nil && claim.Labels[smv1.LabelModule] == smv1.ModuleName && (claim.Spec.VolumeName == "" || claim.Spec.VolumeName == pv.Name) {
			found = append(found, claim)
		}
	}
	return found, nil
}

func volumeNames(pvs []corev1.PersistentVolume) []string {
	var names []string
	for _, pv := range pvs {
		name := "PersistentVolume " + pv.Name
		if ref := pv.Spec.ClaimRef; ref != nil && pv.Status.Phase == corev1.VolumeBound {
			// Its claim keeps it, also one that does not belong to the module.
			name += " (bound to claim " + ref.Namespace + "/" + ref.Name + ")"
		}
		names = append(names, name)
	}
	return names
}

func claimNames(claims []corev1.PersistentVolumeClaim) []string {
	var names []string
	for _, c := range claims {
		names = append(names, "claim "+c.Namespace+"/"+c.Name)
	}
	return names
}

// shortList joins names for a message and shortens a long list.
func shortList(names []string) string {
	const most = 5
	if len(names) > most {
		return strings.Join(names[:most], ", ") + fmt.Sprintf(" and %d more", len(names)-most)
	}
	return strings.Join(names, ", ")
}
