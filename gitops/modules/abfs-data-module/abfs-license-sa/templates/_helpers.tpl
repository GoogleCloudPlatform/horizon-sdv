#
# Copyright (c) 2026 Accenture, All Rights Reserved.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#         http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

{{- define "abfsLicenseSa.ensureKubectl" -}}
# The image must include kubectl (cloudSdkImage of abfs-data-module). Nothing is installed at run time.
if ! command -v kubectl >/dev/null 2>&1; then
  echo "ERROR: kubectl is not available in the image; use a google-cloud-cli image that includes kubectl" >&2
  exit 1
fi
{{- end -}}
