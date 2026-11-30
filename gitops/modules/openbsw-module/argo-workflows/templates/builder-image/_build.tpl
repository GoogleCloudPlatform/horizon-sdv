{{- /*
Copyright (c) 2026 Accenture, All Rights Reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

        http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.

Description:
DAG template of openbsw-builder-image. Calls ClusterWorkflowTemplate common-docker-image-build
(module workloads-common) on the OpenBSW Dockerfile.
  build          entrypoint; values come from the workflow parameters. Pushes only when noPush=false.
*/ -}}

{{- define "openbsw.builderImage.templates" -}}
{{- $creds := eq (include "openbsw.useUmbrellaCreds" .) "true" -}}
- name: build
  dag:
    tasks:
{{- if $creds }}
{{- include "openbsw.prepareGitCredsTask" (dict "root" .) | nindent 6 }}
{{- end }}
      - name: build-image
        templateRef:
          name: {{ .Values.builderImage.clusterWorkflowTemplateName | quote }}
          template: build
          clusterScope: true
{{- if $creds }}
        depends: prepare-pipeline-git-creds.Succeeded
{{- end }}
        arguments:
          artifacts:
            - name: source
              path: /workspace
{{- include "openbsw.pipelineRepoGitArtifact" . | nindent 14 }}
          parameters:
            - name: horizonSubmittedFrom
              value: '{{ "{{" }}workflow.parameters.horizonSubmittedFrom{{ "}}" }}'
            - name: cloudProject
              value: {{ .Values.cloud.project | quote }}
            - name: cloudRegion
              value: {{ .Values.cloud.region | quote }}
            - name: dockerfileDir
              value: {{ .Values.builderImage.dockerfileDir | quote }}
            - name: platform
              value: linux/amd64
            - name: openbswPool
              value: "true"
            - name: dockerArtifactPathName
              value: '{{ "{{" }}workflow.parameters.dockerArtifactPathName{{ "}}" }}'
            - name: imageTag
              value: '{{ "{{" }}workflow.parameters.imageTag{{ "}}" }}'
            - name: dryRun
              value: '{{ "{{" }}workflow.parameters.noPush{{ "}}" }}'
            - name: buildkitReleaseTag
              value: '{{ "{{" }}workflow.parameters.buildkitReleaseTag{{ "}}" }}'
            - name: dockerCredentialsUrl
              value: '{{ "{{" }}workflow.parameters.dockerCredentialsUrl{{ "}}" }}'
            - name: buildArgs
              value: |
{{- range .Values.builderImage.parameters }}
{{- if .buildArg }}
                {{ .buildArg }}={{ "{{" }}workflow.parameters.{{ .name }}{{ "}}" }}
{{- end }}
{{- end }}
{{- end -}}
