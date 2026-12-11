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

# mtk-connect module

Helm chart: `gitops/modules/mtk-connect-module`  
Argo CD parent Application: **`mod-mtk-connect`** (enabled from the Developer Portal, catalog name `mtk-connect`).

Packages MTK Connect as a Horizon module so it can be enabled and disabled from Administration → Modules.

## Module Metadata

| Metadata Field | Value |
| :--- | :--- |
| **STATUS** | experimental |
| **OWNER** | Accenture |
| **CONTACT** | module: [horizon-sdv@accenture.com](mailto:horizon-sdv@accenture.com) |
| **CHART VERSION** | 0.3.0 |
| **CONTAINS_COMMERCIAL** | no |

## Catalog

| Setting | Value |
|---------|--------|
| Module name | `mtk-connect` |
| Hard dependencies | none |
| `autoDisableWhenUnused` | `false` (MongoDB data belongs to this product; stays enabled until you disable it) |
| Overview service | `mod-mtk-connect-overview` in namespace `<prefix>mtk-connect-overview` |

The catalog entry is in `gitops/apps/module-manager/templates/module-catalog.yaml`.

## Controller

Child Applications, in sync-wave order:

| Application | Wave | Chart | Purpose |
|-------------|------|-------|---------|
| `mod-<module>-storage` | 0 | `storage/` | The StorageClass and the MongoDB and artifacts PVCs |
| `mod-<module>-operator` | 1 | `operator/` | Controller Deployment, RBAC, NetworkPolicies and (main environment only) the CRDs |
| `mod-<module>-server` | 2 | `gitops/apps/mtk-connect` | The MTK Connect server, MongoDB and router, and the Developer Portal card |
| `mod-<module>-gateway` | 3 | `gateway/` | The `/mtk-connect` route, its policies and the NetworkPolicies |
| `mod-<module>-integration` | 4 | `integration/` | The `MTKConnectInstance` resource `default` in `<prefix>mtk-connect` |
| `mod-<module>-workflows` | 5 | `workflows/` | The exposed workflow `mtk-connect-testbench-submit`, its Sensor and RBAC |

The controller (`mtk-connect-module-app` image, source in `terraform/modules/sdv-container-images/images/mtk-connect-module`) runs without privileged jobs and:

- creates or updates the Keycloak SAML client `mtk-connect` and writes `mtk-connect-keycloak`; the server Deployment is rolled once per change of the key material (pod-template annotation `horizon-sdv.io/keycloak-secret-hash`);
- creates the `mtk-connect-admin` service account (through `createServiceAccount.js` in the server pod) when `mtk-connect-apikey` is missing or its key is rejected;
- rotates the API key every `keyRotation.interval`, writes it to `mtk-connect-apikey` and every entry of `credentialDistribution`, and deletes keys superseded for more than `keyRotation.overlap`;
- reports `status.phase` (`Configuring`, `Ready`, `Degraded`), conditions, Kubernetes Events and the metrics `mtkc_rotation_failures_total`, `mtkc_key_expiry_seconds` and `mtkc_api_requests_total`.

Force a rotation:

```bash
kubectl -n <prefix>mtk-connect annotate mtkconnectinstance default \
  mtkconnect.horizon-sdv.io/rotate-now="$(date +%s)" --overwrite
```

Notes:

