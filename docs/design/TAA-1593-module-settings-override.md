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

# TAA-1593 Storage Mirror settings in Module Manager: design note

Status: proposal, 22 December 2026, waiting for architect approval. Code references use `5fcbfa4`. Scope: the
`storage-mirror` module only; a generic settings framework for all modules is a separate task. See also the
[design](TAA-1593-storage-mirror-design.md) and the [as-built LLD](TAA-1593-storage-mirror-LLD-as-built.md).

Paths: `MM` = `terraform/modules/sdv-container-images/images/module-manager/module-manager-app`, `CTL` =
`terraform/modules/sdv-container-images/images/storage-mirror-module/storage-mirror-module-app`, `CH` =
`gitops/modules/storage-mirror-module`.

## 1. Today

Module Manager creates `mod-storage-mirror` with inline Helm values that hold only `moduleName`, `config`
(MODULE_CONFIG), `overviewNamespace` and `repo` (`BuildHelmValuesYAML`, `MM/internal/api/argo_app.go:47`). All
`mirror.*` values come from `CH/values.yaml`, so changing one needs a Git change. Inline values win over the chart's
`values.yaml`, so a top-level `mirror` block in them is enough to override it. It cannot go under `config`:
`mergeModuleConfigIntoHelmValuesYAML` (`MM/internal/controller/application_helm_config.go:62`) replaces that block.

## 2. Storage

| Option | Assessment |
|---|---|
| **ConfigMap `module-settings-storage-mirror`** in the Module Manager namespace (recommended) | Has its own `resourceVersion`, so no other write can undo a save. Module Manager already has the RBAC (`module-manager-soft-features` in `gitops/apps/module-manager/templates/rbac.yaml`). It is not in Git, so Argo CD does not manage it. No API-server schema: Module Manager validates. |
| Field in `ModuleCatalog` | Rendered from Git (`templates/module-catalog.yaml` of the same chart), so the next sync can overwrite it. Rejected. |
| Field in `ModuleManagerState` | Every writer saves the whole status (`StateStoreCR.Update`, `MM/internal/controller/statestore_cr.go:103`) without a shared lock. A disable keeps the state it read before a long drain and writes it back (`PerformModuleDisable`, `module_disable.go:69` and `:156`), which would undo a save. Rejected. |

The ConfigMap holds one JSON document with only the keys an admin has set. Module Manager reads it through the API
reader, not the informer cache, so it never sees an old copy.

## 3. API and keys

`GET` and `PUT /modules/storage-mirror/settings`. `GET` returns `version` (the `resourceVersion`), `settings` (stored),
`effective` (from the live `StorageMirrorConfig/default`; absent while the module is disabled), `applied` (the
Application carries the stored values) and `reserved` (stored but not merged; empty now that every key has a chart
path). In a `PUT`, an omitted key stays as it is and `null` removes the override, so an older client cannot clear a key
it does not know.

| API key | Chart path (all exist in `CH/values.yaml`) | Type and allowed values | Error |
|---|---|---|---|
| `volume.capacityGb` | `mirror.volume.capacityGb` | integer 1024..102400; multiple of 256 up to 9984, of 2560 from 10240 (`ValidateCapacity`, `CTL/internal/volume/volume.go`); not below the floor in section 5 | 422; 503 if the floor cannot be read |
| `volume.tier` | `mirror.volume.tier` | `ZONAL` only, see section 8 | 422 |
| `volume.allowDestroy` | `mirror.volume.allowDestroy` | boolean | 400 |
| `defaults.repo.manifestUrl` | `mirror.defaults.repo.manifestUrl` | `https://` URL (CRD pattern) without user name or password | 422 |
| `defaults.repo.manifestRef` | `mirror.defaults.repo.manifestRef` | non-empty string, no spaces, no leading `-` | 422 |
| `schedules` | `mirror.schedules` | list of `{name, cron, timeZone, selector}`; unique names, 5-field cron that fires, valid time zone (as `ValidateSchedule`, `CTL/internal/controller/scheduler.go`); replaces the whole chart list, `[]` = none | 422 |
| `retention.gc` | `mirror.retention.gc` | `None`, `Auto`, `Aggressive` (CRD enum) | 422 |
| `adoptExisting` | `mirror.adoptExisting` | boolean | 400 |
| `scheduleAll.{enabled, cron, kinds, gc, syncTimeout}` | `mirror.scheduleAll.{enabled, cron, kinds, gc, syncTimeout}` | boolean; five-field UTC cron without `H` that fires, required when enabled; non-empty list of `repo`, `git`; `None`, `Auto`, `Aggressive` or empty; duration greater than zero or empty (as `ValidateScheduleAll`, `CTL/internal/controller/scheduler.go`) | 422 |

Unknown keys, wrong JSON types and invalid JSON give 400. Errors name the field:
`{"error": "...", "fields": {"volume.capacityGb": "..."}}`. In a sub-environment `PUT` gives 409, because the chart
renders nothing there (`mainEnv` in `CH/templates/_helpers.tpl`).

Checked with `helm template`: each override reaches `StorageMirrorConfig` (`tier` was only set to its current value),
`defaults` and `retention` also reach the workflow child Application.

## 4. Merge

**Order:** chart `values.yaml` (Git), then the stored settings. A stored key always wins over Git, up or down; keys not
stored follow Git. Module Manager owns the whole `mirror` block in the Application and replaces it on each merge.

**When:**

