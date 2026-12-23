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

# TAA-1593 Storage Mirror module: Low Level Design (as built)

**Implementation snapshot: 16 December 2026.** Code references use `3327ff7` on
`feature/cristian-lucan/TAA-1593-StorageMirrorModule`, including `main` at `4455adbc`.
This revision updates the 11 December `e9505e4e` attachment on
[TAA-2306](https://connected-products.atlassian.net/browse/TAA-2306). See the
[design and decision history](TAA-1593-storage-mirror-design.md) for rationale,
[test evidence](#165-validation-record) for the scope of validation and
[acceptance criteria](#18-acceptance-criteria) for outstanding decisions. This snapshot is not an SBX sign-off.

Verification markers:

- **verified by test** names the unit test (`TestName`), the envtest suite (`internal/crdtest`), the API-server
  scenario of the harness (`sim:` prefix, `run.sh --apiserver-only`) or the kind scenario (`run.sh`).
- **not verified at runtime** marks behaviour not covered by the local tests. Earlier SBX observations are
  identified separately; they do not validate the integrated branch.

Source references use paths relative to the repository root or these prefixes, with optional line ranges:

| Prefix | Path |
|---|---|
| `CTL/` | `terraform/modules/sdv-container-images/images/storage-mirror-module/storage-mirror-module-app/` |
| `AGT/` | `terraform/modules/sdv-container-images/images/storage-mirror-module/storage-mirror-sync/` |
| `CH/` | `gitops/modules/storage-mirror-module/` |
| `WF/` | `gitops/modules/storage-mirror-module/argo-workflows/` |
| `HAPI/` | `terraform/modules/sdv-container-images/images/horizon-api/horizon-api-app/` |
| `AUTH/` | `terraform/modules/sdv-container-images/images/shared/horizonauth/` |
| `KC/` | `terraform/modules/sdv-container-images/images/keycloak/keycloak-post-horizon-api/` |
| `CLI/` | `tools/horizon/` |
| `E2E/` | `tools/storage-mirror-e2e/` |
| `AAOS/` | `workloads/android/pipelines/builds/aaos_builder/helm/` |

## 1. Summary and scope

The module adds, as a Module Manager module named `storage-mirror`:

- Two CRDs in group `storagemirror.horizon-sdv.io/v1alpha1` (`CTL/api/v1alpha1/groupversion_info.go:26`):
  `StorageMirrorConfig` (singleton `default`) and `StorageMirror` (one per mirror).
- A controller (`storage-mirror-module-app`) that creates its REST API Secrets, a Config Connector `FilestoreInstance`,
  static PersistentVolumes and claims for the share, starts mirror runs by posting to the Argo Events webhook, derives
  mirror status from Argo Workflows and serves a REST API (`CTL/cmd/manager/main.go:46-167`).
- A workflow image (`storage-mirror-sync`) with `mirror-agent`, `git`, `git-lfs` and `repo` that runs create, sync,
  delete and volume initialisation inside Argo workflow pods (`AGT/cmd/mirror-agent/main.go:15-82`,
  `AGT/Dockerfile:29-55`).
- Four WorkflowTemplates, none exposed to the Horizon API catalog, and four Sensors
  (`WF/templates/workflowtemplates.yaml:14-18`, `WF/templates/sensors.yaml:14-108`).
- Two mirror kinds: `repo` (AOSP `repo init --mirror` / `repo sync`) and `git` (one bare repository), each with
  optional git-lfs (`AGT/internal/mirror/agent.go:380-428`, `AGT/internal/mirror/agent.go:631-658`).
- A Horizon API proxy at `/v1/storage-mirror/*` with seven reads and nine audited mutations. Reads use
  `platform.view` (`viewer`); mutations use `mirrors.admin` (`admin`) (sections 9.2 and 11.5).
- Horizon CLI command `horizon mirror` (`CLI/cmd/mirror/mirror.go:33-43`).
- The on-disk layout and catalog of the Jenkins mirror jobs (`/mnt/mirror-filestore-pvc/horizon-mirrors/<dir>`,
  `metadata.yaml`) (`CH/values.yaml:71-74`, `AGT/internal/catalog/catalog.go:15-38`).

Outside the module the change set also moves the GCS buckets `{project}-aaos` and `{project}-openbsw` from Terraform to
Config Connector in `storage-gcs-module` (section 12), lets `aaos-builder` mount the read-only mirror claim
(section 13), makes the Jenkins Sync All job skip non-`repo` catalog entries, and adds a default-off
`RUN_GARBAGE_COLLECTOR` parameter to the Jenkins Sync Mirror job (section 13).

Scope limit in code: the module renders only in the main environment (`CH/templates/_helpers.tpl:17-22`); every module
template is wrapped in that condition.

## 2. Architecture and components

```mermaid
flowchart LR
  subgraph horizon-api [ns horizon-api]
    HAPI[Horizon API<br/>/v1/storage-mirror/*]
  end
  subgraph horizon [ns horizon]
    CTRL[storage-mirror-module<br/>controller + REST :8443<br/>health :8080]
    SMC[(StorageMirrorConfig/default)]
    SM[(StorageMirror CRs)]
    CM[(ConfigMap storage-mirror-catalog)]
    FI[(FilestoreInstance storage-mirror)]
    SEC[(API token + TLS Secrets)]
  end
  subgraph argo-events [ns argo-events]
    ES[EventSource webhook<br/>:12000 /events/workflow]
    SEN[Sensors webhook-storage-mirror-*]
  end
  subgraph workflows [ns workflows]
    WT[WorkflowTemplates storage-mirror-*<br/>expose false]
    POD[workflow pods<br/>mirror-agent]
    PVCRW[(PVC storage-mirror-rw)]
    PVCRO[(PVC storage-mirror-ro)]
    AAOS[aaos-builder pods]
  end
  subgraph jenkins [ns jenkins]
    PVCJ[(PVC sdv-mirror-filestore-pvc)]
  end
  KCC[Config Connector] --> GCP[(Filestore instance)]
  CLIU[horizon mirror] --> HAPI
  HAPI -->|Bearer horizon-api, TLS| CTRL
  CTRL -->|POST workflow-dispatch| ES --> SEN -->|submit| WT --> POD
  CTRL -->|watch| POD
  POD -->|PUT progress, POST catalog| CTRL
  CTRL --> SMC & SM & CM & FI & SEC
  FI -.-> KCC
  POD --> PVCRW
  AAOS --> PVCRO
  PVCRW & PVCRO & PVCJ -.static PV.-> GCP
```

| Component | Namespace | Identity | Source |
|---|---|---|---|
| Controller Deployment `storage-mirror-module` (1 replica), Service, ServiceAccount | `{prefix}horizon` | SA `storage-mirror-module` | `CH/templates/deployment.yaml:15-136` |
| Overview nginx `mod-storage-mirror-overview` | `storage-mirror-overview` | default SA; `seccompProfile: RuntimeDefault`, no privilege escalation, capabilities `drop: ALL` plus `CHOWN`, `SETGID`, `SETUID`, `NET_BIND_SERVICE` (stock nginx starts as root on port 80) | `CH/templates/module-overview-http.yaml:18-134`, `CH/templates/module-overview-http.yaml:67-84` |
| Child Application `mod-storage-mirror-argo-workflows` | `argocd` | n/a | `CH/templates/application-argo-workflows.yaml:17-63` |
| WorkflowTemplates, semaphore ConfigMap, SA `storage-mirror-sync` | `{prefix}workflows` | SA `storage-mirror-sync` | `WF/templates/workflowtemplates.yaml:20-293` |
| Sensors | `{prefix}argo-events` | SA `sensor-submit-workflow` (baseline) | `WF/templates/sensors.yaml:20-108` |
| Horizon API proxy | `{prefix}horizon-api` | Keycloak user token, shared Horizon RBAC (`mirrors.admin` for writes) | `HAPI/internal/api/mirrors.go`, `HAPI/internal/api/access.go` |

Namespaces are `{namespacePrefix}horizon`, `workflows`, `jenkins`, `horizon-api`, `argo-events`
(`CH/templates/_helpers.tpl:24-42`).

## 3. Package layout

### 3.1 Module chart and catalog entry

| Item | Value | Source |
|---|---|---|
| Catalog entry | `name: storage-mirror`, `path: gitops/modules/storage-mirror-module`, overview service `mod-storage-mirror-overview` in `storage-mirror-overview`, `autoDisableWhenUnused: false` | `gitops/apps/module-manager/templates/module-catalog.yaml:130-136` |
| Soft dependencies | `workloads-android` lists `[mtk-connect, storage-mirror]`. `HelmValuesAndConfigMap` propagates the independent flags to Argo through Helm and to Jenkins through a ConfigMap. | `gitops/apps/module-manager/templates/module-catalog.yaml:81-90` |
| Parent chart | `storage-mirror-module` 0.1.0, appVersion 0.1.0 | `CH/Chart.yaml:15-20` |
| Child chart | `storage-mirror-module-argo-workflows` 0.1.0 | `WF/Chart.yaml:15-19` |
| CRDs | `CH/crds/storagemirrorconfigs.yaml`, `CH/crds/storagemirrors.yaml`, generated by `CTL/hack/update-crds.sh:26-44` (controller-gen v0.20.0) | `CH/crds/storagemirrors.yaml:14-24` |
| Templates | `storagemirrorconfig.yaml`, `deployment.yaml`, `rbac.yaml`, `network-policies.yaml`, `validating-admission-policy.yaml`, `application-argo-workflows.yaml`, `module-overview-http.yaml`, `_helpers.tpl` | `CH/templates/` |
| Child templates | `workflowtemplates.yaml`, `sensors.yaml`, `_helpers.tpl` | `WF/templates/` |
| Portal page | static `portal/overview.html` served by nginx | `CH/templates/module-overview-http.yaml:41-43` |
| Lint values | placeholder MODULE_CONFIG for `helm lint` / `helm template` outside the cluster (parent and child chart); never deployed | `CH/ci/lint-values.yaml:15-52`, `WF/ci/lint-values.yaml:15-21` |

The API Secrets are not chart templates; the controller creates them (section 11.2).

### 3.2 Images

| Image | Version in Terraform | Build | Runtime | Source |
|---|---|---|---|---|
| `storage-mirror-module-app` | 0.1.0 | `golang:${GO_VERSION}-bookworm`, `go build ./cmd/manager` | `gcr.io/distroless/static-debian12:nonroot` | `versions.yaml:95-96`, `terraform/modules/base/locals.tf:66-70`, `CTL/Dockerfile:15-34` |
| `storage-mirror-sync` | 0.1.0 | `golang:${GO_VERSION}-bookworm`, `go build ./cmd/mirror-agent` | `debian:12-slim` after `apt-get upgrade -y` (`AGT/Dockerfile:32-34`) + `git git-lfs python3 gnupg curl ca-certificates`, `repo` launcher verified with GPG key `8BB9AD79…5C65`, user `horizon-sdv-mirror-ops` (UID 1000) | `versions.yaml:97-98`, `terraform/modules/base/locals.tf:71-75`, `AGT/Dockerfile:17-55` |
| `horizon-api-app` | 1.2.0 | baseline | baseline | `versions.yaml:129-130`, `terraform/modules/base/locals.tf:162-166` |

Go modules: controller `storage-mirror-module` (go 1.27.0, controller-runtime v0.23.3, k8s.io/api v0.35.5,
robfig/cron v3.0.1, sigs.k8s.io/yaml v1.6.0) (`CTL/go.mod:15-28`); agent `storage-mirror-sync` (go 1.27.0,
creack/pty v1.1.24, gopkg.in/yaml.v3 v3.0.1) (`AGT/go.mod:15-23`). Both Dockerfiles take the Go image patch from the
`GO_VERSION` build argument (`CTL/Dockerfile:15-16`, `AGT/Dockerfile:17-18`), which Terraform passes to every image from
`tools.go.version` in `versions.yaml` (`terraform/modules/base/locals.tf:41`, `terraform/modules/base/main.tf:215-235`).

Image references reach the charts through MODULE_CONFIG `containerImages.storageMirrorModule` and
`containerImages.storageMirrorSync`: Terraform sets them on the root Application
(`terraform/modules/sdv-gke-apps/main.tf:563-564`) and `gitops/templates/module-manager.yaml` forwards them to Module
Manager (`gitops/templates/module-manager.yaml:83-84`).

## 4. CRDs

Both CRDs carry `argocd.argoproj.io/sync-options: Delete=false,Prune=false` (`CH/crds/storagemirrors.yaml:23`,
`CH/crds/storagemirrorconfigs.yaml:23`). Behaviour of Argo CD on module disable: **not verified at runtime**.

CEL and OpenAPI rules are applied to a real kube-apiserver 1.35 in **`internal/crdtest` `TestConfigCEL`,
`TestMirrorCEL`** (`CTL/internal/crdtest/crd_test.go:114-245`) and in the kind and API-server scenarios `CEL: ...`
(**verified by test**).

### 4.1 StorageMirrorConfig (`smc`)

Namespaced, status subresource, print columns Volume and Capacity. Rule: `self.metadata.name == 'default'`
(`CTL/api/v1alpha1/types.go:325-339`). The chart renders the single object `default` in `{prefix}horizon` with sync
wave 2 and no finalizer (`CH/templates/storagemirrorconfig.yaml:15-80`).

`spec.volume` (`CTL/api/v1alpha1/types.go:88-122`):

| Field | Type | Default | Validation | Used by |
|---|---|---|---|---|
| `resourceID` | string | `sdv-storage-mirror` | immutable | Filestore name (`CTL/internal/volume/volume.go:71-79`) |
| `existingInstance` | string | | immutable | replaces `resourceID` as the GCP instance name (`CTL/internal/volume/volume.go:72-74`) |
| `capacityGb` | int64 | (chart 2048) | required, 1024..102400; CEL `self < 10240 ? (self % 256 == 0 && self <= 9984) : self % 2560 == 0`; `self >= oldSelf` | instance and PV size (`CTL/api/v1alpha1/types.go:99-105`) |
| `tier` | string | `ZONAL` | | `CTL/internal/volume/volume.go:127-130` |
| `zone` | string | | required | instance location, CSI volume handle |
| `network` | string | | required | `projects/<project>/global/networks/<network>` (`CTL/internal/volume/volume.go:120-123`) |
| `reservedIpRange` | string | | | optional instance network field (`CTL/internal/volume/volume.go:124-126`) |
| `shareName` | string | `mirror` | | file share name (`CTL/internal/volume/volume.go:82-87`) |
| `allowDestroy` | bool | false | | Git half of the volume destroy (`CTL/internal/api/volume.go:176-178`) |

The capacity CEL rule is the same rule as `ValidateCapacity` (`CTL/internal/volume/volume.go:383-400`).
**Verified by test** `TestConfigCEL` (10000, 10496, 11000 rejected; 12800 accepted) and `TestValidateCapacity`.

`spec.layout` (`CTL/api/v1alpha1/types.go:124-134`), whole object immutable (`self == oldSelf`): `rootSubdir` (default
`horizon-mirrors`, pattern `^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`, so a single path component). The controller uses it as
the catalog root key (`CTL/internal/controller/config_controller.go:451-458`); mirror-agent derives the same key as the
basename of the root directory (`AGT/internal/catalog/catalog.go:57-58`). The pod mount path is not a CRD field; it is
the chart value `mirror.layout.mountPath` rendered into the WorkflowTemplates
(`CH/templates/application-argo-workflows.yaml:48`). **Verified by test** `TestConfigCEL` (`a/b` rejected).

`spec.defaults` (`CTL/api/v1alpha1/types.go:136-174`): `repo.{manifestUrl, manifestRef, manifestFile, syncJobs,
syncTimeout}` (`manifestUrl` pattern `^https://`, `CTL/api/v1alpha1/types.go:137-141`), `git.{branches, excludeRefs,
syncTimeout}`, `lfs` (enum `Disabled|Enabled|Auto`, default `Disabled`). Read by `dispatch.MirrorRunParams` (`CTL/internal/dispatch/dispatch.go:192-249`).

`spec.schedules[]` (`CTL/api/v1alpha1/types.go:176-186`): `name`, `cron`, `timeZone` (default `UTC`), `selector` (label
selector over StorageMirror labels; empty selects all). Read by the scheduler (section 5.4). The CRD does not validate
`cron`; the ConfigReconciler checks every schedule with `ValidateSchedules` and reports the result in condition
`SchedulesValid` (`CTL/internal/controller/config_controller.go:149-164`, `CTL/internal/controller/scheduler.go:265-294`).

`spec.scheduleAll` (`CTL/api/v1alpha1/types.go:188-211`), optional: one batch over all mirrors of some kinds (section 5.4).

| Field | Default | Validation in the CRD |
|---|---|---|
| `enabled` | false | needs a `cron` when true |
| `cron` | | at most 100 characters; a Jenkins `H` is refused with `Jenkins hashed cron (H) is not supported; use explicit minutes and hours (UTC)`. `THU` is allowed |
| `kinds` | `[repo]` | `repo`, `git`; not empty |
| `gc` | empty: `retention.gc` | `None`, `Auto`, `Aggressive` |
| `syncTimeout` | empty: the mirror, then the default of its kind | |

A refused value fails the Argo CD sync of the module with that message. What the CRD cannot check (five fields, values that
parse and fire, the timeout) is checked by `ValidateScheduleAll` and shown in condition `ScheduleAllValid`. An invalid block
starts nothing.

`spec.retention` (`CTL/api/v1alpha1/types.go:213-228`):

| Field | Default | Behaviour |
|---|---|---|
| `syncHistoryLimit` | 10 | length of `status.history` (`CTL/internal/controller/status.go:34-37`, `CTL/internal/controller/status.go:185-196`) |
| `pruneRefs` | | `pruneRefs` run parameter (`CTL/internal/dispatch/dispatch.go:200`) |
| `gc` | `None` (options: `Aggressive`, `Auto`, `None`) | `gc` run parameter, unless the request carries its own (section 5.3) (`CTL/internal/dispatch/dispatch.go:199`) |
| `staleAfterDays` | 14 | `Stale` condition (`CTL/internal/controller/status.go:89-98`) |

`spec.consumers` (`CTL/api/v1alpha1/types.go:230-263`): `jenkins.{enabled, namespace=jenkins,
claimName=sdv-mirror-filestore-pvc, readOnly}`, `workflows.{namespace=workflows, rwClaimName=storage-mirror-rw,
roClaimName=storage-mirror-ro}`.

`spec.adoptExisting` (`CTL/api/v1alpha1/types.go:280-282`): import catalog entries without a CR, except the
unregistered directories (section 5.7).

The Argo semaphore value (`mirror.concurrency.maxParallelSyncs`) is a chart value only and is not part of the CRD
(`CH/values.yaml:101-103`, `WF/templates/workflowtemplates.yaml:249-260`).

Status (`CTL/api/v1alpha1/types.go:285-323`): `observedGeneration`, `volume.{phase, instanceName, ip, capacityGb,
actualCapacityGb, usedBytes, availableBytes, usageReportedAt}`, `volumeInitRequestId`, `volumeInitRequestedAt`,
`unregisteredDirectories` (section 5.7), `conditions`.
`capacityGb` is the size set on the FilestoreInstance, `actualCapacityGb` the last size Config Connector has confirmed (section 5.6).

Every condition is set with `SetConfigCondition` and holds the fixed public message of its reason (section 9.1), never an error
text. Conditions set by the controller (`CTL/internal/controller/config_controller.go:133-293`,
`CTL/internal/controller/config_controller.go:372-404`):

| Type | Status / Reason |
|---|---|
| `VolumeReady` | `True/Ready`; `False/Provisioning`, `False/InstanceNotReady` (Config Connector reports `Ready=False`; its reason and message are in an Event, section 5.6), `False/InstanceError`, `False/Destroying`, `False/Destroyed` |
| `VolumeDestroying` | `True/<step>` of the volume destroy (section 9.1); absent otherwise |
| `VolumeDestroyFailed` | `True/<step>` after a failure; `True/DestroyNotAllowed`, `DestroyNotConfirmed`, `InstanceInUse` or `OtherInstance` while the destroy is paused; only during a destroy |
| `ConsumersReady` | `True/Bound`; `False/JenkinsClaimConflict`, `False/Error` |
| `ResizeAccepted` | `True/Steady`, `True/Resizing`, `False/ResizeRejected` |
| `VolumeInitialized` | `True/CatalogReported`; `False/Pending` |
| `SchedulesValid` | `True/Valid`; `False/InvalidSchedule` (a cron that does not parse or never fires, unknown time zone) |
| `ScheduleAllValid` | `True/Valid`, `True/Disabled`; `False/InvalidSchedule`; absent without `spec.scheduleAll` |

`status.volume.phase` values: `Provisioning`, `Ready`, `Destroying`, `Destroyed` (`CTL/internal/controller/config_controller.go:202-216`,
`CTL/internal/controller/destroy.go:193-222`).

### 4.2 StorageMirror (`smir`)

Namespaced, status subresource; rule `size(self.metadata.name) <= 63`; print columns Kind, Phase, Progress
(`.status.currentRun.progress.overallPercent`), Last-Sync (`CTL/api/v1alpha1/types.go:572-588`).

`spec` (`CTL/api/v1alpha1/types.go:387-420`), with rule `self.kind == 'Repo' ? !has(self.git) : (has(self.git) &&
!has(self.repo))` (`CTL/api/v1alpha1/types.go:384`):

| Field | Type | Default | Validation |
|---|---|---|---|
| `kind` | string | | required, `Repo` or `Git`, immutable |
| `directory` | string | (`metadata.name` at use) | pattern `^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`, immutable, `!= 'metadata.yaml'` |
| `repo.manifestUrl` | string | | pattern `^https://`, immutable |
| `repo.manifestRef`, `repo.manifestFile` | string | | |
| `repo.syncJobs` | int32 | | minimum 1 |
| `git.url` | string | | required, pattern `^https://`, immutable |
| `git.branches` | []string | | |
| `git.credentialsSecretRef.name` | string | | Secret in the workflows namespace; pattern `^storage-mirror-git-[a-z0-9]([-a-z0-9]*[a-z0-9])?$`, max 63 |
| `lfs` | string | `Inherit` | `Inherit`, `Disabled`, `Enabled`, `Auto` |
| `schedule` | string | `Inherit` | `Inherit`, `None` or a cron expression (not validated by the CRD; the API rejects one that does not parse or never fires, section 9.1) |
| `suspend` | bool | | |
| `syncTimeout` | string | | GNU timeout format, not validated by the CRD |
| `deletionPolicy` | string | `Retain` | `Retain` or `Delete` |

Sources: `CTL/api/v1alpha1/types.go:350-385` (repo, git, secret ref), `CTL/api/v1alpha1/types.go:387-420` (spec).
`DirectoryOrName()` returns `spec.directory` or `metadata.name` (`CTL/api/v1alpha1/types.go:603-609`). A `Repo` mirror
without `spec.repo` passes the CRD; the API and the controller then require a manifest URL and ref from the config
defaults (section 5.3).

`status` (`CTL/api/v1alpha1/types.go:533-570`): `observedGeneration`, `phase`, `catalogStatus`,
`lastSuccessfulSyncTime`, `lastHandledSyncRequest`, `pendingRequestId`, `pendingRequestAt`, `dispatch`, `lfsDetected`,
`currentRun`, `lastRun`, `history[]`, `batches[]`, `batchesDroppedUntil`, `conditions`.

`BatchMember` (`status.batches[]`, `CTL/api/v1alpha1/types.go:515-531`), the part of the mirror in one batch sync (section 5.3):
`batchId`, `requestedAt` and `size` (the same on every mirror of the batch), `requestId`, `workflowName`, `phase`, `message`.
The API leaves both batch fields out of the mirror views; `GET /syncs/{batchId}` answers for them.

`DispatchStatus` (`status.dispatch`, `CTL/api/v1alpha1/types.go:495-513`), the last attempt to start a run: `requestId`,
`syncRequest` (the `sync-requested-at` value it serves), `state` (`Sending`, `Sent`, `Failed`), `attemptedAt`, `failures`.

`RunStatus` (`CTL/api/v1alpha1/types.go:469-493`): `workflowName`, `template`, `requestId`, `batchId` (of the batch that started the run), `submittedBy`, `phase`,
`startedAt`, `finishedAt`, `message`, `progress`.

`Progress` (`CTL/api/v1alpha1/types.go:422-467`): `phase`, `state`, `attempt`, `maxAttempts`, `projectsDone`,
`projectsTotal`, `currentProject`, `refsUpdated`, `objectsReceived`, `objectsTotal`, `bytesReceived`, `bytesFreed`
(delete runs), `lfsObjectsDone`, `lfsObjectsTotal`, `phasePercent`, `overallPercent`, `elapsedSeconds`, `etaSeconds`,
`updatedAt`, `stale`, `message`.

Phases (`CTL/api/v1alpha1/types.go:43-48`): `Pending`, `Initializing`, `Syncing`, `Ready`, `Error`, `Deleting`.
Conditions: `Ready` (reason = phase), `Stale` (`Fresh`/`NotSyncedRecently`), `Dispatched` (True: `Dispatched`, `Folded`;
False: `DispatchFailed`, `RunNotStarted`, `Suspended`, `InvalidSpec`, `VolumeDestroyed`; section 5.3), `Deleted` (`DeleteFailed`)
(`CTL/internal/controller/status.go:89-103`, `CTL/internal/controller/requests.go:411-567`,
`CTL/internal/controller/mirror_controller.go:290-291`).

Labels and annotations used on CRs, Workflows and Secrets:

| Key | Where | Source |
|---|---|---|
| `storagemirror.horizon-sdv.io/data` | finalizer on every StorageMirror | `CTL/api/v1alpha1/types.go:65-66` |
| `horizon-sdv.io/module=storage-mirror` | Workflows, PVs, PVCs, FilestoreInstance, catalog ConfigMap, API Secrets | `CTL/api/v1alpha1/types.go:74`, `CTL/api/v1alpha1/types.go:81` |
| `storagemirror.horizon-sdv.io/mirror` | Workflows | `CTL/api/v1alpha1/types.go:75` |
| `storagemirror.horizon-sdv.io/request-id` | Workflows | `CTL/api/v1alpha1/types.go:76` |
| `storagemirror.horizon-sdv.io/batch-id` | Workflows of create and sync; empty unless a batch started the run | `CTL/api/v1alpha1/types.go:77-78` |
| `storagemirror.horizon-sdv.io/sync-batch` | StorageMirror annotation (JSON): the batch of one request, and the id of that request | `CTL/internal/controller/batch.go:39-40` |
| `storagemirror.horizon-sdv.io/kind` | StorageMirror (`repo`/`git`) | `CTL/api/v1alpha1/types.go:79`, `CTL/internal/api/mirrors.go:256` |
| `storagemirror.horizon-sdv.io/access` | PVs (`rw`/`ro`) | `CTL/api/v1alpha1/types.go:80`, `CTL/internal/volume/volume.go:276` |
| `storagemirror.horizon-sdv.io/sync-requested-at`, `sync-request-id`, `sync-requested-by`, `submitted-from` | StorageMirror annotations (sync or create request) | `CTL/api/v1alpha1/types.go:68`, `CTL/internal/controller/mirror_controller.go:45-57` |
| `storagemirror.horizon-sdv.io/sync-options-for`, `sync-gc`, `sync-timeout` | StorageMirror annotations: the options of one request, and its id | `CTL/internal/controller/options.go:27-34` |
| `storagemirror.horizon-sdv.io/created-by` | StorageMirror annotation | `CTL/api/v1alpha1/types.go:72` |
| `storagemirror.horizon-sdv.io/delete-request-id`, `delete-requested-by` | StorageMirror annotations (purge run ID and submitter) | `CTL/api/v1alpha1/types.go:69-71` |
| `storagemirror.horizon-sdv.io/imported-status`, `imported-by` | imported StorageMirror annotations | `CTL/internal/controller/status.go:27-28`, `CTL/internal/controller/import.go:198` |
| `storagemirror.horizon-sdv.io/volume-destroy-in-progress`, `volume-destroy-instance`, `volume-destroy-requested-by` | StorageMirrorConfig annotations: a destroy that has not finished, the name of the instance it was confirmed for, and who confirmed it (section 9.1) | `CTL/internal/controller/destroy.go:46-54` |
| `storagemirror.horizon-sdv.io/volume-destroyed` | StorageMirrorConfig annotation; never together with `volume-destroy-in-progress` | `CTL/internal/controller/config_controller.go:50-51` |
| `storagemirror.horizon-sdv.io/unregistered-directories` | ConfigMap `storage-mirror-catalog`, annotation (section 5.7) | `CTL/internal/controller/unregistered.go:30-32` |

## 5. Controller

### 5.1 Process

`main` (`CTL/cmd/manager/main.go:46-167`):

- Environment: `MANAGER_NAMESPACE` (default `horizon`), `WORKFLOW_NAMESPACE` (`workflows`), `JENKINS_NAMESPACE`
  (`jenkins`; empty disables the Jenkins claim cache), `GOOGLE_CLOUD_PROJECT`, `EVENTS_WEBHOOK_URL`,
  `HORIZON_API_NAMESPACE` (`horizon-api`), `API_TOKEN_SECRET` (`storage-mirror-module-api-token`), `API_TLS_SECRET`
  (`storage-mirror-module-api-tls`), `API_SERVICE_NAME` (`storage-mirror-module`), `API_TLS_ADDR` (`:8443`),
  `API_HTTP_ADDR` (`:8080`), `POD_NAMESPACE`, `TEST_NFS_SERVER`, `TEST_NFS_PATH` (`CTL/cmd/manager/main.go:48-71`,
  `CTL/cmd/manager/main.go:117-122`, `CTL/cmd/manager/main.go:145-155`).
- Before the manager starts, `secrets.Ensure` creates or reuses the API Secrets with an uncached client and returns the
  token map and server certificate (`CTL/cmd/manager/main.go:63-82`; section 11.2).
- Cache: default namespace is the controller namespace; PVCs are cached in the controller, workflows and Jenkins
  namespaces; Workflows (unstructured) in the workflows namespace only (`CTL/cmd/manager/main.go:83-101`).
- Leader election ID `storage-mirror-module.storagemirror.horizon-sdv.io`; metrics and probe servers disabled
  (`CTL/cmd/manager/main.go:102-107`).
- Registers `ConfigReconciler`, `MirrorReconciler` and the `Scheduler` runnable (`CTL/cmd/manager/main.go:123-138`).
- API server: `Client` and `Reader` are the manager client (cache reads), `APIReader` is the manager API reader
  (`CTL/cmd/manager/main.go:140-144`). Every read that a write or a dispatch decision depends on uses `APIReader`
  (`CTL/internal/api/server.go:48-85`; section 9.1).
- Starts the health server (`GET /health`) and the TLS API (min TLS 1.2, in-memory certificate) in goroutines before
  `mgr.Start`; both run independently of leader election (`CTL/cmd/manager/main.go:145-161`). The Deployment has 1
  replica (`CH/templates/deployment.yaml:26`).

### 5.2 Run dispatch through Argo Events

`dispatch.Dispatcher.Dispatch` (`CTL/internal/dispatch/dispatch.go:136-175`) posts JSON to `EVENTS_WEBHOOK_URL`
(chart: `http://webhook-eventsource-svc.{prefix}argo-events.svc.cluster.local:12000/events/workflow`,
`CH/templates/deployment.yaml:70-71`) with a 25 s timeout; non-2xx is an error. The webhook does not return a Workflow
name; the controller correlates runs by `requestId` (24 hex characters, `CTL/internal/dispatch/dispatch.go:93-98`).

Body (`CTL/internal/dispatch/dispatch.go:100-134`): `workflowTemplateName`, `workflowTemplateNamespace`,
`horizonModule=storage-mirror`, `horizonSubmittedBy`, `horizonSubmittedFrom` (default `api`) and one field per template
parameter except `horizonSubmittedFrom`. Values containing CR or LF are rejected; `requestId` is required.

Parameter order (shared with the chart; **verified by test** `TestParamOrderMatchesChart`):

| Template | Parameters (index 0..n) | Source |
|---|---|---|
| `storage-mirror-create`, `storage-mirror-sync` | 0 `horizonSubmittedFrom`, 1 `requestId`, 2 `mirror`, 3 `directory`, 4 `kind`, 5 `manifestUrl`, 6 `manifestRef`, 7 `manifestFile`, 8 `syncJobs`, 9 `gitUrl`, 10 `gitBranches`, 11 `gitCredentialsSecret`, 12 `lfs`, 13 `syncTimeout`, 14 `pruneRefs`, 15 `excludeRefs`, 16 `gc`, 17 `submittedBy`, 18 `useGitCredentials` | `CTL/internal/dispatch/dispatch.go:47-55`, `WF/templates/_helpers.tpl:21-23` |
| `storage-mirror-delete` | 0 `horizonSubmittedFrom`, 1 `requestId`, 2 `mirror`, 3 `directory`, 4 `confirm` | `CTL/internal/dispatch/dispatch.go:57-58`, `WF/templates/_helpers.tpl:24-26` |
| `storage-mirror-volume-init` | 0 `horizonSubmittedFrom`, 1 `requestId` | `CTL/internal/dispatch/dispatch.go:60-61`, `WF/templates/_helpers.tpl:27-29` |

`MirrorRunParams` (`CTL/internal/dispatch/dispatch.go:192-249`) merges the options of the request (`RunOptions`,
`CTL/internal/dispatch/options.go`), the mirror and the `StorageMirrorConfig` defaults, in this order of precedence:

| Parameter | Value |
|---|---|
| `mirror`, `directory`, `kind` | `metadata.name`, `DirectoryOrName()`, lower-case kind |
| `gc` | request → `retention.gc` → `None`; the mirror spec has no gc field |
| `pruneRefs` | `retention.pruneRefs` joined by `,` |
| `lfs` | `spec.lfs`, or `defaults.lfs` when `Inherit`/empty, else `Disabled`; lower case |
| git: `gitUrl`, `gitBranches`, `gitCredentialsSecret`, `excludeRefs`, `syncTimeout` | spec, `defaults.git.branches`, secret name, `defaults.git.excludeRefs`; timeout: request → spec → defaults → `6h` |
| `useGitCredentials` | `true` when the git mirror has `credentialsSecretRef`, else `false` (`CTL/internal/dispatch/dispatch.go:201-202`, `CTL/internal/dispatch/dispatch.go:222-224`); the templates choose the credentials step on it (section 7.2) |
| repo: `manifestUrl`, `manifestRef`, `manifestFile`, `syncJobs`, `syncTimeout` | spec → defaults; file → `default.xml`; jobs → 3; timeout: request → spec → defaults → `20h` |

`ValidateCreate` (`CTL/internal/dispatch/dispatch.go:177-190`) requires `gitUrl` for git, and `manifestUrl` and
`manifestRef` for repo, in the merged parameters of a create.

**Verified by test** `TestRunOptionPrecedence`, `TestMirrorRunParamsDefaults` (including `useGitCredentials` with and without a Secret),
`TestBodyCarriesEveryParameter`, `TestBodyRejectsMultiline`, `TestDispatchPosts`; kind scenarios `create repo mirror`,
`create git mirror`.

The shared EventSource and the Horizon API are distinct trust boundaries. The platform renders
`allow-webhook-ingress` independently of `config.enableNetworkPolicies` (`gitops/templates/argo-events.yaml`).
Network admission is not caller authentication. Section 11 describes the controls and section 18 tracks
the review decision for 2372-5. The controller does not adopt a Workflow without a matching CR (section 5.3).

### 5.3 MirrorReconciler

Watches StorageMirror, module Workflows in the workflows namespace (mapped to the CR named by the `mirror` label) and
a channel the REST API uses to wake it (`CTL/internal/controller/mirror_controller.go:133-156`).

Reconcile (`CTL/internal/controller/mirror_controller.go:158-226`):

1. CR not found: nothing happens. Workflows of a mirror without a CR (deleted, or posted straight to the webhook) are not
   adopted; `POST /api/v1/import` brings their catalog entry under management
   (`CTL/internal/controller/mirror_controller.go:172-176`).
2. List the mirror's Workflows (`ListRuns`, label `horizon-sdv.io/module=storage-mirror` and `mirror=<name>`, oldest
   first; `CTL/internal/controller/workflows.go:112-129`). While the outcome of a dispatch is open, the list is read from
   the API server instead of the cache.
3. `StorageMirrorConfig/default` missing: requeue after 1 minute.
4. Deletion timestamp set: delete handling (section 5.5).
5. Add the finalizer `storagemirror.horizon-sdv.io/data`.
6. `ComputeStatus` (below).
7. `serveRequest` (`CTL/internal/controller/requests.go:409-499`) starts at most one run: the create run if no
   `storage-mirror-create` run exists, phase is `Pending` and the mirror was not imported (no `imported-status`
   annotation); else a sync run if `sync-requested-at` differs from `status.lastHandledSyncRequest` (an *open* request).
   Request tracking is below.
8. Write status, then remove the options of a request that is done (`dropOptions`); requeue after the back-off of a failed dispatch, after 15 s while a run is current or pending, else after
   10 minutes.

Every write carries the resource version that was read. On a conflict nothing is written and the mirror is reconciled again
after 1 s, so the reconciler cannot overwrite a request that the API recorded in the meantime.

An imported mirror therefore waits for a sync request; the sync run creates the mirror when its directory is missing
(section 8.2). **Verified by test** `TestImportedUninitializedWaitsForSync`, `TestCreateNotDispatchedWithoutManifest`,
`TestWorkflowWithoutCRIsNotAdopted`; `sim: a create Workflow without a StorageMirror is not adopted`.

**Request tracking** (`CTL/internal/controller/requests.go`)

| Data | Written by | Meaning |
|---|---|---|
| annotations `sync-requested-at`, `sync-request-id` | API, scheduler (one patch) | The request. This patch alone makes it durable |
| annotations `sync-options-for`, `sync-gc`, `sync-timeout` | API (same patch; for a create in the new CR); removed by the reconciler | Options of that request only. Without options they do not exist |
| `status.pendingRequestId`, `pendingRequestAt` | API and scheduler after the annotations; reconciler | The accepted request that has no Workflow yet |
| `status.dispatch` | reconciler | The last attempt; saved as `Sending` before the event is posted |
| `status.lastHandledSyncRequest` | reconciler | `sync-requested-at` of the last request that was sent, folded or refused |

A request is handled in one of these ways; in each case `pendingRequestId` stops showing it in the same status write (after
a dispatch: when its Workflow is seen):

| Case | Result |
|---|---|
| Event accepted by the webhook | `lastHandledSyncRequest` set, `Dispatched=True/Dispatched`; pending until the Workflow with that request id is seen |
| Dispatch failed | Stays open and pending, `Dispatched=False/DispatchFailed`; the same id is sent again after 15 s, doubling per consecutive failure up to 5 min (`dispatch.failures`, reset by a success). The pause counts from the answer of the webhook. A restart or another event does not shorten it |
| A run the API did not know of is active | Folded into it, `Dispatched=True/Folded` with both ids |
| `spec.suspend`, sync request | Refused, `Dispatched=False/Suspended`. Suspending is also the way to drop a sync request whose dispatch keeps failing. It does not stop a create request: the create run of a suspended mirror is still dispatched and repeated |
| Create request not sent, and another run of the mirror appears (for example posted straight to the webhook) | Closed, `Dispatched=True/Folded`: the mirror no longer needs its create run. After a restart in the middle of a dispatch only after 2 minutes, because the event may have been sent |
| New mirror without manifest URL or ref (`ValidateCreate`) | Refused, `Dispatched=False/InvalidSpec`; the create run starts once the spec is complete |
| Sync sent, no Workflow within 2 minutes | Pending cleared, `Dispatched=False/RunNotStarted`. Not sent again: Argo Events may still deliver the event, and the late run is picked up as `currentRun`. A create or delete event is sent again with the same id |
| Mirror deleted | Dropped; with `purge` the delete request id takes its place |

Two API calls record a request, and the dispatch is a third step. What happens if the process or a call fails in between:

- *Annotations written, status not*: the client gets 202 with the id. `GET .../status` and `GET .../mirrors` derive
  `pendingRequestId` from the annotations (`PendingRequest`), so clients see no difference; the reconciler dispatches and
  writes the field.
- *Annotations not written*: the client gets an error and there is no request.
- *Restart after `Sending` was saved*: the event may or may not have been posted. For 2 minutes the controller only looks for
  a Workflow with the request id. If it finds one, the request is handled; otherwise the same id is sent again.
- *Stale cache or a second controller process*: saving `Sending` fails with a conflict, so nothing is posted.

Limit: Argo Events accepts an event without naming a Workflow. If it delivers one later than 2 minutes after a restart, or
accepts an event but answers with an error, a second Workflow with the same request id is possible. The per-mirror mutex
runs them one after the other.

The request id is the `sync-request-id` annotation. If somebody sets `sync-requested-at` by hand and leaves an id that was
already used, the controller writes a new one first. Submitter: `created-by` annotation for create, `sync-requested-by` for
sync, else `storage-mirror-module`. Submitted from: `submitted-from` annotation.

**Options of one run** (`CTL/internal/controller/options.go`). A create, sync or batch sync can set the gc and the timeout of
the run it asks for (section 9.1). They follow the life cycle of the request:

- `sync-options-for` holds the request id the options belong to. The reconciler uses them only for that id, so a later
  sync, a scheduled run or a request written by hand never gets them, even if they were left behind.
- They stay while the request is pending (back-off, restart, an event sent again with the same id) and while the mirror
  still needs its create run. They are removed after the status write that shows the request as done: its Workflow was
  seen, or it was folded, refused, reported as `RunNotStarted`, withdrawn or dropped with the mirror. A new request
  replaces them in its own patch.
- A request that joins a pending request or an active run does not change that run. The answer names the options that were
  not applied (section 5.4). If the reconciler folds a request, the `Dispatched=True/Folded` message does.

**Verified by test** `TestOptionsApplyToOneRequest`, `TestOptionsSurviveACrashDuringTheDispatch`,
`TestCreateOptionsApplyToTheFirstRunOnly`, `TestCreateOptionsWaitForAValidConfig`, `TestOptionsAreDroppedWithTheirRequest`,
`TestLeftOverOptionsAreNotUsed`; `sim: the retry sends the options; gc None wins over the module's Auto`, `sim: the next sync
uses the module gc and the mirror timeout again`.

**Batch of a request** (`CTL/internal/controller/batch.go`). A batch has no object of its own. Every mirror keeps its part in
`status.batches`, and all parts together are the batch.

- *New request:* the batch goes into annotation `sync-batch` in the patch that records the request, together with the request
  id. Both the status write of the API and the reconciler copy it to `status.batches` from there. The reconciler uses it only
  for that request id, so a later sync never gets it. A new request replaces or removes it, and it is removed together with
  the run options. It survives a failed dispatch, a repeated dispatch and a restart.
- *Pending request or active run already there:* the part follows that request or run and gets its result. *Suspended or being
  deleted:* the part is `Refused`. Both are one status write with an optimistic lock; on a conflict the mirror is read again (up
  to 4 times), so a batch cannot join a run that has just ended.
- `settleBatches` in `ComputeStatus` moves the part with its run and keeps the end result. From then on it depends neither on the
  Workflow TTL, nor on `syncHistoryLimit`, nor on newer requests of the mirror. A folded request hands its batch to the run it joined.

| `phase` | Meaning | Counts as |
|---|---|---|
| `Pending` | No Workflow yet, or the Workflow waits (semaphore, mutex). `message` tells when the event could not be sent | running |
| `Running` | The Workflow runs | running |
| `Succeeded` | | succeeded |
| `Failed`, `Error` | The Workflow failed or was cancelled | failed |
| `Refused` | Suspended or being deleted when the batch was requested | failed |
| `NotRun` | The request ended without a run (`InvalidSpec`, `Suspended`, `RunNotStarted`, withdrawn, mirror deleted), the Workflow was deleted before its result was seen, or no Workflow within 2 hours after `requestedAt` | failed |

The 2 hours end the wait when the webhook or the config is gone, so a batch cannot stay open for ever. They are applied when the
batch is read (`ExpireWait`); the request itself stays pending. If a run of the request starts after all, a `NotRun` part follows it.
So a batch can go from `failed` back to `running`. A batch requested through the API never leaves `succeeded` while its mirrors exist.
A `scheduleAll` batch can: when the controller restarts within an hour of the tick, it requests the batch again, and mirrors that were
created or resumed since the tick join it. A batch that had already succeeded then grows and is `running` until they are done.

**Verified by test** `TestBatchFollowsItsRun`, `TestBatchNoteOfAnEarlierRequest`, `TestBatchJoinsPendingAndActiveRuns`,
`TestFoldedBatchFollowsTheOtherRun`, `TestBatchWithoutARunEnds`, `TestBatchSurvivesRetryAndRestart`,
`TestBatchJoinRepeatsOnConflict`, `TestBatchesAreBounded`, `TestBatchExpiredWaitIsNotStored`; `sim: the events carry the batch id`.

The reconciler keeps an unsent request pending only while it would still send it: an open sync request, a mirror that needs
its create run (`needsCreate`, the condition `serveRequest` uses too) or a mirror being deleted. Everything else is closed
in `expirePending`, so an id cannot stay in `pendingRequestId` and block later syncs.

In addition the process remembers its own dispatches for up to 2 minutes
(`CTL/internal/controller/mirror_controller.go:76-117`), which also covers a status that was cleared by hand.
This guard and `status.dispatch.attemptedAt` start at the same second, the answer of the webhook (which may take up to
25 s), so they end together. If only the guard holds, a request waits and is looked at again after 1 s; it is not folded,
because a run may not exist.

**Verified by test** `TestDispatchFailureIsRetriedWithBackoff`, `TestCreateFailureIsRetriedWithTheSameID`,
`TestRestartAfterDispatchFindsTheRun`, `TestRestartAfterDispatchReadsRunsLive`,
`TestRestartAfterLostDispatchSendsTheSameID`, `TestSentSyncWithoutWorkflowIsReported`, `TestStaleReadDoesNotDispatch`,
`TestStatusWriteKeepsANewerRequest`, `TestLostStatusWriteKeepsTheRequest`, `TestFoldedAndRefusedRequestsAreClosed`,
`TestCreateReplacedByAnotherRunIsClosed`, `TestWithdrawnRequestIsClosed`, `TestSlowWebhookThenNewRequest`,
`TestSlowFailureKeepsThePause`, `TestLostCreateEventIsSentAgainInTime`, `TestLostOutcomeInTheSameProcess`,
`TestStatusClearedByHandDoesNotSendTwice`, `TestHandWrittenRequestGetsItsOwnID`, `TestParallelRequestsDispatchOnce`,
`TestParallelSyncPosts`,
`TestNewMirrorDispatchesCreateOnce`; API-server scenarios `sim: two parallel syncs dispatch one event`, `sim: the same
request id is sent again when the webhook is back`, `sim: a create request that failed to dispatch is closed when another
run creates the mirror`, `sim: the next sync of that mirror is dispatched`, `sim: sync while a request is pending is folded into it`.

`ComputeStatus` (`CTL/internal/controller/status.go:30-104`):

- A Workflow whose request ID equals `pendingRequestId` clears it; a sent request without a Workflow is dropped after 2
  minutes. A request that was not sent yet stays while it is still needed (request tracking above).
- Finished runs are upserted into `history` (newest first, limit `syncHistoryLimit`, default 10) and become `lastRun`
  if not older; a Succeeded create or sync updates `lastSuccessfulSyncTime`; the live progress entry is forgotten.
- The active run becomes `currentRun` with progress from the live store (section 8.5), else from Argo's `N/M` node
  progress marked `stale`, else the previous progress of the same run.
- Phase (`CTL/internal/controller/status.go:107-138`): active create → `Initializing`/catalog `syncing`; active delete
  → `Deleting`; other active run → `Syncing`/`syncing`; last run Succeeded → `Ready`/`ready`; last run not Succeeded →
  `Error`/`error`; `imported-status` annotation `ready` → `Ready`, `uninitialized` → `Pending`, other → `Error`;
  previous phase; else `Pending`/`uninitialized`. A deletion timestamp forces `Deleting`.
- `Ready` condition is True for `Ready`, or `Syncing` with a previous successful sync.

Status writes skip progress-only changes within 15 s (`statusChanged`,
`CTL/internal/controller/mirror_controller.go:394-420`): the status without progress and condition times is compared
with `apiequality.Semantic.DeepEqual`, so nested time pointers compare by value. **Verified by test**
`TestStatusChangedThrottlesProgressOnly`, `TestRunsDriveStatusAndProgress`,
`TestSyncRequestDispatchesAndDeduplicates`; kind scenarios `repo mirror reaches Ready`, `sync finishes Ready`,
`Syncing phase with fetch progress observed`, `cancelled run leaves phase Error`, `history keeps the run across the
restart`.

Run model (`CTL/internal/controller/workflows.go:35-97`): template from label
`workflows.argoproj.io/workflow-template` or `spec.workflowTemplateRef.name`; mirror and request ID from labels or the
`mirror`/`requestId` parameters; submitter from annotation `horizon-sdv.io/submitted-by`. `Active()` = phase empty,
`Pending` or `Running`.

### 5.4 Scheduler

`Scheduler` runs on the leader only (`CTL/internal/controller/scheduler.go:39-62`), ticks every minute, and on start
looks back one hour for missed ticks (`CTL/internal/controller/scheduler.go:64-87`). Each tick
(`CTL/internal/controller/scheduler.go:103-156`) skips suspended and deleting mirrors, computes the latest due time in
`(previous tick, now]` and, unless a run is current, pending or started at or after that time, calls `RequestSync` with
submitter `storage-mirror-scheduler` and submitted-from `api`. The tick reads the cache; `RequestSync` decides on the live
mirror, exactly as for an API request. While the volume is being destroyed or is destroyed (read live) a tick does nothing, and its
times are not made up for later.

**`spec.scheduleAll`** (`CTL/internal/controller/scheduler.go:158-198`): when its cron fired in the same window, the tick requests one
batch over the mirrors of the given kinds, with its `gc` and `syncTimeout` as run options.

- Suspended and deleting mirrors are left out. `schedule: None` switches off only the own schedule of a mirror; it is still part of
  `scheduleAll`. Use `suspend` to keep it out.
- It runs after the per-mirror schedules. A mirror whose own schedule fires in the same minute has a pending request then, and the
  batch joins it. A run that started at or after the tick, even one that has ended, also serves the batch. So there is one run; it keeps
  its own options.
- The batch id is derived from the tick time. A tick that is seen again (look-back after a restart, or a mirror that could not be
  asked) finds the same batch and asks only the mirrors that are not in it yet.
- Missed ticks: as for the per-mirror schedules, one hour of look-back and only the latest tick. If the module is restarted within an
  hour after `scheduleAll` was switched on, a tick from before that is served too.

The batch id is in the controller log (`scheduleAll fired`), in `batchId` of the runs (`/runs`) and on the Workflow label.

`DueAt` (`CTL/internal/controller/scheduler.go:207-263`): `schedule: None` → never; `Inherit`/empty → every config
schedule whose selector matches the mirror labels, in its `timeZone`; any other value is parsed as a 5-field cron (or
descriptor) in UTC. Parser: minute, hour, day of month, month, day of week, descriptors
(`CTL/internal/controller/scheduler.go:59`). An expression that never matches (for example `0 0 30 2 *`) makes the
cron library return the zero time; the tick loop stops there, so such a schedule yields no tick instead of blocking
the scheduler (`CTL/internal/controller/scheduler.go:243-263`).

`ValidateSchedule` (`CTL/internal/controller/scheduler.go:265-284`) rejects an expression that does not parse, has an
unknown time zone or has no next tick. The API applies it to the mirror `schedule` on create and update (section 9.1);
`ValidateSchedules` (`CTL/internal/controller/scheduler.go:286-294`) sets `SchedulesValid` on the config (section 4.1).

`RequestSync` (`CTL/internal/controller/requests.go:86-190`) is the only way a sync request is made (API and scheduler):

1. Read the mirror from the API server. Deleting or suspended: refuse. Active run or pending request: answer with its id, and
   with the requested options it was not given (`NotApplied`): for an active run every option of the request, for a pending
   request those that differ from its own.
2. Patch the annotations `sync-requested-at` (RFC 3339 nano), `sync-request-id`, `sync-requested-by`, `submitted-from`
   and the option and batch annotations with an optimistic lock. On a conflict start again at step 1 once: a request that won the race is then pending and its id is the
   answer. A second conflict is returned: the API answers 409; the scheduler tries that mirror again on its next tick (one
   minute later), as after any other failed request.
3. Patch `pendingRequestId`, `pendingRequestAt` and the batch in the status, only these fields and only while the request is open. A
   failure here is logged and does not fail the request.

**Verified by test** `TestDueAt` (including `0 0 30 2 *`), `TestValidateSchedule`,
`TestConfigReconcileFlagsNeverFiringSchedule`, `TestSchedulerUsesTheSamePath`, `TestSchedulerRepeatsAFailedRequest`,
`TestRequestSyncConflict`, `TestJoinedRequestKeepsItsOptions`, `TestScheduleAll`, `TestScheduleAllWithOwnSchedule`,
`TestScheduleAllRepeatsFailedMirrors`, `TestValidateScheduleAll`, `TestScheduleAllCondition`; `sim: scheduleAll starts a batch`,
`sim: the scheduled runs get the options of scheduleAll`. Scheduled runs on a cluster: **not verified at runtime**.

### 5.5 Finalizer and delete semantics

`reconcileDelete` (`CTL/internal/controller/mirror_controller.go:248-362`):

- `deletionPolicy` other than `Delete` (Retain): add the directory to `status.unregisteredDirectories` (section 5.7), then
  remove the finalizer. No Workflow runs; the data and catalog entry stay.
- `Delete`: if the `storage-mirror-delete` run with id `delete-request-id` Succeeded, take the directory off that list and remove the finalizer; if that run
  finished otherwise, set `Deleted=False/DeleteFailed` and look again in 1 minute; while it is active or was sent less than 2
  minutes ago, wait. While a create or sync is active, wait. Otherwise save a new `delete-request-id` annotation, then the
  pending status and phase `Deleting`, and only then dispatch `storage-mirror-delete` with `confirm = directory` and
  submitter = `delete-requested-by` annotation (else `storage-mirror-module`). A failed or lost dispatch is repeated with
  the same id (back-off as in section 5.3). An open sync request is dropped.
- `Delete` without a volume: while the volume is being destroyed no delete run is started, and the destroy releases the mirror; once it is
  destroyed (confirmed with a live read) the finalizer goes without a run. A `DELETE` without `purge` turns a purge into a Retain
  delete, but not while a delete run is active or was sent and has no Workflow yet (`PurgeActive`): releasing the mirror would not stop the
  run, so the API answers 409. The check reads the runs live, and the write has an optimistic lock, because the controller saves an attempt
  before it sends it. While the volume is being destroyed or is destroyed the mirror is released all the same.
- `DeleteFailed` goes when the next delete run starts, which the controller does by itself once the failed Workflow is cleaned up.
- Known limit: when the webhook accepts the event but no Workflow ever appears, the controller sends it again about every 2 minutes, and the
  API refuses to keep the data all that time. Way out: check that no `storage-mirror-delete` Workflow of the mirror is active, then set
  `spec.deletionPolicy` of the StorageMirror to `Retain` with kubectl.

The REST API sets `deletionPolicy` and `delete-requested-by` before deleting: `Retain` without `purge`, `Delete` with
`purge=true` and `confirm` equal to the name or directory (`CTL/internal/api/mirrors.go:572-659`).

**Verified by test** `TestDeleteRetainReleasesFinalizer`, `TestDeleteIDIsSavedBeforeDispatch`,
`TestDeleteAfterAFailedCreate`,
`TestDeletePurgeWaitsForDeleteRun` (submitter from `delete-requested-by`), `TestPurgeWithoutAVolume`, `TestCreateSyncDelete`;
API-server scenarios `sim: CR kept until the delete run succeeds`,
`sim: CR released after the delete run`, `sim: Retain delete releases the CR without a delete run`; kind scenarios
`retain delete removes the CR`, `retain delete keeps the data`, `purge: CR released after the delete run`,
`purge: directory removed`, `purge: catalog entry removed`.

### 5.6 ConfigReconciler and volume

Watches `StorageMirrorConfig`, module Workflows without a `mirror` label (volume-init), the `FilestoreInstance`
(unless the test driver is active) and the API wake channel (`CTL/internal/controller/config_controller.go:107-130`).
Only the object named `default` is reconciled (`CTL/internal/controller/config_controller.go:133-137`).

Reconcile (`CTL/internal/controller/config_controller.go:133-243`):

1. Annotation `volume-destroy-in-progress=true`: run the next pass of the destroy (section 9.1) and stop. Annotation
   `volume-destroyed=true`: `volume.phase=Destroyed` and no other volume field, `VolumeReady=False/Destroyed`; stop the runs of the module
   that still appear, look again after 1 minute, and stop. In both cases the conditions `ConsumersReady`, `ResizeAccepted` and
   `VolumeInitialized` and the last volume-init request are removed, because they describe the old volume.
   `POST /api/v1/volume/recreate` removes the `volume-destroyed` annotation.
2. Ensure the FilestoreInstance (below). Without `Ready=True` and an IP: `Provisioning`, requeue in 30 s. When Config
   Connector reports `Ready=False`, `VolumeReady` is `False/InstanceNotReady`, with its reason and message in an Event
   (`CTL/internal/controller/config_controller.go:199-214`, `CTL/internal/volume/volume.go:208-232`); otherwise
   `False/Provisioning`.
3. Ensure consumers: static PVs and claims (below).
4. Catalog: volume-init and usage (section 5.8).
5. Requeue after 1 minute while `VolumeInitialized` is not True, else after 5 minutes.

The config, the FilestoreInstance, the PVs, the claims and the catalog ConfigMap are read with `APIReader`: after a destroy and
recreate the cache can still hold the old objects, and the old address would go into the new PVs.

*Reconcile during a destroy.* A reconcile and a destroy pass hold the same lock (`lockVolume`). The destroy can also be confirmed while a
reconcile runs, or by another controller pod during a rollout. So `mayProvision` reads the config live before every write that creates or
changes the instance, a PV or a claim, before adoption and before the volume-init dispatch; the reconcile ends when a destroy has started
(`CTL/internal/controller/destroy.go:252-274`). `writeStatus` aligns the status with the annotations it reads right before the write.
**Verified by test** `TestReconcileUnderWayDoesNotProvisionAgain`, `TestDestroyPassAndReconcileDoNotOverlap`.

*Events.* `report` (`CTL/internal/controller/conditions.go:135-166`) writes the raw text behind a reason to the log and to a Warning
Event (`events.k8s.io/v1`) on the StorageMirrorConfig, with the reason of the condition as reason and its type as action, at most 1000
bytes. The same text of a reason gives a new Event after 30 minutes, a changed text after 10 minutes, so a reconcile loop does not flood the
namespace. The gate is in memory: a controller restart reports a problem once more.

*Capacity.* `status.volume.capacityGb` is the size in the spec of the FilestoreInstance, so it has the new value as soon as a resize
is requested. `actualCapacityGb` takes that size only while Config Connector reports `Ready=True` for the current generation
(`status.observedGeneration`; without that field `Ready=True` is enough) (`ActualCapacityGb`,
`CTL/internal/volume/volume.go:185-193`). While a resize runs or fails it keeps the last confirmed value. It is absent until the
instance was ready once and after a destroy. With the test driver it is the size of the config. How Config Connector sets
`observedGeneration` during a resize of a real instance: **not verified at runtime**.

`ensureInstance` (`CTL/internal/controller/config_controller.go:245-301`): `ValidateCapacity`
(`CTL/internal/volume/volume.go:383-400`: 1024..102400; below 10240 a multiple of 256 and at most 9984; from 10240 a
multiple of 2560). Missing instance → create. Larger `capacityGb` → update `spec.fileShares[0].capacityGb`
(`ResizeAccepted=True/Resizing`); smaller → `ResizeRejected`, capacity unchanged. The controller also reconciles
its KCC annotations independently of capacity (`SyncFilestoreAnnotations`, `CTL/internal/volume/volume.go:144-165`).
This does not change the immutable `spec.projectRef` of an existing instance.

FilestoreInstance object (`CTL/internal/volume/volume.go:108-142`): `filestore.cnrm.cloud.google.com/v1beta1`, name
`storage-mirror` in the controller namespace, annotations `cnrm.cloud.google.com/project-id`,
`cnrm.cloud.google.com/deletion-policy: abandon`, and `cnrm.cloud.google.com/state-into-spec: merge`. Horizon sets
cluster `stateIntoSpec: Absent` (`gitops/templates/config-connector-init.yaml:203`); the per-resource `merge` annotation
is a deliberate exception so the controller can obtain the Filestore IP from KCC. Earlier SBX QA confirmed
volume readiness after this change, not which of the supported IP fields was populated (section 16.5).
Spec: `projectRef.external=<GOOGLE_CLOUD_PROJECT>`, `resourceID`,
`location=zone`, `tier`, `fileShares[{name, capacityGb}]`,
`networks[{networkRef.external, modes:[MODE_IPV4], reservedIpRange?}]`. The IP is read from the first `ipAddresses`
entry under `status.observedState.networks`, `status.networks` or `spec.networks`
(`CTL/internal/volume/volume.go:243-263`). **Verified by test** `TestFilestoreInstanceAbandonAndShape`,
`TestInstanceIPAndReady`, `TestSyncFilestoreAnnotations`, `TestConfigReconcileSyncsFilestoreAnnotations`,
`TestConfigReconcileCreatesInstanceThenClaims` (also asserts `projectRef`, `state-into-spec` and the
`InstanceNotReady` condition), `TestRawErrorsGoToEventsOnly`, `TestReportKeepsEventsShort`, `TestConsumerErrorsArePublicSafe`,
`TestCapacityRequestedAndActual`, `TestActualCapacityGb`, `TestDestroyedVolumeLeavesNoOldState`, `TestVolumeIsReadLive`; `sim: the
cause is in an Event of the StorageMirrorConfig`. `FilestoreInstance` does not take the project from the `project-id` annotation: without
`spec.projectRef` Config Connector used the namespace name (`horizon`) as the project and failed with a 403 on SBX
(TAA-2522); `projectRef` fixes that part.

Consumers (`CTL/internal/volume/volume.go:90-106`):

| PV | Claim | Access | Condition |
|---|---|---|---|
| `storage-mirror-workflows-rw` | `workflows/storage-mirror-rw` | RWX | always |
| `storage-mirror-workflows-ro` | `workflows/storage-mirror-ro` | ROX, CSI `readOnly` | always |
| `storage-mirror-jenkins` | `jenkins/sdv-mirror-filestore-pvc` | ROX if `jenkins.readOnly`, else RWX | `jenkins.enabled` |

PV (`CTL/internal/volume/volume.go:266-294`): capacity `<capacityGb>Gi`, reclaim `Retain`, storage class
`storage-mirror-static` (binding key, no provisioner), pre-bound `claimRef`, CSI driver `filestore.csi.storage.gke.io`,
volume handle `modeInstance/<zone>/<instance>/<share>`, attributes `ip`, `volume=<share>`. Claim
(`CTL/internal/volume/volume.go:354-375`): same class, `volumeName` = PV, request `ClaimRequestGb` (1024 GiB) whatever
the share size, module label. The claims bind statically by `volumeName`, so the request is only a lower bound for
binding; Kubernetes does not resize statically bound claims, so only the PV follows a resize
(`CTL/internal/volume/volume.go:53-56`).

`ensureConsumers` (`CTL/internal/controller/config_controller.go:303-333`): an existing claim without the module label
is reported as a conflict (`ConsumersReady=False/JenkinsClaimConflict`) and left untouched; an existing PV without the
module label is an error; an existing PV gets its capacity updated (`CTL/internal/controller/config_controller.go:335-370`);
claims are created only when missing. `ensurePV` clears the UID in the `claimRef` of a PV only when the `claimRef` has the namespace and name of
the configured claim, and this claim does not exist or has another UID: Kubernetes would not bind the PV to a new claim of that name
otherwise. This happens when a destroy is broken off (section 9.1). In every other case the `claimRef` stays as it is.

*Claim name or namespace changed in Git* (`consumers.workflows`, `consumers.jenkins`): the old claim stays Bound and is not deleted; the new
claim is created and stays Pending, because the PV is still reserved for the old one. `ConsumersReady` is `True/Bound` all the same: it does not
look at the phase of the claims. After undoing the change everything is as before, except that the Pending claim is left over.
**Verified by test** `TestRenamedClaimKeepsItsPV`, `TestPVOfAReplacedClaim`, `TestModuleEnabledAgainDuringADestroy` (all without a PV controller), `TestConsumersAndPV` (claim request fixed at 1Ti while the PV
is 20Ti), `TestConfigReconcileCreatesInstanceThenClaims` (foreign Jenkins claim untouched); kind scenarios `Jenkins claim
sdv-mirror-filestore-pvc is Bound`, `Jenkins PV is read-only`.

Test volume driver: with `TEST_NFS_SERVER` set, no FilestoreInstance is created or watched, `instanceName=test-nfs`,
and PVs use an `nfs:` source (`CTL/internal/controller/config_controller.go:178-184`,
`CTL/internal/controller/config_controller.go:316-319`, `CTL/internal/volume/volume.go:332-351`). The chart never sets
it (`CH/templates/deployment.yaml:57-79`). **Verified by test** `TestConfigReconcileTestNFSDriver`; used by both harness
modes.

### 5.7 Import

`Import` (`CTL/internal/controller/import.go:152-165`) creates a `Retain` StorageMirror for the selected catalog entries: the given
directories, or all. It lists the mirrors live and sorts the selection first (`CTL/internal/controller/import.go:107-150`). Skipped, with a
reason: `AlreadyManaged`, `Deleting` (the mirror still exists), `NotInCatalog`, `NoRepositoryURL` (`git` entry without
`repository_url`) and `Invalid` (refused by the CRD). Name: `CRName(dir)` (lower case, invalid characters to `-`, at most 63, fallback
`mirror`; `CTL/internal/controller/import.go:36-47`). When two selected directories have the same name, or a mirror of another directory
already has it, nothing is imported and the conflicts are returned. A mirror created between this check and the import can still cause a
conflict; the import then ends, and `imported` lists what was created before.

Spec from the entry: `type git` → `Git{url=repository_url, branches}`, else
`Repo{manifest_url, manifest_ref, manifest_file, repo_sync_jobs}` (`repo_sync_jobs` that is not an int32 of at least 1
becomes 0, the default); annotations `imported-status=<status>`, `created-by`,
`imported-by=<source>` (`CTL/internal/controller/import.go:49-76`). `POST /api/v1/import` calls `Import` (source `api:<user>`). With
`adoptExisting` the ConfigReconciler calls `Adopt` (source `adoptExisting`, `CTL/internal/controller/import.go:167-191`), which takes every entry
except the unregistered ones; a name conflict leaves out only the directories concerned and is logged. Imported mirrors are never created
automatically (section 5.3).

**Verified by test** `TestImportCreatesRetainCRs`, `TestImportedUninitializedWaitsForSync`; kind `import brings it back
under management`.

*Unregistered directories.* A mirror deleted without purge leaves its catalog entry, and `adoptExisting` would create the mirror
again. `status.unregisteredDirectories` of the config lists these directories; adoption skips them
(`CTL/internal/controller/unregistered.go:73-84`, `CTL/internal/controller/unregistered.go:86-91`).

| Entry | When |
|---|---|
| added | by `DELETE /api/v1/mirrors/{name}` before the CR is deleted, and by the finalizer before it is released. The finalizer covers deletes with kubectl and removals from Git. Not while the volume is being destroyed or is destroyed |
| removed | when a mirror with the directory gets its finalizer (created by the API, kubectl or Git, or imported), by the import itself, after a successful purge, and all entries by `POST /api/v1/volume/recreate` |

If the list cannot be written, the API answers with an error and deletes nothing; if the delete then fails, the entry is removed again
(an entry of an existing mirror has no effect). A CR deleted with kubectl before its first reconcile has no finalizer and is not listed.
Writes use an optimistic lock on a live read and are repeated on a conflict (`CTL/internal/controller/unregistered.go:93-117`). The
ConfigReconciler replaces the rest of the status and takes the list that it reads right before its write. Adoption reads the mirrors first and the
list after them, both live, so a delete in between is seen in one of the two. An entry whose directory leaves the catalog in another way stays
on the list.

*Module disable.* Module Manager deletes the parent Application, which has the Argo CD resources finalizer, and Argo CD then deletes
`StorageMirrorConfig/default` with its status (section 15.4). So the list has a copy: annotation
`storagemirror.horizon-sdv.io/unregistered-directories` (a JSON list) on ConfigMap `storage-mirror-catalog`, which the controller creates and a
disable leaves in place. The copy is written first and it is the one that counts; the ConfigReconciler writes it into the status of the new
config, and adoption reads it directly (`CTL/internal/controller/unregistered.go:30-71`). A catalog report keeps the annotation. Before the
first report there is no ConfigMap: the list is then in the status only, and the first reconcile after the report copies it. A volume destroy or
recreate deletes the ConfigMap with the list. Limit: the list is lost when the ConfigMap and the config are both deleted.

**Verified by test** `TestUnregisteredSurvivesModuleDisable`, `TestDeletedMirrorIsNotAdoptedAgain`, `TestConfigStatusWriteKeepsUnregistered`,
`TestUnregisteredEditRetriesOnConflict`, `TestUnregisteredEntryIsRemoved`, `TestDeleteWithoutPurgeUnregisters`,
`TestFailedDeleteLeavesNoEntry`, `TestRecreateClearsUnregistered`, `TestImportConflictsImportNothing`, `TestImportConflictWhileCreating`,
`TestAdoptLeavesOutConflicts`, `TestImportSkipsMirrorBeingDeleted`, `TestImportContract`, `TestImportAllIgnoresAnEmptyList`; `sim: adoptExisting takes the catalog entries over`
and the checks after it (`sc_sim_import`).

### 5.8 Catalog snapshot

The agent is the only writer of `metadata.yaml` (section 6). The controller keeps the last report in ConfigMap
`storage-mirror-catalog` in its namespace with keys `metadata.yaml`, `usage.json`, `reportedAt` (RFC 3339)
(`CTL/internal/catalog/catalog.go:36-42`, `CTL/internal/catalog/catalog.go:104-156`), written by
`POST /internal/v1/catalog` after the YAML parses with the configured root key (`CTL/internal/api/volume.go:395-433`). While the volume is being destroyed or is destroyed a
report gets 409: a run that was still active would restore the catalog of the old volume.

`Store` (`CTL/internal/catalog/catalog.go:107-127`) reads the ConfigMap live and repeats a conflicting write up to 3 times, each time
after a new read. A snapshot received later than its own stays, and a ConfigMap deleted in the meantime (volume destroy) is not created
again. If the conflict remains, the answer is 409 with `Retry-After: 1`. The agent repeats a 409 only with that header (section 8.5).
**Verified by test** `TestStoreRetriesOnConflict`, `TestStoreDoesNotRestoreDeletedCatalog`, `TestCatalogConflictIsMarkedTransient`.

While the ConfigMap does not exist, `VolumeInitialized=False/Pending` and `maybeVolumeInit`
(`CTL/internal/controller/config_controller.go:406-449`) dispatches `storage-mirror-volume-init` with submitter
`storage-mirror-module` unless a volume-init run is active or the last request is younger than 2 minutes (no Workflow
with its ID seen) or 15 minutes (Workflow seen) (`CTL/internal/controller/config_controller.go:53-59`). When the
ConfigMap exists: `VolumeInitialized=True/CatalogReported`; `usage.json` sets `status.volume.usedBytes`,
`availableBytes`, `usageReportedAt`. The volume destroy deletes the ConfigMap (section 9.1).

**Verified by test** `TestVolumeInitLostDispatchIsResent`, `TestCatalogReportAndUnmanagedList`,
`TestCatalogReportOfADestroyedVolumeIsRefused`; `sim: volume-init dispatched once`; kind `volume-init reported the catalog (VolumeInitialized=True)`.

## 6. Storage and on-disk layout

Paths (`AGT/internal/mirror/config.go:105-106`, `AGT/internal/mirror/config.go:132-139`, `CH/values.yaml:71-74`):

| Path | Content |
|---|---|
| `/mnt/mirror-filestore-pvc` | share root, group 1000 with setgid (volume-init) |
| `/mnt/mirror-filestore-pvc/horizon-mirrors/` | root subdirectory |
| `…/horizon-mirrors/metadata.yaml` | catalog |
| `…/horizon-mirrors/<directory>/` | one mirror; `repo`: `.repo/` plus bare project repositories; `git`: one bare repository |
| `…/horizon-mirrors/.storage-mirror/catalog.lock` | flock file |
| `…/horizon-mirrors/.storage-mirror/progress/<directory>.json` | last progress snapshot of a run |

Volume-init permissions step (`WF/templates/workflowtemplates.yaml:218-244`), as root in the platform Alpine image
(`config.alpine.image:tag`, passed to the child chart as `alpineImage`, `CH/templates/application-argo-workflows.yaml:42-43`,
`WF/templates/workflowtemplates.yaml:223`): `chown :1000` and
`chmod g+ws` on the share root, create `.storage-mirror/progress`, `chown -R :1000` the root subdirectory,
`chmod -R g+ws .storage-mirror`, `chmod g+ws` the root subdirectory.

### 6.1 metadata.yaml

Format (`AGT/internal/catalog/catalog.go:15-38`, `AGT/internal/catalog/catalog.go:187-207`): one top-level key equal to
the root subdirectory name (`horizon-mirrors`), one mapping per mirror directory, every value a YAML string (`!!str`),
two-space indent; an empty root is written as `{}`. Unknown keys and key order are preserved (yaml.v3 node tree). Writes
run under an exclusive `flock` on `catalog.lock` (polled every 0.5 s, 5-minute timeout) and replace the file atomically
through a temp file, `fsync`, `chmod 0664` and `rename` (`AGT/internal/catalog/catalog.go:219-288`).

Keys written by the agent (`AGT/internal/mirror/agent.go:167-220`, `AGT/internal/mirror/agent.go:229-237`,
`AGT/internal/mirror/agent.go:268-279`, `AGT/internal/mirror/agent.go:476-481`, `AGT/internal/mirror/agent.go:520-523`,
`AGT/internal/mirror/agent.go:724-728`):

| Key | Kind | Written | Value |
|---|---|---|---|
| `name` | both | entry creation | directory |
| `type` | both | entry creation | `repo` or `git` |
| `manifest_url` | repo | entry creation | manifest URL |
| `manifest_ref`, `manifest_file`, `repo_sync_jobs` | repo | creation and after init; `repo_sync_jobs` also lowered on retry | strings |
| `repository_url` | git | entry creation | upstream URL |
| `branches` | git | creation and after init | comma-separated patterns |
| `status` | both | `uninitialized` on creation, `syncing` per fetch attempt, `ready` on success, `error` on failure | |
| `last_successful_sync_time` | both | `""` on creation, then on success | `date(1)` layout `Mon Jan _2 15:04:05 MST 2006` in UTC |
| `created_by` | both | entry creation | `SM_SUBMITTED_BY` or `storage-mirror-module` |
| `managed_by` | both | every run | `storage-mirror-module` |
| `lfs` | both | every run | `disabled`, `enabled` or `auto` |
| `last_run_id` | both | every run | Workflow name of the run that wrote the entry last (section 8.2) |
| `last_sync_attempt_time_rfc3339` | both | each fetch attempt | RFC 3339 UTC |
| `last_successful_sync_time_rfc3339` | both | on success | RFC 3339 UTC |

Delete removes the whole entry. The first group of keys (`name` … `created_by`) is the set the Jenkins scripts write
(`workloads/android/pipelines/environment/mirror/utils/utils.sh:333-342`).

**Verified by test** `TestRoundTripKeepsJenkinsFormat`, `TestSetKeepsOrderAndQuotesNumbers`, `TestEmptyRootFromJenkins`,
`TestUpdateCreatesAndRewritesAtomically`; kind `catalog entry in Jenkins format (type repo, status ready, created_by)`
and the `metadata.yaml` captured from NFS in a kind run (section 16.3). `flock` on NFS: kind `flock on the NFS share
blocks a second locker` (**verified by test**; kind nodes share the host kernel, so locking between two separate NFS
clients is **not verified at runtime**).

## 7. Workflows and Sensors

### 7.1 Common pod settings

From `WF/templates/_helpers.tpl:31-165`:

- Workflow metadata: label `horizon-sdv.io/module=storage-mirror`; `labelsFrom` `request-id` ←
  `workflow.parameters.requestId` and (not for volume-init) `mirror` ← `workflow.parameters.mirror`
  (`WF/templates/_helpers.tpl:37-48`). **Verified by test**: schema in `TestWorkflowTemplatesAgainstArgoSchema`; runtime
  in kind `Workflow carries labelsFrom request-id and mirror labels`.
- `serviceAccountName: storage-mirror-sync`, `podGC` strategy from `podGcStrategy` (default `OnPodCompletion`),
  `ttlStrategy` 86400 s after success and 259200 s after failure (`WF/templates/_helpers.tpl:50-56`,
  `WF/values.yaml:61-64`).
- Pod labels `mirror_build_pod=true`, `horizon-sdv.io/storage-mirror-api-client=true`,
  `horizon-sdv.io/storage-mirror-writer=true`; annotation `cluster-autoscaler.kubernetes.io/safe-to-evict: "false"`;
  pod `runAsUser/runAsGroup 1000` (`WF/templates/_helpers.tpl:57-67`).
- Volumes: `mirror` = claim `storage-mirror-rw`; `api-tls` = Secret `storage-mirror-module-api-tls`
  (`WF/templates/_helpers.tpl:68-74`).
- Agent container (`WF/templates/_helpers.tpl:99-165`): image `syncImage`, `IfNotPresent`, command
  `mirror-agent <op>`; one env `SM_<PARAM>` per template parameter except `horizonSubmittedFrom` (snake case, upper
  case); `SM_DEFAULT_*` from the Helm defaults; `SM_RUN_ID={{workflow.name}}`, `SM_MOUNT_PATH`, `SM_ROOT_SUBDIR`,
  `SM_CONTROLLER_URL`, `SM_CONTROLLER_CA_FILE=/etc/storage-mirror/tls/ca.crt`, `SM_CONTROLLER_TOKEN` from Secret key
  `storage-mirror-agent` (optional); requests = limits from `resources.<repo|git|light>`; `runAsNonRoot`, no privilege
  escalation, all capabilities dropped; mounts `mirror` at `mountPath` and `api-tls` at `/etc/storage-mirror/tls`
  (read-only), a sibling of the credentials mount, so no Secret mount is nested inside another
  (`WF/templates/_helpers.tpl:157-164`).
- Android scheduling on the repo and git mirror steps (`run-repo`, `run-git`, `run-git-credentials`;
  `WF/templates/_helpers.tpl:77-97`, `WF/templates/workflowtemplates.yaml:115-136`): pod label `aaos_pod=true`,
  `nodeSelector workloadLabel=android`, toleration `workloadType=android:NoSchedule`, required anti-affinity against
  pods with `aaos_pod` in every namespace (`namespaceSelector: {}`). This is the rule the Jenkins mirror sync and the
  Android build pods use; workstation image builds also carry `aaos_pod`. Git steps need it when they request
  resources.git (4 CPU / 16Gi) on clusters whose android pool is tainted (bug TAA-2531 on sbx: git create stayed
  Pending without this block).

### 7.2 WorkflowTemplates

All four templates carry `horizon-sdv.io/expose: "false"`. The supported path is controller → Argo Events
→ Sensor → Workflow, not generic Horizon template submission (`WF/templates/workflowtemplates.yaml`).

| Template | Synchronization | Steps | Source |
|---|---|---|---|
| `storage-mirror-create` | semaphore `storage-mirror-semaphores/sync`; mutex `storage-mirror-{{directory}}` | `run-repo` if kind ≠ `git`; `run-git` if git and `useGitCredentials` ≠ `true`; `run-git-credentials` if git and `useGitCredentials` = `true` | `WF/templates/workflowtemplates.yaml:20-140` |
| `storage-mirror-sync` | same | same | same |
| `storage-mirror-delete` | same semaphore and mutex | `main`: agent `delete`, `light` resources, deadline `delete` | `WF/templates/workflowtemplates.yaml:141-183` |
| `storage-mirror-volume-init` | mutex `storage-mirror-volume` | `permissions` (platform Alpine image, root) then `catalog` (agent `init-volume`) | `WF/templates/workflowtemplates.yaml:184-247` |

Defaults of the create template (`WF/templates/workflowtemplates.yaml:45-99`): `kind=repo`, manifest URL/ref/file,
`syncJobs`, `gitBranches`, `lfs` from `defaults`; sync leaves `kind`, manifest fields, `syncJobs`, `gitBranches`, `lfs`
empty (filled from the catalog by the agent). Both: `pruneRefs` from `retention.pruneRefs`, `excludeRefs` from
`defaults.git.excludeRefs`, `gc` from `retention.gc` (lower case), `useGitCredentials=false`
(`WF/templates/workflowtemplates.yaml:100-102`).

The mirror steps (`run-repo`, `run-git`, `run-git-credentials`) of create and sync have a `podSpecPatch` that sets
`terminationGracePeriodSeconds` (value of the same name, default 120) and nothing else. Argo merges it into the pod and uses the same
value between its stop signal and SIGKILL; the kubelet uses it when the pod is deleted. A node drain therefore waits up to 120 s for such a
pod instead of 30 s. Section 8.2 shows how the agent uses the time.

Deadlines (`WF/values.yaml:54-57`): repo 93600 s, git 28800 s, delete 21600 s. Resources (`WF/values.yaml:44-53`):
repo 98 CPU / 180000Mi, git 4 CPU / 16Gi, light 1 CPU / 2Gi.

The step choice reads only `useGitCredentials`, which the controller sets (section 5.2); `gitCredentialsSecret` is used
only as the volume source (`WF/templates/workflowtemplates.yaml:105-114`). `run-git-credentials` adds volume
`git-credentials` from the Secret named by `gitCredentialsSecret`, mounted at `/etc/storage-mirror/git-credentials`
(`WF/templates/workflowtemplates.yaml:128-139`). A run posted straight to the webhook can still set both parameters;
the admission policy `storage-mirror-sync-secrets` limits the Secret to `storage-mirror-git-*` (section 11.4). **Verified by test**: kind
`private git mirror reaches Ready (credentials Secret mounted)` against a private Gitea repository
(`E2E/manifests/seed.sh:85-97`, `E2E/scenarios.sh:215-225`).

Other objects: ConfigMap `storage-mirror-semaphores` with `sync: <maxParallelSyncs>`
(`WF/templates/workflowtemplates.yaml:249-260`); ServiceAccount `storage-mirror-sync` with
`iam.gke.io/gcp-service-account: gke-argo-workflows-sa@<project>.iam…` when `projectID` is set, for the log upload of
the Argo wait sidecar (section 17)
(`WF/templates/workflowtemplates.yaml:262-274`); RoleBinding to the platform Role `argo-workflowtaskresults`
(`WF/templates/workflowtemplates.yaml:276-293`).

Not in the Horizon API catalog: **verified by test** `TestStorageMirrorTemplatesNotInCatalog`
(`HAPI/internal/catalog/storage_mirror_expose_test.go:30-80`), which renders the four templates and runs them through
the catalog ingestion (`HAPI/internal/catalog/catalog.go:152-179`).

Concurrency at runtime: **verified by test** kind `semaphore: at most 1 mirror workflow Running at a time` and
`mutex: two runs of one mirror never Running together`.

### 7.3 Sensors

One Sensor per template, `webhook-storage-mirror-<op>` in `argo-events` (`WF/templates/sensors.yaml:20-108`):

- Event bus `default`; SA `sensor-submit-workflow`; dependency on EventSource `webhook`, event `workflow-dispatch`,
  string filter (a regular expression) `^storage-mirror-<op>$` on `body.workflowTemplateName`, anchored so it matches
  only that name (`WF/templates/sensors.yaml:34-47`).
- Trigger `argoWorkflow` `submit` of a Workflow with `generateName: webhook-storage-mirror-<op>-`, label
  `horizon-sdv.io/module=storage-mirror`, `workflowTemplateRef` and one empty argument per parameter
  (`WF/templates/sensors.yaml:48-69`).
- Parameter mapping (`WF/templates/sensors.yaml:70-107`): annotation `horizon-sdv.io/submitted-by` ←
  `body.horizonSubmittedBy`; label `horizon-sdv.io/submitted-from` ← `body.horizonSubmittedFrom` (default `api`); label
  `request-id` ← `body.requestId`; label `batch-id` ← `body.batchId` (create and sync; empty without a batch); label `mirror` ← `body.mirror` (when the template has it);
  `spec.arguments.parameters.<i>.value` ← `body.<param>`, except `submittedBy` ← `body.horizonSubmittedBy`. A missing
  field defaults to `""`, except `pruneRefs`, `excludeRefs` and `gc`, which default to the template defaults rendered
  from the same values (`WF/templates/sensors.yaml:23`, `WF/templates/sensors.yaml:100-107`). Argo Events fails a
  trigger whose parameter has neither the body field nor a default, so the defaults cannot simply be dropped. The
  controller always sends every field (section 5.2), so this matters for direct posts only.

Neither the Sensors nor the EventSource filter on `horizon-sdv.io/expose`, and nothing checks the sender. The webhook
itself admits ingress from `argo-events`, `horizon-api` and the controller pod (`gitops/templates/argo-events.yaml:49-83`);
this is the accepted direct-post risk of section 5.2. Sensor submission at
runtime: **verified by test** (all kind run scenarios start Workflows through the Sensors).

## 8. Sync agent (`mirror-agent`)

### 8.1 Entry and configuration

`mirror-agent create|sync|delete|init-volume` (`AGT/cmd/mirror-agent/main.go:36-82`); SIGTERM/SIGINT cancel the
context; exit 1 with a masked error on failure. Configuration from `SM_*` (`AGT/internal/mirror/config.go:84-130`),
including `SM_GIT_CREDENTIALS_DIR` (default `/etc/storage-mirror/git-credentials`, used if the directory exists),
`ARGO_PROGRESS_FILE`, retry policy fixed at 3 attempts and 60 s delay. Empty `directory` → mirror name.

`ApplyDefaults` (`AGT/internal/mirror/config.go:151-227`): empty parameters are taken first from the existing catalog
entry (`type`, manifest fields, `repo_sync_jobs`, `repository_url`, `branches`, `lfs`), then from `SM_DEFAULT_*`. Repo:
jobs → 3, timeout → default repo timeout (`20h`); manifest URL and ref required, and the manifest URL must start with
`https://` (`AGT/internal/mirror/config.go:199-201`). Git: branches → `*`; timeout → default git timeout (`6h`); URL must
start with `https://`. Tests may allow `file://` for both (`allowLocalURLs`, never set from the environment). `lfs` must be `disabled|enabled|auto`.
`ParseTimeout` accepts Go durations and GNU forms (`20h`, `90m`, `3600`, `1d`) (`AGT/internal/mirror/config.go:229-254`).
`ValidateDirectory` uses the CRD pattern, rejects `metadata.yaml` and `..` (`AGT/internal/mirror/config.go:141-149`).

**Verified by test** `TestSyncUsesCatalogParameters`, `TestValidateDirectory`, `TestParseTimeout`,
`TestRepoManifestURLMustBeHTTPS`.

### 8.2 Create and sync flow

`syncFlow` (`AGT/internal/mirror/agent.go:129-220`), shared by create and sync (sync of a missing mirror creates it;
create of an existing entry continues as sync):

1. Read the catalog; apply defaults; refuse a changed type, manifest URL or repository URL (`immutableMatches`,
   `AGT/internal/mirror/agent.go:239-251`).
2. Start progress reporting every 5 s (section 8.5).
3. Credentials for git (`AGT/internal/mirror/agent.go:322-377`): the mounted Secret's name
   (`SM_GIT_CREDENTIALS_SECRET`) must start with `storage-mirror-git-`; `username`/`password` must not contain control
   characters (no CR/LF injection of extra credential lines); the URL must parse as `https` with a host and without
   user information. The store line is `https://` + `url.UserPassword(user, pass)` + `@` + host → temporary
   `credential.helper store` file and `GIT_CONFIG_GLOBAL`. Always: `GIT_TERMINAL_PROMPT=0` and
   `GIT_ALLOW_PROTOCOL`: `https` for git mirrors; `https:file` for repo mirrors, because the `repo` launcher fetches its
   git-repo checkout from a local `clone.bundle` (without `file` every `repo init` fails, seen in the kind run), and with
   the test allowance. No other transport (`ssh`, `git`, `ext`, plain `http`) is followed
   (`AGT/internal/mirror/agent.go:322-332`).
4. Catalog: insert the entry if missing (status `uninitialized`); set `managed_by`, `lfs`.
5. `mkdir -p` the mirror directory (mode `02775`).
6. Phase `init`:
   - repo (`AGT/internal/mirror/agent.go:380-394`): if `.repo/` exists reuse it, else
     `repo init -u <url> -b <ref> -m <file> --mirror` (`--git-lfs` when `lfs=enabled`), 1 h timeout.
   - git (`AGT/internal/mirror/agent.go:400-428`): an existing bare repository must have the same `remote.origin.url`; a
     non-empty non-repository directory is an error; branches `*` → `git clone --mirror --progress` (the clone is the
     first fetch); otherwise `git init --bare`, `remote add origin`. Refspecs (`AGT/internal/mirror/agent.go:432-456`):
     `*` → `+refs/*:refs/*` and `remote.origin.mirror=true`; else `+refs/heads/<p>:refs/heads/<p>` per pattern plus
     `+refs/tags/*:refs/tags/*`.
7. Catalog: repo → `manifest_ref`, `manifest_file`, `repo_sync_jobs`; git → `branches`.
8. Phase `fetch` with retries (section 8.3).
9. Phase `prune-refs` (`AGT/internal/mirror/agent.go:588-614`): patterns = `pruneRefs` (+ `excludeRefs` for git); a
   trailing `/*` becomes a prefix; matching refs are deleted with `git update-ref --stdin` in every project.
10. Phase `lfs` (section 8.4).
11. Phase `gc` (`AGT/internal/mirror/agent.go:660-676`): `aggressive` → `git gc --aggressive --prune=all --quiet`,
    `auto` → `git gc --auto --quiet` in every project; anything else, also an empty value → skip. The module default is
    `None` (`CH/values.yaml:104-110`), as in the Jenkins Sync Mirror job (section 13). **Verified by test** `TestGCRunsOnlyWhenAskedFor`,
    `TestGCDefaultMatchesChart`.
    git gc keeps a `gc.pid` while it runs and refuses to run next to another one. A gc that was killed leaves the file, and git honours the file of
    another host name, so of every other pod, for 12 hours. Before a gc the agent removes a `gc.pid` that is there, but only when no other run is
    active on the mirror (`AGT/internal/mirror/runlock.go:25-91`). The mutex does not tell that, because Argo gives it free while a stopped run still
    ends. Each run therefore holds a shared flock on `.storage-mirror/run-<directory>.lock` from before its first child process until it ends (the
    kernel releases it when the agent is killed), and the removal needs the exclusive lock. It waits up to 130 s for it, longer than a stopped pod
    lives; after that the file stays, and git decides. A gc started by hand or by a Jenkins job on the same directory does not hold the lock and is
    not seen. **Verified by test** `TestLeftOverGCPid`, `TestRunIsVisibleToOthers`.
12. Catalog: `status=ready`, both success times.

Projects (`AGT/internal/mirror/agent.go:548-569`): git → the mirror itself; repo → every bare `*.git` directory under
the mirror except the top-level `.repo/`.

On return (`finish`, `AGT/internal/mirror/agent.go:255-306`): on error, catalog `status=error`; progress state
`succeeded`, `failed` or `cancelled` (the signal arrived, whatever error the stopped step returned); catalog reported to the
controller; final progress published.

*Cancel.* `POST …/sync/cancel` stops the Workflow: Argo sends SIGTERM and, after the grace period of the pod, SIGKILL. With the
Kubernetes default of 30 s the agent could be killed before it wrote `error`: the fetch alone may take 30 s to stop, and the agent then
walked the whole mirror for lock files and waited for the catalog lock. Now the pod has 120 s, and the agent uses them in this order:

| Step | At most |
|---|---|
| stop the process group of the child: fetch, gc or any other git command (SIGTERM, SIGKILL after 30 s, end of the output; section 8.3) | 41 s |
| catalog `status=error`, under the lock as every write (`cancelLockWait`) | 45 s |
| catalog report and final progress, with retries (`reportTime`) | 30 s |
| remove `*.lock` files; killed at the end of the grace period if it takes longer, the next run then removes them | rest |

The signal also ends the pause between two attempts and every wait for the catalog lock. The status is not written without the lock: that
could undo a write of another mirror. If the lock is not free in 45 s, the catalog keeps `syncing` until the next sync; the mirror still
shows phase `Error`, which comes from the Workflow.

Argo releases the mutex of the mirror as soon as the Workflow is stopped, so a new sync can start while the old agent still ends. Each run writes its
Workflow name to `last_run_id` first. A stopped run leaves the status and the lock files alone when that id belongs to a newer run
(`AGT/internal/mirror/agent.go:297-301`). The required anti-affinity on `aaos_pod` keeps the new pod off the node of the old one until that pod is gone.

**Verified by test** `TestSignalDuringFetch`, `TestCancelWhileCatalogIsLocked` (lock held by another process), `TestCancelEndsWaits`,
`TestCancelledRunLeavesNewerRunAlone`, `TestKilledGitCountsAsCancelled`, `TestCancelDuringGC`. The timing with real Argo pods and NFS is **not verified at
runtime** (kind scenario `cancel`).

**Verified by test** `TestGitMirrorEndToEnd`, `TestGitBranchSubset`, `TestManifestURLIsImmutable`; kind `repo mirror
tree (.repo and project repositories)`, `prune-refs removed refs/changes/*`, `git mirror is a bare repository with
refs`, `next sync after cancel recovers to Ready`, `private mirror has the upstream ref`, `credentials do not appear in
metadata.yaml`.

### 8.3 Fetch retries and timeouts

`fetchWithRetries` (`AGT/internal/mirror/agent.go:460-531`):

- Jobs = `syncJobs`, at least 1, capped at the CPU count.
- Up to 3 attempts. Each attempt sets catalog `status=syncing` and `last_sync_attempt_time_rfc3339`.
- repo: `repo sync -j<jobs> --optimized-fetch --prune --retry-fetches=3 --auto-gc --no-clone-bundle` under a pty.
- git: `git remote update --prune` under a pty.
- Cancel → return; `finish` removes the `*.lock` files (section 8.2). Timeout (`SyncTimeout`) → remove locks, fail without retry.
- Git lock error in the output tail → remove locks, retry at once.
- repo otherwise: after attempt 1 jobs drop to 3 if higher; before the last attempt jobs drop to 1; catalog
  `repo_sync_jobs` updated; wait 60 s.

Runner (`AGT/internal/runner/runner.go:87-264`): child environment from `ChildEnv`, the agent environment without
`SM_CONTROLLER_*` (controller URL, CA path and token) plus the agent's git settings (`AGT/internal/runner/runner.go:75-85`). `Run` logs the
output; `gitQuiet` uses `Output`, which returns stdout (`AGT/internal/mirror/agent.go:114-117`). Every process of the agent starts through these two.
Each command has its own process group (or a new session with pty, 250×50) and a hard timeout from the context. To stop it: SIGTERM to the
group, SIGKILL when any process of the group still runs after 30 s, not only its leader; zombies do not count. When the command has exited, the
rest of the output is read for up to 5 s, so the last lines are not lost and a process outside the group that keeps the output open does not
block the agent. git runs with `gc.autoDetach=false`: otherwise `gc --auto`, also the one that `git fetch` starts, goes to the background in a
session of its own, where no stop reaches it. Output lines split on CR or LF, credentials masked in
URLs (`AGT/internal/runner/runner.go:70-73`), last 64 KiB kept for error matching.

**Verified by test** `TestRepoRetriesFollowJenkinsPolicy`, `TestTimeoutIsNotRetried`, `TestTTYAndTimeout`, `TestTTYKeepsTheLastOutput`,
`TestStopEndsTheWholeGroup`, `TestProcessOutsideTheGroupDoesNotBlock`, `TestGCStaysInTheForeground`,
`TestLinesAndExitCode`, `TestMask`, `TestChildEnvDropsControllerVariables`, `TestChildProcessesAllowOnlyHTTPS` (`https:file`
for repo, `https` for git; a `git` alias runs `env` under `gitQuiet`); kind `cancel: HTTP 202`, `cancelled run leaves phase Error`, `catalog status error
after cancel`.

### 8.4 git-lfs

`lfs` (`AGT/internal/mirror/agent.go:616-658`): `disabled` → skip. `auto` → per project, LFS is used if any `refs/heads`
tip has a `.gitattributes` containing `filter=lfs`. When used (or `enabled`), `Reporter.SetLFSDetected` is called and
`git lfs fetch origin <refs…>` runs in batches of 50 branch refs per project. The image runs
`git lfs install --system --skip-smudge` (`AGT/Dockerfile:43-48`). For `repo` with `lfs=enabled`, `repo init` also gets
`--git-lfs` (`AGT/internal/mirror/agent.go:386-389`).

**Verified by test** `TestGitLFSAutoDetectAndFetch` (git-lfs 3.6.1, file remote); kind `git-lfs auto detected`,
`LFS objects fetched into the mirror` (Gitea over HTTPS).

### 8.5 Progress parsing and reporting

Tracker (`AGT/internal/progress/progress.go:69-163`): phases `init`, `fetch`, `prune-refs`, `lfs`, `gc`, `delete`
(`AGT/internal/progress/progress.go:27-35`); states `running`, `retrying`, `succeeded`, `failed`, `cancelled`
(`AGT/internal/progress/progress.go:37-44`). Overall percent uses fixed weights and never decreases:

| Kind | init | fetch | prune-refs | lfs | gc | delete |
|---|---|---|---|---|---|---|
| repo | 2 | 78 | 2 | 3 | 15 | |
| git | 2 | 83 | 0 | 5 | 10 | |
| delete | | | | | | 100 |

Parsed lines (`AGT/internal/progress/progress.go:165-234`, ANSI codes stripped):

| Pattern | Effect |
|---|---|
| `Fetching: P% (n/N) … \| project`, `Fetching projects: …`, `Syncing: P% (n/N) … \| …` (repo) | phase `fetch`, percent, projects done/total, current project unless `None` or `..…` |
| `Downloading LFS objects: P% (n/N)` | phase `lfs`, LFS objects |
| `Receiving objects` / `Resolving deltas` (git kind) | phase `fetch`; objects, bytes; 0–90 % / 90–100 % |
| ref update lines (`[new branch]`, `a..b`, `[deleted]`) (git kind) | `refsUpdated++` |

ETA = time in phase × remaining / done percentage (`AGT/internal/progress/progress.go:120-132`). Agent-iterated phases
set project counts (`AGT/internal/progress/progress.go:236-244`).

Reporting (`AGT/internal/report/report.go:106-233`), every 5 s and once at the end. `Publish` is serialised by a mutex
and `lfsDetected` is an atomic flag, because the reporting loop and the final report run concurrently
(`AGT/internal/report/report.go:58-86`):

1. `$ARGO_PROGRESS_FILE` ← `<overallPercent>/100`.
2. Log line `STORAGE_MIRROR_PROGRESS <json>` at most every 30 s (and the final one).
3. Disk snapshot `.storage-mirror/progress/<dir>.json` (`runId`, `mirror`, `progress`, `updatedAt`) at most every 30 s.
4. `PUT <controller>/internal/v1/runs/<runId>/progress` with `{mirror, progress, lfsDetected}`, Bearer agent token, TLS
   with the module CA, 10 s timeout; errors are logged only for the final report.

The final progress and the catalog report are repeated after 1, 2 and 4 s when the controller answers 5xx, or 409 with `Retry-After`
(`AGT/internal/report/report.go:167-184`). Other answers are final: 409 without that header (volume destroyed), 403, 404. A
connection error is not repeated. The catalog is read again for each attempt. Both reports together get 30 s. The periodic progress is not
repeated; the next one replaces it. **Verified by test** `TestFinalReportsAreRetried`, `TestRetryEndsWithContext`.

The HTTP client trusts only the CA in `SM_CONTROLLER_CA_FILE`. If that file cannot be read or holds no PEM certificate,
`NewHTTPClient` fails instead of falling back to the system roots (`AGT/internal/report/report.go:88-104`); the agent
then logs a warning and clears the controller URL, so the run continues without progress or catalog reports to the
controller while the other channels (Argo progress file, log line, disk snapshot) still work
(`AGT/cmd/mirror-agent/main.go:45-58`).

The catalog is reported with `POST /internal/v1/catalog` `{metadataYaml, usage}` where usage is `statfs` of the mount
(`AGT/internal/report/report.go:39-56`, `AGT/internal/report/report.go:140-193`).

Controller side: `putProgress` (`CTL/internal/api/volume.go:364-393`) accepts the report only if the Workflow exists in
the workflows namespace with the module label and `mirror` label equal to the reported mirror (else 404/403), stores it
in memory with the receive time (`CTL/internal/state/state.go:25-64`) and wakes the reconciler. Reports older than 60 s
are marked `stale` (`CTL/internal/controller/mirror_controller.go:56`, `CTL/internal/controller/status.go:162-170`).
`GET …/status` overlays the latest in-memory report on `currentRun.progress` (`CTL/internal/api/mirrors.go:513-533`).

**Verified by test** `TestRepoFetchLines`, `TestRepoInterleavedSyncLines`, `TestGitLines`, `TestLFSAndCounts`,
`TestEta`, `TestPublishAllChannels`, `TestConcurrentPublish` (under `-race`), `TestStatFS`,
`TestNewHTTPClientNeverFallsBackToSystemRoots`,
`TestProgressRequiresModuleRun`; `sim: agent progress accepted (204)`, `sim: progress for another mirror rejected
(403)`, `sim: status Initializing with live progress 2/3 54%`; kind `fetch progress reported project counts`, `progress
state running seen with Initializing`.

### 8.6 Delete and init-volume

`Delete` (`AGT/internal/mirror/agent.go:678-730`): validate directory; `SM_CONFIRM` must equal the directory;
`rm -rf` the mirror directory; space freed is reported in `progress.bytesFreed` every 10 s and once after the removal;
remove the progress snapshot, delete the catalog entry (also after a stop signal, because the data is gone); report catalog and final progress
(`AGT/internal/mirror/agent.go:732-743`). A missing directory only removes the catalog entry.

`InitVolume` (`AGT/internal/mirror/agent.go:745-757`): create `.storage-mirror/progress`, create or keep the catalog
(empty `horizon-mirrors: {}`), report the catalog.

**Verified by test** `TestDeleteNeedsConfirm` (also checks `bytesReceived` stays 0 and the final state); kind
`metadata.yaml created on the NFS volume`, `purge: directory removed`.

## 9. REST APIs

### 9.1 Controller API (`:8443`, TLS)

Authentication (`CTL/internal/api/auth.go:55-141`): token map from `tokens.json` `{caller: {current, previous?}}`
(section 11.2); Bearer token compared by SHA-256 constant time; no tokens configured → 503; no match → 401. Route
families: `storage-mirror-agent` → `/internal/*` only; `horizon-api` and `default` → `/api/v1/*` only; otherwise 403.
Each call is logged with caller, token kind and `X-Horizon-User`. Request bodies: JSON, 1 MiB limit, unknown fields
rejected (`CTL/internal/api/server.go:161-168`); catalog body 2 MiB. Errors: `{"detail": "..."}`
(`CTL/internal/api/server.go:176-178`).

Headers: `X-Horizon-User` (submitter; falls back to the caller name), `X-Horizon-Submitted-From` (`api`,
`developer-portal`, `horizon-cli`, `custom`; else `api`) (`CTL/internal/api/server.go:35-40`,
`CTL/internal/api/server.go:144-159`).

Reads: `GET` routes use `Reader` (cache). The mirror and config reads behind every write, the directory conflict list
of a create, the Workflow read of a cancel and every read of the volume destroy use `APIReader`
(`CTL/internal/api/mirrors.go:97-103`, `CTL/internal/api/mirrors.go:192-198`, `CTL/internal/api/mirrors.go:333-342`,
`CTL/internal/api/mirrors.go:555`, `CTL/internal/api/volume.go:183-216`). **Verified by test**
`TestLiveReadsBeforeMutations`.

| Method and path | Behaviour | Success | Errors | Source |
|---|---|---|---|---|
| `GET /api/v1/mirrors?kind=&phase=` | CRs plus catalog-only entries (without `phase` filter) as `managed:false`; sorted by name; `catalogReportedAt` | 200 `{items, catalogReportedAt}` | 500 | `CTL/internal/api/mirrors.go:113-155` |
| `POST /api/v1/mirrors` | `BuildMirror` (below); for `git`, refuses when the Jenkins claim is enabled and not read-only; refuses a directory already in the catalog or used by a CR; `ValidateCreate` on the merged parameters; sets annotations `created-by`, `sync-request-id`, `submitted-from` and those of the run options (below); creates the CR | 201 `{name, requestId, mirror}` | 400 JSON, 404 (no config), 409, 422, 500 | `CTL/internal/api/mirrors.go:293-371` |
| `GET /api/v1/mirrors/{name}` | CR view with catalog entry, or catalog-only entry | 200 `MirrorView` | 404, 500 | `CTL/internal/api/mirrors.go:168-190` |
| `PATCH /api/v1/mirrors/{name}` | mutable fields `manifestRef`, `manifestFile`, `syncJobs` (repo, ≥1), `branches` (git), `lfs`, `schedule`, `suspend`, `syncTimeout`; `manifestUrl`, `url`, `kind`, `directory` → 422 | 200 view | 400, 404, 409, 422, 500 | `CTL/internal/api/mirrors.go:373-449` |
| `DELETE /api/v1/mirrors/{name}?purge=&confirm=&uid=` | with `uid`, refuses a mirror that has the name but another uid; both writes name the uid of the mirror that was read; sets `deletionPolicy` and `delete-requested-by`; without purge lists the directory as unregistered (section 5.7); deletes the CR | 202 `{mirror, purge, deletionPolicy}` | 400 (purge without matching confirm), 404, 409 (mirror was replaced; without purge also while a run deletes the data) | `CTL/internal/api/mirrors.go:572-659` |
| `POST /api/v1/mirrors/{name}/sync` | Optional body `{gc?, syncTimeout?}` (run options, below). `RequestSync` (section 5.4). Deleting or suspended → 409. A pending request or active run is not doubled: the answer carries its `requestId`, and `runId` for a run; `detail` names the options that were not applied | 202 `{mirror, requestId, runId?, detail?}` | 400 JSON, 404, 409 (also after two conflicting changes in a row), 422, 500 | `CTL/internal/api/mirrors.go:451-511` |
| `POST /api/v1/mirrors/{name}/sync/cancel` | merge-patch `spec.shutdown: Stop` on the current Workflow (must carry the mirror label) | 202 `{mirror, runId, status:stopping}` | 404, 409 | `CTL/internal/api/mirrors.go:544-570` |
| `GET /api/v1/mirrors/{name}/status` | phase, catalog status, current/last run (live progress), pending ID (shown from the moment the request is accepted), last success, conditions | 200 | 404 | `CTL/internal/api/mirrors.go:513-533` |
| `GET /api/v1/mirrors/{name}/runs` | `{mirror, current, items=history}` | 200 | 404 | `CTL/internal/api/mirrors.go:535-542` |
| `POST /api/v1/syncs` | `{all, kinds?}` (non-suspended CRs, optionally of some kinds) or `{mirrors}`, with `gc?`, `syncTimeout?` for all of these runs, checked before any request is recorded; per-mirror `SyncResult` as for a single sync (a mirror that cannot be synced gets a `detail` and no `requestId`); below | 202 `{batchId?, items, results}` | 400, 422 (nothing selected, kinds, run options), 500 | `CTL/internal/api/batch.go:82-144` |
| `GET /api/v1/syncs/{batchId}` | State of a batch, computed from the mirrors; below | 200 `{batchId, requestedAt, aggregate, mirrors}` | 404 (unknown or expired), 500 | `CTL/internal/api/batch.go:146-212` |
| `POST /api/v1/import` | `{mirrors:[<directory>…]}` or `{all:true}`; `Import` from the snapshot (section 5.7) | 200 `{imported, skipped:[{directory, name?, reason}], catalogReportedAt}` | 400 (no selection, or both; an empty list counts as not given), 409 `{detail, conflicts:[{crName, directories}], imported, skipped}`, 500 | `CTL/internal/api/mirrors.go:663-701` |
| `GET /api/v1/volume` | instance, tier, zone, capacities, `allowDestroy`, status, conditions; below | 200 | 404, 500 | `CTL/internal/api/volume.go:39-71` |
| `DELETE /api/v1/volume?confirm=&force=` | below | 202 `{instance, status:destroying, step, remaining}`, 202 or 200 `{instance, status:destroyed}` | 400, 403, 404, 409, 500; with `step` when a pass was paused or has failed | `CTL/internal/api/volume.go:113-219` |
| `POST /api/v1/volume/recreate?confirm=` | below | 202 `{instance, status:recreating}` | 400, 404, 409, 500 | `CTL/internal/api/volume.go:222-315` |
| `GET /api/v1/config` | `{spec, status}` of `StorageMirrorConfig/default`; below | 200 | 404, 500 | `CTL/internal/api/volume.go:73-91` |
| `PUT /internal/v1/runs/{runId}/progress` | section 8.5 | 204 | 400, 403, 404 | `CTL/internal/api/volume.go:364-393` |
| `POST /internal/v1/catalog` | section 5.8 | 204 | 400, 409 (volume being destroyed or destroyed; with `Retry-After`: write conflict), 500 | `CTL/internal/api/volume.go:395-433` |
| `GET /health` (`:8080`, plain HTTP, no auth) | `{"status":"ok"}` | 200 | | `CTL/internal/api/server.go:111-118` |

**Batch sync.** Answer to `POST /api/v1/syncs`, one entry per mirror in both lists, in the order of the request (`all`: by name):

```json
{
  "batchId": "5f0c1d2e3a4b5c6d7e8f9a0b",
  "items": [{"name": "aosp", "requestId": "<24 hex>"}, {"name": "old"}],
  "results": [
    {"mirror": "aosp", "requestId": "<24 hex>"},
    {"mirror": "old", "detail": "mirror is suspended (PATCH suspend=false to resume)"}
  ]
}
```

- `results` is unchanged for existing clients and has the details (`runId`, `detail`). `items` has the names and ids only. An entry
  without `requestId` got no run.
- `batchId` is absent when no mirror could record the batch (for example only unknown names); there is nothing to follow then.
- `kinds` (`["repo"]`, `["git"]` or both) limits `all`. Absent or `null`: all kinds. An empty list, another value, or `kinds`
  without `all` gets 422, and so does a selection without a mirror. A name given twice counts once.

`GET /api/v1/syncs/{batchId}` (`CTL/internal/api/batch.go`), read from the API server:

```json
{
  "batchId": "5f0c1d2e3a4b5c6d7e8f9a0b",
  "requestedAt": "2026-12-22T02:00:00Z",
  "aggregate": {"state": "running", "total": 4, "running": 1, "succeeded": 1, "failed": 2, "missing": 1},
  "mirrors": [
    {"name": "aosp", "requestId": "<24 hex>", "runId": "<workflow>", "phase": "Succeeded", "result": "succeeded"},
    {"name": "kernel", "requestId": "<24 hex>", "phase": "Pending"},
    {"name": "old", "phase": "Refused", "result": "failed", "message": "mirror is suspended (PATCH suspend=false to resume)"}
  ]
}
```

- `total` = `running` + `succeeded` + `failed`. `state` is `running` while `running` > 0, then `failed` if `failed` > 0, else
  `succeeded`. One failed mirror does not end the batch.
- `missing` is the part of `failed` without an entry in `mirrors`: unknown names, mirrors that could not record the batch, and
  mirrors deleted since, whatever their result was.
- `result` is absent while the mirror waits or runs. The phases are listed in section 5.3.
- A mirror that joined an earlier request or run shows the ids and the result of that one.

How long a batch can be read: every mirror keeps its latest 100 batches; finished ones make room first. The Workflow TTL, the run
history and newer requests do not matter. A batch is complete or gone: if a part is missing and one of the mirrors has already dropped
batches as old as this one (`status.batchesDroppedUntil`), the answer is 404, as for an unknown id and when all mirrors of the batch
are deleted. A batch with a missing part never reports `succeeded`.

**Verified by test** `TestBatchAggregate`, `TestBatchUnknownOrExpired`, `TestBatchDoesNotWaitForEver`, `TestBatchKinds`,
`TestBatchRoundTrip`; `sim: a batch is readable at once; the unknown mirror counts as failed`, `sim: a failed mirror does not end the
batch`, `sim: the batch ends as failed with the result of every mirror`, `sim: an unknown batch gets HTTP 404`.

Following a request id (from create, sync or batch sync) in `GET .../status`: `pendingRequestId` equal to the id = accepted,
no Workflow yet; `currentRun.requestId` = running; `lastRun.requestId` (later `items[].requestId` of `/runs`) = finished,
result in `phase`. If the id is in none of them, `conditions[type=Dispatched]` gives the reason (section 5.3).

Kubernetes errors map to 404 (not found), 422 (invalid), 409 (conflict), else 500
(`CTL/internal/api/mirrors.go:703-714`).

`BuildMirror` (`CTL/internal/api/mirrors.go:200-258`): name must be a DNS-1123 label (63); `kind` `repo` (default) or
`git`; `git` needs `git.url` starting with `https://`; a given `repo.manifestUrl` must start with `https://`
(`CTL/internal/api/mirrors.go:228-230`); repo/git sections must match the kind; `directory` must not
contain `/` or `\`, start with `.`, or be `metadata.yaml`; `git.credentialsSecretName`, if given, must be a DNS-1123
label starting with `storage-mirror-git-`; `lfs` and `deletionPolicy` are case-insensitive enums with
defaults `Inherit`/`Retain`; `schedule` `inherit`/`none` normalised, any other value must be a cron expression that
parses and fires (`validateSchedule` → `ValidateSchedule` in UTC, section 5.4; `CTL/internal/api/mirrors.go:253-255`,
`CTL/internal/api/mirrors.go:282-291`), on create and on PATCH (`CTL/internal/api/mirrors.go:436-441`). Create body fields:
`name, kind, directory, repo{manifestUrl, manifestRef, manifestFile, syncJobs}, git{url, branches,
credentialsSecretName}, lfs, schedule, syncTimeout, deletionPolicy, gc, firstRunSyncTimeout` (`CTL/internal/api/mirrors.go:49-78`).

Run options (`CTL/internal/api/options.go`) apply to the requested run only; a create applies them to its first run:

| Field | Values | Absent or `null` |
|---|---|---|
| `gc` (create, sync, batch sync) | `None`, `Auto`, `Aggressive`, case-insensitive | `retention.gc` |
| `syncTimeout` (sync, batch sync), `firstRunSyncTimeout` (create) | What the agent accepts (section 8.3), greater than zero: a Go duration, or a number with an optional `s`, `m`, `h` or `d`. Stored in one spelling (`90m` → `1h30m0s`) | `spec.syncTimeout`, then the default of the kind |

- `syncTimeout` in a create body is the setting of the mirror (`spec.syncTimeout`); hence the other name for the first run.
- An explicit `None` is a value: it switches gc off for the run whatever the module says. An empty string is not absent; it gets
  422, like every bad value: `gc: must be None, Auto or Aggressive`, `syncTimeout: must be a duration greater than zero, for
  example 6h or 90m`.
- There is no upper limit; the Workflow deadline (section 7.2) still ends a longer run.
- `detail` of a joined request: `a run was already requested` or `a run is already active`, followed by `; not applied: gc,
  syncTimeout` with the options that the joined run was not given.
- A sync body is decoded strictly, like the other bodies: an unknown field gets 400. An empty body is allowed.

**Verified by test** `TestRunOptionValidation`, `TestRunOptionsAreStoredWithTheRequest`,
`TestCreateOptionsAreNotStoredInTheSpec`, `TestJoinedSyncNamesTheOptionsNotApplied`; `sim: a joining sync is told which options
were not applied`.

**Requests without a volume.** While the volume is being destroyed (`the volume is being destroyed`) or is destroyed (`the volume is
destroyed; recreate it first`), create, sync, batch sync, import and delete with `purge=true` get 409 and record nothing
(`volumeRefused`, `CTL/internal/api/volume.go:323-340`). Cancel, PATCH and delete without `purge` stay possible. A request that was recorded
right before the destroy gets no run: `Dispatched=False/VolumeDestroyed` (`serveRequest`, section 5.3).

**Volume destroy** (`CTL/internal/api/volume.go:113-219`, `CTL/internal/controller/destroy.go`). The preconditions, in this order, with live
reads; until all have passed nothing is changed:

| Check | Answer |
|---|---|
| `spec.volume.allowDestroy` is true | 403 |
| `confirm=<instance>` | 400 |
| The FilestoreInstance object stands for that instance (`spec.resourceID`); it does not when `existingInstance` was set later | 409, `reason: OtherInstance` |
| No PV without the module label uses the instance (below); an adopted instance can still serve the volume it was created for | 409, `reason: InstanceInUse` |
| No mirror has `currentRun` or `pendingRequestId`, and no other unfinished Workflow of the module exists | 409, `reason: RunsActive`, `runs`; `force=true` skips only this check |

```json
{"detail": "runs are active: aosp (storage-mirror-sync-x7k2p), kernel (requested); wait for them, or pass force=true to stop them",
 "reason": "RunsActive",
 "runs": [{"mirror": "aosp", "runId": "storage-mirror-sync-x7k2p", "requestId": "<24 hex>"}, {"mirror": "kernel", "requestId": "<24 hex>"}]}
```

Mirrors without a run do not need `force`. Then the annotations `volume-destroy-in-progress=true` and `volume-destroy-instance=<instance>` are set with
an optimistic lock; on a conflict all checks run again (up to 4 times).

A PV uses the instance when its CSI handle names it, when its `nfs.server` is an address of the instance, or when a CSI volume attribute contains such an
address (`10.0.0.2`, `10.0.0.2:/share`; `UsesAddress`). The addresses are read from the FilestoreInstance (`status.observedState.networks`, `status.networks`
or `spec.networks`, field `ipAddresses`; Config Connector writes the last one because of `state-into-spec: merge`), else from `status.volume.ip` of the
config. Limits: while no address is known, only the CSI handle counts; host names are not resolved; a pod that mounts the share directly, without a PV, is not
seen. Without a FilestoreInstance, or when it is being deleted already, the two checks on the instance pass: there is nothing left to protect.

The steps:

| Step (reason of `VolumeDestroying`) | Action | Waits |
|---|---|---|
| `StoppingRuns` | `spec.shutdown: Stop` on every unfinished Workflow of the module, as for a cancel | no |
| `DeletingClaims` | delete the claims with the module label: in the namespaces of the consumers, and those that a PV of the volume is reserved for | until they are gone |
| `DeletingVolumes` | delete the PVs with the module label that are not for another instance | until they are gone |
| `ReleasingMirrors` | set every StorageMirror to `Retain` and delete it (no delete run); delete the catalog ConfigMap | no |
| `SettingDeletionPolicy` | repeat the checks, then set `deletion-policy: delete` on the FilestoreInstance, also when it has no annotations | no |
| `DeletingInstance` | repeat the checks, then delete the FilestoreInstance; Config Connector deletes the instance in Google Cloud | until it is gone |

When nothing of the volume is left (`VolumeRemains`), one write replaces the annotations of the destroy by `volume-destroyed`.

- *Passes.* Every pass starts at the first step and looks at the live objects, so it goes on at the first unfinished step after a failure, a
  restart or a second `DELETE`. The request runs the first pass and is bounded to about 25 s (the proxy waits 30 s). The ConfigReconciler runs
  the others: every 5 s while a step waits, 30 s after a failure. Another `DELETE` runs a pass at once; it needs `allowDestroy` and `confirm`, not `force`.
- *State.* The annotations are the only lasting state; `volume-destroy-in-progress` and `volume-destroyed` are never set together. `AlignDestroyStatus` derives phase and conditions from them
  whenever the status is written or read by the API, so they do not contradict each other (`CTL/internal/controller/destroy.go:193-222`).
- *Failure.* `VolumeDestroyFailed=True/<step>`, an Event with the cause, and 500 `{detail, step}` for the request. The annotation stays. When Config
  Connector reports `DeleteFailed`, that counts as a failure of `DeletingInstance`.
- *Confirmation.* The config is read live before every step. When `volume-destroy-instance` is missing or is not the instance that the config names, the pass
  stops before it touches anything, also runs: `DestroyNotConfirmed`. So `volume-destroy-in-progress` set by hand deletes nothing. A `DELETE` then runs all
  checks of a new destroy, records the name and goes on. When the name was changed in Git, changing it back is enough.
- *Checks before the instance goes.* The steps before can take hours. `mayDeleteInstance` therefore repeats every precondition except the one for active runs, on
  live data, directly before the policy is set to `delete` and again directly before the FilestoreInstance is deleted: `allowDestroy`, the confirmed name,
  `OtherInstance`, `InstanceInUse`. A PV that is created between the last check and the delete is not seen.
- *Pauses.* `DestroyNotAllowed` (403), `DestroyNotConfirmed`, `InstanceInUse` and `OtherInstance` (409) are the reason of `VolumeDestroyFailed=True` and of the
  answer `{detail, step, reason}`; `VolumeDestroying` keeps the step. While a destroy is paused, the deletion policy is set back to `abandon`, unless the
  instance is being deleted already. The controller looks again every 30 s and goes on when the cause is gone; only `DestroyNotConfirmed` can need a new `DELETE`.
- *`allowDestroy` taken back.* `DestroyNotAllowed`: the pass that is running stops at the next step, and before each of the two writes above. Set it to true
  again to finish.
- *Active runs.* With `force` they are stopped, not waited for. A stopped pod can take up to `terminationGracePeriodSeconds` (120 s), and PVC protection keeps the claims until then.
  Pods that are not runs of the module, for example of `aaos-builder` with the read-only claim or of Jenkins, are not stopped: the controller has no
  access to pods. `DeletingClaims` waits for them, possibly for hours; the data is still complete then. A run that appears later, because its event
  was sent before the destroy, is stopped too.
- *Adopted instance* (`existingInstance`). A destroy deletes that instance and its data in Google Cloud, as before; the two keys and its name confirm it. A
  recreate then makes a new, empty instance with that name.
- *Without a confirmed destroy* no path deletes the FilestoreInstance or sets its policy to `delete` (`TestInstanceIsKeptWithoutADestroy`,
  `TestAnnotationAloneDestroysNothing`). This guards against mistakes, not against intent: someone with write access to the StorageMirrorConfig who sets
  `allowDestroy` and forges both `volume-destroy-in-progress` and `volume-destroy-instance` is not stopped. The checks before the instance goes still apply.
- *Way back: module disable and enable.* The config goes with its annotations. The enable sets `abandon` again and provisions what is missing, with the data
  as it was, unless the FilestoreInstance was already being deleted: then the volume is new and empty. A PV whose configured claim is gone is made available again
  (section 5.6). A claim that a pod still holds goes when the pod ends and is created again at a later reconcile (every 5 minutes). Mirrors that
  `ReleasingMirrors` has removed come back with an import.
- *Switched-off Jenkins consumer.* Its claim is found through the PV. The chart then grants get and delete on `jenkins.claimName` (section 11.1). If the name was
  changed too, `DeletingClaims` fails until the consumer is enabled with the old name.

Answers: 202 `{"instance", "status": "destroying", "step", "remaining": ["claim workflows/storage-mirror-rw", ...]}` while a step waits; 202
`{"instance", "status": "destroyed"}` when the pass has finished; 200 with the same body when the volume is destroyed and nothing is left. Horizon API
replaces every 5xx of the controller by 502 with a general text, so its clients take the failed step from the conditions of `GET /volume`.

Volume recreate (`CTL/internal/api/volume.go:222-315`) lets the controller provision again after a destroy. `allowDestroy` is not
needed. The checks, in this order, all with live reads:

1. `confirm=<instance>`, else the same 400 as for the destroy.
2. The volume is destroyed, else 409: `the volume is still being destroyed; try again later`, or `the volume is not destroyed`. So a second
   call while the new volume is being created is refused and changes nothing.
3. Nothing of the old volume is left (`VolumeRemains`, `CTL/internal/controller/recreate.go:31-51`): the FilestoreInstance, and the PVs and
   claims that a destroy deletes. Objects that are still being deleted count, those of others do not. Else 409 with their names; a `DELETE`
   removes them.
4. No run of the module is active, else 409 with their names: a run of the old volume could use the new one or report the old catalog.
5. No StorageMirror exists, else 409 with their names: status, history, batches and pending requests of a mirror belong to the old
   volume. The destroy releases all mirrors, so this concerns mirrors created after it with kubectl or from Git. Delete them without purge.

Then it deletes the catalog ConfigMap, empties `status.unregisteredDirectories` and removes the annotation with an optimistic lock. On a conflict all checks run again (up to 4
times), so a slow call cannot undo a newer destroy. The controller creates the instance, PVs and claims, and volume-init writes a new,
empty catalog. Follow it with `GET /api/v1/volume`.

`GET /api/v1/volume` during a resize from 2048 to 2304 GiB:

```json
{
  "instance": "sdv-storage-mirror", "tier": "ZONAL", "zone": "europe-west1-d", "allowDestroy": false,
  "capacityGb": 2304, "requestedCapacityGb": 2304, "actualCapacityGb": 2048,
  "status": {"phase": "Provisioning", "instanceName": "sdv-storage-mirror", "capacityGb": 2304, "actualCapacityGb": 2048},
  "conditions": [{"type": "ResizeAccepted", "status": "True", "reason": "Resizing", "message": "The capacity is being increased.",
    "observedGeneration": 3, "lastTransitionTime": "2026-12-22T10:00:00Z"}]
}
```

- `requestedCapacityGb` is `spec.volume.capacityGb`; `capacityGb` is the same value and stays for older clients.
- `actualCapacityGb` is `status.volume.actualCapacityGb` (section 5.6). The key is always there: `null` until the instance was ready
  once and after a destroy. `status.actualCapacityGb` is left out in that case.
- A refused shrink shows as `ResizeAccepted=False/ResizeRejected` with `actualCapacityGb` above `requestedCapacityGb`.

*Public conditions.* `/volume` and `/config` return type, status, reason, times and a fixed message per type and reason
(`conditionMessages`, `CTL/internal/controller/conditions.go:46-100`). The API sets the message again when it reads, so a text stored by an
earlier version is not shown. `status.volume.ip` (both) and `spec.volume.reservedIpRange` (`/config`) are left out; the resource keeps
them. "Event" marks the reasons whose cause is in an Event (section 5.6); their messages end with "An administrator finds the cause in
the events of StorageMirrorConfig default."

| Type | Status / Reason | Message | Event |
|---|---|---|---|
| `VolumeReady` | `True/Ready` | The volume is ready. |  |
| `VolumeReady` | `False/Provisioning` | The volume is being created. This can take several minutes. |  |
| `VolumeReady` | `False/InstanceNotReady` | The Filestore instance is not ready: it is still being created or changed, or the last change failed. | yes |
| `VolumeReady` | `False/InstanceError` | The Filestore instance could not be read, created or changed. The controller tries again. | yes |
| `VolumeReady` | `False/Destroying` | The volume is being destroyed. |  |
| `VolumeReady` | `False/Destroyed` | The volume was destroyed. Recreate it to use mirrors again. |  |
| `VolumeDestroying` | `True/StoppingRuns` | The volume is being destroyed: active runs are being stopped. |  |
| `VolumeDestroying` | `True/DeletingClaims` | The volume is being destroyed: its claims are being deleted. This waits for the pods that use the volume, also those of builds. |  |
| `VolumeDestroying` | `True/DeletingVolumes` | The volume is being destroyed: its PersistentVolumes are being deleted. |  |
| `VolumeDestroying` | `True/ReleasingMirrors` | The volume is being destroyed: the mirrors and the catalog are being removed. |  |
| `VolumeDestroying` | `True/SettingDeletionPolicy` | The volume is being destroyed: the Filestore instance is being released for deletion. |  |
| `VolumeDestroying` | `True/DeletingInstance` | The volume is being destroyed: the Filestore instance is being deleted. This can take several minutes. |  |
| `VolumeDestroyFailed` | `True/StoppingRuns` | The active runs could not be stopped. The controller tries again. | yes |
| `VolumeDestroyFailed` | `True/DeletingClaims` | The claims on the volume could not be deleted. The controller tries again. | yes |
| `VolumeDestroyFailed` | `True/DeletingVolumes` | The PersistentVolumes could not be deleted. The controller tries again. | yes |
| `VolumeDestroyFailed` | `True/ReleasingMirrors` | The mirrors or the catalog could not be removed. The controller tries again. | yes |
| `VolumeDestroyFailed` | `True/SettingDeletionPolicy` | The Filestore instance could not be released for deletion. The controller tries again. | yes |
| `VolumeDestroyFailed` | `True/DeletingInstance` | The Filestore instance could not be deleted. The controller tries again. | yes |
| `VolumeDestroyFailed` | `True/DestroyNotAllowed` | The destroy is paused: mirror.volume.allowDestroy is no longer true in Git. Set it to true to finish the destroy. |  |
| `VolumeDestroyFailed` | `True/DestroyNotConfirmed` | The destroy is paused: it was not confirmed for the instance that is configured now. Nothing more is deleted until the destroy is requested again with the name of the instance. |  |
| `VolumeDestroyFailed` | `True/InstanceInUse` | The destroy is paused: PersistentVolumes that do not belong to the module use the instance. It goes on when they are removed. | yes |
| `VolumeDestroyFailed` | `True/OtherInstance` | The destroy is paused: the FilestoreInstance stands for another instance than the configured one. Correct mirror.volume in Git. | yes |
| `ConsumersReady` | `True/Bound` | The claims on the volume are in place. |  |
| `ConsumersReady` | `False/JenkinsClaimConflict` | A claim with the name of a module claim exists and does not belong to the module. It was left unchanged. | yes |
| `ConsumersReady` | `False/Error` | The claims on the volume could not be created or updated. The controller tries again. | yes |
| `ResizeAccepted` | `True/Steady` | The Filestore instance is configured with the requested capacity. |  |
| `ResizeAccepted` | `True/Resizing` | The capacity is being increased. |  |
| `ResizeAccepted` | `False/ResizeRejected` | The requested capacity was refused: the volume cannot shrink, and only certain sizes are allowed. | yes |
| `VolumeInitialized` | `True/CatalogReported` | The volume is initialized. |  |
| `VolumeInitialized` | `False/Pending` | The volume is being initialized. |  |
| `SchedulesValid` | `True/Valid` | The schedules are valid. |  |
| `SchedulesValid` | `False/InvalidSchedule` | A schedule has a cron expression or time zone that is not valid, or it never fires. | yes |
| `ScheduleAllValid` | `True/Valid` | The schedule for all mirrors is valid. |  |
| `ScheduleAllValid` | `True/Disabled` | The schedule for all mirrors is switched off. |  |
| `ScheduleAllValid` | `False/InvalidSchedule` | The schedule for all mirrors is not valid, so it starts nothing. | yes |

Any other type or reason gets "No description is available for this state.", followed by the same sentence about the events.
`TestEveryConditionHasAPublicMessage` reads the source and fails when a condition is set with a reason that has no message, or in
another way than with `SetConfigCondition`.

**Verified by test** `TestCallerRouting`, `TestCreateSyncDelete`, `TestBuildMirrorValidation` (also non-https manifest URLs, `0 0 30 2 *` and
an unparsable schedule on create and PATCH),
`TestCreateRepoNeedsManifest`, `TestSyncRefusedWhenSuspended`, `TestLiveReadsBeforeMutations`,
`TestGitMirrorNeedsReadOnlyJenkinsClaim`, `TestVolumeDestroyNeedsBothKeys` (403, 400, 409, then forced destroy releases
the mirror and deletes the snapshot), the destroy tests of `CTL/internal/api/destroy_test.go`, `CTL/internal/controller/destroy_test.go` and `destroy_confirm_test.go` (every
precondition, a failure and a restart at each step, a missing or changed confirmation, changes right before the two writes, foreign objects, `TestRequestsWithoutAVolume`, `TestDestroyThenRecreate`), `sc_sim_destroy`, `TestRecreateVolume`, `TestRecreateWaitsForTheOldVolume`, `TestRecreateReadsLive`,
`TestRecreateRacesAndErrors`, `TestVolumeCapacityFields`, `TestVolumeAndConfigHideRawText`, `TestPublicConditions`,
`TestSetterProblems`, `TestCatalogReportAndUnmanagedList`; `sim: recreate accepted when nothing is left`; `sim: create HTTP 201`, `sim: purge HTTP
202`; kind `sync request: HTTP 202`, `batch sync: HTTP 202`, `cancel: HTTP 202`, `purge without confirm is refused (HTTP
400)`, `retained mirror listed as unmanaged`. Volume destroy and recreate against Filestore: **not verified at runtime**.

### 9.2 Horizon API proxy (`/v1/storage-mirror/*`)

`mirrorRoutes` in `HAPI/internal/api/mirrors.go` maps the following 16 operations to `/api/v1/` on the controller:

| Method | Horizon API path | Upstream | Mutating |
|---|---|---|---|
| GET | `/v1/storage-mirror/mirrors` | `/api/v1/mirrors` | no |
| POST | `/v1/storage-mirror/mirrors` | `/api/v1/mirrors` | yes |
| GET, PATCH, DELETE | `/v1/storage-mirror/mirrors/{name}` | `/api/v1/mirrors/{name}` | PATCH, DELETE |
| POST | `/v1/storage-mirror/mirrors/{name}/sync` | `…/sync` | yes |
| POST | `/v1/storage-mirror/mirrors/{name}/sync/cancel` | `…/sync/cancel` | yes |
| GET | `/v1/storage-mirror/mirrors/{name}/status`, `/runs` | same suffix | no |
| POST | `/v1/storage-mirror/syncs`, `/v1/storage-mirror/import` | `/api/v1/syncs`, `/api/v1/import` | yes |
| GET | `/v1/storage-mirror/syncs/{batchId}` | `/api/v1/syncs/{batchId}` | no |
| GET, DELETE | `/v1/storage-mirror/volume` | `/api/v1/volume` | DELETE |
| POST | `/v1/storage-mirror/volume/recreate` | `/api/v1/volume/recreate` | yes |
| GET | `/v1/storage-mirror/config` | `/api/v1/config` | no |

`registerMirrorRoutes` registers the seven GETs with `authed` and capability `capView` (`platform.view`, role
`viewer`), and the nine mutations with `audited` and capability `capMirrorsAdmin` (`mirrors.admin`, role `admin`,
`HAPI/internal/api/access.go`). `GET /v1/me` lists `mirrors.admin` after `platform.modules`; its group is `mirrors`
(the part of the ID before the dot). The audit wrapper surrounds `withAuth`, so unauthenticated and denied writes are
recorded as well as successful ones. Reads do not emit a mutation audit entry. The action prefix is `mirrors.`;
suffixes are `create`, `update`, `delete`, `sync` (single and batch sync), `cancel`, `import`, `volume.destroy` and `volume.recreate`.
The target is `{name}` for named routes, `volume` for both volume operations, or the path after `/v1/storage-mirror/` for the
others (`syncs`, `import`; `mirrorAuditTarget`).

Request handling (`HAPI/internal/api/server.go`, `access.go` and `mirrors.go`), in order:

1. `withAuth` verifies the Keycloak bearer token with `horizonauth` (401 on failure). With platform role checks
   enabled, reads need the client rank `viewer` and mutations need `admin` (403 with the shared `Forbidden` body and
   the `mirrors.admin` reason otherwise). The default order `viewer,developer,admin` gives every signed-in user the
   first rank implicitly. With role checks off every signed-in caller passes, as on the other Horizon API routes.
2. `{name}` must be a DNS-1123 label → 400. `{batchId}` must be 24 lower-case hex digits → else 404, as for an unknown batch.
3. Module `storage-mirror` enabled in Module Manager state (`HAPI/internal/catalog/catalog.go`, `ModuleEnabled`) → else 404;
   lookup error → 500.
4. URL, token (re-read from file on each call) and CA must be configured → else 503.
5. Forward with `Authorization: Bearer <horizon-api token>`, `Content-Type: application/json`,
   `X-Horizon-User: <sub>`, `X-Horizon-Submitted-From` (from the caller's header), query string, body limit 1 MiB, 30 s
   timeout.
6. Upstream 401 → 502; upstream 5xx → 502 with the generic body `storage-mirror module error`, the upstream body
   (first 512 bytes) only in the log (`handleMirrorProxy`); timeout → 504; connection error → 502;
   otherwise the upstream status and body (16 MiB limit) are returned with `Content-Type: application/json`.

The shared authorizer uses `horizonauth.WriteForbidden` for a role denial. The proxy uses `http.Error`
for its own checks. Configuration (`HAPI/main.go`, `gitops/apps/horizon-api/templates/deployment.yaml`): flag `--mirror-module-url` /
`MIRROR_MODULE_URL` (platform value `https://storage-mirror-module.{prefix}horizon.svc.cluster.local:8443/`,
`gitops/templates/horizon-api.yaml:48`), `MIRROR_MODULE_TOKEN_FILE=/etc/storage-mirror-token/horizon-api`,
`MIRROR_MODULE_CA_FILE=/etc/storage-mirror/ca.crt` (both from optional Secret volumes of the controller-created copies).
`HAPI/internal/catalog/openapi_mirror.go` describes the operations; `CLI/internal/openapi_embed.json` carries
the corresponding CLI schema.

The generic Horizon API submit route `POST /v1/modules/{module}/workflowTemplates/{template}/submit`
only accepts templates in the catalog, which lists templates labelled `horizon-sdv.io/expose: "true"`.
None of the four mirror templates is listed. Horizon API clients use the dedicated proxy (section 7.2).

**Verified by test** `TestMirrorProxyForwards`, `TestMirrorProxyGates`, `TestMirrorBatchRoute`, `TestMirrorProxyUpstreamUnauthorized`,
`TestMirrorProxyHidesUpstreamServerErrors`, `TestMirrorRouteAuthorizationAndAudit` (401 without a token, viewer and
developer refused on every mutation, admin passes, audit action and target), `TestMirrorVolumeRecreate`, `TestMirrorRoutesWithRoleChecksOff`,
`TestMe` (`mirrors.admin` row), `TestOpenAPIDocumentsEndpointRoles`, `TestOpenAPIDocumentsMirrorPaths`,
`TestStorageMirrorTemplatesNotInCatalog`. Through a deployed Horizon API with
Keycloak: **not verified at runtime**.

## 10. Horizon CLI

`horizon mirror` (alias `storage-mirror`) with the standard API flags (`CLI/cmd/mirror/mirror.go:33-43`). All calls go to
`/v1/storage-mirror` with header `X-Horizon-Submitted-From: horizon-cli` (`CLI/internal/mirrors.go:95-106`,
`CLI/internal/commands.go:39`).

| Command | Flags | Call | Source |
|---|---|---|---|
| `list` | `--kind`, `--phase` | GET `/mirrors` | `CLI/cmd/mirror/mirror.go:50-67` |
| `get NAME` | | GET `/mirrors/NAME` | `CLI/cmd/mirror/mirror.go:69-86` |
| `create NAME` | `--kind` (default `repo`), `--directory`, `--manifest-url`, `--manifest-ref`, `--manifest-file`, `--sync-jobs`, `--url` (required for git), `--branches`, `--credentials-secret`, `--lfs`, `--schedule`, `--sync-timeout`, `--gc` and `--timeout` (first run only; `gc`, `firstRunSyncTimeout`), `--watch`, `--interval` (5 s) | POST `/mirrors` | `CLI/cmd/mirror/mirror.go:88-187` |
| `update NAME` | `--manifest-ref`, `--manifest-file`, `--sync-jobs`, `--branches`, `--lfs`, `--schedule`, `--sync-timeout`, `--suspend`, `--resume` (only changed flags are sent) | PATCH `/mirrors/NAME` | `CLI/cmd/mirror/mirror.go:189-253` |
| `sync [NAME…]` | `--all`, `--kind` (with `--all`: `repo`, `git`; default all kinds), `--gc` and `--timeout` (these runs only; `gc`, `syncTimeout`; sent only when given), `--watch`, `--interval` | one name: POST `/mirrors/NAME/sync`; several or `--all`: POST `/syncs` | `CLI/cmd/mirror/mirror.go:255-323` |
| `batch BATCH_ID` | | GET `/syncs/BATCH_ID`; prints the state, the counts and one line per mirror | `CLI/cmd/mirror/mirror.go:325-341`, `CLI/internal/mirrors.go:315-358` |
| `status NAME` | `--watch/-w`, `--interval` | GET `/mirrors/NAME/status`; with watch, polls until no current or pending run and exits non-zero if the watched run did not succeed | `CLI/cmd/mirror/mirror.go:343-361`, `CLI/internal/mirrors.go:239-271` |
| `runs NAME` | | GET `/mirrors/NAME/runs` | `CLI/cmd/mirror/mirror.go:363-376` |
| `cancel NAME` | | POST `/mirrors/NAME/sync/cancel` | `CLI/cmd/mirror/mirror.go:378-395` |
| `delete NAME` | `--purge`, `--yes` (otherwise the name must be typed) | DELETE `/mirrors/NAME[?purge=true&confirm=NAME]` | `CLI/cmd/mirror/mirror.go:397-450` |
| `import DIRECTORY…` or `--all` | `--all` | POST `/import` | `CLI/cmd/mirror/mirror.go:452-482` |
| `volume` | | GET `/volume` | `CLI/cmd/mirror/mirror.go:484-495` |
| `volume recreate` | `--confirm NAME` (required; the Filestore instance name) | POST `/volume/recreate?confirm=NAME` | `CLI/cmd/mirror/mirror.go:497-522` |
| `config` | | GET `/config` | `CLI/cmd/mirror/mirror.go:524-533` |

Text progress line (`CLI/internal/mirrors.go:161-208`): phase, attempt, projects, objects, refs, a 20-character bar,
percent, elapsed, ETA, state, `(stale)`, run name, current project and the `horizon workflow logs` hint.

**Verified by test** `TestFormatProgress`, `TestMirrorStatusWatchUntilDone`, `TestMirrorList`, `TestRunOptionFlags`, `TestSyncKindNeedsAll`, `TestBatchOutput`. CLI against a cluster:
**not verified at runtime**.

## 11. Security

### 11.1 Identities and RBAC

| Identity | Permissions | Source |
|---|---|---|
| SA `horizon/storage-mirror-module` | Role in `horizon`: CRs and status/finalizers; `filestoreinstances` incl. delete; ConfigMaps get/list/watch/create, and update/patch/delete on `storage-mirror-catalog` only; PVCs get/list/watch/create/delete; leases; `events.k8s.io` Events create/patch; Secrets create, and get/update on the two API Secret names | `CH/templates/rbac.yaml:20-82` |
| | Role in `workflows`: Workflows get/list/watch/patch; PVCs get/list/watch/create/delete; Secrets create, and get/update on the two API Secret names | `CH/templates/rbac.yaml:83-123` |
| | Role in `horizon-api`: Secrets create, and get/update on the two API Secret names | `CH/templates/rbac.yaml:124-155` |
| | Role in `jenkins` (only when the Jenkins consumer is enabled): PVCs get/list/watch/create; delete on the configured claim name only | `CH/templates/rbac.yaml:156-191` |
| | ClusterRole: PersistentVolumes all verbs; only while the Jenkins consumer is off: PVCs get/delete on the configured Jenkins claim name (volume destroy) | `CH/templates/rbac.yaml:192-227` |
| SA `workflows/storage-mirror-sync` | RoleBinding to `argo-workflowtaskresults`; Workload Identity annotation to `gke-argo-workflows-sa` | `WF/templates/workflowtemplates.yaml:262-293` |
| GSA `gke-argo-workflows-sa` (Terraform `sa9`) | gains the KSA binding `workflows/storage-mirror-sync`, used by the Argo wait sidecar to archive step logs (the agent makes no GCP call); existing roles unchanged; a dedicated GSA is a follow-up (section 17) | `terraform/env/main.tf:394-425` |
| Config Connector GSA `gke-config-connector-sa` (`sa11`) | baseline `roles/editor`, `roles/iam.serviceAccountTokenCreator`; no change | `terraform/env/main.tf:458-503` |

RBAC cannot restrict `create` by name, so Secrets `create` is namespace-wide in those three namespaces
(`CH/templates/rbac.yaml:58-65`). The controller does not create Workflows; runs start through the Sensors' SA
`sensor-submit-workflow` (baseline, `gitops/templates/argo-events.yaml:85-160`).

### 11.2 API tokens and TLS

`secrets.Ensure` (`CTL/internal/secrets/secrets.go:79-107`) runs at controller start:

- Token Secret `storage-mirror-module-api-token` in `horizon` (`CTL/internal/secrets/secrets.go:109-140`):
  `tokens.json` `{caller: {current, previous?}}` for callers `default`, `horizon-api`, `storage-mirror-agent` (48
  random alphanumeric characters each, `CTL/internal/secrets/secrets.go:267-280`), plus one key per caller with the
  current token. Missing callers get a token; existing entries (including `previous`) are kept.
- TLS Secret `storage-mirror-module-api-tls` (`kubernetes.io/tls`) in `horizon` (`CTL/internal/secrets/secrets.go:142-160`):
  generated only when missing; ECDSA P-256 CA `storage-mirror-module-ca` and server certificate (8250 days) for
  `storage-mirror-module`, `.<ns>`, `.<ns>.svc`, `.<ns>.svc.cluster.local` (`CTL/internal/secrets/secrets.go:162-220`).
- Copies (`CTL/internal/secrets/secrets.go:92-104`): in `workflows`, the agent token only and `ca.crt`; in
  `horizon-api`, the `horizon-api` token only and `ca.crt`. A copy that differs is rewritten
  (`CTL/internal/secrets/secrets.go:222-265`).
- All Secrets carry labels `app.kubernetes.io/name: storage-mirror-module` and `horizon-sdv.io/module: storage-mirror`
  and no ownerReferences. They are not chart resources (`CH/templates/deployment.yaml:72-79`), so Argo CD renders never
  regenerate them and a module disable does not delete them; they survive like the mirror data and are reused on
  re-enable.
- Rotation: set `previous` and a new `current` for a caller in `tokens.json` and restart the controller; it rewrites
  the per-caller keys and the copies (`CH/README.md:132-136`). Horizon API re-reads its token file on each call
  (`HAPI/internal/api/mirrors.go`, `readSecretFile`).

**Verified by test** `TestEnsureCreatesAndReuses` (creation, certificate verifies against the copied CA for the service
DNS name, second start reuses tokens and certificate, tampered copy restored), `TestEnsureKeepsRotationEntries`;
`sim: controller created the API Secrets; copies carry one caller token each`; kind `restart reuses the API token and
TLS Secrets`. Behaviour across an Argo CD disable and re-enable: **not verified at runtime**.

### 11.3 NetworkPolicies

| Policy | Namespace | Rule | Source |
|---|---|---|---|
| `allow-storage-mirror-module-egress` | horizon | controller egress TCP 443 to `0.0.0.0/0` except `169.254.169.254/32`; TCP 12000 to `argo-events` | `CH/templates/network-policies.yaml:18-48` |
| `allow-storage-mirror-module-ingress` | horizon | TCP 8080 from `probeSourceCIDRs`; TCP 8443 from workflows pods labelled `horizon-sdv.io/storage-mirror-api-client=true` and from namespace `horizon-api` | `CH/templates/network-policies.yaml:50-86` |
| `allow-workflow-pods-to-storage-mirror-module` | workflows | Workflow pods egress TCP 8443 to the controller pod | `gitops/templates/argo-workflows.yaml:390-417` |
| `allow-webhook-ingress` | argo-events | Platform policy, always rendered; includes the mirror controller in `horizon` alongside the existing namespace rules (section 5.2) | `gitops/templates/argo-events.yaml` |

DNS for the controller comes from the platform `allow-dns` policy in `horizon` (baseline
`gitops/templates/namespaces.yaml`). **Verified by test**: the kind run applies the platform policies rendered from the
root chart plus kind-only additions (`E2E/run.sh:192-202`, `E2E/manifests/harness-policies.yaml:21-75`).
Passing the scenarios confirms the tested flows work, not that the target cluster enforces every policy.

### 11.4 ValidatingAdmissionPolicy

Two policies on Pod CREATE in the workflows namespace, both `failurePolicy: Fail` with binding action `Deny`:

- `{prefix}storage-mirror-rw-claim` (`CH/templates/validating-admission-policy.yaml:21-55`): a pod that mounts claim
  `storage-mirror-rw` must use service account `storage-mirror-sync`.
- `{prefix}storage-mirror-sync-secrets` (`CH/templates/validating-admission-policy.yaml:57-97`): match condition
  service account `storage-mirror-sync`; every `secret` volume and every `projected` Secret source must name
  `storage-mirror-git-*` or the API TLS Secret (`api.tlsSecretName`, `storage-mirror-module-api-tls`). This covers the
  credentials volume, whose Secret name is a workflow parameter that a direct webhook post can set (section 7.2).

**Verified by test**: `admission: only storage-mirror-sync may mount storage-mirror-rw`, `admission: storage-mirror-sync
may not mount other Secrets` (Secret `storage-mirror-module-api-token`) and `admission: storage-mirror-sync may mount
storage-mirror-git-* and the API CA Secret` (server dry runs, `E2E/scenarios.sh:141-175`; kind and API-server modes).

### 11.5 Horizon API capability

Mirror access uses the shared Horizon roles; there is no mirror-specific Keycloak role. Reads need `platform.view`
(`viewer`). Mutations need the capability `mirrors.admin` (`capMirrorsAdmin` in `HAPI/internal/api/access.go`):
required role `admin`, label "Create, change, sync, cancel, delete and import mirrors; manage the mirror volume",
reason "Mirror changes use the shared mirror volume and can delete mirror data for everyone." The reason is returned in
the 403 body and by `GET /v1/me`. `keycloak-post-horizon-api` maps the `admin` client role of `horizon-api` to the
`administrators` group (`KC/keycloak.mjs`); a service account such as `service-account-horizon-api-ci` needs that client
role to change mirrors. With `roleChecks: false` every signed-in caller has every capability, as on the other routes.

Enforcement is in the Horizon API proxy (section 9.2) for mutating routes, and the generic submit route cannot reach
the storage-mirror templates (section 7.2). The controller API itself has no role check; it trusts the `horizon-api`
and `default` callers. The capability does not cover a run posted straight to the webhook by a pod that NetworkPolicy
lets reach it (section 11.3); see sections 5.2 and 18 for the outstanding review decision.
**Verified by test** `TestMirrorRouteAuthorizationAndAudit`, `TestMirrorRoutesWithRoleChecksOff` and `TestMe`
(section 9.2). Against Keycloak: **not verified at runtime**.

### 11.6 Git credentials Secrets

The `run-git-credentials` step mounts the Secret named by `gitCredentialsSecret`, and the agent sends its contents to
the mirror URL host. Only Secrets named `storage-mirror-git-*` can be used, checked three times: `BuildMirror`
(`CTL/internal/api/mirrors.go:242-244`), the CRD pattern on `credentialsSecretRef.name`
(`CTL/api/v1alpha1/types.go:367-371`, constant `GitCredentialsSecretPrefix` at `CTL/api/v1alpha1/types.go:85`), and
the agent before it reads the files (`AGT/internal/mirror/agent.go:337-339`). For runs posted directly to the webhook
the agent check stops the contents of another Secret from being read, and the admission policy
`storage-mirror-sync-secrets` stops it from being mounted at all (section 11.4); the step itself is chosen by
`useGitCredentials`, not by the Secret name (section 7.2). **Verified by test** `TestBuildMirrorValidation`,
`TestMirrorCEL`, `TestSetupCredentialsNeedsPrefixedSecret`, `TestCredentialLine`, `admission: storage-mirror-sync may not
mount other Secrets`; kind `private git mirror reaches Ready (credentials
Secret mounted)` with Secret `storage-mirror-git-e2e`.

## 12. Config Connector and Terraform

Mirror volume: the controller creates the `FilestoreInstance` (section 5.6); Terraform creates no Filestore resource.
Config Connector's GSA permissions are unchanged (`terraform/env/main.tf:500-503`).

storage-gcs buckets:

- `gitops/modules/storage-gcs-module/templates/kcc-buckets.yaml:20-43`: for each `config.projectBuckets.names` (default
  `aaos`, `openbsw`) a `StorageBucket` `{projectID}-<name>` in `{prefix}horizon`, location `config.storageLocation`
  (required), uniform bucket-level access, `publicAccessPrevention: enforced`
  (`gitops/modules/storage-gcs-module/templates/kcc-buckets.yaml:41`), `deletion-policy: abandon`, Argo CD
  `Delete=false,Prune=false,SkipDryRunOnMissingResource=true`, sync wave -1; gated by `config.projectBuckets.manage`
  (default true, a missing `projectBuckets` map renders nothing) and the main environment
  (`gitops/modules/storage-gcs-module/values.yaml:54-61`). Terraform never set public access prevention
  (`terraform/modules/sdv-gcs/main.tf:17-21`), so acquisition changes the live buckets; the upgrade guide assumes no
  public bindings exist and says how to check (`docs/guides/upgrade_guide_5_1_0_to_5_2_0.md:53-64`).
- `storageLocation` comes from MODULE_CONFIG `storageLocation: ${var.gcp_storage_location}`
  (`terraform/modules/sdv-gke-apps/main.tf:523`, baseline).
- Terraform `module.sdv_gcs` and `module.sdv_gcs_openbsw` replaced by `removed { lifecycle { destroy = false } }` and
  dropped from the `sdv_gke_cluster` dependencies. The two `removed` blocks are in
  `terraform/modules/base/main.tf:257-274`. IAM remains in Terraform, including the custom bucket creator
  role and its binding (`terraform/modules/base/main.tf:90-105`).
- The storage-gcs chart version and `appVersion` are 1.1.0 (`gitops/modules/storage-gcs-module/Chart.yaml:18-20`), and
  its README opens with the Module Metadata table (`gitops/modules/storage-gcs-module/README.md:15-29`), describes the
  Config Connector ownership and that on a fresh installation the buckets exist only once `storage-gcs` is enabled
  (`gitops/modules/storage-gcs-module/README.md:33`), and tells users with old `GCSBucket` CRs for these buckets to
  delete them with `Retain` and not to import the buckets back into Terraform
  (`gitops/modules/storage-gcs-module/README.md:155`). `docs/terraform.md` describes the same ownership
  (`docs/terraform.md:115`, `docs/terraform.md:162`, `docs/terraform.md:192`).
- The Storage GCS 1.1.0 internal workflows retain the curl `runAsUser: 100` setting from
  [PR #227](https://github.com/GoogleCloudPlatform/horizon-sdv/pull/227)
  (`gitops/modules/storage-gcs-module/argo-workflows/templates/workflowtemplates-internal.yaml:48`,
  `gitops/modules/storage-gcs-module/argo-workflows/templates/workflowtemplates-internal.yaml:101`,
  `gitops/modules/storage-gcs-module/argo-workflows/templates/workflowtemplates-internal.yaml:183`).
- Upgrade: `docs/guides/upgrade_guide_5_1_0_to_5_2_0.md` (indexed in `docs/guides/README.md:33`): the plan must show both
  bucket resources as no longer managed (forget), not destroyed; enable `storage-gcs` so Config Connector acquires
  them; check `public_access_prevention` (`docs/guides/upgrade_guide_5_1_0_to_5_2_0.md:66-96`).

Terraform additions:

| Change | Source |
|---|---|
| `sa9` gains KSA `workflows/storage-mirror-sync` | `terraform/env/main.tf:414-417` |
| Image versions in `versions.yaml` are read by `locals.tf` through `local.versions.images[...]` | Section 3.2 lists each image and its source |
| Terraform sets `storageMirror.network`, `containerImages.storageMirrorModule` and `containerImages.storageMirrorSync` on the root Application. Module Manager merges the forwarded configuration into the module Application. | `terraform/modules/sdv-gke-apps/main.tf:528-529`, `terraform/modules/sdv-gke-apps/main.tf:563-564`, `gitops/templates/module-manager.yaml:70-73`, `gitops/templates/module-manager.yaml:83-84` |

Local tests do not provision GCP resources. Section 16.5 records the earlier SBX Filestore result;
bucket handover and retention still need environment verification.

## 13. Integration changes outside the module

| Area | Change | Source |
|---|---|---|
| `workloads-android` | passes `aospMirror.enabled` = `softFeaturesEnabled["storage-mirror"]` to `aaos-builder`; chart 0.2.2 / appVersion 0.2.2. No dependency on `storage-gcs`, whose `StorageBucket` now creates `{project}-aaos`: on a fresh installation `storage-gcs` must be enabled first, documented, not enforced (`AAOS/README.md:72`, upgrade guide) | `gitops/modules/workloads-android/templates/application-workloads-android.yaml:56-58`, `gitops/modules/workloads-android/Chart.yaml:18-20` |
| `aaos-builder` values | `aospMirror.{enabled=false, claimName=storage-mirror-ro, mountPath, rootSubdir}`; `spec.useLocalAospMirror="false"`, `spec.aospMirrorDirName="none"`. `none` is a "not set" sentinel: a non-empty default makes the parameter optional for Horizon API submits (`validateParams` in `HAPI/internal/api/server.go`). The shell uses the name only when `useLocalAospMirror=true`, and the init check rejects `none` then. | `AAOS/values.yaml:55-63`, `AAOS/values.yaml:90-94` |
| `aaos-builder` gate | enabled only when `aospMirror.enabled` and not the ABFS variant | `AAOS/templates/_helpers.tpl:50-55` |
| `aaos-builder` template | parameters `useLocalAospMirror` (`true` or `false`) and `aospMirrorDirName` appended after `aiReviewRuntime`. The read-only claim is not a workflow volume: init, build, storage and gemini-review have an Argo expression in `podSpecPatch` that adds the volume `aosp-mirror` and its read-only mount to the container `main` only when `useLocalAospMirror` is exactly `true`. Every other value gives an empty string, and the pod does not refer to the claim. With `true` and no claim the init pod stays `Pending` | `AAOS/templates/workflow/workflowtemplates.yaml:152-163`, `AAOS/templates/_helpers.tpl:57-78` |
| `aaos-builder` env | `USE_LOCAL_AOSP_MIRROR`, `AOSP_MIRROR_DIR_NAME`, `MIRROR_DIR_FULL_PATH=<mountPath>/<rootSubdir>/<dir>`; consumed by the baseline `workloads/android/pipelines/builds/aaos_builder/aaos_initialise.sh:96-122` (`--reference`) | `AAOS/templates/_env.tpl:60-68` |
| `aaos-builder` init check | fails if `useLocalAospMirror=true` and the directory is empty, `none`, contains `/` or starts with `.` | `AAOS/templates/workflow/_init.tpl:76-81` |
| `aaos-builder` Sensor | body fields `useLocalAospMirror`, `aospMirrorDirName` mapped to the two parameter indexes after `aiReviewRuntime` (13 and 14 in the standard job, after `postRepoCommand` at 11) | `AAOS/templates/workflow/sensors.yaml:21-25`, `AAOS/templates/workflow/sensors.yaml:86-91`, `AAOS/templates/workflow/sensors.yaml:156-167` |
| Jenkins `sync_mirror.sh` | Sync All skips catalog entries whose `type` is neither `repo` nor `null` | `workloads/android/pipelines/environment/mirror/sync_mirror/sync_mirror.sh:162-169` |
| Jenkins Sync Mirror gc | New `booleanParam` `RUN_GARBAGE_COLLECTOR`, default false (`workloads/android/pipelines/environment/mirror/sync_mirror/groovy/job.groovy:83-93`), passed as the last argument of `sync_mirror.sh` (`workloads/android/pipelines/environment/mirror/sync_mirror/Jenkinsfile:306`); `sync_mirror.sh` defaults it to false and threads it through `process_single_mirror` and `sync_mirror_with_retries` (`workloads/android/pipelines/environment/mirror/sync_mirror/sync_mirror.sh:29`, `workloads/android/pipelines/environment/mirror/sync_mirror/sync_mirror.sh:53`, `workloads/android/pipelines/environment/mirror/sync_mirror/sync_mirror.sh:115-116`, `workloads/android/pipelines/environment/mirror/sync_mirror/sync_mirror.sh:186-187`, `workloads/android/pipelines/environment/mirror/sync_mirror/sync_mirror.sh:228-229`, `workloads/android/pipelines/environment/mirror/utils/utils.sh:659`, `workloads/android/pipelines/environment/mirror/utils/utils.sh:682`); `sync_mirror` runs `git gc --aggressive --prune=all` only when it is `true`, otherwise it logs that gc was skipped (`workloads/android/pipelines/environment/mirror/utils/utils.sh:546`, `workloads/android/pipelines/environment/mirror/utils/utils.sh:637-642`). Return codes unchanged. Documented in `docs/workloads/android/environment/mirror.md:83-84` | same |
| Platform Horizon API | `mirrorModuleUrl` value; egress comment | `gitops/templates/horizon-api.yaml:48`, `gitops/templates/gateway-horizon-api.yaml:142` |
| Platform Argo | NetworkPolicies (section 11.3) | `gitops/templates/argo-workflows.yaml:390-417`, `gitops/templates/argo-events.yaml:49-83` |
| Module Manager config | forwards `storageMirror.network`, both mirror images and the separate `modules.mtk-connect.containerImage` setting | `gitops/templates/module-manager.yaml:70-73`, `gitops/templates/module-manager.yaml:83-88` |

Every aaos-builder addition is inside the `aaos-builder.aospMirrorEnabled` condition. **Verified by test**
`TestAaosBuilderMirrorParamsOptional` (`HAPI/internal/api/aaos_mirror_params_test.go:32-84`): renders the chart with
`aospMirror.enabled=true` and checks that `validateParams` accepts a submit without the two mirror parameters (it fails
with the former empty default). The aaos-builder mirror mount is **not verified at runtime**.

## 14. Configuration reference

### 14.1 MODULE_CONFIG keys read by the module

Module Manager replaces the module Application's `config` with MODULE_CONFIG, the `config` block that
`gitops/templates/module-manager.yaml` renders from the root Application values; the storage-mirror keys are forwarded at
`gitops/templates/module-manager.yaml:70-73` and `gitops/templates/module-manager.yaml:83-84`. The chart guesses none of
the required values: nested maps are read through `| default dict`, and a missing value stops the render with the
message in the table. `CH/ci/lint-values.yaml` (and `WF/ci/lint-values.yaml` for the child chart) holds placeholder
values for `helm lint` / `helm template`; a render without values is not expected to pass (`CH/README.md:65-84`).

| Key | Used for | Source |
|---|---|---|
| `config.namespacePrefix` | namespace names, ClusterRole/VAP names | `CH/templates/_helpers.tpl:24-42` |
| `config.projectID` | `GOOGLE_CLOUD_PROJECT`; child `projectID` (Workload Identity annotation) | `CH/templates/deployment.yaml:68-69`, `CH/templates/application-argo-workflows.yaml:40` |
| `config.zone` | default for `mirror.volume.zone`; required (`mirror.volume.zone or config.zone is required`) | `CH/templates/storagemirrorconfig.yaml:38` |
| `config.isSubEnvironment` | disables the whole chart when true | `CH/templates/_helpers.tpl:20-22` |
| `config.enableNetworkPolicies` | renders the module NetworkPolicies | `CH/templates/network-policies.yaml:17` |
| `config.probeSourceCIDRs` | ingress for kubelet probes | `CH/templates/network-policies.yaml:65-72` |
| `config.storageMirror.network` | `spec.volume.network`; required (`config.storageMirror.network is required (MODULE_CONFIG)`) | `CH/templates/storagemirrorconfig.yaml:39` |
| `config.containerImages.storageMirrorModule`, `.storageMirrorSync` | images; required (`config.containerImages.<name> is required (MODULE_CONFIG)`) | `CH/templates/deployment.yaml:44`, `CH/templates/application-argo-workflows.yaml:41` |
| `config.nginx.image`, `.tag` | overview nginx; required | `CH/templates/module-overview-http.yaml:72-73` |
| `config.alpine.image`, `.tag` | child `alpineImage` for the volume-init permissions step (section 6); required | `CH/templates/application-argo-workflows.yaml:42-43` |
| `moduleName`, `argocd.namespace`, `argocd.project`, `repo.url`, `repo.revision` | child Application | `CH/templates/application-argo-workflows.yaml:21-35` |
| `overviewServiceName`, `overviewNamespace` | overview objects; `overviewNamespace` is not prefixed with `namespacePrefix` because Module Manager injects it from the static catalog entry `overviewServiceNamespace: storage-mirror-overview` | `CH/templates/module-overview-http.yaml:23-119`, `gitops/apps/module-manager/templates/module-catalog.yaml:130-136` |

### 14.2 Chart values (`CH/values.yaml`)

| Key | Default | Consumer |
|---|---|---|
| `mirror.volume.*` | `resourceID sdv-storage-mirror`, `existingInstance ""`, `capacityGb 2048`, `tier ZONAL`, `zone ""`, `reservedIpRange ""`, `shareName mirror`, `allowDestroy false` | `StorageMirrorConfig.spec.volume` (`CH/values.yaml:58-70`) |
| `mirror.layout.mountPath` | `/mnt/mirror-filestore-pvc` | child `mountPath` only (`CH/values.yaml:71-73`) |
| `mirror.layout.rootSubdir` | `horizon-mirrors` | `spec.layout.rootSubdir` and child `rootSubdir` (`CH/values.yaml:74`) |
| `mirror.defaults.repo.*` | `https://android.googlesource.com/platform/manifest`, `android-17.0.0_r1`, `default.xml`, 3, `20h` | spec.defaults and child defaults (`CH/values.yaml:75-81`) |
| `mirror.defaults.git.*` | branches `["*"]`, excludeRefs `refs/pull/*`, `refs/changes/*`, `refs/merge-requests/*`, `6h` | same (`CH/values.yaml:82-85`) |
| `mirror.defaults.lfs` | `Disabled` | same (`CH/values.yaml:86`) |
| `mirror.schedules` | `[]` | spec.schedules (`CH/values.yaml:87-90`) |
| `mirror.scheduleAll.*` | `enabled false`, `cron ""`, `kinds [repo]`, `gc ""`, `syncTimeout ""` | spec.scheduleAll (`CH/values.yaml:91-100`) |
| `mirror.concurrency.maxParallelSyncs` | 1 | Argo semaphore only (`CH/values.yaml:101-103`) |
| `mirror.retention.*` | 10, `["refs/changes/*"]`, `None`, 14 | spec.retention and child retention (`CH/values.yaml:104-110`) |
| `mirror.consumers.jenkins.*` | `enabled true`, `claimName sdv-mirror-filestore-pvc`, `readOnly true` | spec.consumers, Jenkins RBAC, `JENKINS_NAMESPACE` (`CH/values.yaml:111-116`) |
| `mirror.consumers.workflows.*` | `storage-mirror-rw`, `storage-mirror-ro` | spec.consumers, VAP, child `rwClaimName` (`CH/values.yaml:117-119`) |
| `mirror.adoptExisting` | false | spec (`CH/values.yaml:120`) |
| `workflows.resources.*`, `activeDeadlineSeconds.*`, `ttlSecondsAfterSuccess`, `ttlSecondsAfterFailure` | section 7.2 | child chart (`CH/values.yaml:123-140`) |
| `config.nginx`, `config.alpine` (render defaults only; MODULE_CONFIG replaces them) | `nginx:1.29`, `alpine:3.24` | `CH/values.yaml:48-54` |
| `api.tokenSecretName`, `api.tlsSecretName` | `storage-mirror-module-api-token`, `storage-mirror-module-api-tls` | controller env, RBAC resource names, child chart (`CH/values.yaml:142-144`) |

The child chart also has `gcpServiceAccount: gke-argo-workflows-sa` (`WF/values.yaml:27-28`), not set by the parent,
`podGcStrategy` (default `OnPodCompletion`), `terminationGracePeriodSeconds` (default 120, section 7.2) and `alpineImage` (default `alpine:3.24`, set by the parent)
(`WF/values.yaml:61-66`).

### 14.3 Horizon API values

`gitops/apps/horizon-api/values.yaml` sets `mirrorModuleUrl` (default `""`, platform supplies the module URL),
`roleOrder` (default `viewer,developer,admin`) and `roleChecks` (default `true`). Section 9.2 explains which role
each mirror route needs.

## 15. Sequences

### 15.1 Enable

```mermaid
sequenceDiagram
  participant MM as Module Manager
  participant ACD as Argo CD
  participant C as Controller
  participant K as Config Connector
  participant AE as Argo Events
  participant AW as Argo Workflows
  participant A as mirror-agent
  Note over MM: MODULE_CONFIG = config rendered by gitops/templates/module-manager.yaml<br/>(storageMirror.network, containerImages.storageMirror*, nginx, alpine)
  MM->>ACD: app-of-apps mod-storage-mirror (catalog entry, config = MODULE_CONFIG)
  ACD->>ACD: CRDs; wave 0 SA, RBAC, NP, VAP; wave 1 Deployment; wave 2 StorageMirrorConfig
  ACD->>ACD: child mod-storage-mirror-argo-workflows: wave 6 SA, semaphore; wave 7 WorkflowTemplates; wave 8 Sensors
  C->>C: create or reuse API token and TLS Secrets (+ copies in workflows, horizon-api)
  C->>K: create FilestoreInstance storage-mirror (abandon)
  K-->>C: Ready + IP
  C->>C: static PVs + PVCs (workflows rw/ro, jenkins)
  C->>AE: POST storage-mirror-volume-init (resent after 2 min if no Workflow appears)
  AE->>AW: Sensor submits Workflow
  AW->>A: permissions (root) then init-volume
  A->>C: POST /internal/v1/catalog
  C->>C: ConfigMap storage-mirror-catalog, VolumeInitialized=True
```

Wave annotations: `CH/templates/rbac.yaml:28`, `CH/templates/deployment.yaml:24`,
`CH/templates/storagemirrorconfig.yaml:28`, `WF/templates/workflowtemplates.yaml:33`,
`WF/templates/workflowtemplates.yaml:258`, `WF/templates/workflowtemplates.yaml:270`, `WF/templates/sensors.yaml:33`.
The MODULE_CONFIG hop is exercised by the harness: it renders the root chart, takes the `config` of the rendered
`module-manager` Application and fails if a key the module needs is empty (`E2E/run.sh:78-91`,
`E2E/render.py:76-99`). Enable through Module Manager and Argo CD: **not verified at runtime** (the harness applies
rendered manifests with kubectl).

### 15.2 Create and sync with progress

```mermaid
sequenceDiagram
  participant U as CLI / client
  participant H as Horizon API
  participant C as Controller
  participant AE as Argo Events
  participant AW as Argo Workflows
  participant A as mirror-agent
  U->>H: POST /v1/storage-mirror/mirrors (role checked)
  H->>C: POST /api/v1/mirrors (Bearer horizon-api, X-Horizon-User)
  C->>C: validate (live reads), create StorageMirror (created-by, sync-request-id)
  C-->>U: 201 {requestId}
  C->>C: reconcile: finalizer, phase Pending, ValidateCreate, save dispatch Sending
  C->>AE: POST body (template, requestId, params)
  AE->>AW: Workflow webhook-storage-mirror-create-xxxxx (labels mirror, request-id)
  AW->>AW: semaphore sync + mutex storage-mirror-<dir>
  AW->>A: mirror-agent create
  loop every 5 s
    A->>C: PUT /internal/v1/runs/<wf>/progress
  end
  A->>A: metadata.yaml under flock
  A->>C: POST /internal/v1/catalog
  AW-->>C: Workflow Succeeded (watch)
  C->>C: phase Ready, lastRun, history
  U->>H: GET .../status (polling, --watch)
  H->>C: GET /api/v1/mirrors/<name>/status
```

Sync uses the same path after `POST …/sync` records the request (sections 5.3 and 5.4)
(`CTL/internal/api/mirrors.go:474-511`).

### 15.3 Delete

```mermaid
sequenceDiagram
  participant U as Client
  participant C as Controller
  participant AE as Argo Events
  participant A as mirror-agent
  U->>C: DELETE /api/v1/mirrors/<name> (Retain)
  C->>C: deletionPolicy=Retain, delete-requested-by, delete CR
  C->>C: reconcileDelete: remove finalizer
  Note over C: data and catalog entry stay (listed as managed:false)
  U->>C: DELETE /api/v1/mirrors/<name>?purge=true&confirm=<name>
  C->>C: deletionPolicy=Delete, delete CR (finalizer holds it), save delete-request-id and pending status
  C->>AE: POST storage-mirror-delete (confirm=directory, submitter delete-requested-by)
  AE->>A: Workflow under semaphore + mutex
  A->>A: rm -rf directory (bytesFreed), remove catalog entry
  A->>C: POST /internal/v1/catalog
  C->>C: delete run Succeeded: remove finalizer
```

### 15.4 Disable

Code facts relevant to disable (behaviour with Module Manager and Argo CD: **not verified at runtime**):

- CRDs carry `Delete=false,Prune=false` (`CH/crds/storagemirrors.yaml:23`, `CH/crds/storagemirrorconfigs.yaml:23`).
- `StorageMirrorConfig/default` is Argo CD managed and has neither a finalizer nor `Delete=false` (`CH/templates/storagemirrorconfig.yaml:15-31`), so
  a disable deletes it with its status; enable creates it again. ConfigMap `storage-mirror-catalog` stays, with the list of unregistered
  directories (section 5.7).
- StorageMirror CRs are created by the API or by import, not by Argo CD; each carries the data finalizer.
- FilestoreInstance, PVs, PVCs and the API Secrets are created by the controller without ownerReferences (no
  `OwnerReference` in `CTL/internal`), and the FilestoreInstance has `deletion-policy: abandon`
  (`CTL/internal/volume/volume.go:115-119`). None of them is a chart resource, so a disable leaves them in place.
- The child Application has the Argo CD resources finalizer (`CH/templates/application-argo-workflows.yaml:28-29`).
- The catalog entry sets `autoDisableWhenUnused: false`.

## 16. Test coverage

### 16.1 Unit and integration tests

| Package | Tests |
|---|---|
| `CTL/internal/api` | `TestCallerRouting`, `TestCreateSyncDelete`, `TestCreateRepoNeedsManifest`, `TestSyncRefusedWhenSuspended`, `TestLiveReadsBeforeMutations`, `TestBuildMirrorValidation`, `TestProgressRequiresModuleRun`, `TestCatalogReportAndUnmanagedList`, `TestGitMirrorNeedsReadOnlyJenkinsClaim`, `TestVolumeDestroyNeedsBothKeys`, the capacity, condition and recreate tests of `volume_test.go` (section 9.1), the destroy tests of `destroy_test.go` (section 9.1), `TestParallelSyncPosts`, `TestSyncResponsesAndPendingStatus`, `TestSyncRightAfterCreateJoinsTheCreateRun`, the run option tests of `options_test.go` the batch tests of `batch_test.go` (section 9.1) and the import and delete tests of `import_test.go` (section 5.7) |
| `CTL/internal/catalog` | `TestParseJenkinsCatalog`, `TestParseEmptyAndWrongRoot`, `TestStoreRetriesOnConflict`, `TestStoreDoesNotRestoreDeletedCatalog` |
| `CTL/internal/controller` | `TestNewMirrorDispatchesCreateOnce`, `TestImportedUninitializedWaitsForSync`, `TestCreateNotDispatchedWithoutManifest`, `TestRunsDriveStatusAndProgress`, `TestSyncRequestDispatchesAndDeduplicates`, `TestDeleteRetainReleasesFinalizer`, `TestDeletePurgeWaitsForDeleteRun`, `TestWorkflowWithoutCRIsNotAdopted`, `TestConfigReconcileCreatesInstanceThenClaims`, `TestDueAt`, `TestValidateSchedule`, `TestConfigReconcileFlagsNeverFiringSchedule`, `TestImportCreatesRetainCRs`, `TestParseArgoProgress`, `TestConfigReconcileTestNFSDriver`, `TestVolumeInitLostDispatchIsResent`, `TestStatusChangedThrottlesProgressOnly`, the condition and Event tests of `conditions_test.go` (sections 5.6 and 9.1), and the request tracking, run option, batch and `scheduleAll` tests of `requests_test.go`, `options_test.go` and `batch_test.go` (sections 5.3 to 5.5), the import and adoption tests of `unregistered_test.go` (section 5.7), the destroy tests of `destroy_test.go` (sections 5.4 to 5.6 and 9.1) |
| `CTL/internal/crdtest` (envtest; skipped without `KUBEBUILDER_ASSETS`) | `TestConfigCEL`, `TestMirrorCEL`, `TestWorkflowTemplatesAgainstArgoSchema` (Argo Workflows v3.7.10 full CRDs, strict field validation) |
| `CTL/internal/dispatch` | `TestParamOrderMatchesChart`, `TestBodyCarriesEveryParameter`, `TestBodyRejectsMultiline`, `TestDispatchPosts`, `TestMirrorRunParamsDefaults`, `TestRunOptionPrecedence`, `TestGCDefaultMatchesChart` |
| `CTL/internal/secrets` | `TestEnsureCreatesAndReuses`, `TestEnsureKeepsRotationEntries` |
| `CTL/internal/volume` | `TestFilestoreInstanceAbandonAndShape`, `TestInstanceIPAndReady`, `TestConsumersAndPV`, `TestValidateCapacity`, `TestActualCapacityGb` |
| `AGT/internal/catalog` | `TestRoundTripKeepsJenkinsFormat`, `TestSetKeepsOrderAndQuotesNumbers`, `TestEmptyRootFromJenkins`, `TestUpdateCreatesAndRewritesAtomically` |
| `AGT/internal/mirror` | `TestGCRunsOnlyWhenAskedFor`, `TestRepoRetriesFollowJenkinsPolicy`, `TestTimeoutIsNotRetried`, `TestManifestURLIsImmutable`, `TestSyncUsesCatalogParameters`, `TestDeleteNeedsConfirm`, `TestValidateDirectory`, `TestParseTimeout`, `TestGitMirrorEndToEnd`, `TestGitBranchSubset`, `TestGitLFSAutoDetectAndFetch` (skipped without git-lfs), `TestCredentialLine`, `TestSetupCredentialsNeedsPrefixedSecret`, `TestRepoManifestURLMustBeHTTPS`, `TestChildProcessesAllowOnlyHTTPS`, the cancel tests of `cancel_test.go` (section 8.2) |
| `AGT/internal/progress` | `TestRepoFetchLines`, `TestRepoInterleavedSyncLines`, `TestGitLines`, `TestLFSAndCounts`, `TestEta` |
| `AGT/internal/report` | `TestPublishAllChannels`, `TestConcurrentPublish`, `TestStatFS`, `TestNewHTTPClientNeverFallsBackToSystemRoots`, `TestFinalReportsAreRetried`, `TestRetryEndsWithContext` |
| `AGT/internal/runner` | `TestMask`, `TestLinesAndExitCode`, `TestTTYAndTimeout`, `TestTTYKeepsTheLastOutput`, `TestStopEndsTheWholeGroup`, `TestProcessOutsideTheGroupDoesNotBlock`, `TestChildEnvDropsControllerVariables` |
| `AUTH/` | `TestVerifyRealmRoles` distinguishes Keycloak realm roles from client roles |
| `HAPI/internal/api` | `TestMirrorRouteAuthorizationAndAudit` and `TestMirrorRoutesWithRoleChecksOff` cover all 16 operations; `TestMirrorVolumeRecreate`, `TestMirrorProxyForwards`, `TestMirrorProxyGates`, `TestMirrorBatchRoute`, `TestMirrorProxyUpstreamUnauthorized`, `TestMirrorProxyHidesUpstreamServerErrors`, `TestOpenAPIDocumentsMirrorPaths`, `TestOpenAPIDocumentsRunOptions`, `TestCLIOpenAPICopyMatchesMirrorPaths`, `TestAaosBuilderMirrorParamsOptional` (needs `helm`; skipped otherwise) |
| `HAPI/internal/catalog` | `TestStorageMirrorTemplatesNotInCatalog` (needs `helm`; skipped otherwise) |
| `CLI/cmd/mirror` | `TestRunOptionFlags`, `TestSyncKindNeedsAll`, `TestBatchOutput`, `TestVolumeRecreate` |
| `CLI/internal` | `TestFormatProgress`, `TestMirrorStatusWatchUntilDone`, `TestMirrorList` |
| Charts | `helm lint` and `helm template` of `CH/`, `WF/` and `gitops/modules/storage-gcs-module` with their `ci/lint-values.yaml`; `helm template` of `gitops/` with environment values checks that MODULE_CONFIG carries the storage-mirror keys (manual, no CI job) |

### 16.2 Harness (`tools/storage-mirror-e2e`)

Safety (`E2E/lib.sh:20-44`, `E2E/run.sh:93-124`): `KUBECONFIG` is unset; every `kubectl`/`helm` call uses
`/tmp/storage-mirror-e2e/kubeconfig` and the dedicated context; `assert_local_cluster` refuses non-loopback API servers;
the kind cluster API binds to `127.0.0.1` (`E2E/kind-config.yaml:20`); the cluster is deleted at exit unless
`--keep`/`--reuse`.

Modes (`E2E/run.sh:31-46`): default (kind), `--apiserver-only`, `--render-only`, `--keep`, `--reuse`, `--skip-build`,
`--only <scenario>`.

kind mode: builds both images with `GO_VERSION` read from `versions.yaml` and loads them with `kind load`
(`E2E/run.sh:125-134`); NFS server
`registry.k8s.io/e2e-test-images/volume/nfs:1.4` and Gitea `1.22.6-rootless` over HTTPS with LFS
(`E2E/manifests/infra.yaml:39`, `E2E/manifests/infra.yaml:82`); seed of a three-project manifest, an LFS repository and
a private repository (`E2E/manifests/seed.sh:17-100`); Argo Workflows chart 0.47.4 and Argo Events chart 2.3.2
(`E2E/run.sh:50-51`); the root chart `gitops/` rendered with `E2E/values/platform-root.yaml` (the keys Terraform sets)
supplies both the module `config`, taken from the rendered `module-manager` Application as Module Manager would
(`E2E/run.sh:78-91`, `E2E/render.py:76-99`), and the platform NetworkPolicies (`E2E/run.sh:192-202`); test-only patches
(`E2E/render.py:37-65`: drop Applications, `TEST_NFS_SERVER`, `IfNotPresent`, `GIT_SSL_NO_VERIFY=true`).

kind scenarios (`E2E/scenarios.sh`, `run_scenarios`): `cel`, `volume`, `vap` (read-write claim and Secret volume policies), `flock`, `create-repo`, `create-git-lfs`,
`create-git-credentials`, `sync`, `batch`, `mutex`, `cancel`, `restart`, `retain`, `purge`.

The `cancel` scenario holds the catalog lock while starting a sync. `Syncing` alone can mean that Argo is
still initializing the pod. `sync_agent_running` waits for the matching `currentRun.requestId`, state `running`
and a non-null `currentRun.progress.updatedAt` from the agent. After cancellation the test checks HTTP 202,
mirror phase `Error`, `status: error` in `metadata.yaml` on NFS and recovery to `Ready` on the next sync.
It does not specify what should happen to the catalog if cancellation precedes agent startup.

API-server mode (`E2E/run.sh:254-310`, `E2E/apiserver/main.go`, `E2E/fake-webhook.py`, `E2E/scenarios.sh`):
envtest control plane with the module, Argo Workflows full-schema and Argo Events CRDs; strict apply of the rendered
manifests; the controller as a local process, which creates its API Secrets in the envtest server; Workflows simulated.

### 16.3 Observed on-disk catalog (kind run)

```yaml
horizon-mirrors:
  aosp-cmp:
    name: aosp-cmp
    type: repo
    manifest_url: https://gitea.e2e.svc.cluster.local:3000/e2e/manifest
    manifest_ref: main
    manifest_file: default.xml
    repo_sync_jobs: "2"
    status: ready
    last_successful_sync_time: Thu Nov 26 11:58:18 UTC 2026
    created_by: storage-mirror-module
    managed_by: storage-mirror-module
    lfs: disabled
    last_sync_attempt_time_rfc3339: "2026-11-26T11:58:07Z"
    last_successful_sync_time_rfc3339: "2026-11-26T11:58:18Z"
```

### 16.4 Outside local runtime coverage

- Real Filestore through Config Connector (instance creation, resize, IP field, `abandon`, `existingInstance`
  acquisition) and Filestore CSI static PVs. Both local modes set `TEST_NFS_SERVER`; only kind mounts the test share.
  See section 16.5 for the earlier SBX provisioning result.
- StorageBucket acquisition of the existing `{project}-aaos` and `{project}-openbsw` buckets and the Terraform
  `removed` blocks.
- Module enable and disable through Module Manager and Argo CD, including `Delete=false` on CRDs and the survival of
  the controller-created Secrets and volume objects across a disable.
- Horizon API proxy and role enforcement with Keycloak tokens; the Keycloak post job against Keycloak; Horizon CLI end
  to end.
- Scheduled syncs on a cluster; volume destroy; `adoptExisting`.
- aaos-builder with `aospMirror.enabled` (`repo init --reference` against the mirror).
- The Jenkins Sync Mirror job with `RUN_GARBAGE_COLLECTOR` (the guarded block was exercised only by a local bash check
  with a stubbed `repo`; there is no automated shell test).
- Production-sized AOSP sync (pty progress, retries and timeouts against Google).
- `flock` between separate NFS client machines.
- The overview nginx container under its restricted `securityContext`: it was Ready in the kind run of 2026-12-04, but no
  scenario asserts it.

### 16.5 Validation record

16 December 2026: local integration with `main` at `4455adbc` (merge `7d259fd`, harness correction `3327ff7`).
Each row describes a separate run. The targeted rerun overlaps the full suite and is not an additional 16 checks.

| Scope | Result | What this establishes |
|---|---|---|
| Horizon API, shared `horizonauth`, CLI, Keycloak post job | Passed | Route and role handling, audit, OpenAPI, CLI rendering and mocked Keycloak provisioning; no live Keycloak |
| Controller and sync agent | Controller passed; agent 30 passed, 1 skipped; `go vet` passed for both | Host lacked `git-lfs`; kind verified detection and object fetch in the agent image |
| `CTL/internal/crdtest` with envtest and Argo v3.7.10 schemas | 3 passed | `TestConfigCEL`, `TestMirrorCEL`, `TestWorkflowTemplatesAgainstArgoSchema` ran without skips |
| Helm lint, template and `--render-only` | Passed | Parent, workflow and Storage GCS charts; harness rendered 24 module and 11 workflow objects |
| `--apiserver-only` | 31 passed, 0 failed, 1 group skipped | Real API server and controller, simulated Workflow lifecycle; the skipped group needs kind |
| kind, initial run | 53 passed, 1 failed, 2 skipped | Cancellation occurred during pod initialization; the agent had not written the expected catalog status |
| kind, `--only volume --only create-repo --only cancel` | 16 passed, 0 failed, 2 skipped | The corrected cancellation scenario retained both the on-disk assertion and the recovery check |
| kind, full rerun | 54 passed, 0 failed, 2 skipped | Real Argo Workflows, Argo Events, NFS and Gitea; no Argo CD `Delete=false` check or CLI end to end with Horizon API and Keycloak |

**Earlier SBX evidence** (`sdvc-2108202401`, before this integration). The 11 December handover and the
integrated history use different commit IDs for two changes. Each pair below has the same Git tree.
The IDs identify equivalent code, not separate deployments.

| Change | Handover | Integrated history |
|---|---|---|
| [TAA-2522](https://connected-products.atlassian.net/browse/TAA-2522): set `spec.projectRef.external` on creation | `f5aac3fb` | `f5aac3fb` |
| TAA-2522: set `state-into-spec: merge` and reconcile annotations on existing instances | `3f605b67` | `f2ab8b95` |
| [TAA-2531](https://connected-products.atlassian.net/browse/TAA-2531): Android scheduling for `run-git` and `run-git-credentials` on create and sync | `e9505e4e` | `974ad1e8` |

- **Filestore, 9 December:** KCC rejected the in-place change to immutable `spec.projectRef`. QA recreated
  the misconfigured resource. After the annotation fix and redeployment, QA reported `VolumeReady=True`,
  `ConsumersReady=True`, `VolumeInitialized=True` and both workflow PVCs `Bound`. This did not retest resize.
- **Git create, reported 11 December:** the run for `qa-git-t06-retest` succeeded. The mirror reported
  `Ready`, catalog `ready` and a populated `lastSuccessfulSyncTime`. This was a create retest, not a separate
  SBX run for every template branch.

Neither retest covers the complete integrated branch. [TAA-2486](https://connected-products.atlassian.net/browse/TAA-2486)
tracks the outstanding QA regression. The kind fixture uses a Gitea manifest at `main`, not the production default.

## 17. Not implemented in code

Established by searching the diff for the corresponding code:

- No sub-environment support: every module template is disabled when `config.isSubEnvironment` is true
  (`CH/templates/_helpers.tpl:17-22`).
- No adoption of Workflows into StorageMirror CRs (`CTL/internal/controller/mirror_controller.go:172-176`); catalog
  entries are brought under management only by import.
- Kubernetes Events are written only for the StorageMirrorConfig (section 5.6), not for mirrors.
- Mirror responses are not sanitised like the conditions of the volume: `status.dispatch`, the `DispatchFailed` and `DeleteFailed`
  conditions and the run messages can hold texts of the webhook, the network or Argo Workflows.
- No metrics endpoint (`BindAddress: "0"`, `CTL/cmd/manager/main.go:102`).
- No ownerReferences on FilestoreInstance, PVs, PVCs or Secrets.
- No automatic token or certificate rotation; rotation is a manual `tokens.json` edit and a controller restart.
- A volume destroy cannot be aborted, does not stop pods that are not runs of the module, and waits for them (section 9.1).
- No CLI command for `DELETE /volume` (`CLI/cmd/mirror/mirror.go:484-522` reads and recreates the volume).
- No credentials support for `repo` mirrors (credentials are read only for `git`, `AGT/internal/mirror/agent.go:334`).
- No role check in the controller API.
- **FU-1:** No sender authentication on the shared webhook path. Direct Workflow creation by the controller instead of
  Sensor dispatch is a proposal, not implemented or approved here (sections 5.2 and 18).
- `workflows/storage-mirror-sync` keeps Workload Identity on the shared `gke-argo-workflows-sa`
  (`WF/templates/workflowtemplates.yaml:271-274`, `terraform/env/main.tf:413-417`). The agent itself calls no GCP API
  (its only modules are `creack/pty` and `gopkg.in/yaml.v3`, `AGT/go.mod:21-24`), but the Argo wait sidecar of every
  step uploads the step log to the GCS artifact repository with the pod identity (`archiveLogs: true`,
  `gitops/templates/argo-workflows.yaml:39-44`, `gitops/templates/argo-workflows.yaml:129-132`), so the binding cannot
  simply be removed. Follow-up: a dedicated GSA with object write on the Argo Workflows bucket only.
- The sync image keeps `git config --system safe.directory '*'` (`AGT/Dockerfile:42-48`): Debian 12 ships git 2.39.5,
  which matches `safe.directory` only exactly or with `*` (prefix patterns such as `<root>/*` need git 2.46), so the
  mirror root alone would not cover the repositories under it.
- The Mirrors tab of the Developer Portal lists the mirrors, with details, live progress and runs of each, and shows the volume. With `mirrors.admin` it can create mirrors,
  edit their mutable fields, sync, cancel, suspend and resume them, delete them with or without their data (typed directory name, `uid` of the mirror that was shown), import unmanaged directories, and destroy and recreate the volume (typed instance name; `force` only after a `RunsActive` refusal).
  It is hidden until the
  rollout flag is on: `storageMirrorUi` in Module Manager (`GET`/`PUT /settings/storage-mirror-ui`, default `false`), read
  in the portal with `useStorageMirrorUi()`. The other actions need the REST API or the CLI.

## 18. Acceptance criteria

The criterion IDs and ratings match both the `e9505e4e` attachment to
[TAA-2306](https://connected-products.atlassian.net/browse/TAA-2306) and
[PR #194](https://github.com/GoogleCloudPlatform/horizon-sdv/pull/194) at `974ad1e8`. The evidence column
reflects the integrated code and the checks in section 16. A baseline rating is not a new QA approval.
**External** means the criterion cannot be verified in code; **N/A** means it
was not a code criterion. The numbers before the hyphen identify the Jira ticket, e.g. `2372-5` is criterion 5
of [TAA-2372](https://connected-products.atlassian.net/browse/TAA-2372).

| Scope | Met | Partly met | Not met | External | N/A | Total |
|---|---:|---:|---:|---:|---:|---:|
| Epic | 10 | 2 | 0 | 2 | 0 | 14 |
| Child items | 21 | 3 | 3 | 4 | 2 | 33 |
| Total | 31 | 5 | 3 | 6 | 2 | 47 |

### 18.1 [TAA-1593](https://connected-products.atlassian.net/browse/TAA-1593) — epic

| ID | Criterion | PR baseline | Evidence or remaining work |
|---|---|---|---|
| E1 | Design created and published | External | This LLD exists; confirm the revision on the [Confluence LLD page](https://connected-products.atlassian.net/wiki/spaces/GAC/pages/2686091265/TAA-1593+Storage+Mirror+Module) |
| E2 | Register with Module Manager | Met | `gitops/apps/module-manager/templates/module-catalog.yaml` registers `storage-mirror` |
| E3 | Install and remove through Argo CD app-of-apps | Met | Module Manager forwards the images and Filestore network to the parent and workflow child (sections 14–15); live disable still needs QA |
| E4 | Internal controller, CRDs and REST API | Met | Sections 4, 5 and 9.1 |
| E5 | Create, list, sync, delete and query status | Met | Sections 9.1–9.2; controller and kind tests |
| E6 | AOSP manifest and single Git repository mirrors | Met | Section 8; kind exercises both kinds |
| E7 | Report progress during sync | Met | Sections 8–10; kind observes live project counts and state |
| E8 | Create, sync and delete WorkflowTemplates for both kinds | Met | Shared templates in section 7.2 |
| E9 | Multiple named mirrors, one volume, catalog and status | Met | Sections 5.3, 5.8 and 6; kind batch and concurrency checks |
| E10 | REST API design and implementation | Met | Section 9; OpenAPI and embedded CLI schema |
| E11 | CRD defaults, capacity, branches, schedules and retention | Met | `StorageMirrorConfig` in sections 4 and 14; section 5.4 covers schedules that never fire |
| E12 | Move mirror provisioning from Terraform to Config Connector | Partly met | Controller creates the KCC instance; earlier SBX readiness confirmed (16.5); legacy Jenkins PVC Terraform remains (2375-1/2) |
| E13 | Move Storage GCS provisioning from Terraform to Config Connector | Partly met | Buckets moved with uniform access and public access prevention; IAM remains in Terraform (2376-1/2) |
| E14 | Publish test cases | External | Verify the [Confluence test cases](https://connected-products.atlassian.net/wiki/spaces/GAC/pages/3175546897/TAA-1593+Storage+Mirror+Module+Test+Cases) against section 16 |

### 18.2 Child items

| ID | Criterion | PR baseline | Evidence or remaining work |
|---|---|---|---|
| 2207-1 | Jenkins garbage collection is opt-in | Met | `RUN_GARBAGE_COLLECTOR` defaults to false; independent of module `retention.gc` (section 13) |
| 2306-1 | Review and update the LLD | External | The original Confluence page points to the Jira attachment as its replacement. Publish or confirm the canonical as-built revision (E1) |
| 2306-2 | Create, link and estimate stories | N/A | Check Jira links and estimates |
| 2306-3 | Publish the test specification | External | The original page links to the test cases. Confirm coverage against section 16 and link the Squash execution evidence (E14) |
| 2309 | Delete while the Jenkins Git daemon has a mount | N/A | Bug without a formal AC; module delete tests do not verify the legacy Jenkins job |
| 2371-1 | Parent chart with controller and workflow child Applications | Partly met | Parent renders the controller directly; only workflows and Sensors are a child Application |
| 2371-2 | Register module name, path and overview service | Met | Module catalog entry (E2) |
| 2371-3 | Enable and disable from Administration → Modules | External | Exercise both transitions in the portal and verify retained resources |
| 2371-4 | Serve the overview and show the tab when ready | External | nginx is packaged; verify the tab and content in the portal |
| 2371-5 | Start the module README with metadata | Met | `CH/README.md` |
| 2372-1 | Define configuration and per-mirror status | Met | `StorageMirrorConfig` and `StorageMirror` CRDs |
| 2372-2 | Reconcile multiple mirrors on shared storage | Met | Static RWX claim, catalog snapshot and per-mirror reconciliation |
| 2372-3 | Provide mirror lifecycle REST operations | Met | Controller routes in section 9.1 |
| 2372-4 | Surface live synchronization progress | Met | `currentRun.progress` (16.2); provisioning errors appear separately in `VolumeReady` as `InstanceNotReady` (5.6) |
| 2372-5 | Authenticate and network-restrict API and controller access | Met | **Formal review pending** for the shared webhook path (FU-1); see sections 5.2, 11 and 18.3 |
| 2373-1 | Repo create, sync and delete | Met | Shared templates; repo agent path |
| 2373-2 | Map and filter repo submissions | Met | Anchored Sensor template-name filters and parameter mappings (section 7.3) |
| 2373-3 | Publish repo sync progress | Met | Project counts and percentages; kind `create-repo` |
| 2373-4 | Label repo templates for the module and catalog | Met | Module label and `expose: "false"` |
| 2373-5 | Run repo operations on the share | Met | `storage-mirror-rw`; kind verifies the repo tree. Repo steps use the shared `aaos_pod` scheduling rule (7.1) |
| 2374-1 | Git create, sync and delete | Met | Shared templates; Git agent paths with and without credentials |
| 2374-2 | Map and filter Git submissions | Met | Same anchored Sensor filters as repo, with Git parameter mappings (section 7.3) |
| 2374-3 | Publish Git sync progress | Met | Object and ref counters; agent progress tests |
| 2374-4 | Label Git templates for the module and catalog | Met | Same internal templates as repo |
| 2374-5 | Run Git operations on the share | Met | `storage-mirror-rw`; kind verifies bare refs and LFS objects. Git steps use the same Android scheduling as repo (TAA-2531, 7.1) |
| 2375-1 | Declare mirror KCC resources in the chart | Partly met | `CTL/internal/volume/volume.go` builds `FilestoreInstance` at reconciliation time |
| 2375-2 | Remove equivalent legacy mirror Terraform | Not met | `workloads/android/pipelines/environment/mirror/terraform/` still manages the Jenkins PVC |
| 2375-3 | Provision on enable and clean up on disable | Not met | Disable retains the instance and data; explicit volume destruction is separate |
| 2375-4 | Preserve capacity and default branch behaviour | Met | 2048 GiB, Git `*`, `android-17.0.0_r1` (18.3); see 16.5 for Filestore provisioning evidence |
| 2376-1 | Declare GCS buckets and IAM in KCC | Partly met | `gitops/modules/storage-gcs-module/templates/kcc-buckets.yaml` owns buckets only |
| 2376-2 | Remove equivalent Terraform bucket resources | Met | `terraform/modules/base/main.tf` uses `removed` blocks with `destroy = false` |
| 2376-3 | Provision on enable and clean up on disable | Not met | `Delete=false`, `Prune=false` and `deletion-policy: abandon` retain the buckets |
| 2376-4 | Document bucket ownership and chart metadata | Met | `gitops/modules/storage-gcs-module/README.md`, chart 1.1.0; curl `runAsUser` fix retained (section 12) |

### 18.3 Decisions and evidence still needed

- **Scope and retention:** the seven proposed clarifications are reproduced in section 18.4. The original
  ratings apply until the ticket owners confirm the wording.
- **2372-5:** the baseline marked the criterion met. The handover requests formal acceptance of the shared
  webhook risk or completion of follow-up **FU-1** (section 17). Neither is recorded as complete here.
  If reclassified as *Partly met*, the totals become 30 met and 6 partly met. The proxy authorization tests
  alone do not resolve this decision.
- **2375-4:** `fa63685` aligned the parent and child charts with the Android build default from
  [PR #193](https://github.com/GoogleCloudPlatform/horizon-sdv/pull/193). Use `android-17.0.0_r1` for a fresh
  default installation. The 11 December attachment already uses that ref; the older PR description and
  QA expectation still cite `android-16.0.0_r3`.
  Confirm the effective manifest ref in SBX, accounting for environment overrides.
- **Release evidence:** link the integrated SBX regression and the two published Confluence revisions.
  The linked Jenkins issue [TAA-2503](https://connected-products.atlassian.net/browse/TAA-2503) is not one
  of the 47 criteria; its release scope is a separate decision.

### 18.4 Proposed AC wording

These are the seven proposals from section 18.1 of the 11 December Jira attachment, not additional criteria
or approved changes to Jira. The earlier `TAA-1593-LLD-ticket-contradictions.md` (25 November) compares
the original design with the tickets. Its recommendations are historical, not the implemented contract.

| Ticket | AC | Proposed text |
|---|---|---|
| TAA-2371 | 2371-1 | New Helm chart under gitops/modules/storage-mirror-module, enabled through the Module Manager parent app-of-apps; the controller is rendered by the parent chart (storage-gcs-module pattern) and the WorkflowTemplates and Sensors are a child Application. |
| TAA-2207 | 2207-1 | In the Jenkins Sync Mirror job, a RUN_GARBAGE_COLLECTOR parameter (default false) is created, and `git gc --aggressive --prune=all` runs only when it is set. The storage-mirror module controls gc with `retention.gc` (default `None`) and is out of scope for this flag. |
| TAA-2375 | 2375-1 (E12) | Required GCP resources managed as Config Connector resources by the module (chart or controller). |
| TAA-2375 | 2375-2 (E12) | No new mirror Terraform added; the Jenkins mirror Terraform is removed together with the Jenkins pipelines (separate ticket). |
| TAA-2375 | 2375-3 | Resources provisioned on enable; on disable they are retained (deletion policy `abandon`) and removed only through the two-key volume destroy. |
| TAA-2376 | 2376-1 (E13) | Required GCS resources (buckets, with uniform bucket-level access and public access prevention enforced) declared as Config Connector resources; IAM remains in Terraform. |
| TAA-2376 | 2376-3 | Buckets provisioned or acquired on enable and retained on disable. |
