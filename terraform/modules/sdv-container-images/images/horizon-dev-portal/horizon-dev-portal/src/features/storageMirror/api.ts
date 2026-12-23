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
//
import { apiHorizon } from '../../utils/api';
import { forbiddenMessage, parseForbidden } from '../../utils/forbidden';

// Client for /v1/storage-mirror/* of Horizon API. The types hold the fields the portal reads; the full shapes are
// MirrorView (storage-mirror-module-app internal/api/mirrors.go) and api/v1alpha1/types.go. Go leaves out empty
// values, so a missing number or boolean means 0 or false. Phases and kinds are plain strings: a newer module can
// send values this portal does not know.

const BASE_PATH = '/v1/storage-mirror';

/** Longer than the 30 s limit of the Horizon API proxy. Without a limit a hanging request would stop the polling. */
const REQUEST_TIMEOUT_MS = 45_000;

/** What the agent of a run has reported last. */
export interface MirrorProgress {
  /** init, fetch, prune-refs, lfs, gc or delete. */
  phase?: string;
  /** running, retrying, succeeded, failed or cancelled. */
  state?: string;
  attempt?: number;
  maxAttempts?: number;
  projectsDone?: number;
  projectsTotal?: number;
  currentProject?: string;
  refsUpdated?: number;
  objectsReceived?: number;
  objectsTotal?: number;
  lfsObjectsDone?: number;
  lfsObjectsTotal?: number;
  overallPercent?: number;
  elapsedSeconds?: number;
  /** Rest of the current phase. */
  etaSeconds?: number;
  updatedAt?: string;
  stale?: boolean;
}

/** One Argo Workflow run of a mirror. */
export interface MirrorRun {
  /** The run id. */
  workflowName?: string;
  /** storage-mirror-create, storage-mirror-sync or storage-mirror-delete. */
  template?: string;
  requestId?: string;
  /** Argo phase: Pending, Running, Succeeded, Failed or Error. */
  phase?: string;
  startedAt?: string;
  finishedAt?: string;
  message?: string;
  /** Only of an active run. */
  progress?: MirrorProgress;
}

export interface MirrorSpec {
  /** Repo or Git; Mirror.kind has the same value in lower case. */
  kind: string;
  /** Inherit, None or a cron expression in UTC. */
  schedule?: string;
  suspend?: boolean;
  /** Inherit, Disabled, Enabled or Auto. */
  lfs?: string;
  syncTimeout?: string;
  repo?: { manifestUrl?: string; manifestRef?: string; manifestFile?: string; syncJobs?: number };
  git?: { url: string; branches?: string[]; credentialsSecretRef?: { name: string } };
}

export interface MirrorStatus {
  /** Pending, Initializing, Syncing, Ready, Error or Deleting. Empty until the first reconcile. */
  phase?: string;
  lastSuccessfulSyncTime?: string;
  /** Accepted request that has no run yet. */
  pendingRequestId?: string;
  currentRun?: MirrorRun;
  /** Last finished run, also a delete run. */
  lastRun?: MirrorRun;
  history?: MirrorRun[];
  conditions?: MirrorCondition[];
}

/** A selected directory that was not imported. */
export interface ImportSkip {
  directory: string;
  /** The mirror that has the directory. */
  name?: string;
  /** AlreadyManaged, Deleting, NotInCatalog, NoRepositoryURL or Invalid. */
  reason: string;
}

/** A mirror name that several directories lead to. */
export interface ImportConflict {
  crName: string;
  directories: string[];
}

export interface ImportResult {
  /** Names of the new mirrors. */
  imported: string[];
  skipped: ImportSkip[];
}

export interface Mirror {
  /** Tells a mirror from a later one with the same name. Only managed mirrors have it. */
  uid?: string;
  /** Mirror name; the directory for an unmanaged entry. */
  name: string;
  directory: string;
  /** repo or git. */
  kind?: string;
  /** False: only an entry of metadata.yaml on the volume, without spec and status. */
  managed: boolean;
  spec?: MirrorSpec;
  status?: MirrorStatus;
  /** Entry of metadata.yaml: status, last_successful_sync_time, last_successful_sync_time_rfc3339 and others. */
  catalog?: Record<string, string>;
}

/** Body of POST /mirrors. What is left out gets the default of the module. */
export interface CreateMirrorBody {
  name: string;
  kind: string;
  directory?: string;
  repo?: { manifestUrl?: string; manifestRef?: string; manifestFile?: string; syncJobs?: number };
  git?: { url: string; branches?: string[]; credentialsSecretName?: string };
  lfs?: string;
  schedule?: string;
  /** Stays with the mirror; firstRunSyncTimeout and gc are for the create run only. */
  syncTimeout?: string;
  gc?: string;
  firstRunSyncTimeout?: string;
}

