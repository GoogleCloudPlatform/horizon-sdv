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
import { formatDurationBetween } from '../../pages/modulePageLogic';
import type { Mirror, MirrorProgress, MirrorRun, MirrorStatus } from './api';
import { scheduleLabel } from './mirrorsLogic';

/** A name with its value, as the drawer lists them. */
export type Fact = [label: string, value: string];

const MODULE_DEFAULT = 'Default of the module';

const PROGRESS_PHASES: Record<string, string> = {
  init: 'Preparing',
  fetch: 'Fetching',
  'prune-refs': 'Removing refs',
  lfs: 'Fetching LFS objects',
  gc: 'Garbage collection',
  delete: 'Deleting data',
};

const RUN_TYPES: Record<string, string> = {
  'storage-mirror-create': 'First sync',
  'storage-mirror-sync': 'Sync',
  'storage-mirror-delete': 'Delete',
};

/** Unknown phases are shown as they are. */
export function progressPhaseLabel(phase: string | undefined): string {
  return phase ? (PROGRESS_PHASES[phase] ?? phase) : 'Starting';
}

export function runTypeLabel(run: MirrorRun): string {
  return run.template ? (RUN_TYPES[run.template] ?? run.template) : 'Run';
}

export function durationText(seconds: number): string {
  return formatDurationBetween(new Date(0).toISOString(), new Date(seconds * 1000).toISOString());
}

function partOf(done: number | undefined, total: number | undefined): string {
  const count = (done ?? 0).toLocaleString();
  return total ? `${count} of ${total.toLocaleString()}` : count;
}

/** The numbers of a run. Go leaves out zeros, so only what belongs to the kind is shown without a value. */
export function progressFacts(kind: string | undefined, progress: MirrorProgress): Fact[] {
  const facts: Fact[] = [];
  if (progress.stale && !progress.updatedAt) {
    // Without a report of the agent the module counts the steps of the Workflow, not projects or objects.
    return facts;
  }
  if (kind === 'git') {
    facts.push(['Objects', partOf(progress.objectsReceived, progress.objectsTotal)]);
    facts.push(['Refs updated', partOf(progress.refsUpdated, 0)]);
  } else {
    facts.push(['Projects', partOf(progress.projectsDone, progress.projectsTotal)]);
    if (progress.currentProject) {
      facts.push(['Current project', progress.currentProject]);
    }
  }
  if (progress.lfsObjectsTotal) {
    facts.push(['LFS objects', partOf(progress.lfsObjectsDone, progress.lfsObjectsTotal)]);
  }
  if (progress.attempt && progress.attempt > 1) {
    facts.push(['Attempt', partOf(progress.attempt, progress.maxAttempts)]);
  }
  if (progress.elapsedSeconds) {
    facts.push(['Elapsed', durationText(progress.elapsedSeconds)]);
  }
  if (progress.etaSeconds) {
    // The agent estimates the current phase, not the whole run.
    facts.push(['Left in this phase', `about ${durationText(progress.etaSeconds)}`]);
  }
  return facts;
}

/** The settings of a managed mirror, or the catalog entry of an unmanaged directory. */
export function mirrorFacts(mirror: Mirror): Fact[] {
  if (!mirror.managed) {
    return [
      ['Directory', mirror.directory],
      ...Object.entries(mirror.catalog ?? {}).filter(([, value]) => value !== ''),
    ];
  }
  const { spec } = mirror;
  const source: Fact[] =
    mirror.kind === 'git'
      ? [
          ['Git URL', spec?.git?.url ?? '—'],
          ['Branches', spec?.git?.branches?.join(', ') || MODULE_DEFAULT],
          ['Credentials Secret', spec?.git?.credentialsSecretRef?.name ?? 'None'],
        ]
      : [
          ['Manifest URL', spec?.repo?.manifestUrl || MODULE_DEFAULT],
          ['Manifest ref', spec?.repo?.manifestRef || MODULE_DEFAULT],
          ['Manifest file', spec?.repo?.manifestFile || MODULE_DEFAULT],
          ['Sync jobs', spec?.repo?.syncJobs ? String(spec.repo.syncJobs) : MODULE_DEFAULT],
        ];
  return [
    ['Directory', mirror.directory],
    ...source,
    ['Git LFS', !spec?.lfs || spec.lfs === 'Inherit' ? MODULE_DEFAULT : spec.lfs],
    ['Schedule', scheduleLabel(mirror)],
    ['Sync timeout', spec?.syncTimeout || MODULE_DEFAULT],
    ['Suspended', spec?.suspend ? 'Yes' : 'No'],
  ];
}

/** Something is going on, so the state is asked for more often. */
export function isActive(status: MirrorStatus | null): boolean {
  return Boolean(status?.currentRun || status?.pendingRequestId);
}

/** Changes whenever a run has ended, which is when the history is different. */
export function historyKey(status: MirrorStatus): string {
  return `${status.lastRun?.workflowName ?? ''}/${status.lastRun?.phase ?? ''}/${status.lastRun?.finishedAt ?? ''}`;
}
