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
Inline AI review step (runs workloads/common/agentic-ai/ai-review/run_ai_review.sh via Antigravity).
Same pod volume wiring as build; env matches Jenkins AAOS AI review.
*/ -}}

{{- define "aaos-builder.template.ai-review" -}}
- name: ai-review
  metadata:
    labels:
      aaos_pod: "true"
  inputs:
    artifacts:
      - name: pipeline-repo
        path: /workspace
        optional: true
  # Cross-namespace aaos_pod rule, excluding this workflow so the review pod
  # can join the build pod that still holds the ReadWriteOnce cache.
  podSpecPatch: |
{{- include "aaos-builder.podAffinitySameWorkflow" . | nindent 4 }}
      podAntiAffinity:
        requiredDuringSchedulingIgnoredDuringExecution:
          - labelSelector:
              matchExpressions:
                - key: aaos_pod
                  operator: Exists
                - key: workflows.argoproj.io/workflow
                  operator: NotIn
                  values:
                    - {{ "{{workflow.name}}" }}
            namespaceSelector: {}
            topologyKey: kubernetes.io/hostname
  container:
    image: {{ include "aaos-builder.builderImage" . | quote }}
{{- if or .Values.localRepoHostPath .Values.localRepoPvcName }}
    workingDir: {{ .Values.localRepoMountPath | quote }}
{{- else }}
    workingDir: "/workspace"
{{- end }}
    command: [bash, -euo, pipefail, -c]
{{- include "aaos-builder.cloudEnvFrom" . | nindent 4 }}
    env:
{{- include "aaos-builder.commonEnv" . | nindent 6 }}
{{- if not (or .Values.localRepoHostPath .Values.localRepoPvcName) }}
      # Per-step git artifact uses /workspace (not /horizon shared pipeline-workspace checkout).
      - name: PIPELINE_REPO_ROOT
        value: "/workspace"
      - name: WORKSPACE
        value: "/workspace"
{{- end }}
      - name: JOB_NAME
        value: '{{ "{{" }}workflow.name{{ "}}" }}'
      - name: BUILD_NUMBER
        value: '{{ "{{" }}workflow.uid{{ "}}" }}'
      - name: GEMINI_LOCATION_GLOBAL
        value: {{ .Values.spec.geminiLocationGlobal | quote }}
      - name: GEMINI_PREVIEW_FEATURES
        value: {{ .Values.spec.geminiPreviewFeatures | quote }}
      - name: GEMINI_MODEL
        value: {{ .Values.spec.geminiModel | default "" | quote }}
      - name: AI_EXECUTION_TIMEOUT_MINUTES
        value: {{ .Values.spec.aiExecutionTimeoutMinutes | default "60" | quote }}
      # Log-only staging dir (no shared out_sdv-* trees from other lunch/jobs).
      - name: GEMINI_ANALYSIS_PATH
        value: '/aaos-cache/aaos_builds/.ai-review/{{ "{{" }}workflow.name{{ "}}" }}'
      # Write gemini-assist/ and traces on the workflow PVC so storage uploads them (not /workspace git clone).
      - name: GEMINI_ARTIFACT_WRITE_ROOT
        value: "/aaos-cache/aaos_builds"
      - name: GEMINI_SKIP_MOVE_ARTIFACTS
        value: "1"
      - name: GEMINI_HOOK_PROFILE
        value: "aaos"
      - name: GEMINI_HOOK_DIR
        value: "workloads/android/pipelines/builds/aaos_builder/hooks"
    resources:
{{- include "aaos-builder.workflowStepResources" (dict "root" . "step" "aiReview") | nindent 6 }}
    securityContext:
      privileged: true
    volumeMounts:
      - name: aaos-cache
        mountPath: /aaos-cache
{{- if or .Values.localRepoHostPath .Values.localRepoPvcName }}
      - name: local-repo
        mountPath: {{ .Values.localRepoMountPath | quote }}
        readOnly: true
{{- end }}
    args:
      - bash "${PIPELINE_REPO_ROOT}/workloads/common/agentic-ai/ai-review/run_ai_review.sh"
{{- end }}
