{{/*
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
*/}}

{{/*
"<object> <sha1>" lines for the plugin mirror, from gerrit.plugins.mirrored.
*/}}
{{- define "gerrit.pluginMirror.list" -}}
{{- range .Values.gerrit.plugins.mirrored }}
{{ required "gerrit.plugins.mirrored[].object is required" .object }} {{ required "gerrit.plugins.mirrored[].sha1 is required" .sha1 }}
{{- end }}
{{- end }}

{{/*
Base URL of the plugin mirror Service.
*/}}
{{- define "gerrit.pluginMirror.baseURL" -}}
http://gerrit-plugin-mirror.{{ .Values.config.namespacePrefix }}gerrit.svc.cluster.local:8080
{{- end }}
