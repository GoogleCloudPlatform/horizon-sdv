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

# Gerrit migration: 3.11.1 to k8s-gerrit 3.14.2

This guide moves an existing Horizon Gerrit from the k8s-gerrit 3.11.1 image to the k8s-gerrit 3.14.2 image and keeps the data. The repositories, the ZooKeeper refdb, and the Gerrit site stay. The schema is migrated and all four indexes are rebuilt.

This procedure has not been executed on a Horizon cluster. Run it on SBX, then replace the expected log lines below with the ones recorded there.

## Table of Contents

- [What the target image is](#what-the-target-image-is)
- [What the refdb does in Horizon](#what-the-refdb-does-in-horizon)
- [Pins](#pins)
- [Prerequisites](#prerequisites)
- [Section #1 - Build, upload and serve zookeeper-refdb](#section-1---build-upload-and-serve-zookeeper-refdb)
- [Section #2 - Step the operator API version](#section-2---step-the-operator-api-version)
- [Section #3 - Switch to the 3.14.2 image](#section-3---switch-to-the-3142-image)
- [Section #4 - Verification](#section-4---verification)
- [When to stop](#when-to-stop)
- [Related files](#related-files)

## What the target image is

The image tag `v0.1-838-gfcfe8f33e2-3.14.2-867-ge39fb28ce8` is the k8s-gerrit build Horizon pins as 3.14.2. Its Gerrit is commit `e39fb28ce8` (9 Sep 2026) on the Gerrit `master` branch, 867 commits after the `v3.14.2` tag. It is not the `stable-3.14` release build. Every `k8sgerrit/gerrit` tag on Docker Hub is built this way. The 3.11.1 image Horizon runs today is too: its Gerrit is `master` commit `177cc22f91` from 5 Feb 2025.

For the Horizon site this means:

| Item | Today (`177cc22f91`) | After this migration (`e39fb28ce8`) |
| --- | --- | --- |
| NoteDb schema | 185 | 186 |
| Changes index | v86 | v90 |
| Accounts index | v14 | v15 |
| Groups index | v11 | v12 |
| Projects index | v9 | v10 |
| Java in the container | as shipped in the 3.11.1 image | OpenJDK 25, inside the image |

All four indexes change version. The target build can still read the old versions, so left alone Gerrit would start on them and rebuild online. This guide rebuilds all four offline in `gerrit-init` before Gerrit serves, as the Gerrit 3.14 release notes require when upgrading from a version older than 3.13.

`Schema_186` makes one commit to `refs/meta/config` of `All-Projects`. It grants `postReviewComment` on `refs/*` to Registered Users, unless an administrator has already set that permission. `gerrit-post` edits `All-Projects` in place with `sed` and does not remove the grant.

After schema 186, the site cannot go back to 3.11.1. It also cannot move to a `stable-3.14` release build, which is schema 185. The next upgrade has to move forward from this build.

## What the refdb does in Horizon

Horizon runs one Gerrit primary replica. For that layout the operator adds only `com.gerritforge.gerrit.globalrefdb.validation.LibModule` to `gerrit.installModule`, and `zookeeper-refdb` to the required plugins. It adds the `installDbModule` that routes ref updates through the refdb only for a highly available primary, with more than one replica, or for multi-site. This is the same at the current operator commit and at the target commit.

So `zookeeper-refdb` loads and connects to ZooKeeper, but Gerrit does not check or record ref updates in it, before or after this migration. There is no refdb data to migrate. The `zookeeper-data` volume stays as it is.

To confirm this on SBX, list the operator's default root node, `<namespace>/<GerritCluster name>`. It should be absent or empty:

```bash
kubectl -n zookeeper exec zookeeper-0 -- /opt/bitnami/zookeeper/bin/zkCli.sh ls -R /gerrit
```

If it holds refs, the site was run in a different layout at some point. Keep the backup of `zookeeper-data` and record what the node contains before you continue.

## Pins

| Piece | From | To |
| --- | --- | --- |
| Gerrit image | `v0.1-764-g2f33a537b8-3.11.1-489-g177cc22f91` | `v0.1-838-gfcfe8f33e2-3.14.2-867-ge39fb28ce8` |
| Operator | commit `7c0185d9f1c72fafde047bcb70d6943671fe7f06`, image `v0.1-767-g7c0185d9` | commit `fcfe8f33e280b3896e18de98daa3da6d0aa730c1`, image `v0.1-838-gfcfe8f33` |
| `GerritCluster` API | `gerritoperator.google.com/v1beta15` | `gerritoperator.google.com/v1beta18` |
| `gerrit-oauth-provider` | v3.5.1 | v3.13.4, sha1 `20e0f7157909f97529aa2324a0f8c19137f2c236` |
| `zookeeper-refdb` | inside the 3.11.1 image | `v3.3.0-44-g04b3cb4`, Apache 2.0 JAR built from `stable-3.12` commit `04b3cb44776593a54a504da59e6e5c63592a2b81`, sha1 `5fb96830f613cea85e68cd688db0fd9237706527`, served by `gerrit-plugin-mirror` |
| Bitnami ZooKeeper chart | `zookeeper/13.8.7` | unchanged |

The operator and the Gerrit image for the final step come from the same k8s-gerrit commit. `gerrit-oauth-provider` stays, at v3.13.4: the newest release that still ships one `gerrit-oauth-provider.jar` and the existing `[plugin "gerrit-oauth-provider-keycloak-oauth"]` section.

## Prerequisites

- Argo CD shows `gerrit-operator` and `gerrit` as `Synced` and `Healthy` on the 3.11.1 pins.
- You can change `gitops/values.yaml` on the branch the SBX root app tracks. The Gerrit application follows the root app's branch.
- Terraform has been applied with this change, so the service account `gke-gerrit-plugins-sa` exists with object read on the bucket `<project>-gerrit-plugins`.
- `kubectl` 1.24 or newer, for `--subresource=status`.
- `gcloud` with permission to write objects to `<project>-gerrit-plugins`.
- A backup of these volumes, taken while Gerrit is stopped or idle. This is the only way back after [Section #3](#section-3---switch-to-the-3142-image):
  - PersistentVolumeClaim `gerrit-shared-git` in namespace `gerrit`: repositories, on Filestore
  - the Gerrit site PersistentVolumeClaim of `gerrit-0` in namespace `gerrit`: `etc`, `index`, and caches
  - PersistentVolumeClaim `zookeeper-data` in namespace `zookeeper`: the global refdb

Do not delete these PVCs or the Secret `gerrit-secure-config`. Deleting the Gerrit applications in Argo CD does not by itself delete them.

Record the starting state:

```bash
kubectl -n gerrit get pvc
kubectl -n zookeeper get pvc zookeeper-data -o jsonpath='{.metadata.creationTimestamp}{"\n"}'
kubectl -n gerrit get pvc gerrit-shared-git -o jsonpath='{.metadata.creationTimestamp}{"\n"}'
kubectl -n gerrit exec gerrit-0 -c gerrit -- cat /var/gerrit/index/gerrit_index.config
kubectl get crd -o name | grep gerritoperator.google.com | while read -r crd; do
  echo "$crd $(kubectl get "$crd" -o jsonpath='{.status.storedVersions}')"
done
```

`gerrit_index.config` should show `accounts_0014`, `changes_0086`, `groups_0011`, and `projects_0009` with `ready = true`.

Every `storedVersions` value must be `["v1beta15"]` before [Section #2](#section-2---step-the-operator-api-version). If one still lists `v1beta14`, run the rewrite in step 2.3 with `v1beta15` first.

## Section #1 - Build, upload and serve zookeeper-refdb

`gerrit-init` downloads plugins with a plain HTTP GET and cannot authenticate. Horizon therefore keeps plugin JARs in the private bucket `<project>-gerrit-plugins` and serves them inside the cluster:

- The root application creates the bucket (`gitops/templates/gerrit-plugins-bucket.yaml`, main environment only). Public access is prevented and object versioning is on.
- The `gerrit-plugin-mirror` Deployment in namespace `gerrit` runs as `gke-gerrit-plugins-sa` through Workload Identity. Its init container downloads every object listed in `gerrit.plugins.mirrored` in `gitops/apps/gerrit/values.yaml`, and stops unless the sha1 matches. nginx then serves the files read-only on port 8080, to Gerrit pods only.
- The `GerritCluster` gets `http://gerrit-plugin-mirror.gerrit.svc.cluster.local:8080/<object>` and the same sha1. `gerrit-init` checks the sha1 again.

The Apache 2.0 repository at `https://gerrit.googlesource.com/plugins/zookeeper-refdb` has no `stable-3.13` or `stable-3.14` branch. `stable-3.12` is the newest Apache branch. The plugin builds inside a Gerrit source tree and compiles against `global-refdb`. Both are Apache 2.0 on `stable-3.12`.

```bash
git clone -b stable-3.12 --recurse-submodules https://gerrit.googlesource.com/gerrit
cd gerrit/plugins
git clone -b stable-3.12 https://gerrit.googlesource.com/plugins/zookeeper-refdb
git -C zookeeper-refdb checkout 04b3cb44776593a54a504da59e6e5c63592a2b81
git clone -b stable-3.12 https://gerrit.googlesource.com/modules/global-refdb
ln -sf zookeeper-refdb/external_plugin_deps.bzl .
cd ..
bazelisk build plugins/zookeeper-refdb
sha1sum bazel-bin/plugins/zookeeper-refdb/zookeeper-refdb.jar
```

A build on 30 Nov 2026 with these commands, in the `eclipse-temurin:21-jdk` container with Bazelisk v1.25.0, produced:

| Item | Value |
| --- | --- |
| Gerrit tree | `stable-3.12` at `c1761b65b6665460487eee7378c21bd3d325d68a` |
| `zookeeper-refdb` | `04b3cb44776593a54a504da59e6e5c63592a2b81` |
| `global-refdb` | `stable-3.12` at `dfca5ff2654b5fbcba7e670a91f6580049442765` |
| `Implementation-Version` | `v3.3.0-44-g04b3cb4` |
| `Gerrit-ApiVersion` | `3.12.13-SNAPSHOT` |
| sha1 | `5fb96830f613cea85e68cd688db0fd9237706527` |

Whether a rebuild gives the same sha1 has not been checked. The sha1 in `values.yaml` has to be the one of the file that is uploaded.

That JAR was tested locally in the target image `k8sgerrit/gerrit:v0.1-838-gfcfe8f33e2-3.14.2-867-ge39fb28ce8`, against a ZooKeeper 3.9 container, with the configuration the operator writes. It loaded, logged `Shared ref-db engine: Zookeeper`, and connected. With the high-availability `ValidationModule` from the same k8s-gerrit build added, creating an account wrote the `All-Users` refs and their locks to ZooKeeper without errors. That second check covers the code path Horizon does not use today. The same two checks passed in the current image, `k8sgerrit/gerrit:v0.1-764-g2f33a537b8-3.11.1-489-g177cc22f91`, so the plugin can be switched before the Gerrit upgrade.

Upload the JAR to the object path that `gitops/apps/gerrit/values.yaml` lists:

```bash
PROJECT=<project id>
gcloud storage cp bazel-bin/plugins/zookeeper-refdb/zookeeper-refdb.jar \
  gs://${PROJECT}-gerrit-plugins/zookeeper-refdb/v3.3.0-44-g04b3cb4/zookeeper-refdb.jar
```

Do not overwrite an object that is in use. A new build goes to a new path, with its sha1, in `gerrit.plugins.mirrored`.

The first commit switches to the mirrored plugin while Gerrit stays on 3.11.1. Push this change with the Gerrit pins in `config.chartVersions.gerrit` of `gitops/values.yaml` set back to the values Horizon runs today:

| Key | Value |
| --- | --- |
| `operator.targetRevision` | `7c0185d9f1c72fafde047bcb70d6943671fe7f06` |
| `operator.imageTag` | `v0.1-767-g7c0185d9` |
| `apiVersion` | `gerritoperator.google.com/v1beta15` |
| `imageTag` | `v0.1-764-g2f33a537b8-3.11.1-489-g177cc22f91` |

Argo CD creates the bucket from the root application, then syncs the Gerrit application: the mirror at wave 3, the `GerritCluster` at wave 4 once the mirror is Ready. `gerrit-0` restarts, downloads the plugin from the mirror, and logs `Plugins were installed or updated. Initializing.` in `gerrit-init`.

```bash
kubectl -n gerrit logs deploy/gerrit-plugin-mirror -c fetch
kubectl -n gerrit logs gerrit-0 -c gerrit | grep -E "zookeeper-refdb|Shared ref-db engine"
```

The mirror logs `Fetched gs://<project>-gerrit-plugins/zookeeper-refdb/v3.3.0-44-g04b3cb4/zookeeper-refdb.jar`. Gerrit logs `Loaded plugin zookeeper-refdb, version v3.3.0-44-g04b3cb4`.

If the mirror pod stays in `Init`, read the `fetch` log. `curl: (22) ... 404` means the object is not at that path. `403` means Terraform has not granted `gke-gerrit-plugins-sa` read on the bucket. `ERROR: no access token from the metadata server` means the Workload Identity binding or the network policy to the metadata server is missing. A sha1 error means the uploaded file is not the one in `values.yaml`.

## Section #2 - Step the operator API version

The operator custom resource definitions use no conversion webhook. Each operator serves two API versions. The newer one is stored. Kubernetes rejects a definition update that drops a version still listed in `status.storedVersions`, so every object must be rewritten and the old version cleared before the next step.

Keep `config.chartVersions.gerrit.imageTag` on `v0.1-764-g2f33a537b8-3.11.1-489-g177cc22f91` for both steps.

| Step | `operator.targetRevision` | `operator.imageTag` | `apiVersion` |
| --- | --- | --- | --- |
| A | `c554aa3c427043d223a3e5078af4fdea3db296fc` | `v0.1-811-gc554aa3c` | `gerritoperator.google.com/v1beta16` |
| B | `9cb5278d6bece05af9aae4f5f8717b1f096a4d6f` | `v0.1-832-g9cb5278d` | `gerritoperator.google.com/v1beta17` |

For each step:

1. Set the three values in `config.chartVersions.gerrit` in `gitops/values.yaml` and push. Argo CD syncs `gerrit-operator` at wave 2, then `gerrit` at wave 4.
2. Wait until `gerrit-0` is Ready again and the `gerrit-init` log still shows `3.11.1`. The old `gerrit-init` now runs under a newer operator. Stop if it fails. Do not move to the next step.

   ```bash
   kubectl -n gerrit-operator get pods
   kubectl -n gerrit get gerritcluster gerrit -o jsonpath='{.apiVersion}{"\n"}'
   kubectl -n gerrit logs gerrit-0 -c gerrit-init --tail=50
   ```

3. Rewrite every object in the group at the new storage version, then clear the old version. Set `NEW` to `v1beta16` for step A and `v1beta17` for step B.

   ```bash
   NEW=v1beta16
   for crd in $(kubectl get crd -o name | grep gerritoperator.google.com); do
     plural=${crd#*/}
     if [ -n "$(kubectl get "$plural" -A -o name)" ]; then
       kubectl get "$plural" -A -o json | kubectl replace -f -
     fi
     kubectl patch "$crd" --subresource=status --type=merge \
       -p "{\"status\":{\"storedVersions\":[\"$NEW\"]}}"
   done
   ```

4. Confirm that every definition now lists only `NEW`, using the loop from [Prerequisites](#prerequisites).

If Argo CD reports the operator definitions as invalid, with a stored version that must appear in `spec.versions`, step 3 of the previous step was not done.

## Section #3 - Switch to the 3.14.2 image

Mark every index not ready, immediately before pushing the commit below. `gerrit-init` rebuilds only indexes that are not ready. It reads this file on the site volume:

```bash
kubectl -n gerrit exec gerrit-0 -c gerrit -- df -h /var/gerrit
kubectl -n gerrit exec gerrit-0 -c gerrit -- sh -c '
  f=/var/gerrit/index/gerrit_index.config
  for key in $(git config -f "$f" --name-only --get-regexp "^index\..*\.ready$"); do
    git config -f "$f" "$key" false
  done
  cat "$f"'
```

The new indexes are written next to the old ones on the site volume. Expand the site PVC first if `df` shows less free space than the current `/var/gerrit/index`. If the 3.11.1 pod restarts before the commit lands, its own `gerrit-init` rebuilds the old indexes offline. That is slow but harmless.

One commit sets the four pins in `config.chartVersions.gerrit` of `gitops/values.yaml` to the values already in the repository: `operator.targetRevision` `fcfe8f33e280b3896e18de98daa3da6d0aa730c1`, `operator.imageTag` `v0.1-838-gfcfe8f33`, `apiVersion` `gerritoperator.google.com/v1beta18`, `imageTag` `v0.1-838-gfcfe8f33e2-3.14.2-867-ge39fb28ce8`. The plugins do not change. Then run step 2.3 and step 2.4 with `NEW=v1beta18`.

`gerrit-init` on the new image does the migration before Gerrit starts:

1. It downloads `gerrit-oauth-provider` from GitHub and `zookeeper-refdb` from the mirror, and checks their sha1. A download or checksum failure stops here, before the site is touched.
2. It sees a different `gerrit.war` and runs `gerrit.war init --batch` against the existing site. This applies `Schema_186`. Init does not reindex, because every index already has an entry.
3. It finds the indexes marked not ready and runs `gerrit.war reindex` offline for accounts, changes, groups, and projects. Gerrit is not serving during this step.

Watch it:

```bash
kubectl -n gerrit logs -f gerrit-0 -c gerrit-init
```

Expect these, in order:

- `Installed Gerrit version:` with `3.11.1-489-g177cc22f91`, and `Provided Gerrit version:` with `3.14.2-867-ge39fb28ce8`
- `Reinitializing site to perform update.`
- `Index accounts not ready.`, and the same for `changes`, `groups`, and `projects`
- `Starting to reindex.` then `Finished reindexing.`

Record how long the reindex took and how many changes the site has. That is the downtime to plan for.

## Section #4 - Verification

```bash
kubectl -n gerrit exec gerrit-0 -c gerrit -- cat /var/gerrit/index/gerrit_index.config
kubectl -n gerrit exec gerrit-0 -c gerrit -- java -jar /var/gerrit/bin/gerrit.war version
kubectl -n gerrit get pvc gerrit-shared-git -o jsonpath='{.metadata.creationTimestamp}{"\n"}'
kubectl -n zookeeper get pvc zookeeper-data -o jsonpath='{.metadata.creationTimestamp}{"\n"}'
```

- `gerrit_index.config` has `accounts_0015`, `changes_0090`, `groups_0012`, and `projects_0010` with `ready = true`.
- Both PVC timestamps match the ones recorded in [Prerequisites](#prerequisites).
- `https://<domain>/gerrit/` opens, and Keycloak login works.
- The plugin list includes `zookeeper-refdb`, `gerrit-oauth-provider`, `download-commands`, `delete-project`, and `gitiles`.
- A repository and a change that existed before the upgrade are still visible, and a search for that change finds it.
- `All-Projects` has a new `refs/meta/config` commit, `Add Post Review Comment permission for all registered users`. A Registered User can still comment on a change.
- The `gerrit` log has `Loaded plugin zookeeper-refdb, version v3.3.0-44-g04b3cb4` and `Shared ref-db engine: Zookeeper`, with no ZooKeeper connection errors.
- A push to a repository and a ref update in `All-Projects` both succeed.
- The Jenkins Gerrit post jobs still reach Gerrit.

## When to stop

Stop and record the log, without changing licence, when `zookeeper-refdb` fails to load. Typical signs in the `gerrit-init` or `gerrit` log are `NoSuchMethodError`, `AbstractMethodError`, or `ClassNotFoundException` from `com.googlesource.gerrit.plugins.validation.dfsrefdb.zookeeper`. The plugin source targets Gerrit 3.12, and the image is a later Gerrit `master` build. The local tests in [Section #1](#section-1---build-upload-and-serve-zookeeper-refdb) did not show these errors. If the plugin fails after the first commit of Section #1, Gerrit is still on 3.11.1: revert that commit and the image provides its own `zookeeper-refdb` again.

Only a failure in step 1 of [Section #3](#section-3---switch-to-the-3142-image) leaves the site at schema 185. Then put the 3.11.1 image pin back and keep the PVCs. Once `gerrit.war init` has run, treat the site as migrated. Do not start a 3.11.1 pod on it. The way back is to restore all three volumes from the backup taken in [Prerequisites](#prerequisites).

## Related files

- `gitops/values.yaml`: operator commit, operator image, `GerritCluster` API version, Gerrit image tag.
- `gitops/apps/gerrit/values.yaml`: `gerrit-oauth-provider` URL and sha1, and the mirrored plugins (`gerrit.plugins.mirrored`: object path and sha1).
- `gitops/apps/gerrit/templates/gerrit.yaml`: the `GerritCluster`.
- `gitops/apps/gerrit/templates/plugin-mirror.yaml` and `plugin-mirror-configmap.yaml`: the plugin mirror.
- `gitops/templates/gerrit-plugins-bucket.yaml`: the private plugin bucket.
- `gitops/templates/gerrit.yaml`: the Gerrit application and the network policies, including those of the mirror.
- `gitops/templates/gerrit-operator.yaml`: the operator Application.
- `terraform/env/main.tf` (`sa17`) and `terraform/env/locals.tf` (`gerrit_plugins`): `gke-gerrit-plugins-sa` and its read access to the bucket.
