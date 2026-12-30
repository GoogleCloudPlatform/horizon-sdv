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

// Package v1alpha1 contains the VM Manager API, group vmmanager.horizon-sdv.io.
//
// Run "go generate ./..." after changing a type. It updates zz_generated.deepcopy.go and the CRDs that the
// operator chart installs (gitops/modules/vm-manager-module/operator/files/crds).
//
// +kubebuilder:object:generate=true
// +groupName=vmmanager.horizon-sdv.io
package v1alpha1

import (
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/scheme"
)

//go:generate go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.20.1 object:headerFile=../../hack/boilerplate.go.txt crd:headerFile=../../hack/boilerplate.yaml.txt paths=. output:crd:dir=../../../../../../../../gitops/modules/vm-manager-module/operator/files/crds

var (
	// GroupVersion is the group version of the VM Manager API.
	GroupVersion = schema.GroupVersion{Group: "vmmanager.horizon-sdv.io", Version: "v1alpha1"}

	// SchemeBuilder collects the types of this group version.
	SchemeBuilder = &scheme.Builder{GroupVersion: GroupVersion}

	// AddToScheme adds the types of this group version to a scheme.
	AddToScheme = SchemeBuilder.AddToScheme
)