/** Body of PATCH /mirrors/{name}. An empty text or list brings the default of the module back. */
export interface MirrorPatch {
  manifestRef?: string;
  manifestFile?: string;
  syncJobs?: number;
  branches?: string[];
  lfs?: string;
  schedule?: string;
  syncTimeout?: string;
  suspend?: boolean;
}

/** Options of one sync. What is left out comes from the mirror or the module. */
export interface SyncOptions {
  syncTimeout?: string;
  gc?: string;
}

/** Outcome of a sync request for one mirror. */
export interface SyncResult {
  mirror: string;
  /** Missing when the mirror could not be synced; `detail` then has the cause. */
  requestId?: string;
  /** Only when a run is active already, which the request has joined. */
  runId?: string;
  /** Also says which run was joined and which options it was not given. */
  detail?: string;
}

/** Answer to a sync of several mirrors. */
export interface BatchAnswer {
  /** Missing when no mirror could record the batch. */
  batchId?: string;
  results: SyncResult[];
}

export interface BatchView {
  batchId: string;
  aggregate: {
    /** running, succeeded or failed. */
    state: string;
    total: number;
    running: number;
    succeeded: number;
    failed: number;
    /** The part of `failed` that has no entry in `mirrors`. */
    missing: number;
  };
  mirrors: {
    name: string;
    /** Pending, Running, Succeeded, Failed, Error, Refused or NotRun. */
    phase: string;
    /** succeeded or failed; missing while it is open. */
    result?: string;
    message?: string;
  }[];
}

export interface MirrorList {
  items: Mirror[];
  /** Year 1 when no catalog was reported yet. */
  catalogReportedAt?: string;
}

export interface MirrorCondition {
  type: string;
  status: string;
  reason: string;
  /** Fixed text per type and reason, safe to show. */
  message: string;
  lastTransitionTime?: string;
}

export interface MirrorVolumeStatus {
  /** Provisioning, Ready, Destroying or Destroyed. Empty until the first reconcile. */
  phase?: string;
  usedBytes?: number;
  availableBytes?: number;
  /** Set with the usage values; missing until the first report and after a destroy. */
  usageReportedAt?: string;
}

export interface MirrorVolume {
  /** Filestore instance name. */
  instance: string;
  tier: string;
  zone: string;
  /** Capacities are in GiB. */
  requestedCapacityGb: number;
  /** Null until the instance was ready once and after a destroy. */
  actualCapacityGb: number | null;
  allowDestroy: boolean;
  status: MirrorVolumeStatus;
  conditions: MirrorCondition[] | null;
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function parseJson(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}

/**
 * An answer of the mirror API with an error status. A call that got no answer (network, time limit) or an unreadable one
 * throws another Error, so what it did is not known.
 */
export class MirrorApiError extends Error {
  readonly status: number;
  /** The JSON object of the body, for example `reason` and `runs` of a 409. Empty for any other body. */
  readonly details: Record<string, unknown>;

  constructor(message: string, status: number, details: Record<string, unknown> = {}) {
    super(message);
    this.name = 'MirrorApiError';
    this.status = status;
    this.details = details;
  }

