<!-- Copyright (c) 2026 Accenture, All Rights Reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

        http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License. -->

# Upgrade note: Terraform 1.14.2 and provider pins

Use this on an existing environment when moving onto the provider-pin change. It is not a greenfield install.

Terraform CLI must be `>= 1.14.2`. The KMS root and the workload roots now require that version, and their Google provider is pinned to `8.12.0`.

`terraform/env` uses the base module pins in `terraform/modules/base/version.tf`: Google and Google Beta `8.12.0`, Helm `3.3.0`, Kubernetes `3.6.0`, Docker `4.7.0`, and kubectl `1.19.0`. The VPC module in `terraform/modules/sdv-network/main.tf` is `18.3.1`, and the egress route `tags` value is the list `["egress-inet"]`.

Re-initialize each root so it downloads the pinned providers:

```bash
terraform -chdir=terraform/env init -upgrade
terraform -chdir=terraform/kms init -upgrade
terraform -chdir=workloads/cloud-workstations/terraform/cluster init -upgrade
terraform -chdir=workloads/cloud-workstations/terraform/config init -upgrade
terraform -chdir=workloads/cloud-workstations/terraform/workstation init -upgrade
terraform -chdir=workloads/android/pipelines/environment/mirror/terraform init -upgrade
```

The main Keycloak placeholder `s4` is moved in `terraform/modules/sdv-secrets/main.tf`. For each existing sub-environment, move its state before apply. Replace `<env>` with the sub-environment name from `sdv_sub_env_configs`:

```bash
terraform -chdir=terraform/env state mv \
  'module.base.module.sdv_secrets.google_secret_manager_secret_version.sdv_gsmsv_dont_use_git_value["s_<env>_keycloak_idp_client"]' \
  'module.base.module.sdv_secrets.google_secret_manager_secret_version.sdv_gsmsv_keycloak_idp_placeholder["s_<env>_keycloak_idp_client"]'
```

Skipping this destroys that sub-environment's secret version and publishes a new latest version set to the base64 of `dummy`.

Review `terraform plan` before apply.

Apply the Terraform `gce-creds` change and the Jenkins ExternalSecret together. `terraform/modules/sdv-sa-key-secret/main.tf` stores the provider's base64 private key, and `gitops/templates/jenkins-init.yaml` sets `decodingStrategy: Base64` on `gce-creds`. Until both are in place, Jenkins receives the wrong key bytes and GCE workers fail.

Rebuild the pipeline images on the next deploy. `tools/scripts/container-images/build.sh` and `tools/scripts/horizon-api/horizon-api-build-push-restart.sh` read image tags from `versions.yaml`.