1. **Enable:** before the Application is created, so the first sync has the right capacity. Enable also patches an
   existing Application, which `createApplicationIdempotent` (`argo_app.go:105`) leaves unchanged.
2. **PUT while the module is enabled:** validate, save the ConfigMap, patch the Application with a retry on conflict.
   Argo CD then syncs. If the patch fails, the answer is 500 "saved but not applied" and `applied` is `false`.
3. **Module Manager start:** one pass repairs a save that was not applied, next to the existing startup syncs.
4. **Target-revision change:** `PatchApplicationTargetRevision` (`argo_app.go:172`) rebuilds the values from scratch and
   would drop the overrides. It must keep the current `mirror` block. The other patches keep unknown top-level keys.

## 5. Capacity: grow only

The floor is the highest of: `StorageMirrorConfig.spec.volume.capacityGb`, `FilestoreInstance/storage-mirror`
`spec.fileShares[0].capacityGb` (both in `{prefix}horizon`) and, while the Application exists, the stored value, which
Argo CD may still be applying. Module Manager can already read both objects (`module-manager-kcc-drain` ClusterRole).

- **Module disabled:** `StorageMirrorConfig` is gone, but the `FilestoreInstance` stays, because it has no owner
  reference and is not a chart resource (LLD section 15.4). The check still works.
- **Neither object exists:** there is no volume, so only the range and step rules apply.
- **Read fails for another reason:** a `PUT` that changes the capacity gets 503. Other keys can still be saved.
- **Removing the override** is refused (422) once a volume exists: Module Manager cannot see the Git value, which may
  be lower.
- **Behind this check** the CRD refuses a decrease (`self >= oldSelf`) and the controller never shrinks the instance
  (`ensureInstance`, `CTL/internal/controller/config_controller.go:189`). A refused decrease fails the Argo CD sync
  and so holds back the other settings too, which is why the `PUT` must catch it first.
- **Not covered:** an instance adopted with `existingInstance`, until the controller has created its `FilestoreInstance`.

## 6. Conflicts, concurrency and disable

- **Git changes a stored key:** no effect until the override is removed; `GET` shows `settings` and `effective`.
- **Someone edits `StorageMirrorConfig` directly:** Argo CD does not revert it at once (`selfHeal: false`,
  `BuildArgoCDApplication`), only at the next sync. A capacity raised this way counts in the floor.
- **Someone edits the Application in Argo CD:** the next merge replaces an edited `mirror` block. Helm `parameters`
  added there win over the settings; `effective` shows the difference.
- **Two admins save at once:** `PUT` must send the `version` it read. The second save gets 409 and must reload. The
  first save creates the ConfigMap, so there too the second one gets 409.
- **Save during enable or disable:** both hold `ModuleOpsMutex` (`enableModule`, `disableModule` in
  `MM/internal/api/handler.go`), sometimes for minutes. `PUT` tries the lock for 5 seconds, then gives 409 "a module
  operation is running". One mutex is enough: the Deployment has one replica with strategy `Recreate`.
- **Save during a target-revision change:** that handler does not take the mutex. Both update the Application with its
  `resourceVersion`, so the later one gets a conflict instead of overwriting.
- **Disable and re-enable:** disable keeps the ConfigMap; a `PUT` while disabled only stores; enable applies the values.
  A platform teardown removes them with the namespace, like `ModuleManagerState`.

## 7. Access and upgrade

Both calls need role `admin`, through a new entry in `MM/internal/api/access.go` (`accessRead`, used by the other `GET`
calls, is viewer). `PUT` is audited as `modules.updateSettings`. The portal shows the action with `platform.modules`.
With `roleChecks` off, every signed-in user can call both, as for the other Module Manager calls.

**Upgrade:** a new Module Manager image; no CRD, RBAC or Terraform change. Until the first save there is no `mirror`
block, so nothing re-syncs. The chart default of `retention.gc` is `None`; environments without a stored `retention.gc`
follow it. After a downgrade the ConfigMap is ignored, and the next target-revision change drops the overrides.

## 8. Differences between the task brief and the code

- `defaults.schedules`: the chart has `mirror.schedules`, not a key under `mirror.defaults`. The API key is therefore
  `schedules`.
- `volume.tier`: neither the CRD nor the chart lists allowed values. The code supports only `ZONAL`: the capacity steps
  are zonal and the location is a zone. For an existing instance `ensureInstance` ignores a tier change. More tiers need
  controller work first.
- `volume.allowDestroy`: the code and documents call it the Git half of a two-key destroy (`destroyVolume`,
  `CTL/internal/api/volume.go`). With this API, one admin can turn both keys. B6 must update the text that says Git is
  the only writer.

## 9. Decisions for the architect

1. Store the settings in the ConfigMap `module-settings-storage-mirror`? **Recommended: yes.**
2. Does a stored setting always win over Git until an admin removes it? **Recommended: yes.**
3. May an admin set `allowDestroy` here, so that the destroy no longer needs a Git change? **Recommended: yes**, because
   the destroy still needs the typed instance name, and both steps are audited. If no, the key becomes read-only here.
4. Accept only `ZONAL` for `volume.tier` for now? **Recommended: yes.**
5. Refuse a capacity change (503) when the live capacity cannot be read? **Recommended: yes.**
6. Keep the settings when the module is disabled and apply them again on enable? **Recommended: yes.**
7. Use the API key `schedules` instead of `defaults.schedules`? **Recommended: yes.**
