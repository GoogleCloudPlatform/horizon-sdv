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

This procedure was run end to end. The expected log lines below are the ones recorded there. [Results](#results) lists the timings and what was found.

## Table of Contents

- [What the target image is](#what-the-target-image-is)
- [What the refdb does in Horizon](#what-the-refdb-does-in-horizon)
- [Pins](#pins)
- [Prerequisites](#prerequisites)
- [Section #1 - Build and serve zookeeper-refdb](#section-1---build-and-serve-zookeeper-refdb)
- [Section #2 - Step the operator API version](#section-2---step-the-operator-api-version)
- [Section #3 - Switch to the 3.14.2 image](#section-3---switch-to-the-3142-image)
- [Section #4 - Verification](#section-4---verification)
- [After the upgrade](#after-the-upgrade)
- [Results](#results)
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

So `zookeeper-refdb` loads and connects to ZooKeeper, but Gerrit does not check or record ref updates in it, before or after this migration. There is no refdb data to migrate. The ZooKeeper volume stays as it is.

To confirm this, count the znodes. Without refdb data, ZooKeeper holds only its own nodes and the operator's root node: 5 before and after the migration.

```bash
kubectl -n zookeeper exec zookeeper-0 -- sh -c 'echo mntr | nc -w 2 localhost 2181 | grep znode_count'
```

Do not run `zkCli.sh` inside the pod. It starts a second JVM, which pushes the pod over its memory limit, and the container is killed.

If the count is much higher, the site was run in a different layout at some point. Keep the backup of the ZooKeeper volume and record the count before you continue.

## Pins

| Piece | From | To |
| --- | --- | --- |
| Gerrit image | `v0.1-764-g2f33a537b8-3.11.1-489-g177cc22f91` | `v0.1-838-gfcfe8f33e2-3.14.2-867-ge39fb28ce8` |
| Operator | commit `7c0185d9f1c72fafde047bcb70d6943671fe7f06`, image `v0.1-767-g7c0185d9` | commit `fcfe8f33e280b3896e18de98daa3da6d0aa730c1`, image `v0.1-838-gfcfe8f33` |
| `GerritCluster` API | `gerritoperator.google.com/v1beta15` | `gerritoperator.google.com/v1beta18` |
| `gerrit-oauth-provider` | v3.5.1 | v3.13.4, sha1 `20e0f7157909f97529aa2324a0f8c19137f2c236` |
| `zookeeper-refdb` | inside the 3.11.1 image | `v3.3.0-44-g04b3cb4`, Apache 2.0 JAR built from `stable-3.12` commit `04b3cb44776593a54a504da59e6e5c63592a2b81`, sha1 `eea1b3fc362cc8cdeddc006601ec868d0d48be22`, served by `gerrit-plugin-mirror` |
| Bitnami ZooKeeper chart | `zookeeper/13.8.7` | unchanged |

The operator and the Gerrit image for the final step come from the same k8s-gerrit commit. `gerrit-oauth-provider` stays, at v3.13.4: the newest release that still ships one `gerrit-oauth-provider.jar` and the existing `[plugin "gerrit-oauth-provider-keycloak-oauth"]` section. Unlike v3.5.1, it no longer adds `/auth` to `root-url`, so `root-url` is now `https://<domain>/auth`, the path Horizon's Keycloak is served on.

## Prerequisites

- Argo CD shows `gerrit-operator` and `gerrit` as `Synced` and `Healthy` on the 3.11.1 pins.
- You can change `gitops/values.yaml` on the branch the root app tracks. The Gerrit application follows the root app's branch.
- Terraform has been applied with this change, so Artifact Registry contains `gerrit-plugin-mirror` and the Gerrit application values point at it.
- `kubectl` 1.24 or newer, for `--subresource=status`.
- A backup of these volumes, taken while Gerrit is stopped or idle. This is the only way back after [Section #3](#section-3---switch-to-the-3142-image):
  - PersistentVolumeClaim `gerrit-shared-git` in namespace `gerrit`: repositories, on Filestore
  - the Gerrit site PersistentVolumeClaim of `gerrit-0` in namespace `gerrit`: `etc`, `index`, and caches
  - PersistentVolumeClaim `data-zookeeper-0` in namespace `zookeeper`: the global refdb

ZooKeeper's data is on `data-zookeeper-0`, not on `zookeeper-data`. `gitops/templates/zookeeper.yaml` sets `existingClaim` under `primary.persistence`, which the Bitnami ZooKeeper chart does not read, so the chart creates its own claim. The `zookeeper-data` claim from `gitops/templates/zookeeper-init.yaml` is not mounted. Check which claim the pod uses before you back it up:

```bash
kubectl -n zookeeper get pod zookeeper-0 -o jsonpath='{.spec.volumes[?(@.name=="data")].persistentVolumeClaim.claimName}{"\n"}'
```

Do not delete these PVCs or the Secret `gerrit-secure-config`. Deleting the Gerrit applications in Argo CD does not by itself delete them.

Record the starting state:

```bash
kubectl -n gerrit get pvc
kubectl -n zookeeper get pvc data-zookeeper-0 -o jsonpath='{.metadata.creationTimestamp}{"\n"}'
kubectl -n gerrit get pvc gerrit-shared-git -o jsonpath='{.metadata.creationTimestamp}{"\n"}'
kubectl -n gerrit exec gerrit-0 -c gerrit -- cat /var/gerrit/index/gerrit_index.config
kubectl get crd -o name | grep gerritoperator.google.com | while read -r crd; do
  echo "$crd $(kubectl get "$crd" -o jsonpath='{.status.storedVersions}')"
done
```

`gerrit_index.config` should show `accounts_0014`, `changes_0086`, `groups_0011`, and `projects_0009` with `ready = true`.

Every `storedVersions` value must be `["v1beta15"]` before [Section #2](#section-2---step-the-operator-api-version). If one still lists `v1beta14`, run the rewrite in step 2.3 with `v1beta15` first.

## Section #1 - Build and serve zookeeper-refdb

`gerrit-init` downloads plugins with a plain HTTP GET and cannot authenticate. The k8s-gerrit image does not ship `zookeeper-refdb`. Horizon builds that JAR into the `gerrit-plugin-mirror` image and serves it inside the cluster:

- Terraform (`module.sdv_container_images`) builds `gerrit-plugin-mirror` from `terraform/modules/sdv-container-images/images/gerrit/gerrit-plugin-mirror` and pushes it to Artifact Registry. The Dockerfile checks out the three commits below, runs `bazelisk build plugins/zookeeper-refdb`, repacks the JAR, and fails unless the sha1 is the one in `gerrit.plugins.mirrored`.
- The `gerrit-plugin-mirror` Deployment in namespace `gerrit` runs that image. nginx serves the JAR read-only on port 8080, to Gerrit pods only. There is no init container, no bucket, and no Workload Identity on the mirror.
- The `GerritCluster` gets `http://gerrit-plugin-mirror.gerrit.svc.cluster.local:8080/<object>` and the same sha1. `gerrit-init` checks the sha1 again.

The Apache 2.0 repository at `https://gerrit.googlesource.com/plugins/zookeeper-refdb` has no `stable-3.13` or `stable-3.14` branch. `stable-3.12` is the newest Apache branch. The plugin builds inside a Gerrit source tree and compiles against `global-refdb`. Both are Apache 2.0 on `stable-3.12`.

The image build runs in `eclipse-temurin:21-jdk`, pinned by digest, with Bazelisk v1.25.0, pinned by sha256. A first build takes about 4 minutes. Gerrit's plugin rule sets every entry of the JAR to the build time, so the image build then repacks the JAR with the same content, a fixed time, and a fixed entry order. The build stops unless the sha1 is the one in `gerrit.plugins.mirrored`. The runtime stage is `nginx` at `tools.nginx.tag` from `versions.yaml`, and the JAR is copied to `/srv/plugins/<object>`. That object path is also the URL path. The two must match.

The build gave:


| Item | Value |
| --- | --- |
| Gerrit tree | `stable-3.12` at `c1761b65b6665460487eee7378c21bd3d325d68a` |
| `zookeeper-refdb` | `04b3cb44776593a54a504da59e6e5c63592a2b81` |
| `global-refdb` | `stable-3.12` at `dfca5ff2654b5fbcba7e670a91f6580049442765` |
| `Implementation-Version` | `v3.3.0-44-g04b3cb4` |
| `Gerrit-ApiVersion` | `3.12.13-SNAPSHOT` |
| sha1 | `eea1b3fc362cc8cdeddc006601ec868d0d48be22` |

A rebuild gives the same sha1. This was checked on 3 Dec 2026 with a clean build: new clones and an empty Bazel cache. Its entries were byte-identical to the 30 Nov 2026 build, and only the entry times differed. Repacking either JAR, or one with its entries shuffled, gives `eea1b3fc362cc8cdeddc006601ec868d0d48be22`. Both builds ran on the same machine.

Without the repack, every build has a new sha1. The 30 Nov 2026 JAR tested on SBX had sha1 `5fb96830f613cea85e68cd688db0fd9237706527`. It has the same content as the repacked JAR, and the repacked JAR also loaded in the target image and connected to ZooKeeper.

That JAR was tested locally in the target image `k8sgerrit/gerrit:v0.1-838-gfcfe8f33e2-3.14.2-867-ge39fb28ce8`, against a ZooKeeper 3.9 container, with the configuration the operator writes. It loaded, logged `Shared ref-db engine: Zookeeper`, and connected. With the high-availability `ValidationModule` from the same k8s-gerrit build added, creating an account wrote the `All-Users` refs and their locks to ZooKeeper without errors. That second check covers the code path Horizon does not use today. The same two checks passed in the current image, `k8sgerrit/gerrit:v0.1-764-g2f33a537b8-3.11.1-489-g177cc22f91`, so the plugin can be switched before the Gerrit upgrade.

A new plugin version is a new object path and sha1 in `gerrit.plugins.mirrored`, the same path, commits, and sha1 in the Dockerfile, and a new `images.gerrit-plugin-mirror` in `versions.yaml`. One apply builds the image, pushes it, and rolls the mirror.

An environment that already has the bucket `<project>-gerrit-plugins` can leave it. The Config Connector resource used `deletion-policy: abandon`, so removing the manifest does not delete the bucket. Delete the bucket manually once nothing references it.

The first commit switches to the mirrored plugin while Gerrit stays on 3.11.1. Push this change with the Gerrit pins in `config.chartVersions.gerrit` of `gitops/values.yaml` set back to the values Horizon runs today:

| Key | Value |
| --- | --- |
| `operator.targetRevision` | `7c0185d9f1c72fafde047bcb70d6943671fe7f06` |
| `operator.imageTag` | `v0.1-767-g7c0185d9` |
| `apiVersion` | `gerritoperator.google.com/v1beta15` |
| `imageTag` | `v0.1-764-g2f33a537b8-3.11.1-489-g177cc22f91` |

Terraform apply builds and pushes `gerrit-plugin-mirror`. Argo CD then syncs the Gerrit application: the mirror at wave 3, the `GerritCluster` at wave 4 once the mirror is Ready. `gerrit-0` restarts, downloads the plugin from the mirror, and logs `Plugins were installed or updated. Initializing.` in `gerrit-init`.

```bash
kubectl -n gerrit get pods
kubectl -n gerrit port-forward deploy/gerrit-plugin-mirror 8080:8080
curl -fsS http://localhost:8080/healthz
curl -fsS http://localhost:8080/zookeeper-refdb/v3.3.0-44-g04b3cb4/zookeeper-refdb.jar | sha1sum
kubectl -n gerrit logs gerrit-0 -c gerrit | grep -E "zookeeper-refdb|Shared ref-db engine"
```

`/healthz` returns `ok`. The JAR sha1 is `eea1b3fc362cc8cdeddc006601ec868d0d48be22`. Gerrit logs `Loaded plugin zookeeper-refdb, version v3.3.0-44-g04b3cb4`.

If the mirror stays in `ImagePullBackOff`, the image was not pushed. Run the deployment apply again. A 404 from the mirror means the object path in the image does not match `gerrit.plugins.mirrored`. A sha1 error in `gerrit-init` means the JAR in the image is not the one in `values.yaml`.

## Section #2 - Step the operator API version

`./deploy.sh -a` and `./container-deploy.sh -a` run this walk when the cluster already exists. They call `tools/scripts/gerrit/migrate-gerrit-operator-api.sh` before Terraform. The pins in `gitops/values.yaml` stay on `v1beta18` and the 3.14.2 image. The script pauses auto-sync of `gerrit-operator` and every `gerrit` application, installs each operator below, rewrites every object, and clears the old stored version. It then marks indexes not ready and turns auto-sync back on, so Argo CD applies this chart. A new cluster has no Gerrit custom resource definitions, so the script returns immediately and the operator is installed at `v1beta18`. The same apply also repairs a cluster whose operator sync is already failing because `status.storedVersions` is still an older beta.

An interrupted apply can be run again. The script retries `kubectl` calls that fail, for example on a Connect Gateway `connection reset by peer`. If an earlier run stopped after the definitions of a step were applied but before the operator deployment followed, the next run applies that operator step again before it continues. A missing Deployment, or a Deployment read that still fails after the retries, is installed again the same way. When the running operator is already newer than that step, or its image is not a `v0.1-<n>-g<sha>` tag, the Deployment is left as it is and empty definitions are still removed. Definitions that a newer operator chart no longer ships, such as `incomingreplicationtasks.gerritoperator.google.com` from `v0.1-832-g9cb5278d`, are deleted when they hold no objects. If one still holds objects, the script stops and names it. Each Gerrit application whose auto-sync is off, including one paused by an earlier version of this script, is marked `horizon-sdv/gerrit-migration-paused=true`. The run that finishes turns auto-sync back on.

The operator records the API version of an owner when it creates an object, for example `gerritoperator.google.com/v1beta15` on the Gerrit StatefulSet, and does not update it later. Once that version is no longer served, Kubernetes cannot resolve the owner and does not delete the object when its owner is deleted, so removing a `GerritCluster` leaves `gerrit-0` running and the `gerrit-shared-git` claim in use. Every apply on a cluster with Gerrit definitions, including one already at `v1beta18`, points these owner references at `v1beta18`.

The steps below are that walk, for a cluster you are repairing by hand.

The operator custom resource definitions use no conversion webhook. Each operator serves two API versions. The newer one is stored. Kubernetes rejects a definition update that drops a version still listed in `status.storedVersions`, so every object must be rewritten and the old version cleared before the next step.

Keep `config.chartVersions.gerrit.imageTag` on `v0.1-764-g2f33a537b8-3.11.1-489-g177cc22f91` for both steps.

| Step | `operator.targetRevision` | `operator.imageTag` | `apiVersion` |
| --- | --- | --- | --- |
| A | `c554aa3c427043d223a3e5078af4fdea3db296fc` | `v0.1-811-gc554aa3c` | `gerritoperator.google.com/v1beta16` |
| B | `9cb5278d6bece05af9aae4f5f8717b1f096a4d6f` | `v0.1-832-g9cb5278d` | `gerritoperator.google.com/v1beta17` |

For each step:

1. Set the three values in `config.chartVersions.gerrit` in `gitops/values.yaml` and push. Argo CD syncs `gerrit-operator` at wave 2, then `gerrit` at wave 4.
2. Wait until the operator and `gerrit-0` are Ready again and the `gerrit-init` log still shows `3.11.1`. The old `gerrit-init` now runs under a newer operator. Stop if it fails. Do not move to the next step.

   The operator generates a 4096-bit RSA key for its webhook keystore at every start, and creates its Service and validation webhooks only after that. On a busy node the key can take longer than the liveness probe allows, so the operator may restart several times before it is Ready. Until then, writes to Gerrit objects fail with `service "gerrit-operator" not found`.

   ```bash
   kubectl -n gerrit-operator rollout status deploy/gerrit-operator --timeout=30m
   kubectl -n gerrit get gerritcluster gerrit -o jsonpath='{.apiVersion}{"\n"}'
   kubectl -n gerrit logs gerrit-0 -c gerrit-init --tail=50
   ```

3. Rewrite every object in the group at the new storage version, then clear the old version. Set `NEW` to `v1beta16` for step A and `v1beta17` for step B. Each object is rewritten by setting an annotation to `NEW`. Do not use `kubectl replace`: it copies the live object, including `resourceVersion`, into the `kubectl.kubernetes.io/last-applied-configuration` annotation, and the next Argo CD sync of the `GerritCluster` then fails with `metadata.resourceVersion: Invalid value: 0`. The old version is cleared from a definition only after its objects were rewritten; if a rewrite fails, the loop stops and can be run again.

   ```bash
   NEW=v1beta16
   for crd in $(kubectl get crd -o name | grep gerritoperator.google.com); do
     plural=${crd#*/}
     for obj in $(kubectl get "$plural" -A -o jsonpath='{range .items[*]}{.metadata.namespace}/{.metadata.name}{" "}{end}'); do
       kubectl -n "${obj%/*}" patch "$plural" "${obj#*/}" --type=merge \
         -p "{\"metadata\":{\"annotations\":{\"horizon-sdv/storage-version\":\"$NEW\"}}}" \
         || { echo "rewrite of $plural $obj failed"; break 2; }
     done
     kubectl patch "$crd" --subresource=status --type=merge \
       -p "{\"status\":{\"storedVersions\":[\"$NEW\"]}}"
   done
   ```

   If an object was already rewritten with `kubectl replace` and Argo CD reports `metadata.resourceVersion: Invalid value: 0`, remove the annotation. The next sync succeeds:

   ```bash
   kubectl -n gerrit annotate gerritcluster gerrit kubectl.kubernetes.io/last-applied-configuration-
   ```

4. Confirm that every definition now lists only `NEW`, using the loop from [Prerequisites](#prerequisites).

If Argo CD reports the operator definitions as invalid, with a stored version that must appear in `spec.versions`, step 3 of the previous step was not done.

## Section #3 - Switch to the 3.14.2 image

Apply marks every index not ready while `gerrit-0` is still on 3.11.1, after the operator storage version is `v1beta18` and before it turns auto-sync back on. Auto-sync then applies the 3.14.2 image. The commands below are that mark, for a cluster you are repairing by hand. `gerrit-init` rebuilds only indexes that are not ready. It reads this file on the site volume:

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
- `Migrating data to schema 186`
- `Index accounts not ready.`, and the same for `changes`, `groups`, and `projects`
- `Starting to reindex.` then `Finished reindexing.`

Record how long the reindex took and how many changes the site has. That is the downtime to plan for.

## Section #4 - Verification

```bash
kubectl -n gerrit exec gerrit-0 -c gerrit -- cat /var/gerrit/index/gerrit_index.config
kubectl -n gerrit exec gerrit-0 -c gerrit -- java -jar /var/gerrit/bin/gerrit.war version
kubectl -n gerrit get pvc gerrit-shared-git -o jsonpath='{.metadata.creationTimestamp}{"\n"}'
kubectl -n zookeeper get pvc data-zookeeper-0 -o jsonpath='{.metadata.creationTimestamp}{"\n"}'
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

## After the upgrade

Tell users about these two changes:

- **Reload the web UI.** A browser that still has the 3.11.1 UI open, or cached, shows `Error 404: robot comments unsupported` on a change page. Gerrit 3.14 removed robot comments, and the old UI still requests them. The page footer then shows `3.11.1`. Reload the page without the cache (Ctrl+Shift+R). If the footer still shows `3.11.1`, clear the site data for `https://<domain>/gerrit/` in the browser.
- **HTTP passwords become authentication tokens.** Gerrit 3.14 replaces HTTP passwords with authentication tokens. An existing HTTP password keeps working for Git over HTTPS and is shown as a legacy HTTP password under Settings, HTTP Credentials. It is removed when the user creates the first authentication token. From then on, the token is the Git password.

`gerrit-post` still sets the `gerrit-admin` HTTP password with `gerrit set-account --http-password`. That works on 3.14.2 and is stored as a legacy HTTP password. Do not create an authentication token for `gerrit-admin`: it removes that password, and Jenkins and the Gerrit MCP server can no longer authenticate.

## Results


| Item | Result |
| --- | --- |
| Section #1, mirrored `zookeeper-refdb` on 3.11.1 | Gerrit 3.11.1 logged `Loaded plugin zookeeper-refdb, version v3.3.0-44-g04b3cb4` and `Shared ref-db engine: Zookeeper`. A pod in another namespace could not reach the mirror. The same JAR is now built into the `gerrit-plugin-mirror` image; `gerrit-init` still checks the sha1. |
| Section #2, steps A and B | Both passed. On a busy node the operator restarted several times while generating its keystore, before it was Ready. |
| Section #3, `gerrit-init` | About 22 seconds in total, of which the offline reindex took about 9 seconds. Gerrit was unavailable for 1 to 2 minutes, including the pod restart. The reindex time grows with the number of changes. |
| Section #4 | Indexes `accounts_0015`, `changes_0090`, `groups_0012`, and `projects_0010`, all ready. Keycloak login, a change created on 3.11.1, a search, a comment, and a new patch set pushed over HTTPS all worked. All six plugins loaded. `gerrit-post` ran again on 3.14.2 and completed. |
| ZooKeeper | `znode_count` was 5 before and after. The operator still adds only `LibModule`, so no refs were recorded. |


## When to stop

Stop and record the log, without changing licence, when `zookeeper-refdb` fails to load. Typical signs in the `gerrit-init` or `gerrit` log are `NoSuchMethodError`, `AbstractMethodError`, or `ClassNotFoundException` from `com.googlesource.gerrit.plugins.validation.dfsrefdb.zookeeper`. The plugin source targets Gerrit 3.12, and the image is a later Gerrit `master` build. The local tests in [Section #1](#section-1---build-and-serve-zookeeper-refdb) did not show these errors. If the plugin fails after the first commit of Section #1, Gerrit is still on 3.11.1: revert that commit and the image provides its own `zookeeper-refdb` again.

Only a failure in step 1 of [Section #3](#section-3---switch-to-the-3142-image) leaves the site at schema 185. Then put the 3.11.1 image pin back and keep the PVCs. Once `gerrit.war init` has run, treat the site as migrated. Do not start a 3.11.1 pod on it. The way back is to restore all three volumes from the backup taken in [Prerequisites](#prerequisites).

## Related files

- `gitops/values.yaml`: operator commit, operator image, `GerritCluster` API version, Gerrit image tag.
- `gitops/apps/gerrit/values.yaml`: `gerrit-oauth-provider` URL and sha1, and the mirrored plugins (`gerrit.plugins.mirrored`: object path and sha1).
- `gitops/apps/gerrit/templates/gerrit.yaml`: the `GerritCluster`.
- `gitops/apps/gerrit/templates/plugin-mirror.yaml` and `plugin-mirror-configmap.yaml`: the plugin mirror.
- `terraform/modules/sdv-container-images/images/gerrit/gerrit-plugin-mirror`: the image that builds and serves the JAR.
- `versions.yaml` (`images.gerrit-plugin-mirror`) and `terraform/modules/base`: image version and the nginx build-arg.
- `gitops/templates/gerrit.yaml`: the Gerrit application and the network policies, including those of the mirror.
- `gitops/templates/gerrit-operator.yaml`: the operator Application.
- `tools/scripts/gerrit/migrate-gerrit-operator-api.sh`: the walk `./deploy.sh -a` runs on an existing cluster.
