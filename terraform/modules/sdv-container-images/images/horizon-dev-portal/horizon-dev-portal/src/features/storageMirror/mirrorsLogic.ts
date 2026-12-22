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
import type { Mirror, MirrorVolume } from './api';

/** Filter value that keeps every mirror. */
export const FILTER_ALL = 'all';

export const MIRROR_KINDS = ['repo', 'git'];

export const MIRROR_PHASES = ['Pending', 'Initializing', 'Syncing', 'Ready', 'Error', 'Deleting'];

const DELETE_TEMPLATE = 'storage-mirror-delete';

const BYTES_PER_GIB = 1024 ** 3;

/** Unknown kinds are shown as they are. */
export function kindLabel(kind: string | undefined): string {
  switch (kind) {
    case 'repo':
      return 'Repo';
    case 'git':
      return 'Git';
    default:
      return kind || '—';
  }
}

export function mirrorPhaseColor(
  phase: string | undefined
): 'default' | 'success' | 'error' | 'warning' | 'info' {
  switch (phase) {
    case 'Ready':
      return 'success';
    case 'Error':
      return 'error';
    case 'Initializing':
    case 'Syncing':
      return 'info';
    case 'Pending':
    case 'Deleting':
      return 'warning';
    default:
      return 'default';
  }
}

/** Unmanaged entries have no schedule. A managed mirror without one inherits, the default of the resource. */
export function scheduleLabel(mirror: Mirror): string {
  if (!mirror.managed) {
    return '—';
  }
  const schedule = mirror.spec?.schedule || 'Inherit';
  if (schedule === 'Inherit') {
    return 'Inherited';
  }
  return schedule === 'None' ? 'None' : `${schedule} (UTC)`;
}

export interface LastSync {
  time?: string;
  /** Argo phase of the run. */
  result: string;
}

/**
 * Last finished create or sync run. Without one, the last successful sync in the status or in the catalog, which is what
 * imported and unmanaged mirrors have. Null when the mirror never synced.
 */
export function lastSync(mirror: Mirror): LastSync | null {
  const { status, catalog } = mirror;
  const runs = [status?.lastRun, ...(status?.history ?? [])];
  const run = runs.find((r) => r !== undefined && r.template !== DELETE_TEMPLATE);
  if (run) {
    return { time: run.finishedAt ?? run.startedAt, result: run.phase || 'Unknown' };
  }
  const time =
    status?.lastSuccessfulSyncTime ||
    catalog?.last_successful_sync_time_rfc3339 ||
    catalog?.last_successful_sync_time;
  return time ? { time, result: 'Succeeded' } : null;
}

/** Known values first, then others from the data. The selected value stays an option when no mirror has it any more. */
export function filterOptions(
  known: string[],
  values: (string | undefined)[],
  selected: string
): string[] {
  const others = [...values, selected].filter(
    (v): v is string => !!v && v !== FILTER_ALL && !known.includes(v)
  );
  return [...known, ...[...new Set(others)].sort((a, b) => a.localeCompare(b))];
}

/** Unmanaged entries have no phase, so a phase filter leaves them out, as the phase parameter of the API does. */
export function filterMirrors(mirrors: Mirror[], kind: string, phase: string): Mirror[] {
  return mirrors.filter(
    (m) =>
      (kind === FILTER_ALL || m.kind === kind) &&
      (phase === FILTER_ALL || m.status?.phase === phase)
  );
}

function formatGiB(gib: number): string {
  return `${gib.toLocaleString(undefined, { maximumFractionDigits: 1 })} GiB`;
}

/** Used and total size. Each value can be missing on its own; a phase other than Ready is named. */
export function volumeSummary(volume: MirrorVolume): string {
  const { phase, usedBytes, usageReportedAt } = volume.status;
  if (phase === 'Destroyed') {
    return 'destroyed';
  }
  const used =
    usedBytes !== undefined || usageReportedAt
      ? `${formatGiB((usedBytes ?? 0) / BYTES_PER_GIB)} used`
      : 'usage not reported yet';
  const total =
    typeof volume.actualCapacityGb === 'number'
      ? `${formatGiB(volume.actualCapacityGb)} total`
      : 'total size not known yet';
  const state = phase && phase !== 'Ready' ? ` (${phase})` : '';
  return `${used} / ${total}${state}`;
}