- The CRD is `operator/templates/crd-mtkconnectinstance.yaml`. It is cluster-wide, so only the main environment installs it (`Prune=false,Delete=false`); a sub-environment needs the module enabled in the main environment first.
- The controller Secret and Deployment names (`mtk-connect-keycloak`, `mtk-connect-apikey`, `mtk-connect`, plus `mtk-connect-testbench-tokens` for testbench registration tokens) and the Keycloak admin Secret (`keycloak-initial-creds`) are fixed in `operator/templates/rbac.yaml`. `spec.server.deployment`, `keycloakSecret` and `apiKeySecret` stay in the CRD for compatibility but must keep these values; any other value is reported as `InvalidSpec` instead of failing later with a 403. The Secrets that receive the credentials (`credentialDistribution`) take their names from the chart, so those can be changed.
- The controller reaches the Kubernetes API through the GKE private control-plane address (`kubeApiServerCIDRs`, default `10.0.0.0/28`); it is not a pod in `kube-system`. Change it if the cluster's `master_ipv4_cidr_block` changes.
- The controller calls the router in-cluster without the public `/mtk-connect` prefix, because the gateway strips it before the request reaches the router.
- A stored API key is replaced only after it is rejected on two consecutive reconciles; a missing `mtk-connect-apikey` is bootstrapped immediately. While the server is down or not yet ready the instance reports `Configuring` or `Degraded` with reason `ServerNotReady`.
- Deleting the `MTKConnectInstance` leaves the Keycloak client, Secrets and keys in place.
- Only the `MTKConnectInstance` named by `INSTANCE_NAME` (default `default`) is reconciled, the same one the testbench and device controllers read. Another instance in the namespace is ignored.
- `spec.keycloak.url` and `spec.server.url` must be in-cluster Service addresses (`<service>.<namespace>.svc` or `.svc.cluster.local`, no user info, query or fragment), because the controller sends the Keycloak admin password and the API key to them. The namespace in `spec.keycloak.url` must be the namespace of `spec.keycloak.adminSecretRef`, and `spec.domain` must be a plain host name. A spec that breaks these rules is reported as `InvalidSpec` and nothing is sent.
- The controller image reference comes from `config.modules.mtk-connect.containerImage` (see [Module-specific MODULE_CONFIG](../../../docs/architecture/06_interfaces.md#module-specific-module_config)).
- Testbench namespaces are the chart's top-level `testbenchNamespaceSuffixes` (`workflows`, `jenkins` by default). Module Manager drain reads that list from the operator Application's Helm values.

## Platform couplings and permissions

The module depends on platform components, not on other modules, so the catalog declares no dependencies. The couplings are:

| Coupling | Why |
|----------|-----|
| Keycloak (`<prefix>keycloak`): read `keycloak-initial-creds` | Log in as admin to create the SAML client `mtk-connect`. The Role grants `get` on that one Secret. |
| `workflows` namespace: write the Secrets listed in `credentialDistribution` | Argo workflows (CVD/CTS) read the distributed admin API key (`workflow-mtk-connect-apikey`). The distribution Role grants `get` and `update` by `resourceNames`, and `create`. The testbench Role in this same namespace also grants `get`, `create` and `update` on every Secret; the policy `<prefix>mtk-connect-workflow-secret` limits those writes to `<testbench>-agent` and this named Secret. `get` stays unscoped, because admission does not apply to it. The second entry of `credentialDistribution` writes the same admin key to the `jenkins` namespace as the Jenkins credential `jenkins-mtk-connect-apikey`, which the OpenBSW jobs bind. The Android jobs do not bind it. |
| `workflows` namespace: write `<testbench>-agent` | The host credential (an `mtk-connect-agent` key, the registration and its token). It is not a Jenkins credential. |
| `jenkins` namespace: write `mtkc-<namespace>-<testbench>-agent` | The same agent username and password, and nothing else, labelled `jenkins.io/credentials-type: usernamePassword`. The name includes the testbench namespace. The credentials provider only lists Secrets in this namespace. Admission allows this ServiceAccount to change or delete that Secret only when it already has `mtkconnect.horizon-sdv.io/jenkins-credential`. A testbench that itself lives in this namespace also has its host Secret `<testbench>-agent`, which must not carry that label, including when that name starts with `mtkc-`. `get` on Secrets in this namespace stays unscoped: admission does not apply to it, and the Secret name is not known when the chart is rendered. |
| The server chart (`gitops/apps/mtk-connect`) | The server child Application deploys the server, MongoDB and router from it; see "Enable and disable" below. |

`pods/exec` is granted on the pods of `<prefix>mtk-connect`, because the controller runs `createServiceAccount.js` in the server pod to create the service account. Kubernetes cannot limit `pods/exec` by label, so the grant also covers the other pods in that namespace, MongoDB included. The controller code only execs into a ready pod matching `spec.server.podSelector`, with a fixed command.

The `MTKConnectInstance`, `MTKConnectTestbench` and `MTKConnectDevice` CRDs are cluster-wide and installed by the main environment only. A sub-environment applies the integration Application without installing them, so enable the module in the main environment first; the integration Application uses `SkipDryRunOnMissingResource` and syncs once the CRDs exist.

## Testbenches

An `MTKConnectTestbench` (short name `mtkctb`) is one MTK Connect testbench. Create it in `<prefix>workflows` or `<prefix>jenkins` (`testbenchNamespaceSuffixes`):

```yaml
apiVersion: mtkconnect.horizon-sdv.io/v1alpha1
kind: MTKConnectTestbench
metadata:
  name: bench-a
  namespace: workflows
  annotations:
    # Must match the authenticated Kubernetes user (kubectl auth whoami).
    mtkconnect.horizon-sdv.io/owner: system:serviceaccount:workflows:workflow-executor
  labels:
    horizon-sdv.io/submitted-from: developer-portal
spec:
  displayName: Bench A
  access:
    public: true          # the MTK Connect "everyone" group
    users: []             # or e-mail addresses
```

```bash
kubectl -n workflows get mtkctb bench-a -o wide
kubectl -n workflows get mtkctb bench-a -o jsonpath='{.status.registration}'
```

The controller:

- adds the finalizer `mtkconnect.horizon-sdv.io/agent-cleanup` first, then creates an MTK Connect registration named `hz-<16 hex>` (derived from the resource UID) with a token, and the agent that uses that registration. The server rejects an agent whose registration does not already exist, and it rejects a registration that has no token. The registration name is the same on every reconcile, so a controller restart finds the existing agent and creates no second one. The token is a random UUID, generated once and kept in the Secret `mtk-connect-testbench-tokens` in the module namespace (one key per registration name, the value the token); a retry reads it from there. It is not derived from the resource and is never written to `status`, Events or logs. `status.registrationTokenSecret` names that Secret, and the key is `status.registration`. Deleting the testbench removes its key. It then grants `access` to the group or users;
- writes Secret `<testbench>-agent` in the testbench namespace, owned by the testbench. It contains a key of the user `mtk-connect-agent` that expires after `spec.credentialTTL` (default `6h`, at most `testbenchPolicy.maxCredentialTTL`), the registration name and that testbench's registration token. It does not contain the admin API key. `status.agentCredentialSecret` names this Secret. The Android pipelines read it and start the MTK Connect agent with that registration and its token (see the end of this section). The same username and password, without the token, are copied to Secret `mtkc-<namespace>-<testbench>-agent` in the `jenkins` namespace and labelled `jenkins.io/credentials-type: usernamePassword`, because the credentials provider only watches that namespace and uses the Secret name as the credentials id. A Jenkins job that uses this testbench binds it with `usernamePassword(credentialsId: 'mtkc-<namespace>-<testbench>-agent', ...)`. Deleting the testbench removes that copy;
- records the id of every host key on the testbench (`status.hostKeyId`, `status.retiredHostKeys`) before the key is written to the Secret. The controller replaces the key before it expires. The replaced key stays valid until the instance's `keyRotation.overlap` ends, or until it expires if that is sooner, so a host that loaded it is not cut off, and is revoked then. Deleting the testbench revokes the current and the retired keys from that record, so a missing or deleted `<testbench>-agent` Secret does not leave a key alive;
- reports `status.phase`: `Pending` (waiting for the instance or its API key), `AgentProvisioned`, `AwaitingAgent` (agent record exists, nothing has connected), `Ready` (the agent is online), `Offline` (it was online and is not now), `Deleting` or `Failed`;
- shows `status.registration` (the name an agent must connect with), `status.agentId` and `status.url`. `status.url` is the portal root `/mtk-connect/` unless `testbenchURLPath` is set to a path with `{id}`;
- deletes the agent and its registration when the resource is deleted. If the `MTKConnectInstance` is missing, deletion waits; set the annotation `mtkconnect.horizon-sdv.io/skip-agent-cleanup=true` to delete the resource and leave the agent and its registration behind. That annotation still removes the Jenkins credential. It revokes the host key when the API can be reached, and otherwise leaves the key until `credentialTTL`;
- reports the number of testbenches by phase as `mtkc_testbenches{phase}`.

`spec.maxLifetime` (for example `12h`, at most `168h`) makes the controller delete the testbench that long after it was created. The finalizer then removes the agent, its registration and its keys, and the devices go with it. It is optional and has no default, so a testbench made by hand lives until someone deletes it. The Android pipelines set `12h`, so a build that dies before its cleanup leaves nothing behind for longer than that.

The spec is the agent record only, and it is immutable (delete and re-create to change it). It declares no `devices` or `agent` fields, so the API drops them instead of storing a device count the controller would ignore. Devices are a separate resource. The CRD also rejects an `access` with neither `public` nor users.

The ValidatingAdmissionPolicy `<prefix>mtk-connect-testbench` applies on create in this environment's testbench namespaces. It requires the label `horizon-sdv.io/submitted-from` to be one of `testbenchPolicy.allowedSubmittedFrom` (`api`, `developer-portal`, `horizon-cli`, `custom`), and it enforces `allowPublicAccess` and `allowedPermissions`. The controller also refuses a testbench without that label, so one created while the policy is absent still records where it came from.

A testbench stays `AwaitingAgent` until an agent connects with `status.registration`. The MTK Connect agent is not changed. The pipelines give it the testbench's registration before it registers, in one of two ways:

- **Host or VM (systemd).** The agent is installed with `get-agent` (`https://<domain>/mtk-connect/get-agent?platform=linux`, with the testbench's own key as `AUTH`), as `mtk_connect.sh` does. That puts it under `/opt/mtk-connect-agent` and starts `mtk-connect-agent.service`. The service is stopped, `registration.name` and `registration.token` are written to `/opt/mtk-connect-agent/config` (mode `600`, owned by the user the service runs as), and the service is started again.
- **Pod (no systemd).** As `mtk_connect.sh` does with `MTK_CONNECT_CONTAINER_ONLY=true`: `download-agent.js` fetches the agent archive, it is unpacked to `/usr/src/app` with a `.env` holding `agent__uri=https://<domain>/mtk-connect` and `agent__log__appender=file`, the two registration files are written to `/usr/src/config`, and `node index.js` runs in the background as root.

`registration.name` is the file the agent keeps its name in. `registration.token` is the expected file for its token. The agent source is not in this repo, so the pipelines print a note when the installed agent does not mention that file. The host flow has run on a VM. The pod flow follows `mtk_connect.sh` and is not yet confirmed by a run.

Notes:

- The CRD `operator/templates/crd-mtkconnecttestbench.yaml` is installed by the main environment only, like the instance CRD.
- A testbench whose agent is deleted in MTK Connect is reported `Failed` (`AgentMissing`) and is not re-created, because that would change its identity silently. Delete and re-create the resource.

## Devices

An `MTKConnectDevice` (short name `mtkcd`) is one device of a testbench in the same namespace. Create the devices of a testbench in index order, starting at 1, with no gaps: MTK Connect numbers them itself in creation order. `testbenchRef`, `index` and `profile` cannot change. Profiles are `Adb`, `HostOnly` and `TunnelCarrier`. A change is applied on the next watch event, and a device that is waiting is retried every 15 seconds.

The ValidatingAdmissionPolicy `<prefix>mtk-connect-device` applies on create and on spec changes in this environment's testbench namespaces. It enforces `testbenchPolicy.maxDevices` (8) and `tunnelPortMin`..`tunnelPortMax` (1024 to 65535).

Deleting the device removes it from MTK Connect. If the testbench is already gone or being deleted, the agent deletion removes its devices and no separate call is made. The annotation `mtkconnect.horizon-sdv.io/skip-agent-cleanup=true` releases the resource and leaves the device behind.

## Enable and disable

Enabling the module syncs six child Applications, in wave order: storage (0), operator (1), server (2), gateway (3), integration (4), workflows (5). The server child publishes the Developer Portal card (`horizon-sdv.io/portal-url: /mtk-connect`, icon `accenture`, landing `developer`).

Disabling pauses `mod-mtk-connect-integration` (the Application that renders the `MTKConnectInstance`, so Argo CD does not create it again), deletes devices and testbenches in `<prefix>workflows` and `<prefix>jenkins`, waits for their finalizers, then deletes the `MTKConnectInstance`. `mod-mtk-connect-operator` is left alone during the drain, so the controller keeps releasing the finalizers. Each step has 20 minutes. A timeout fails the disable and leaves the module enabled, and the finalizers stay in place.

The same drain runs during platform teardown. While the drain gate holds Argo CD's cascade it behaves like a disable, and Module Manager tries again until the drain passes or an administrator releases the gate. Teardown without the gate goes on after a timeout: Module Manager removes the `mtkconnect.horizon-sdv.io/*` finalizers from devices and testbenches that are already being deleted, and waits for that step once more. It leaves other finalizers and objects that are not being deleted. The agents of those testbenches can remain in MTK Connect, which the teardown deletes as well.

The StorageClass reclaim policy is always `Retain`, because Kubernetes does not allow it to change on an existing class. With `retainData: true` (the default) the artifacts and MongoDB PVCs carry `Delete=false,Prune=false`. With `false` Argo CD deletes the PVCs with the module, and the PersistentVolumes and their disks stay (`Released`) until an administrator deletes them.

The platform chart no longer installs MTK Connect. The server chart `gitops/apps/mtk-connect` is sourced by the server child only. The namespace, default-deny, DNS and the server's internet egress stay in the platform chart.

## Automatic cleanup

The controller lists MTK Connect agents every 15 minutes. An agent whose registration starts with `hz-` and has no testbench is deleted, together with that registration. When an `hz-*` agent stays offline for `orphanOfflineGrace` (default 2h, env `ORPHAN_OFFLINE_GRACE`) and its testbench sets `spec.maxLifetime`, the testbench is deleted with an `AgentOffline` Event, and the testbench finalizer removes the agent. A testbench with no `spec.maxLifetime` (one made by hand or through `mtk-connect-testbench-submit`) is kept however long its agent is offline. Any other agent is left alone. A delete or update that fails is reported and the sweep goes on with the next agent. The Android `delete_mtkc_testbench` job is retired; the OpenBSW job is unchanged.

## Android workflows and Jenkins

The CVD Launcher and CTS Argo workflows run `mtk_module_precheck` before anything is uploaded or created. With `softFeaturesEnabled.mtk-connect` false, CVD Launcher fails immediately, and CTS skips MTK and does not fail. When the module is on, the run pod applies an `MTKConnectTestbench` (`spec.maxLifetime` `12h`, override with `MTK_CONNECT_MAX_LIFETIME`) and its `MTKConnectDevice` resources in `<prefix>workflows`, waits for `AwaitingAgent` (a `Failed` phase or a timeout fails the run, and the message says which), and puts `mtk-connect-registration` and `mtk-connect-agent-credentials-b64` on the VM. The guest (`cvd_argo_remote_entry.sh`) installs the agent with `get-agent`, writes the registration files and starts the service (the host flow under "Testbenches"), then waits up to 5 minutes for MTK Connect to list an online agent for that registration. The EXIT trap of `cvd_argo_gce_ephemeral.sh` deletes the testbench on success and on failure; `maxLifetime` covers a pod that is killed. A testbench gets at most 8 devices (the default of `testbenchPolicy.maxDevices`): a run with a higher `NUM_INSTANCES` goes on, prints a warning, and MTK Connect shows the first 8. A `NUM_INSTANCES` that is not a positive number fails in `mtk_module_precheck`.

Jenkins (`mtkConnect.groovy`, used by `cvdPipeline.groovy`, `dev_instance_build` and `dev_instance_test`) works with the custom resources directly. It does not call the Horizon API and does not run `mtk_connect.sh`:

- A short-lived pod (service account `jenkins-sa`, the Android builder image) reads the ConfigMap `horizon-sdv-soft-features-workloads-android` in `<prefix>jenkins`, applies the testbench and devices in `<prefix>jenkins`, and waits for `AwaitingAgent`. The build fails at this first step when the module is off, when the phase becomes `Failed`, or after 15 minutes, and the log states which. CTS Execution is the exception: its pipeline sets `mtkConnectOptional: true`, so with the module off the MTK Connect stage is skipped (its `when` condition checks the module) along with "Keep Devices Alive", and the build does not fail.
- The same pod reads only `<testbench>-agent` and stashes the credential. The node that runs the build unstashes it, starts the agent and deletes the credential. `dev_instance_build` passes `containerOnly: true`, because its stage runs in a pod, and gets the pod flow; the other callers get the host flow. The log shows the testbench URL.
- The devices have the profile `Adb`. `dev_instance_build` and `dev_instance_test` pass `profile: 'HostOnly'`, as they set `MTK_CONNECT_HOST_ONLY` before: a terminal and the file system of the host, and no adb entry. A testbench gets at most 8 devices (`maxDevices()`, the default of `testbenchPolicy.maxDevices`): a run with more instances goes on, prints a warning, and MTK Connect shows the first 8.
- A second short-lived pod waits up to 5 minutes for the phase `Ready`. When it does not come, the build prints the agent's status and logs, with the values held in the agent's config files redacted, and fails.
- `stop()` (and `post { always }` through `deleteTestbench()`) stops the agent and deletes the testbench on success, failure and abort. A build killed before that leaves the testbench for at most `spec.maxLifetime` (12h).
- `jenkins-sa` has a Role in `<prefix>jenkins` for testbenches, devices, `get` on Secrets and `get` on that one ConfigMap. It has no access to `<prefix>workflows`. `get` on Secrets cannot be pinned to `<testbench>-agent`, because the name is only known when the build runs; the Android jobs do not use the admin key. `MTK_CONNECT_ENABLE` false skips MTK in CTS, `dev_instance_build` and `dev_instance_test` (the last one has the parameter, default true), and the job passes without it. They no longer bind `jenkins-mtk-connect-apikey`. OpenBSW jobs still do.

The exposed workflow `mtk-connect-testbench-submit` remains for the portal and the Horizon CLI. Its Sensor sets `horizon-sdv.io/submitted-from`, `horizon-sdv.io/submitted-by` and `horizon-sdv.io/submitted-by-name` on the Workflow, like the other modules, and fills the `submittedBy` parameter from the webhook `submittedBy`, which Horizon API sets to the caller's token username (see [Interfaces](../../../docs/architecture/06_interfaces.md)). Submitting it needs the `developer` role. Create writes `mtkconnect.horizon-sdv.io/owner` to the authenticated Kubernetes ServiceAccount (`kubectl auth whoami`); the ValidatingAdmissionPolicy `<prefix>mtk-connect-testbench-owner` allows create and delete only for that owner (or the module controller). When the testbench already exists, the workflow also refuses create and delete unless that Horizon identity matches annotation `horizon-sdv.io/submitted-by` or `access.users` — a same-SA filter like the Cloud Workstations user workflows, not a substitute for admission. A delete of a testbench that does not exist succeeds and does nothing.

## What the module owns

The controller creates the Keycloak SAML client, `mtk-connect-keycloak`, `mtk-connect-apikey`, `workflow-mtk-connect-apikey` and the Jenkins credential `jenkins-mtk-connect-apikey`. OpenBSW and Remotive still call `mtk_connect.sh` with that admin key. Android jobs use a testbench and its own agent credential instead. The controller pod label is `app.kubernetes.io/name: mtk-connect-operator`, so selectors for `mtk-connect` do not match it. It patches the server Deployment pod template only when the Keycloak key material changes.

## Moving an existing environment onto the module

The step-by-step procedure is in [docs/guides/upgrade_guide_5_0_0_to_5_0_1.md](../../../docs/guides/upgrade_guide_5_0_0_to_5_0_1.md). This section explains what happens.

Environments installed before the module have MTK Connect in the platform chart: the Application `<prefix>mtk-connect` (with the cascade finalizer), PVCs on a StorageClass with reclaim policy `Delete`, the gateway route and policies, and the MongoDB NetworkPolicies. Removing those templates would delete the server and the data on the next platform sync.

`gitops/templates/mtk-connect-migration.yaml` prevents that. It is a PreSync hook of the platform Application and runs before every platform sync. When it finds the old install, it:

- sets the reclaim policy of the PersistentVolumes behind `mtk-connect-mongodb` and `mtk-connect-artifacts` to `Retain`;
- removes the finalizer from `<prefix>mtk-connect`, so the sync deletes that Application without deleting the server, MongoDB or their Services;
- stops the platform Application tracking the PVCs (which also get `Delete=false,Prune=false`), the HTTPRoute, the health check and backend policies and the MongoDB and gateway NetworkPolicies, so they are not pruned.

The old StorageClass, the post Job, the API-key CronJob and their cluster-admin binding are pruned. If the hook fails, the sync fails before anything is pruned. On a new environment, or one already moved, it does nothing.

After the platform sync the server keeps running with the same data, route and keys, but nothing manages it. Then:

1. Back up MongoDB if the environment matters (the hook does not delete it, but a backup is cheap): `kubectl -n <prefix>mtk-connect exec deploy/mtk-connect-mongodb -- mongodump --archive --gzip > mtk-connect.archive.gz`.
2. Enable **mtk-connect** in Administration → Modules. The children adopt the running objects by name: storage the PVCs (and creates the StorageClass again with `Retain`), server the Deployments, ConfigMap and Services, gateway the route, policies and NetworkPolicies. The controller keeps the existing `mtk-connect-apikey` while MTK Connect accepts it, so the admin key, users, agents and testbenches in MongoDB are kept.
3. Check that `/mtk-connect` loads, existing users can sign in, existing agents are listed, and `MTKConnectInstance default` is `Ready`.

Agents created by `mtk_connect.sh` do not have an `hz-` registration, so the orphan sweeper leaves them alone.