  /** Machine-readable cause that the module sends with some refusals, for example RunsActive. */
  get reason(): string | undefined {
    return typeof this.details.reason === 'string' ? this.details.reason : undefined;
  }
}

/** The API has refused the request. Any other failure, also a 5xx, does not tell whether the change was made. */
export function isRefusal(error: unknown): error is MirrorApiError {
  return error instanceof MirrorApiError && error.status >= 400 && error.status < 500;
}

/**
 * Error for a failed call. The message is the detail of the module, the plain text of Horizon API or the sentence of a 403,
 * and the HTTP status when the body has no message for a user, for example an HTML page of the gateway.
 */
async function mirrorApiError(resp: Response): Promise<MirrorApiError> {
  const { status } = resp;
  const text = (await resp.text()).trim();
  const body = parseJson(text);
  if (isObject(body)) {
    const forbidden = status === 403 ? parseForbidden(text) : null;
    const message = forbidden
      ? forbiddenMessage(forbidden)
      : [body.detail, body.error].find((v) => typeof v === 'string' && v.trim() !== '');
    return new MirrorApiError(
      typeof message === 'string' ? message : `HTTP ${status}`,
      status,
      body
    );
  }
  const readable = text !== '' && body === undefined && !text.startsWith('<');
  return new MirrorApiError(readable ? text : `HTTP ${status}`, status);
}

/**
 * Calls the mirror API and returns the parsed body. Throws an Error whose message can be shown: a MirrorApiError when the
 * API answered with an error status.
 */
async function mirrorRequest(path: string, init: RequestInit = {}): Promise<unknown> {
  const timeout = AbortSignal.timeout(REQUEST_TIMEOUT_MS);
  const signal = init.signal ? AbortSignal.any([init.signal, timeout]) : timeout;
  try {
    const r = await apiHorizon(`${BASE_PATH}${path}`, { ...init, signal });
    if (!r.ok) {
      throw await mirrorApiError(r);
    }
    return parseJson(await r.text());
  } catch (e: unknown) {
    if (timeout.aborted && !init.signal?.aborted) {
      throw new Error('Horizon API did not answer in time.', { cause: e });
    }
    throw e;
  }
}

const UNEXPECTED_ANSWER = 'Horizon API sent an unexpected answer.';

/** GET /v1/storage-mirror/mirrors: managed mirrors and unmanaged entries, sorted by name. */
export async function listMirrors(signal?: AbortSignal): Promise<MirrorList> {
  const body = await mirrorRequest('/mirrors', { signal });
  if (!isObject(body) || !Array.isArray(body.items)) {
    throw new Error(UNEXPECTED_ANSWER);
  }
  return body as unknown as MirrorList;
}

function sendJson(method: string, path: string, body: unknown): Promise<unknown> {
  return mirrorRequest(path, {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
}

/** POST /v1/storage-mirror/mirrors: creates a mirror and requests its first sync, which has the returned requestId. */
export async function createMirror(
  mirror: CreateMirrorBody
): Promise<{ name: string; requestId: string }> {
  const body = await sendJson('POST', '/mirrors', mirror);
  if (!isObject(body) || typeof body.name !== 'string' || typeof body.requestId !== 'string') {
    throw new Error(UNEXPECTED_ANSWER);
  }
  return { name: body.name, requestId: body.requestId };
}

/** PATCH /v1/storage-mirror/mirrors/{name}: changes the given settings. It starts no sync. */
export async function updateMirror(name: string, patch: MirrorPatch): Promise<void> {
  const body = await sendJson('PATCH', `/mirrors/${encodeURIComponent(name)}`, patch);
  if (!isObject(body) || typeof body.name !== 'string') {
    throw new Error(UNEXPECTED_ANSWER);
  }
}

/** POST /v1/storage-mirror/mirrors/{name}/sync: requests a sync, or joins the one that is requested or active. */
export async function syncMirror(name: string, options: SyncOptions): Promise<SyncResult> {
  const body = await sendJson('POST', `/mirrors/${encodeURIComponent(name)}/sync`, options);
  if (!isObject(body) || typeof body.mirror !== 'string') {
    throw new Error(UNEXPECTED_ANSWER);
  }
  return body as unknown as SyncResult;
}

/** POST /v1/storage-mirror/syncs: syncs the named mirrors, or all that are not suspended. `kinds` is only for `all`. */
export async function syncMirrors(
  selection: ({ mirrors: string[] } | { all: true; kinds?: string[] }) & SyncOptions
): Promise<BatchAnswer> {
  const body = await sendJson('POST', '/syncs', selection);
  if (!isObject(body) || !Array.isArray(body.results)) {
    throw new Error(UNEXPECTED_ANSWER);
  }
  return body as unknown as BatchAnswer;
}

/** GET /v1/storage-mirror/syncs/{batchId}; 404 when it is unknown or expired. */
export async function getBatch(batchId: string, signal?: AbortSignal): Promise<BatchView> {
  const body = await mirrorRequest(`/syncs/${encodeURIComponent(batchId)}`, { signal });
  if (!isObject(body) || !isObject(body.aggregate) || !Array.isArray(body.mirrors)) {
    throw new Error(UNEXPECTED_ANSWER);
  }
  return body as unknown as BatchView;
}

/** POST /v1/storage-mirror/mirrors/{name}/sync/cancel: stops the active run, which then needs some time to end. */
export async function cancelMirrorSync(name: string): Promise<void> {
  const body = await sendJson('POST', `/mirrors/${encodeURIComponent(name)}/sync/cancel`, {});
  if (!isObject(body) || typeof body.mirror !== 'string') {
    throw new Error(UNEXPECTED_ANSWER);
  }
}

/** GET /v1/storage-mirror/mirrors/{name}/status, always current, unlike the list. */
export async function getMirrorStatus(name: string, signal?: AbortSignal): Promise<MirrorStatus> {
  const body = await mirrorRequest(`/mirrors/${encodeURIComponent(name)}/status`, { signal });
  if (!isObject(body) || typeof body.mirror !== 'string') {
    throw new Error(UNEXPECTED_ANSWER);
  }
  return body as MirrorStatus;
}

/**
 * DELETE /v1/storage-mirror/mirrors/{name}: unregisters the mirror and keeps its data. `purge`, the name of its directory,
 * deletes the data too. With `uid` a newer mirror of the same name is refused.
 */
export async function deleteMirror(
  name: string,
  { uid, purge }: { uid?: string; purge?: string }
): Promise<void> {
  const query = new URLSearchParams({
    ...(uid && { uid }),
    ...(purge && { purge: 'true', confirm: purge }),
  });
  const body = await mirrorRequest(`/mirrors/${encodeURIComponent(name)}?${query.toString()}`, {
    method: 'DELETE',
  });
  if (!isObject(body) || typeof body.mirror !== 'string') {
    throw new Error(UNEXPECTED_ANSWER);
  }
}

/** POST /v1/storage-mirror/import: manages unmanaged directories. For a 409 with conflicts see importConflictsOf. */
export async function importMirrors(directories: string[]): Promise<ImportResult> {
  const body = await sendJson('POST', '/import', { mirrors: directories });
  if (!isObject(body) || !Array.isArray(body.imported) || !Array.isArray(body.skipped)) {
    throw new Error(UNEXPECTED_ANSWER);
  }
  return body as unknown as ImportResult;
}

/** The result of an import that a name conflict has stopped; null for any other failure. */
export function importConflictsOf(
  error: unknown
): (ImportResult & { conflicts: ImportConflict[] }) | null {
  if (!isRefusal(error) || !Array.isArray(error.details.conflicts)) {
    return null;
  }
  const { conflicts, imported, skipped } = error.details;
  return {
    conflicts: conflicts as ImportConflict[],
    imported: Array.isArray(imported) ? (imported as string[]) : [],
    skipped: Array.isArray(skipped) ? (skipped as ImportSkip[]) : [],
  };
}

/** GET /v1/storage-mirror/mirrors/{name}/runs: the ended runs that the module keeps, newest first. */
export async function getMirrorRuns(name: string, signal?: AbortSignal): Promise<MirrorRun[]> {
  const body = await mirrorRequest(`/mirrors/${encodeURIComponent(name)}/runs`, { signal });
  if (!isObject(body) || typeof body.mirror !== 'string') {
    throw new Error(UNEXPECTED_ANSWER);
  }
  // Go sends null, or nothing, for an empty list.
  return Array.isArray(body.items) ? (body.items as MirrorRun[]) : [];
}

/** Namespace of an Argo Workflow; null when it cannot be read, for example because the Workflow was cleaned up. */
export async function getWorkflowNamespace(
  workflow: string,
  signal?: AbortSignal
): Promise<string | null> {
  try {
    const r = await apiHorizon(`/v1/workflows/${encodeURIComponent(workflow)}`, { signal });
    const body = r.ok ? parseJson(await r.text()) : undefined;
    return isObject(body) && typeof body.namespace === 'string' ? body.namespace || null : null;
  } catch {
    return null;
  }
}

/** GET /v1/storage-mirror/volume */
export async function getMirrorVolume(signal?: AbortSignal): Promise<MirrorVolume> {
  const body = await mirrorRequest('/volume', { signal });
  if (!isObject(body) || !isObject(body.status)) {
    throw new Error(UNEXPECTED_ANSWER);
  }
  return body as unknown as MirrorVolume;
}

/** A run, or a request for one, that keeps a destroy from starting. */
export interface ActiveRun {
  mirror?: string;
  /** Workflow name; missing while the run is only requested. */
  runId?: string;
  requestId?: string;
}

/**
 * The runs of a 409 with the reason RunsActive, the only refusal that `force` overrides. Null for every other error, so
 * that nothing else can lead to a forced destroy.
 */
export function activeRunsOf(error: unknown): ActiveRun[] | null {
  if (!(error instanceof MirrorApiError) || error.status !== 409 || error.reason !== 'RunsActive') {
    return null;
  }
  const { runs } = error.details;
  return Array.isArray(runs) ? (runs.filter(isObject) as ActiveRun[]) : [];
}

/** Sends a change of the volume. An answer that is not one of the module, for example an HTML page, is an error. */
async function changeVolume(method: string, path: string, query: Record<string, string>) {
  const body = await mirrorRequest(`${path}?${new URLSearchParams(query)}`, { method });
  if (!isObject(body) || typeof body.status !== 'string') {
    throw new Error(UNEXPECTED_ANSWER);
  }
}

/**
 * DELETE /v1/storage-mirror/volume: starts the destroy, which the module then finishes by itself. `instance` is the name the
 * user has confirmed; the module refuses it when it is not the configured one. `force` stops active runs.
 */
export async function destroyMirrorVolume(instance: string, force: boolean): Promise<void> {
  await changeVolume('DELETE', '/volume', { confirm: instance, ...(force && { force: 'true' }) });
}

/** POST /v1/storage-mirror/volume/recreate: creates a new, empty volume after a destroy. */
export async function recreateMirrorVolume(instance: string): Promise<void> {
  await changeVolume('POST', '/volume/recreate', { confirm: instance });
}
