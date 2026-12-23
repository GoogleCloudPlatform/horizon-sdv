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

# Interfaces

This page is a reference for the interfaces between the module components: the Horizon API, the Module Manager API, and the contract by which a module learns which of its soft dependencies are enabled. For how the components fit together, see [Modularization Architecture](04_module-architecture.md).

## Table of Contents

- [Horizon API endpoints](#horizon-api-endpoints)
- [Module Manager endpoints](#module-manager-endpoints)
- [Write audit logs](#write-audit-logs)
- [Soft-feature contract](#soft-feature-contract)
- [Module-specific MODULE_CONFIG](#module-specific-module_config)

## Horizon API endpoints

The Horizon API is served at `https://<your-horizon-domain>/horizon-api`. Every `/v1` call needs a Keycloak bearer token for the `horizon` realm. The Swagger page (`/swagger`) and the OpenAPI document (`/openapi.json`) don't.

| Method and path | Minimum role | Purpose |
|---|---|---|
| `GET /v1/me` | viewer | The caller's name, role and capabilities. |
| `GET /v1/catalog` | viewer | Exposed templates of enabled modules, with their parameters, `requiredRole`, `requiredRoleReason` when the template sets one, and `submitWarning` when the template sets `horizon-sdv.io/submit-warning`. |
| `POST /v1/modules/{module}/workflowTemplates/{template}/submit` | developer, and the template's required role | Start a run. Body: `{"parameters": {"<name>": "<value>"}}`. Returns `202` once the event is dispatched to Argo Events. |
| `GET /v1/workflows/running` | viewer | Runs in progress. `limit` defaults to 50, maximum 500. |
| `GET /v1/workflows/history` | viewer | Finished runs. Takes `limit`, `continue` and filters such as `phase`; `continue` can't be combined with filters. |
| `GET /v1/workflows/{workflowName}` | viewer | Detail of one run, including archived log and artifact locations. |
| `GET /v1/workflows/{workflowName}/log` | viewer | Log stream as newline-delimited JSON. Takes `follow` (default `true`), `container` (default `main`) and `podName`. |
| `GET /v1/workflows/{workflowName}/downloadArtifact/{artifactName}` | viewer | Signed URL for an artifact (`durationSeconds`, default 600), or the bytes with `inline=true`. `nodeId` or `templateName` choose between steps that produced the same name. |
| `POST /v1/workflows/{workflowName}/abort` | developer for your own run, admin for any other | Stop a running workflow. |
| `DELETE /v1/workflows/{workflowName}` | admin | Delete a finished run. Argo Workflows garbage-collects its artifacts in GCS. The call waits until the workflow's finalizers are gone. |
| `GET /v1/artifacts/buckets` | viewer | The GCS buckets reachable through the API: the static `ARTIFACTS_ALLOWED_BUCKETS` allowlist plus `GCSBucket` resources, filtered by bucket-name rules and an optional project-id prefix. |
| `GET /v1/artifacts/buckets/{bucket}/objects` | viewer | Objects in a bucket by name. Takes `prefix`, `pageToken` and `limit` (1–1000). Proxied in-cluster to the storage-gcs module. |
| `GET /v1/storage-mirror/mirrors` | viewer | List managed mirrors and catalog-only entries. |
| `POST /v1/storage-mirror/mirrors` | admin | Create a mirror. `gc` and `firstRunSyncTimeout` apply to its first run only. |
| `GET /v1/storage-mirror/mirrors/{name}` | viewer | Get a mirror's configuration, status and catalog entry. |
| `PATCH /v1/storage-mirror/mirrors/{name}` | admin | Update mutable fields. |
| `DELETE /v1/storage-mirror/mirrors/{name}` | admin | Unregister a mirror. `purge=true&confirm=<name>` also deletes its data. `uid=<uid>` refuses a newer mirror with the same name (`409`). Without `purge`, `409` while a run deletes the data. |
| `POST /v1/storage-mirror/mirrors/{name}/sync` | admin | Request a sync. Returns the `requestId` to follow, plus the `runId` when it joined an active run. Optional body: `gc` and `syncTimeout` for this run only; `detail` names those that a joined run was not given. |
| `POST /v1/storage-mirror/mirrors/{name}/sync/cancel` | admin | Stop the active sync. |
| `GET /v1/storage-mirror/mirrors/{name}/status` | viewer | Get live sync progress and the pending request id. |
| `GET /v1/storage-mirror/mirrors/{name}/runs` | viewer | List runs for a mirror. |
| `POST /v1/storage-mirror/syncs` | admin | Sync selected mirrors or all mirrors (`{"all":true}`, optionally with `kinds`), optionally with `gc` and `syncTimeout` for these runs. Returns a `batchId` and the `requestId` of each mirror. |
| `GET /v1/storage-mirror/syncs/{batchId}` | viewer | State of such a batch: `running`, `succeeded` or `failed`, with counts and the result of each mirror. `404` when the batch is unknown or expired. |
| `POST /v1/storage-mirror/import` | admin | Bring catalog-only mirrors under module management. Body `{"mirrors":["<directory>",...]}` or `{"all":true}`; both or neither gets `400`, and an empty list counts as not given. `409` with `conflicts` when several directories lead to the same mirror name. |
| `GET /v1/storage-mirror/volume` | viewer | Get the shared volume's status, requested and actual capacity, usage and conditions. |
| `DELETE /v1/storage-mirror/volume` | admin | Destroy the volume and all mirror data. Requires `mirror.volume.allowDestroy=true` in Git and `confirm=<instance>`. `409` while runs are active or requested; `force=true` stops them. `202` while it runs: follow the conditions `VolumeDestroying` and `VolumeDestroyFailed` of `GET /v1/storage-mirror/volume`. Calling it again resumes. Until the volume is recreated, create, sync, import and purge get `409`. |
| `POST /v1/storage-mirror/volume/recreate` | admin | Create a new, empty volume after a destroy. Requires `confirm=<instance>`. `409` while the volume is not destroyed, while the old volume is still being destroyed, while its runs are still being stopped, or while mirrors exist. |
| `GET /v1/storage-mirror/config` | viewer | Get the effective module configuration. |

The minimum client roles apply when role checks are on, which is the default. `sdv_enable_role_checks` in `terraform.tfvars` controls them, see [Role Checks](../deployment_guide.md#role-checks) in the deployment guide; Terraform passes it to GitOps as `config.roleChecks`. Setting it to `false` turns off client role checks. That option is deprecated and is removed in the next major Horizon release. A caller's role is the highest ranked `horizon-api` client role in the token, `developer` or `admin`, and a signed-in caller with neither is a `viewer`. Each role includes the roles below it.

Horizon API proxies `/v1/storage-mirror/*` to the Storage Mirror module and returns `404` when the module is disabled. Reads need `viewer`. Writes (create, update, delete, sync, cancel, import, volume destroy and volume recreate) need `admin`, the `mirrors.admin` capability, because they use the shared mirror volume and can delete mirror data for everyone. Like every other route, the check follows `config.roleChecks`, and each write is written to the audit log with the action `mirrors.<verb>`; see [Write audit logs](#write-audit-logs) for the targets.

Submit has a further minimum, per template. `GET /v1/catalog` returns it as `requiredRole` (default `developer`) and as `requiredRoleReason` when the template sets one. The values come from the WorkflowTemplate annotations `horizon-sdv.io/required-role` and `horizon-sdv.io/required-role-reason`, read when the catalog is rebuilt. See [Who may submit an exposed template](05_creating-modules.md#2-who-may-submit-an-exposed-template). With role checks on, submit needs `developer` and then that role. A caller below it gets the 403 body below, with `requiredRole` set to the template's role and `reason` set to the annotation. A role that is not in the role order (`roles` on `GET /v1/me`) refuses every caller. With role checks off, the template role is not applied. The same catalog entry returns `submitWarning` when the template sets `horizon-sdv.io/submit-warning`; the Developer Portal shows that text above the submit form.

A caller below the minimum client role gets `403` with this body, which the portal and the CLI show as it is:

```json
{
  "error": "forbidden",
  "requiredRole": "admin",
  "currentRole": "developer",
  "reason": "Deleting removes the workflow record and its logs for everyone, including workflows you started."
}
```

Abort also depends on who owns the run. A run is yours when its `owner` is your token subject, and a developer can abort only their own runs. Every other run needs `admin`: another user's run, a run with no recorded owner, a run that a service account submitted in your name, and a run submitted before Horizon API took the owner from the token.

`GET /v1/me` returns the caller's `name`, `subject`, `role`, the role order (`roles`), whether role checks are on (`roleChecks`), and `capabilities`. Each capability is a row of the permission matrix with its `requiredRole` and whether the caller is `allowed`. The portal's **Your access** panel and the CLI read this list, so they show the same decisions that the endpoints enforce. The answer is computed from the token alone, with no call to Keycloak, Kubernetes or Module Manager.

Submissions record where they came from in the `horizon-sdv.io/submitted-from` label on the workflow. Set it with the `X-Horizon-Submitted-From` header: `api` (the default), `developer-portal`, `horizon-cli`, or `custom` together with your integration ID in `X-Horizon-Submitted-From-Detail`. A `horizonSubmittedFrom` parameter in the body overrides the header. The **Workflows visibility** setting in the portal filters runs by this label.

The submitter comes from the caller's verified access token, never from the request. Horizon API sets the `submittedBy` parameter to the token's `preferred_username`, and records the token subject (`sub`) as the workflow owner in the `horizon-sdv.io/submitted-by` annotation. Every sensor also stores the username in the `horizon-sdv.io/submitted-by-name` annotation; it is for display only and never decides access. A `submittedBy` parameter or `X-Horizon-Submitted-By` header sent by the client is ignored. The exception is a service account with the `horizon-api` client role `impersonate`: it may name a user in either of them, so a pipeline can attribute a run to a person, and the owner stays the service account. The running, history and detail responses return the owner as `owner`, and `startedBy` as the name to display: the `submitted-by-name` annotation, else the `submittedBy` parameter, else the owner.

Horizon API hands each submit to the Argo Events webhook, which has no token or role check of its own. A NetworkPolicy lets pods in the Horizon API and Argo Events namespaces and the Storage Mirror controller in the Horizon namespace reach that webhook on port 12000. It applies even when `config.enableNetworkPolicies` is false. The Argo Workflows server creates Workflows directly, without Horizon API's role checks or audit log, so only members of `administrators` can start, stop or delete runs there. Members of `developers` can sign in to it to view workflows, templates and logs.

## Module Manager endpoints

Module Manager is internal to the cluster. The Developer Portal reaches it through its proxy under `/developer-portal/api/mm/`, forwarding the signed-in user's token. A NetworkPolicy lets only the portal's pods reach the API; it applies even when `config.enableNetworkPolicies` is false.

Every call needs a Keycloak access token for the `horizon` realm with `horizon-api` in `aud`, whether or not role checks are on. Unlike Horizon API, this includes the Swagger page (`/swagger`) and the OpenAPI document (`/openapi.json`). A missing or invalid token, an ID token, or a token for another client gets `401`.

| Method and path | Minimum role | Purpose |
|---|---|---|
| `GET /modules` | viewer | All catalog modules with enabled state, dependencies and merged applications. |
| `GET /modules/{idOrName}` | viewer | One module. |
| `GET /modules/{idOrName}/status` | viewer | Argo CD sync and health of the module's Applications; the portal derives the status chip from it. |
| `GET /modules/{idOrName}/overview` | viewer | The module's overview HTML, fetched from its overview Service. `404` if the catalog has no overview Service for the module. |
| `POST /modules/{idOrName}/enable` | admin | Enable, with hard dependencies first. An optional `targetRevision` in the body pins the module. `409` "platform teardown in progress" while the root Argo CD Application is being deleted. |
| `DELETE /modules/{idOrName}/disable` | admin | Disable. `409` with `hardDependents` if an enabled module requires it. |
| `PUT /modules/{idOrName}/target-revision` | admin | Pin an enabled module to a ref. Body: `{"targetRevision": "<ref>"}`. |
| `DELETE /modules/{idOrName}/target-revision` | admin | Reset the module to the platform branch. |
| `GET /settings/workflows-visibility` | viewer | The **Workflows visibility** setting (`allowedSubmittedFrom`). |
| `PUT /settings/workflows-visibility` | admin | Change the **Workflows visibility** setting. |
| `GET /settings/storage-mirror-ui` | viewer | Whether the portal shows the **Mirrors** pages: `{"storageMirrorUi": <bool>}`. `false` when nothing is stored. |
| `PUT /settings/storage-mirror-ui` | admin | Change that setting. Same body; `400` without a boolean `storageMirrorUi`. |

The minimum roles apply when role checks are on, with the same `config.roleChecks` switch and role ranking as Horizon API; with them off, every signed-in caller can make every call. A caller below the minimum gets the same `403` body as from Horizon API, with a reason for the action: disabling, for example, says that it deletes the module's cloud resources for everyone. `GET /v1/me` lists these rules as the `platform.modules` and `platform.settings` capabilities.

Module Manager reads Keycloak's discovery document in the background, so its controller runs while Keycloak is unavailable. Until it has read it, every call with a token gets `503` with a `Retry-After` header, not `401`, so the portal doesn't sign the user out.

A module's applications are the catalog entry's `applications` list merged with child Argo CD Applications that carry the labels `horizon-sdv.io/module: <module>`, `horizon-sdv.io/app-role: child` and `horizon-sdv.io/expose: "true"`, and the annotation `horizon-sdv.io/portal-url`. See [Expose label](05_creating-modules.md#expose-label-catalog-and-portal-links).

## Write audit logs

Every write call to Horizon API and Module Manager emits one single-line JSON audit entry to container `stdout`, whether it succeeds, is refused (`401` or `403`), or fails (`4xx` or `5xx`). Read calls (`GET`) do not emit audit entries.

| Service | `action` | `target` |
|---|---|---|
| `horizon-api` | `workflows.submit` | `<module>/<template>` |
| `horizon-api` | `workflows.abort` | `<workflowName>` |
| `horizon-api` | `workflows.delete` | `<workflowName>` |
| `horizon-api` | `mirrors.create` | `mirrors` |
| `horizon-api` | `mirrors.update`, `mirrors.delete`, `mirrors.sync`, `mirrors.cancel` | `<name>` |
| `horizon-api` | `mirrors.sync` (batch) | `syncs` |
| `horizon-api` | `mirrors.import` | `import` |
| `horizon-api` | `mirrors.volume.destroy`, `mirrors.volume.recreate` | `volume` |
| `module-manager` | `modules.enable` | `<idOrName>` |
| `module-manager` | `modules.disable` | `<idOrName>` |
| `module-manager` | `modules.setTargetRevision` | `<idOrName>` |
| `module-manager` | `modules.resetTargetRevision` | `<idOrName>` |
| `module-manager` | `settings.update` | `workflows-visibility` or `storage-mirror-ui` |

Each entry contains:

- `audit` (`true`), `message`, `severity` (`INFO` for `2xx`, `WARNING` for `4xx`, `ERROR` for `5xx`) and `time` (when the call arrived, UTC RFC 3339).
- `user` (the caller's `preferred_username`, else token `sub`, or `""` when unauthenticated) and `role` (the caller's ranked role, or `""` when unauthenticated).
- `action`, `target`, `result` (`succeeded`, `denied`, `unauthorized` or `failed`) and `status` (HTTP status code).

A `target` longer than 512 bytes is cut and ends in `...`. A call whose handler panics is recorded as `failed` with status `500`.

On GKE, the logging agent parses each JSON line into Cloud Logging. It moves `severity` and `time` into the `LogEntry`'s `severity` and `timestamp`, shows `message` as the summary line and keeps the other fields in `jsonPayload`. There is no audit UI in the Developer Portal; search Cloud Logging directly, for example:

```text
resource.type="k8s_container"
jsonPayload.audit=true
```

Narrow by service with `resource.labels.container_name` (`horizon-api` or `module-manager`), or by `jsonPayload.user`, `jsonPayload.role`, `jsonPayload.action`, `jsonPayload.target` or `jsonPayload.result`.

## Soft-feature contract

A parent module learns which of its soft dependencies are enabled through the catalog field `softFeaturesPropagation`:

| Value | What the parent gets |
|---|---|
| `HelmValues` (default) | A `softFeaturesEnabled` map (`<dependency>: true\|false`) in the parent Application's Helm values. |
| `ConfigMap` | A ConfigMap named `horizon-sdv-soft-features-<module>` in each namespace listed in `softFeaturesConfigMapNamespaces`. |
| `HelmValuesAndConfigMap` | Both. |

The ConfigMap has two keys. `features.env` holds one `SOFT_FEATURE_ENABLED_<DEPENDENCY>=true|false` line per soft dependency, with the name upper-cased and `-` and `.` replaced by `_` (so `sample-soft` becomes `SOFT_FEATURE_ENABLED_SAMPLE_SOFT`). `soft-features.json` holds the same flags as JSON. Module Manager updates both whenever a soft dependency is enabled or disabled. The `sample` module mounts the ConfigMap into its hello-world pod; see `gitops/modules/sample-module/hello-world`.

## Module-specific MODULE_CONFIG

Module Manager passes the cluster `MODULE_CONFIG` to every module chart as `config`. It replaces the chart's `config` map as a whole; it doesn't merge. Configuration that only one module reads goes under `config.modules.<module-name>.*`, not into a new top-level key. Terraform sets the values in `terraform/modules/sdv-gke-apps/main.tf`, and `gitops/templates/module-manager.yaml` forwards them. Module names contain hyphens, so templates read them with `index`, for example `index .Values.config.modules "mtk-connect"`.

| Key | Set by | Purpose |
|---|---|---|
| `config.modules.mtk-connect.containerImage` | Terraform, from the `mtk-connect-module-app` image | Full image reference of the MTK Connect controller. The `mtk-connect` module's operator chart requires it. |