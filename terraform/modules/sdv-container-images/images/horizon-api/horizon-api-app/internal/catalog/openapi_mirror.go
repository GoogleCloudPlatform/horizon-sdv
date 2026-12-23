// Copyright (c) 2026 Accenture, All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//         http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package catalog

// openapiMirrorPaths documents /v1/storage-mirror/* (proxied to the storage-mirror module; 404 when it is disabled).
func openapiMirrorPaths() map[string]interface{} {
	nameParam := map[string]interface{}{"name": "name", "in": "path", "required": true, "schema": map[string]interface{}{"type": "string"}}
	jsonBody := func(desc string) map[string]interface{} {
		return map[string]interface{}{
			"required":    desc != "",
			"description": desc,
			"content": map[string]interface{}{"application/json": map[string]interface{}{
				"schema": map[string]interface{}{"type": "object", "additionalProperties": true},
			}},
		}
	}
	// optionsBody adds the per-run options to a body; timeout is the name of its timeout field.
	optionsBody := func(desc, timeout string, required bool) map[string]interface{} {
		b := jsonBody(desc)
		b["required"] = required
		schema := b["content"].(map[string]interface{})["application/json"].(map[string]interface{})["schema"].(map[string]interface{})
		schema["properties"] = map[string]interface{}{
			"gc": map[string]interface{}{"type": "string", "enum": []interface{}{"None", "Auto", "Aggressive"},
				"description": "git gc after this run only. Absent: the module setting. `None` switches gc off whatever the module setting is."},
			timeout: map[string]interface{}{"type": "string", "example": "6h",
				"description": "Maximum fetch time of this run only, greater than zero. Absent: the setting of the mirror, else of the module."},
		}
		return b
	}
	op := func(id, summary, desc string, params []interface{}, body map[string]interface{}) map[string]interface{} {
		o := map[string]interface{}{
			"tags":        []interface{}{"Storage Mirror"},
			"operationId": id,
			"summary":     summary,
			"description": desc,
			"responses": map[string]interface{}{
				"200": map[string]interface{}{"description": "OK"},
				"201": map[string]interface{}{"description": "Created"},
				"202": map[string]interface{}{"description": "Accepted (run requested; see requestId / runId)"},
				"400": map[string]interface{}{"description": "Invalid request"},
				"401": map[string]interface{}{"description": "Unauthorized"},
				"403": forbiddenResponseDoc("viewer", ""),
				"404": map[string]interface{}{"description": "Not found, or the storage-mirror module is not enabled"},
				"409": map[string]interface{}{"description": "Conflict (directory in use, run active, mirrors still exist)"},
				"422": map[string]interface{}{"description": "Validation failed (immutable field, bad kind, gc or timeout)"},
				"502": map[string]interface{}{"description": "storage-mirror module error"},
				"503": map[string]interface{}{"description": "storage-mirror module URL, token or CA not configured"},
			},
		}
		if params != nil {
			o["parameters"] = params
		}
		if body != nil {
			o["requestBody"] = body
		}
		return o
	}
	writeOp := func(id, summary, desc string, params []interface{}, body map[string]interface{}) map[string]interface{} {
		o := op(id, summary, desc, params, body)
		also := " (capability `mirrors.admin`)"
		if id == "destroyMirrorVolume" {
			also += ", or volume destruction is not enabled in Git (the module's `{\"error\"}` body)"
		}
		o["responses"].(map[string]interface{})["403"] = forbiddenResponseDoc("admin", also)
		return o
	}
	q := func(n, d string) map[string]interface{} {
		return map[string]interface{}{"name": n, "in": "query", "schema": map[string]interface{}{"type": "string"}, "description": d}
	}
	byName := []interface{}{nameParam}
	syncsBody := optionsBody("Selection and options of the runs", "syncTimeout", true)
	syncsProps := syncsBody["content"].(map[string]interface{})["application/json"].(map[string]interface{})["schema"].(map[string]interface{})["properties"].(map[string]interface{})
	syncsProps["all"] = map[string]interface{}{"type": "boolean", "description": "Every mirror that is not suspended."}
	syncsProps["mirrors"] = map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "Mirror names; ignored with `all`."}
	syncsProps["kinds"] = map[string]interface{}{"type": "array", "minItems": 1, "items": map[string]interface{}{"type": "string", "enum": []interface{}{"repo", "git"}},
		"description": "Only together with `all`: the kinds to sync. Absent: all kinds."}
	importBody := jsonBody("Selection: either `mirrors` or `all`, not both")
	importBody["content"].(map[string]interface{})["application/json"].(map[string]interface{})["schema"].(map[string]interface{})["properties"] = map[string]interface{}{
		"mirrors": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "Directories of the catalog. An empty list counts as not given."},
		"all":     map[string]interface{}{"type": "boolean", "description": "Every directory of the catalog, also those whose mirror was deleted."},
	}
	return map[string]interface{}{
		"/v1/storage-mirror/mirrors": map[string]interface{}{
			"get": op("listMirrors", "List mirrors", "Managed mirrors (StorageMirror resources) and catalog-only entries of metadata.yaml (`managed: false`).",
				[]interface{}{q("kind", "repo or git"), q("phase", "Pending, Initializing, Syncing, Ready, Error, Deleting")}, nil),
			"post": writeOp("createMirror", "Create a mirror", "Body: `{\"name\",\"kind\":\"repo|git\",\"directory\",\"repo\":{\"manifestUrl\",\"manifestRef\",\"manifestFile\",\"syncJobs\"},\"git\":{\"url\",\"branches\",\"credentialsSecretName\"},\"lfs\":\"inherit|disabled|enabled|auto\",\"schedule\":\"inherit|none|<cron>\",\"syncTimeout\",\"gc\",\"firstRunSyncTimeout\"}`. Starts the create run. `gc` and `firstRunSyncTimeout` apply to that run only; `syncTimeout` is stored in the mirror. 409 while the volume is being destroyed or is destroyed.", nil, optionsBody("Mirror definition", "firstRunSyncTimeout", true)),
		},
		"/v1/storage-mirror/mirrors/{name}": map[string]interface{}{
			"get":    op("getMirror", "Get a mirror", "Spec, status and catalog entry.", byName, nil),
			"patch":  writeOp("updateMirror", "Update mutable fields", "manifestRef, manifestFile, syncJobs, branches, lfs, schedule, suspend, syncTimeout. kind, directory, manifestUrl and url are immutable.", byName, jsonBody("Fields to change")),
			"delete": writeOp("deleteMirror", "Delete a mirror", "Unregisters the mirror and keeps its data. The directory is then listed in `status.unregisteredDirectories` of the config: `mirror.adoptExisting` does not bring it back, an import does. `purge=true&confirm=<name>` deletes the data too; 409 while the volume is being destroyed or is destroyed: delete without purge then. Without purge, 409 while a run deletes the data.", []interface{}{nameParam, q("purge", "true deletes the mirror directory"), q("confirm", "mirror name, required with purge"), q("uid", "`uid` of the mirror from a GET; 409 when a newer mirror has the name")}, nil),
		},
		"/v1/storage-mirror/mirrors/{name}/sync": map[string]interface{}{
			"post": writeOp("syncMirror", "Sync a mirror", "Requests a sync through the storage-mirror-sync WorkflowTemplate (Argo Events). Returns `{mirror, requestId, runId?, detail?}`. A request made while another one is pending or a run is active joins it: `requestId` is then the id of that request or run, `runId` its Workflow name once it exists. The joined run keeps its own options; `detail` then ends with `; not applied: gc, syncTimeout` (the requested options it was not given). Follow `requestId` in the status. 409 while the volume is being destroyed or is destroyed.", byName, optionsBody("Options of this run (optional)", "syncTimeout", false)),
		},
		"/v1/storage-mirror/mirrors/{name}/sync/cancel": map[string]interface{}{
			"post": writeOp("cancelMirrorSync", "Stop the active run", "", byName, nil),
		},
		"/v1/storage-mirror/mirrors/{name}/status": map[string]interface{}{
			"get": op("getMirrorStatus", "Sync status and live progress", "phase, currentRun.progress (projects/refs done, percentages, state), lastRun. To follow a request id: `pendingRequestId` (accepted, no Workflow yet), then `currentRun.requestId`, then `lastRun.requestId`. The condition `Dispatched` tells why a request is still pending (`DispatchFailed`, retried) or got no run (`Folded`, `Suspended`, `InvalidSpec`, `RunNotStarted`, `VolumeDestroyed`).", byName, nil),
		},
		"/v1/storage-mirror/mirrors/{name}/runs": map[string]interface{}{
			"get": op("listMirrorRuns", "Run history", "Run IDs are Workflow names; use /v1/workflows/{workflowName}/log for logs.", byName, nil),
		},
		"/v1/storage-mirror/syncs": map[string]interface{}{
			"post": writeOp("syncMirrors", "Sync several mirrors", "Body `{\"all\":true}` (optionally with `kinds`) or `{\"mirrors\":[...]}`, optionally with `gc` and `syncTimeout` for these runs only (checked before any sync is requested). Returns `{batchId, items:[{name, requestId?}], results:[{mirror, requestId?, runId?, detail?}]}`, both lists with one entry per mirror; a mirror that cannot be synced has a `detail` and no `requestId`. Follow the batch with GET /v1/storage-mirror/syncs/{batchId}. `batchId` is absent when no mirror could record the batch, for example when every name is unknown. 409 while the volume is being destroyed or is destroyed.", nil, syncsBody),
		},
		"/v1/storage-mirror/syncs/{batchId}": map[string]interface{}{
			"get": op("getMirrorBatch", "State of a batch sync", "Returns `{batchId, requestedAt, aggregate:{state, total, running, succeeded, failed, missing}, mirrors:[{name, requestId?, runId?, phase, result?, message?}]}`. `state` is `running` while a mirror waits or runs, then `failed` if at least one failed, else `succeeded`. `phase` is Pending, Running, Succeeded, Failed, Error, Refused (suspended or being deleted) or NotRun (the request ended without a run, or got none within 2 hours; a run that starts later still counts); `result` is `succeeded` or `failed` once the mirror is done. A mirror that joined an earlier request or run has the ids and the result of that one. `missing` counts the mirrors of the batch that are unknown, deleted since or could not record the request; they are part of `failed`. 404: unknown batch, or expired (a mirror keeps its latest 100 batches).",
				[]interface{}{map[string]interface{}{"name": "batchId", "in": "path", "required": true, "schema": map[string]interface{}{"type": "string", "pattern": "^[0-9a-f]{24}$"}}}, nil),
		},
		"/v1/storage-mirror/import": map[string]interface{}{
			"post": writeOp("importMirrors", "Manage catalog-only mirrors", "Creates Retain StorageMirror resources for metadata.yaml entries without one. Body `{\"mirrors\":[\"<directory>\",...]}` or `{\"all\":true}`; both or neither gets 400, and an empty list counts as not given. Returns `{imported:[<mirror name>], skipped:[{directory, name?, reason}], catalogReportedAt}`; `reason` is AlreadyManaged, Deleting (try again), NotInCatalog, NoRepositoryURL or Invalid. 409 `{detail, conflicts:[{crName, directories:[...]}], imported, skipped}` when several directories map to one mirror name: nothing is imported (`imported` is empty), unless the conflict appeared only during the import. Only one directory of a conflict can be managed: import it by name. 409 `{detail}` while the volume is being destroyed or is destroyed.", nil, importBody),
		},
		"/v1/storage-mirror/volume": map[string]interface{}{
			"get":    op("getMirrorVolume", "Volume state", "Filestore instance, capacity, usage and conditions. `requestedCapacityGb` is the capacity set in Git (`capacityGb` is the same value, for older clients); `actualCapacityGb` is the last capacity the instance was confirmed with: null until it was ready once, and the previous value while a resize runs or is refused. `status.phase` is Provisioning, Ready, Destroying or Destroyed. The condition `VolumeDestroying` is present during a destroy, `VolumeDestroyFailed` while its last attempt has failed; their reason is the step. While a destroy is paused, the reason of `VolumeDestroyFailed` is `DestroyNotAllowed`, `DestroyNotConfirmed`, `InstanceInUse` or `OtherInstance`. Conditions hold a fixed message per reason; the cause of an error is in the Kubernetes events of the StorageMirrorConfig.", nil, nil),
			"delete": writeOp("destroyMirrorVolume", "Destroy the volume", "Two-key: needs mirror.volume.allowDestroy=true in Git and `confirm=<instance>`. Deletes every mirror's data. An adopted instance (`mirror.volume.existingInstance`) is deleted in Google Cloud too. Refused before anything is changed: 403, 400 and 409 `{detail, reason, runs?}` with `reason` `RunsActive` (`runs:[{mirror?, runId?, requestId?}]`; only this one is overridden by `force=true`, which stops these runs), `InstanceInUse` (PersistentVolumes that do not belong to the module use the instance, by its name or IP address) or `OtherInstance`. 202 `{instance, status:\"destroying\", step, remaining:[...]}`: the module goes on by itself; follow the conditions `VolumeDestroying` and `VolumeDestroyFailed` of the volume state, whose reason is the step (`StoppingRuns`, `DeletingClaims`, `DeletingVolumes`, `ReleasingMirrors`, `SettingDeletionPolicy`, `DeletingInstance`). 202 or 200 `{instance, status:\"destroyed\"}` when nothing is left. A failed step gets 502 here (500 with `step` from the module itself); it is tried again every 30 seconds. Calling DELETE again tries at once, from the first unfinished step, and needs no `force`. A destroy that is paused gets `{detail, step, reason}` and deletes nothing more: 403 `DestroyNotAllowed` (`allowDestroy` was taken back), 409 `InstanceInUse` or `OtherInstance` (checked again before the instance is deleted). It goes on by itself when the cause is gone. `DestroyNotConfirmed` in the conditions: the destroy was not confirmed for the instance configured now; DELETE checks everything again, as for a new destroy, and confirms it.", []interface{}{q("confirm", "Filestore instance name"), q("force", "true also when runs are active or requested: they are stopped")}, nil),
		},
		"/v1/storage-mirror/volume/recreate": map[string]interface{}{
			"post": writeOp("recreateMirrorVolume", "Recreate a destroyed volume", "Creates a new, empty volume after a destroy. 409 while the volume is not destroyed (also when a recreate already runs), while the destroy is in progress, while runs of the old volume are still being stopped, or while mirrors exist.", []interface{}{q("confirm", "Filestore instance name")}, nil),
		},
		"/v1/storage-mirror/config": map[string]interface{}{
			"get": op("getMirrorConfig", "Effective StorageMirrorConfig", "Read-only; Git is the only writer. Conditions hold a fixed message per reason, as in the volume state; the address and the reserved IP range of the volume are left out.", nil, nil),
		},
	}
}
