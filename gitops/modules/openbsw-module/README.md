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

# OpenBSW

Helm chart: `gitops/modules/openbsw-module`

The module runs on the main environment only. It is not deployed on a sub-environment, because the OpenBSW node pool is shared by the cluster.

---

## Module Metadata

| Metadata Field | Value |
| :--- | :--- |
| **STATUS** | horizon-verified |
| **OWNER** | Accenture |
| **CONTACT** | [horizon-sdv@accenture.com](mailto:horizon-sdv@accenture.com) |
| **CHART VERSION** | 0.1.0 |
| **CONTAINS_COMMERCIAL** | no |

---

## What this chart deploys

| Resource | Namespace | Purpose |
|----------|-----------|---------|
| Namespace `openbsw` | — | Module-owned namespace. Annotated with `horizon-sdv.io/node-pool` |
| ConfigMap `openbsw-workflow-scheduling` | `openbsw` | Node selector and tolerations for OpenBSW workflow pods |
| Child Application `mod-openbsw-argo-workflows` | `workflows` | Syncs the `argo-workflows` chart: WorkflowTemplates `openbsw-bsw-builder`, `openbsw-builder-image`, `openbsw-posix-test`, `openbsw-dev-instance` and `openbsw-delete-mtkc-testbench` (in `workflows`) and their webhook Sensors (in `argo-events`) |
| NetworkPolicies `default-deny-all`, `allow-dns`, `allow-overview-from-module-manager` | `openbsw` | Baseline perimeter when `config.enableNetworkPolicies` is true. The last one lets Module Manager reach the overview on port 80 |
| ServiceAccount `openbsw-can-kernel` | `openbsw` | Identity for the CAN DaemonSet. No Role or binding |
| DaemonSet `openbsw-can-kernel` | `openbsw` | Loads `can`, `can-raw`, and `vcan` on the OpenBSW node pool |
| Overview Deployment and Service `mod-openbsw-overview` | `openbsw` | Portal overview page served on port 80. The nginx image is `config.nginx.image:config.nginx.tag`, set from `tools.nginx.tag` in the repo-root `versions.yaml` |

Module Manager injects `moduleName`, `config`, `repo.url`, and `repo.revision` when the module is enabled. `moduleName` stays empty in `values.yaml`.

## Configuration

Parent chart values in `values.yaml`. Module Manager overwrites `moduleName`, `repo.url`, `repo.revision`, and `config` on enable.

| Value | Default | Effect |
|-------|---------|--------|
| `nodePool.name` | `sdv-openbsw-build-node-pool` | Existing Terraform pool. This module does not create the pool |
| `nodeSelector` | `workloadLabel: openbsw` | Selector for workflow pods and the CAN DaemonSet. Workflow templates also select `cloud.google.com/gke-nodepool` equal to `nodePool.name` |
| `tolerations` | `workloadType=openbsw:NoSchedule` | Matches the pool taint |
| `canKernel.image` | `ubuntu:22.04` | Image for DaemonSet `openbsw-can-kernel` |
| `canKernel.modules` | `can`, `can-raw`, `vcan` | Kernel modules the DaemonSet loads with `modprobe` |
| `config.enableNetworkPolicies` | set by Module Manager | When true, namespace `openbsw` gets NetworkPolicies `default-deny-all` and `allow-dns` |

On a sub-environment (`config.isSubEnvironment` true) the chart renders no resources. The OpenBSW node pool is shared by the cluster.

## Workflows

The `argo-workflows/` chart ports the OpenBSW Jenkins jobs. Every WorkflowTemplate carries `horizon-sdv.io/expose: "true"` and `horizon-sdv.io/module: openbsw`, so they appear in the Developer Portal and Horizon CLI. Each has a Sensor on EventSource `webhook`, event `workflow-dispatch`, matching `body.workflowTemplateName`. Like every Horizon Sensor, it maps `body.horizonSubmittedBy` (token subject, the owner) to annotation `horizon-sdv.io/submitted-by` and `body.submittedBy` (username) to the display-only annotation `horizon-sdv.io/submitted-by-name`, so the Developer Portal lists runs by username.

