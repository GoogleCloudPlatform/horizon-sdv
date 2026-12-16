{{- /*
Copyright (c) 2026 The Qt Company Ltd., All Rights Reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

        http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/ -}}

{{/*
Squish settings passed to both child charts, with region and network resolved from the
Module Manager config (config.region, config.network, config.subnetwork) where available.
With createCluster: false, clusterName is taken from existingClusterExternal so that the workflows
(gcloud --cluster) address the existing cluster. hasKey avoids Helm's `default true` pitfall on an explicit false.
*/}}
{{- define "squish-workstation.settings" -}}
{{- $config := .Values.config | default dict -}}
{{- $createCluster := true -}}
{{- if hasKey .Values.squish "createCluster" -}}
{{- $createCluster = .Values.squish.createCluster -}}
{{- end -}}
{{- $resolved := dict
  "region" (.Values.squish.region | default $config.region | default "")
  "network" ($config.network | default .Values.squish.network)
  "subnetwork" ($config.subnetwork | default .Values.squish.subnetwork)
  "createCluster" $createCluster
-}}
{{- if not $createCluster -}}
{{- $external := .Values.squish.existingClusterExternal | default "" -}}
{{- if not (regexMatch "^projects/[^/]+/locations/[^/]+/workstationClusters/[^/]+$" $external) -}}
{{- fail "squish.createCluster is false: set squish.existingClusterExternal to projects/<id>/locations/<region>/workstationClusters/<cluster>." -}}
{{- end -}}
{{- $_ := set $resolved "clusterName" (base $external) -}}
{{- end -}}
{{- merge $resolved (deepCopy .Values.squish) | toYaml -}}
{{- end -}}

{{/*
Fails rendering in a sub-environment: the module's GCP resources (WorkstationCluster, WorkstationConfig, VM service
account, Artifact Registry repository) have project-global IDs, so a second copy would take over the main
environment's resources.
*/}}
{{- define "squish-workstation.requireMainEnv" -}}
{{- if (.Values.config | default dict).isSubEnvironment }}
{{- fail "squish-workstation does not support sub-environments (config.isSubEnvironment=true): its GCP resource IDs are project-global. Enable it in the main environment only." }}
{{- end }}
{{- end -}}
