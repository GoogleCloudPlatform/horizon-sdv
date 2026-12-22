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

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	smv1 "storage-mirror-module/api/v1alpha1"
	"storage-mirror-module/internal/volume"
)

// VolumeDestroyed reports a volume that was destroyed through the API and not recreated since.
func VolumeDestroyed(cfg *smv1.StorageMirrorConfig) bool {
	return cfg.Annotations[AnnotationVolumeDestroyed] == "true"
}

// VolumeRemains names the objects of the module's volume that still exist, also those that are being deleted. A new volume
// must not start before the list is empty: the controller would take over the old instance, or keep an old PV with the
// address of the old instance. live must read from the API server.
func VolumeRemains(ctx context.Context, live client.Reader, cfg *smv1.StorageMirrorConfig) ([]string, error) {
	var left []string
	fs := &unstructured.Unstructured{}
	fs.SetGroupVersionKind(volume.FilestoreGVK)
	err := live.Get(ctx, client.ObjectKey{Namespace: cfg.Namespace, Name: volume.FilestoreInstanceName}, fs)
	switch {
	case err == nil:
		left = append(left, "FilestoreInstance "+volume.FilestoreInstanceName)
	case apierrors.IsNotFound(err), meta.IsNoMatchError(err):
		// Without the Config Connector kind there is no such object (end-to-end harness).
	default:
		return nil, err
	}
	module := client.MatchingLabels{smv1.LabelModule: smv1.ModuleName}
	// By label, not by consumer: the PV of a consumer that was switched off since is a remainder too.
	var pvs corev1.PersistentVolumeList
	if err := live.List(ctx, &pvs, module); err != nil {
		return nil, err
	}
	for _, pv := range pvs.Items {
		left = append(left, "PersistentVolume "+pv.Name)
	}
	seen := map[string]bool{}
	for _, c := range volume.Consumers(cfg.Spec) {
		if seen[c.Namespace] {
			continue
		}
		seen[c.Namespace] = true
		var claims corev1.PersistentVolumeClaimList
		if err := live.List(ctx, &claims, client.InNamespace(c.Namespace), module); err != nil {
			return nil, err
		}
		for _, claim := range claims.Items {
			left = append(left, "claim "+claim.Namespace+"/"+claim.Name)
		}
	}
	return left, nil
}