| WorkflowTemplate | Sensor | Jenkins job | Notes |
|------------------|--------|-------------|-------|
| `openbsw-bsw-builder` | `webhook-openbsw-bsw-builder` | OpenBSW Workflows/Builds/BSW Builder | Build, AI review on failure, GCS storage, optional retention |
| `openbsw-builder-image` | `webhook-openbsw-builder-image` | OpenBSW Workflows/Environment/Docker Image Template | Calls ClusterWorkflowTemplate `common-docker-image-build` (workloads-common) |
| `openbsw-posix-test` | `webhook-openbsw-posix-test` | OpenBSW Workflows/Tests/POSIX | Downloads POSIX artifacts from GCS and exposes the hosts through MTK Connect for `posixKeepAliveTime` minutes |
| `openbsw-dev-instance` | `webhook-openbsw-dev-instance` | OpenBSW Workflows/Environment/Development Instance | Keeps a builder pod for `instanceMaxUptime` hours, optionally on MTK Connect |
| `openbsw-delete-mtkc-testbench` | `webhook-openbsw-delete-mtkc-testbench` | OpenBSW Workflows/Environment/Delete MTK Connect Testbench | Deletes one offline testbench by name. Runs one at a time |

Workflow parameters use the Jenkins names in camelCase. They are defined once, in order, under `<template>.parameters` (`bswBuilder`, `builderImage`, `posixTest`, `devInstance`, `deleteMtkcTestbench`) in `argo-workflows/values.yaml`. The WorkflowTemplate arguments and the Sensor mappings are both generated from those lists.

The READMEs linked below describe the Jenkins jobs. Portal names and defaults are the `value` fields in `argo-workflows/values.yaml`. These defaults differ:

| Portal parameter | Workflow default | Jenkins |
|------------------|------------------|---------|
| `imageTag` | `argowf-latest` | Seed Workloads tag `OPENBSW_IMAGE_TAG` |
| `noPush` on `openbsw-builder-image` | `true`, so the image stays local (same as Jenkins). Passed to `common-docker-image-build` as `dryRun`. The image is only published when `openbsw-builder-image` is started with `noPush=false`; `openbsw-bsw-builder` never builds it | `NO_PUSH`, default `true` |
| `storageBucketDestination` left empty | `gs://<project>-openbsw/OpenBSW/Builds/BSW_Builder/<date>-<time>_<workflow>` | `gs://<bucket>/OpenBSW/Builds/BSW_Builder/<BUILD_NUMBER>` |
| `dockerArtifactPathName` | workflow parameter, default `horizon-sdv/openbsw-builder` | system variable `OPENBSW_BUILD_DOCKER_ARTIFACT_PATH_NAME` |
| `submittedBy` | Horizon API sets the signed-in user | Jenkins records the user who started the job |
| `geminiCommandLine` | `gemini --yolo --output-format json`. The model comes from chart value `bswBuilder.geminiModel` (`GEMINI_MODEL`). Only `gemini` followed by plain options is accepted, because the command line is evaluated in the elevated `ai-review` pod | `gemini --model <GEMINI_MODEL> --yolo --output-format json`, any command line |

Jenkins `BUILDKIT_RELEASE_TAG` is `buildkitReleaseTag` (default `v0.24.0`) and passes through to `common-docker-image-build`. The `docker-credential-gcr` URL and SHA-256 are not Jenkins parameters and not workflow parameters. Jenkins reads `defaults.dockerCredentialsUrl` from `workloads/common/common_docker_image/helm/values.yaml` and installs that archive. `common-docker-image-build` reads the URL and SHA-256 from the same file and checks the archive before installing it.

Jenkins job details: [BSW Builder](../../../workloads/openbsw/pipelines/builds/bsw_builder/README.md), [Docker Image Template](../../../workloads/openbsw/pipelines/environment/docker_image_template/README.md), [POSIX](../../../workloads/openbsw/pipelines/tests/posix/README.md), [Development Instance](../../../workloads/openbsw/pipelines/environment/dev_instance/README.md), and [Delete MTK Connect Testbench](../../../workloads/openbsw/pipelines/environment/delete_mtkc_testbench/README.md).

`openbsw-bsw-builder` runs these steps:

