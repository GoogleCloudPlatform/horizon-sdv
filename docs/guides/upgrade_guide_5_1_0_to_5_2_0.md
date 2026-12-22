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

# Upgrade Guide: 5.1.0 to 5.2.0

This guide explains how to upgrade an existing Horizon SDV 5.1.0 environment to the next release. It currently covers
the changes of TAA-1593 (Storage Mirror module, project buckets moved to the `storage-gcs` module); extend it with the
other changes of the release before it is published.

This is a brownfield upgrade. It is not a greenfield install ([deployment_guide.md](../deployment_guide.md)). Review the
Terraform plan for **your** state before you apply.

## Table of Contents

- [Overview](#overview)
- [Prerequisites](#prerequisites)
- [Section #1 - Review the Terraform plan](#section-1---review-the-terraform-plan)
- [Section #2 - Hand the project buckets to storage-gcs](#section-2---hand-the-project-buckets-to-storage-gcs)
- [Section #3 - Optional Storage Mirror module](#section-3---optional-storage-mirror-module)
- [Related documentation](#related-documentation)

---

## Overview

- The project buckets `{project_id}-aaos` and `{project_id}-openbsw` are no longer Terraform resources. They are Config
  Connector `StorageBucket` resources of the `storage-gcs` module
  (`gitops/modules/storage-gcs-module/templates/kcc-buckets.yaml`) with `deletion-policy: abandon`. Terraform drops the
  former `module.sdv_gcs` and `module.sdv_gcs_openbsw` from its state with `removed { lifecycle { destroy = false } }`
  (`terraform/modules/base/main.tf`); the buckets and their data stay.
- The `StorageBucket` resources set `publicAccessPrevention: enforced`. Terraform never set it, so the live buckets
  change when Config Connector acquires them.
- On a **fresh** installation the two buckets exist only once `storage-gcs` has been enabled. Android and OpenBSW
  builds (Jenkins and the Argo `aaos-builder`) need them; `workloads-android` does not declare a dependency on
  `storage-gcs`, so enable `storage-gcs` first.
- New optional module `storage-mirror` (Storage Mirror). Terraform builds its images and passes
  `storageMirror.network` and `containerImages.storageMirrorModule` / `storageMirrorSync` to Module Manager. Horizon API
  1.2.0 adds `/v1/storage-mirror/*` and the capability `mirrors.admin` (role `admin`) for changing mirrors.
- Module Manager 0.3.12 adds the setting `storageMirrorUi` (`ModuleManagerState` CRD, `/settings/storage-mirror-ui`) and
  the portal a switch for it under Administration → Settings. It hides the portal's future Mirrors pages and is off in
  every environment until an admin turns it on. Nothing has to be done during the upgrade.
- There are no new `terraform.tfvars` keys.

## Prerequisites

Public access prevention blocks every `allUsers` / `allAuthenticatedUsers` grant on the two buckets. This release
assumes there are none. Check before you upgrade:

```bash
gcloud storage buckets get-iam-policy gs://<project_id>-aaos
gcloud storage buckets get-iam-policy gs://<project_id>-openbsw
```

If either policy lists `allUsers` or `allAuthenticatedUsers`, agree with the bucket owners how that access is replaced
(for example signed URLs through the `storage-gcs` API) before you continue.

## Section #1 - Review the Terraform plan

Run the deployment as usual (`deploy.sh` or `terraform plan` in `terraform/env`). In the plan:

- `module.base.module.sdv_gcs.google_storage_bucket.bucket` and
  `module.base.module.sdv_gcs_openbsw.google_storage_bucket.bucket` must be shown as **no longer managed by Terraform**
  (forget), not destroyed. Stop if the plan destroys either bucket.
- `sa9` (`gke-argo-workflows-sa`) gains the Workload Identity member `workflows/storage-mirror-sync` (the Storage Mirror
  workflow pods archive their step logs to the Argo Workflows bucket with it).

## Section #2 - Hand the project buckets to storage-gcs

1. Enable the `storage-gcs` module in the Developer Portal if it is not enabled. Until then the buckets exist but nothing
   manages them; builds keep working.
2. Wait until Config Connector reports both buckets ready:

   ```bash
   kubectl get storagebuckets -n <prefix>horizon
   ```

3. Check that public access prevention is on:

   ```bash
   gcloud storage buckets describe gs://<project_id>-aaos --format="value(public_access_prevention)"
   gcloud storage buckets describe gs://<project_id>-openbsw --format="value(public_access_prevention)"
   ```

   Both print `enforced`.

Disabling `storage-gcs` later leaves both buckets and their data in place (`deletion-policy: abandon`, Argo CD
`Delete=false,Prune=false`). Do not import them back into Terraform.

## Section #3 - Optional Storage Mirror module

Enable `storage-mirror` in the Developer Portal to replace the Jenkins `Android/Environment/Mirror` jobs. Prerequisites and
required values are in [gitops/modules/storage-mirror-module/README.md](../../gitops/modules/storage-mirror-module/README.md);
to reuse the Filestore instance of an existing Jenkins mirror, set `mirror.volume.existingInstance` (chart
`values.yaml`), and either set `mirror.adoptExisting: true` or bring the catalog entries under management with
`POST /api/v1/import` (`{"all":true}`) or `horizon mirror import --all`. Users who manage mirrors need the `admin` client role of `horizon-api` (members of the Keycloak
`administrators` group have it); `viewer` can read mirrors.

**If the module is already installed** from an earlier build: the default of `mirror.retention.gc` changed from `Aggressive` to
`None`. After the upgrade syncs no longer run `git gc`, unless the installation sets the value itself. Nothing else has to be
done; mirrors and their data are not touched. To keep the former behaviour, set `mirror.retention.gc: Aggressive`. To run it
only when it is needed, use `horizon mirror sync NAME --gc Aggressive`.

The import needs a selection now. Change scripts that call `POST /v1/storage-mirror/import` with an empty body, `{}` or an empty list
(400 now) to `{"all":true}`, and `horizon mirror import` without arguments to `horizon mirror import --all`. Update the CLI together with the
module: an older CLI sends `{}`. With `mirror.adoptExisting: true`, a mirror that is deleted without purge now stays deleted until it is
imported.

`DELETE /v1/storage-mirror/volume` works in steps now. It answers `202` while it runs, and the conditions of `GET /v1/storage-mirror/volume`
show the step. `force=true` is needed when a run is active or requested, no longer when mirrors exist: a script that relied on that `409` to
protect existing mirrors must check for mirrors itself. The README of the module describes the flow.

**If the Jenkins Sync Mirror job runs on a cron with `SYNC_ALL_EXISTING_MIRRORS`:** set `mirror.scheduleAll` in the module chart instead.
It takes a five-field cron in UTC. Replace Jenkins hashed values (`H`) with explicit minutes and hours; they are refused. The README of
the module describes the keys.

## Related documentation

- [gitops/modules/storage-gcs-module/README.md](../../gitops/modules/storage-gcs-module/README.md)
- [gitops/modules/storage-mirror-module/README.md](../../gitops/modules/storage-mirror-module/README.md)
- [docs/terraform.md](../terraform.md)
