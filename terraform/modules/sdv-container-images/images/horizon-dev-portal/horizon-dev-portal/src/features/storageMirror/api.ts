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
import { responseErrorText } from '../../utils/forbidden';

// Client for /v1/storage-mirror/* of Horizon API. The types hold the fields the portal reads; the full shapes are
// MirrorView (storage-mirror-module-app internal/api/mirrors.go) and api/v1alpha1/types.go. Go leaves out empty
// values, so a missing number or boolean means 0 or false. Phases and kinds are plain strings: a newer module can
// send values this portal does not know.

const BASE_PATH = '/v1/storage-mirror';

/** Longer than the 30 s limit of the Horizon API proxy. Without a limit a hanging request would stop the polling. */
const REQUEST_TIMEOUT_MS = 45_000;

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
}

export interface MirrorSpec {
  /** Repo or Git; Mirror.kind has the same value in lower case. */
  kind: string;
  /** Inherit, None or a cron expression in UTC. */
  schedule?: string;
  suspend?: boolean;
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
}

export interface Mirror {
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
 * Message of a failed call: the detail of the module, the plain text of Horizon API or the sentence of a 403. The HTTP
 * status when the body has no message for a user, for example an HTML page of the gateway.
 */
export async function mirrorErrorText(resp: Response): Promise<string> {
  const text = (await responseErrorText(resp, 'HTTP')).trim();
  const body = parseJson(text);
  if (isObject(body)) {
    const message = [body.detail, body.error].find((v) => typeof v === 'string' && v.trim() !== '');
    return typeof message === 'string' ? message : `HTTP ${resp.status}`;
  }
  return text === '' || body !== undefined || text.startsWith('<') ? `HTTP ${resp.status}` : text;
}

/** Calls the mirror API and returns the parsed body. Throws an Error whose message can be shown. */
async function mirrorRequest(path: string, init: RequestInit = {}): Promise<unknown> {
  const timeout = AbortSignal.timeout(REQUEST_TIMEOUT_MS);
  const signal = init.signal ? AbortSignal.any([init.signal, timeout]) : timeout;
  try {
    const r = await apiHorizon(`${BASE_PATH}${path}`, { ...init, signal });
    if (!r.ok) {
      throw new Error(await mirrorErrorText(r));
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

/** GET /v1/storage-mirror/volume */
export async function getMirrorVolume(signal?: AbortSignal): Promise<MirrorVolume> {
  const body = await mirrorRequest('/volume', { signal });
  if (!isObject(body) || !isObject(body.status)) {
    throw new Error(UNEXPECTED_ANSWER);
  }
  return body as unknown as MirrorVolume;
}