1. `check-image`: fails when the `imageTag` image is missing, with the hint to run `openbsw-builder-image` with `noPush=false`. The build workflow never builds or publishes the image.
2. `prepare-pipeline-git-creds` (when `config.scm.authMethod` is `app` or `userpass`), in parallel with `check-image`. `fetch-pipeline` waits for both.
3. `fetch-pipeline`: copies the Horizon repo (the module's own `repo.url` / `repo.revision`, the same ones the chart is synced from, so templates and scripts stay on one revision) onto the per-workflow volume `bsw-workspace` (`standard-rwo`, 50Gi, deleted on completion). The volume is ReadWriteOnce. The later steps prefer the node `fetch-pipeline` ran on (see Scheduling), so it normally stays attached to one node.
4. `build`: `bsw_initialise.sh`, then each Jenkins stage via `bsw_build.sh` in one pod, as user `builder`.
5. `ai-review`: on build failure when `enableGeminiAiAssistant` is `true`. Runs `workloads/common/agentic-ai/gemini/run_ai_review.sh` with `AI_REVIEW_RUNTIME=aiReviewRuntime` (default `agy`, the Google Antigravity SDK, as for the AAOS builder). Skill: `workloads/common/agentic-ai/antigravity/skills/openbsw/SKILL.md`. Because this step runs as the elevated account, its scripts, prompts and skills come from its own git checkout of the pipeline repo (`/pipeline-repo`), not from `/horizon` on `bsw-workspace`, which the `build` step writes to and runs user-supplied commands on. The checkout is at the commit `fetch-pipeline` cloned, so a branch that moves during a long build does not change the scripts. `bsw-workspace` is only data for this step (`bsw-build.log` in, `gemini-assist/` and `traces/` out in `/horizon`; the OpenBSW build directory is mounted read-only). With `app` and `enableGeminiAiAssistant` set, `refresh-pipeline-git-creds-after-build` mints the git credentials again before it, because a GitHub App token expires after about an hour (a `userpass` password does not). `ai-review` does not require that refresh to succeed, so a failed refresh cannot stop `storage` from uploading the build output.
6. `storage`: `bsw_storage.sh` to `gs://<project>-openbsw/OpenBSW/Builds/BSW_Builder/<date>-<time>_<workflow>` unless `storageBucketDestination` is set. A custom `storageBucketDestination` must be a subfolder of `gs://<project>-openbsw/`, because `storage.sh` deletes the destination before it uploads.
7. `retain`: keeps a pod with the workspace for `instanceRetentionTime` minutes.
8. `fail-if-build-or-storage-failed`: marks the workflow Failed after retain when the build or the storage upload failed. It runs a small image, so a fresh node does not pull the builder image just to exit.

Workflow pods run as `serviceAccountName` (`workflow-executor`, GCP account `gke-argo-workflows-sa`: GCS objects and Artifact Registry read/write). Only the `ai-review` step runs as `aiReviewServiceAccountName` (`workflow-executor-elevated`), because Vertex AI (`roles/aiplatform.user`) is only on `gke-argo-workflows-elevated-sa`, and that account also holds broad project roles. No AGY key or Secret is mounted. Pods read the `horizon-workflow-cloud-env` ConfigMap, as in the AAOS builder.

`openbsw-posix-test` runs these steps:

1. `prepare-pipeline-git-creds` (when `config.scm.authMethod` is `app` or `userpass`).
2. `test`: one privileged builder pod, with the host `/lib/modules` mounted read-only for the CAN tools. It checks `openbswDownloadUrl`, runs `bsw_download_artifact.sh`, starts MTK Connect with `numHostInstances` devices, keeps them up for `posixKeepAliveTime` minutes, then stops MTK Connect. An empty or unlisted URL fails the run; Jenkins skipped the download instead.

`openbsw-dev-instance` runs `prepare-pipeline-git-creds`, then `instance`: one builder pod that stays up for `instanceMaxUptime` hours. The log prints the `kubectl exec` command to open a shell in it. With `mtkConnectEnable` set to `true` it also starts MTK Connect. If MTK Connect fails to start, the pod is still kept and the workflow ends Failed, as Jenkins `catchError` did. Each instance gets a node to itself through the `openbsw_pod` anti-affinity (see Scheduling).

`openbsw-delete-mtkc-testbench` runs `prepare-pipeline-git-creds`, then `delete`: `mtk_connect.sh --delete` for `mtkConnectTestbench`, which deletes the testbench only when it is offline. A mutex (`deleteMtkcTestbench.concurrencyMutexName`) runs one deletion at a time, like Jenkins `blockOn`.

### MTK Connect

The POSIX, development-instance, and delete templates call the same `workloads/common/mtk-connect/mtk_connect.sh` as Jenkins, fetched from the module's `repo.url` / `repo.revision`.

| Setting | Value |
|---------|-------|
| API key | Secret `mtkConnect.secretName` (default `workflow-mtk-connect-apikey`, keys `username` and `password`) in `workflows`. Missing key fails the step before any API call |
| Domain | `HORIZON_DOMAIN` from `horizon-workflow-cloud-env` |
| Testbench | `OpenBSW/Tests/POSIX-<workflow>` and `OpenBSW/Environment/Development_Instance-<workflow>` |
| Owner | `submittedBy`, which Horizon API fills with the signed-in user. Empty fails unless `mtkConnectPublic` is `true` (owner `everyone`) |
| Devices | `numHostInstances`, 1 to `mtkConnect.maxDevices` (default 8), named `mtkConnect.devicePrefix` (`BSW`) |

Start, keep-alive and stop run in one pod, because the MTK Connect agent runs in the background of that pod. The pod traps SIGTERM (workflow stop or terminate) and runs `--stop` within `mtkConnect.stopGracePeriodSeconds`. If the workflow still does not end Succeeded, the `exit-handler` mints fresh git credentials and runs `mtk-cleanup`, which deletes the same testbench once it is offline, after `mtkConnect.cleanupDelaySeconds`.

Testbench names, owners and device counts are checked against a strict character set before `mtk_connect.sh` writes them to its env file. The API key reaches the script only through the environment (`sudo --preserve-env`), never on a command line. `openbsw-delete-mtkc-testbench` only accepts names that contain `mtkConnect.testbenchMustContain` (`OpenBSW`), the same guard as the Jenkins job. Either job can therefore delete an offline testbench the other created, for example a Jenkins `OpenBSW/Tests/POSIX-<build number>` from Argo. This is intended: the guard matches Jenkins, and `remove-testbench.js` deletes an exact name match only after it has confirmed the record is a testbench. A testbench is online when it is connected and healthy. A stopped Jenkins agent stays `online: true` until MTK Connect drops its websocket, while `healthy` is already false and the portal shows it offline; that testbench is deleted. A resource of another type is left in place.

The delete steps (`openbsw-delete-mtkc-testbench` and `mtk-cleanup`) run the `imageTag` builder image, as the Jenkins job runs `IMAGE_TAG`, and call `mtk_connect.sh --delete` through `sudo --preserve-env`.

`openbswDownloadUrl` must start with one of `posixTest.downloadUrlAllowPrefixes`. The default is the module bucket `gs://<project>-openbsw/`.

## Scheduling

WorkflowTemplates stay in the platform `workflows` namespace, which Horizon API and the Argo controller watch. Their pods schedule onto the existing Terraform pool `sdv-openbsw-build-node-pool` (`workloadLabel: openbsw`, taint `workloadType=openbsw:NoSchedule`). This module does not create that pool and does not change its labels or taint.

Each WorkflowTemplate in `argo-workflows/` that runs the builder image sets the block below. `openbsw-delete-mtkc-testbench` only calls the MTK Connect API, so it does not set it and runs on the default pool instead of scaling up the OpenBSW pool:

```yaml
spec:
  templateDefaults:
    metadata:
      annotations:
        cluster-autoscaler.kubernetes.io/safe-to-evict: "false"
      labels:
        horizon-sdv.io/openbsw-workflow: "true"
        openbsw_pod: "true"
    nodeSelector:
      workloadLabel: openbsw
      cloud.google.com/gke-nodepool: sdv-openbsw-build-node-pool
    tolerations:
      - key: workloadType
        operator: Equal
        value: openbsw
        effect: NoSchedule
    affinity:
      podAntiAffinity:
        requiredDuringSchedulingIgnoredDuringExecution:
          - labelSelector:
              matchExpressions:
                - key: openbsw_pod
                  operator: Exists
                - key: workflows.argoproj.io/workflow
                  operator: NotIn
                  values: ["{{workflow.name}}"]
            namespaceSelector: {}
            topologyKey: kubernetes.io/hostname
      podAffinity:
        preferredDuringSchedulingIgnoredDuringExecution:
          - weight: 100
            podAffinityTerm:
              labelSelector:
                matchExpressions:
                  - key: workflows.argoproj.io/workflow
                    operator: In
                    values: ["{{workflow.name}}"]
              topologyKey: kubernetes.io/hostname
```

`argo-workflows/templates/_helpers.tpl` defines `openbsw.templateDefaults` for that block. The same selector and tolerations are in the `openbsw-workflow-scheduling` ConfigMap.

Every pod on the pool carries `openbsw_pod` and refuses a node that runs an `openbsw_pod` pod of another workflow (`workflows.argoproj.io/workflow` `NotIn` the own `{{workflow.name}}`). Pods of the same workflow may share a node and prefer it (`preferredDuringScheduling` pod affinity on the same label), so the pod-per-step steps of one build, including the parallel `check-image` and `prepare-pipeline-git-creds`, do not each hold a machine. Jenkins OpenBSW pods have no workflow label and the same `openbsw_pod` rule. `namespaceSelector: {}` matches that label in every namespace, including the `jenkins` namespace, so an Argo pod and a Jenkins pod do not share a node. Resource requests and limits are capacity settings and do not reserve the node, so they keep working if the pool machine type changes. `safe-to-evict: "false"` stops a scale-down from killing a build, test or development instance.

The pod affinity only sees running pods, so it does not hold together steps that run one after another. In `openbsw-bsw-builder` each step therefore also gets a `podSpecPatch` with a preferred node affinity (weight 100) on `kubernetes.io/hostname`: `fetch-pipeline` prefers the node of `check-image` (`{{tasks.check-image.hostNodeName}}`), and every later step the node of `fetch-pipeline`. The preference is not required, so a step still runs when that node is gone or another workflow took it between two steps (the anti-affinity then keeps it off), instead of staying Pending.

`openbsw-builder-image` calls `common-docker-image-build` with `openbswPool=true`, which sets the same node selector, toleration, anti-affinity (including the own-workflow exception) and pod affinity on the BuildKit pod. `openbsw-builder-image` also sets `spec.podMetadata.labels.openbsw_pod: "true"`, so the BuildKit pod, which comes from the ClusterWorkflowTemplate, carries the label too: a BSW Builder or Jenkins pod never lands on the node of a running image build.

| Workflow | Pool | Privileged | Host `/lib/modules` | Own node (shared by the pods of one workflow) |
|----------|------|------------|---------------------|----------|
| `openbsw-bsw-builder` | OpenBSW | yes (`build`, `retain`) | read-only | yes |
| `openbsw-builder-image` | OpenBSW | yes (BuildKit sidecar) | no | yes |
| `openbsw-posix-test` | OpenBSW | yes | read-only | yes |
| `openbsw-dev-instance` | OpenBSW | yes | read-only | yes |
| `openbsw-delete-mtkc-testbench` | default | no | no | no |

The builder needs privileged and the modules mount because `posixPytest` runs in the build pod (`bring-up-ethernet.sh`, then `bring-up-vcan0.sh`).

## CAN kernel

DaemonSet `openbsw-can-kernel` loads `can`, `can-raw`, and `vcan` on each node of `sdv-openbsw-build-node-pool`. It uses `nsenter` into the host mount and PID namespace and then `modprobe`. It does not install packages.

The image is `canKernel.image` (`ubuntu:22.04`). It only provides `bash` and `nsenter`; `modprobe` runs from the host (`UBUNTU_CONTAINERD` node image). After each `modprobe` the script checks `/proc/modules` (`can-raw` is listed as `can_raw`). A module that cannot be loaded is logged as `WARNING` and the container keeps running (`sleep infinity`), so a missing module does not crash-loop the pod or mark `mod-openbsw` Degraded.

### Security and RBAC

| Control | Setting |
|---------|---------|
| ServiceAccount | `openbsw-can-kernel` |
| API token | not mounted (`automountServiceAccountToken: false`) |
| Role, ClusterRole, bindings | none. The process does not call the Kubernetes API |
| `privileged` | `true`. Inserting a kernel module needs `CAP_SYS_MODULE` |
| `hostPID` | `true`. `nsenter` has to see the host's PID 1 |
| `hostNetwork` | not set |
| `hostPath` | none |
| Root filesystem | read-only |
| Namespace policy | `openbsw` enforces the privileged Pod Security profile |

### Node labeling

Terraform already labels and taints the pool. This module does not change that.

| Pool (`sdv-openbsw-build-node-pool`) | DaemonSet |
|--------------------------------------|-----------|
| Label `workloadLabel=openbsw` | `nodeSelector` `workloadLabel: openbsw` |
| Label `cloud.google.com/gke-nodepool=sdv-openbsw-build-node-pool` (set by GKE) | `nodeSelector` on that pool name |
| Taint `workloadType=openbsw:NoSchedule` | matching toleration |

The DaemonSet pod does not carry `openbsw_pod`, so the workflow anti-affinity does not count it.

## Jenkins compatibility

Existing OpenBSW Jenkins jobs stay in place and keep working. This module does not change them.

The jobs live under `workloads/openbsw/pipelines/` and run on Jenkins agents in the `jenkins` namespace. Their CAN DaemonSet stays in `gitops/workloads/openbsw/templates/openbsw-host-module.yaml`, in the `jenkins` namespace, using `jenkins-sa`.

The module DaemonSet is a separate object in `openbsw`. It selects the same pool, so both DaemonSets run on every OpenBSW node and both load `can`, `can-raw`, and `vcan` there. `modprobe` of a module that is already loaded succeeds. The module DaemonSet does not use `jenkins-sa` or the label `openbsw_pod`. The Jenkins one uses `hostNetwork`, a read-write `hostPath` of `/lib/modules`, installs `kmod` and `can-utils`, and ignores `modprobe` errors.

Argo workflow pods and Jenkins OpenBSW pods share the `openbsw_pod` anti-affinity, so they take separate nodes.

The `openbsw` namespace and its NetworkPolicies apply only to pods in that namespace. Jenkins pods are outside it.

## Catalog

Registered in `gitops/apps/module-manager/templates/module-catalog.yaml`. Enabling this module enables **workloads-common** first, and workloads-common cannot be disabled while this module is on.

| Setting | Value |
|---------|-------|
| Module name | `openbsw` |
| Path | `gitops/modules/openbsw-module` |
| Overview service | `mod-openbsw-overview` |
| Overview namespace | `openbsw` |
| Hard dependencies | `workloads-common` |

## Validate after enable

1. In the Developer Portal, wait until the module state changes from NOT INSTALLED to READY. Enable `workloads-common` first if it is not already on.
2. In Argo CD, wait until `mod-openbsw` and `mod-openbsw-argo-workflows` are Synced/Healthy.
3. Command-line checks:

```bash
kubectl -n argocd get applications -l horizon-sdv.io/module=openbsw
# expect: mod-openbsw, mod-openbsw-argo-workflows, Synced/Healthy

kubectl -n openbsw get ds,pods -o wide
# expect: DaemonSet openbsw-can-kernel. DESIRED is 0 until the pool has a node

kubectl get nodes -l cloud.google.com/gke-nodepool=sdv-openbsw-build-node-pool
# expect: one row per node in the OpenBSW pool

kubectl -n openbsw logs ds/openbsw-can-kernel --tail=20
# expect: "Loaded can", "Loaded can-raw", "Loaded vcan". A WARNING line names a module the node could not load

kubectl -n openbsw exec ds/openbsw-can-kernel -- nsenter -t 1 -m -p -- lsmod | grep -E '^(can|can_raw|vcan) '
# expect: can, can_raw and vcan listed
```

Workflow checks:

```bash
kubectl -n workflows get workflowtemplates -l horizon-sdv.io/module=openbsw
# expect: openbsw-bsw-builder, openbsw-builder-image, openbsw-posix-test, openbsw-dev-instance,
#         openbsw-delete-mtkc-testbench

kubectl -n argo-events get sensors webhook-openbsw-bsw-builder webhook-openbsw-builder-image \
  webhook-openbsw-posix-test webhook-openbsw-dev-instance webhook-openbsw-delete-mtkc-testbench
# expect: all five listed

kubectl -n workflows get secret workflow-mtk-connect-apikey
# expect: listed. The POSIX, dev instance and delete templates need it

horizon workflow submit --module openbsw --template openbsw-builder-image \
  --params-json '{"noPush":"false"}'
# expect: a workflow named webhook-openbsw-builder-image-* that publishes the argowf-latest image.
#         Run it once before the first build: openbsw-bsw-builder never builds the image

horizon workflow submit --module openbsw --template openbsw-bsw-builder
# expect: a workflow named webhook-openbsw-bsw-builder-*. Its check-image step fails with a hint
#         to run openbsw-builder-image when the imageTag image has not been published

horizon workflow submit --module openbsw --template openbsw-posix-test \
  --params-json '{"openbswDownloadUrl":"gs://<project>-openbsw/OpenBSW/Builds/BSW_Builder/<date>-<time>_<workflow>/posix"}'
# expect: testbench OpenBSW/Tests/POSIX-webhook-openbsw-posix-test-* in MTK Connect, removed after the keep-alive
```

## After disable

Disabling the module deletes the parent Application `mod-openbsw`. Argo CD then prunes the child `mod-openbsw-argo-workflows` with its WorkflowTemplates and Sensors, and the `openbsw` namespace with the CAN DaemonSet, its ServiceAccount, the workflow-scheduling ConfigMap, the NetworkPolicies and the overview.

```bash
kubectl -n argocd get applications -l horizon-sdv.io/module=openbsw
# expect: no results

kubectl get ns openbsw
# expect: NotFound
```

- The `can`, `can_raw` and `vcan` kernel modules stay loaded on the nodes. The DaemonSet does not unload them.
- The Terraform node pool `sdv-openbsw-build-node-pool` is not removed. The Jenkins CAN DaemonSet in `jenkins` is not touched.
- Nothing depends on this module, so it can be disabled while `workloads-common` stays enabled.

## Tests

```bash
python3 gitops/modules/openbsw-module/tests/smoke_test.py
```

The smoke test lints both charts, renders them with `helm template`, checks the `openbsw` ModuleCatalog fields, and checks that the child Application is rendered with `prune: true` and the Argo CD resources finalizer, and that the overview nginx image comes from `config.nginx`. For the MTK Connect templates it checks the single session pod (start, stop, SIGTERM trap, API key from the Secret and kept off the command line), the `exit-handler` order and conditions, and that the delete template runs the `imageTag` builder image unprivileged, uses the mutex and deletes offline testbenches only. It checks that every parameter in the five Jenkins `job.groovy` files exists as a workflow parameter (camelCase name), that every Sensor maps `body.submittedBy` to `horizon-sdv.io/submitted-by-name`, and that `ai-review` rejects a `geminiCommandLine` with shell metacharacters. It is not part of CI.

If the `argo` CLI is installed, the smoke test also covers the workflows, with `git.authMethod` set to `app` and to empty:

- `argo lint --offline` on all five WorkflowTemplates and the ClusterWorkflowTemplates they call (`common-docker-image-build`, `prepare-pipeline-git-creds`).
- A client-side `argo submit --dry-run --from workflowtemplate/<name>` for each template. It talks to a local fake Kubernetes API that serves the rendered templates, so it needs no cluster and does not touch your kube context.
- A simulated webhook event per Sensor. Each Sensor must fire on its own `workflowTemplateName` and on no other (including `<name>-extra` and `x<name>`). The Workflow it would create is then dry-run submitted, body fields must land in the matching parameters, and `submittedBy` must land in the `submitted-by-name` annotation (empty when the field is absent).

Without the `argo` CLI those checks print `SKIPPED`.

Enable creates the parent Application `mod-openbsw`. Disable deletes that parent. The child Application is part of the parent chart, so the parent finalizer prunes it. Those two steps are covered by the Module Manager unit tests `TestEnableOpenBSW_CreatesParentApplication` and `TestPerformModuleDisable_OpenBSWDeletesParentApplication`.
