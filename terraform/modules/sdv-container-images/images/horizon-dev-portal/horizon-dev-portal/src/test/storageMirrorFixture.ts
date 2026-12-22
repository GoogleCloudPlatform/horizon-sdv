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
import type {
  Mirror,
  MirrorCondition,
  MirrorList,
  MirrorVolume,
} from '../features/storageMirror/api';

const GIB = 1024 ** 3;

/** A managed repo mirror as GET /v1/storage-mirror/mirrors returns it: Ready, synced once, inherited schedule. */
export function managedMirror(name: string, overrides: Partial<Mirror> = {}): Mirror {
  return {
    name,
    directory: name,
    kind: 'repo',
    managed: true,
    spec: { kind: 'Repo', schedule: 'Inherit' },
    status: {
      phase: 'Ready',
      lastSuccessfulSyncTime: '2026-12-20T03:00:00Z',
      lastRun: {
        workflowName: `${name}-sync-1`,
        template: 'storage-mirror-sync',
        phase: 'Succeeded',
        startedAt: '2026-12-20T02:00:00Z',
        finishedAt: '2026-12-20T03:00:00Z',
      },
    },
    ...overrides,
  };
}

/** An entry that exists only in metadata.yaml on the volume. */
export function unmanagedMirror(directory: string, catalog: Record<string, string> = {}): Mirror {
  return {
    name: directory,
    directory,
    kind: 'repo',
    managed: false,
    catalog: { name: directory, type: 'repo', status: 'ready', ...catalog },
  };
}

export function mirrorList(...items: Mirror[]): MirrorList {
  return { items, catalogReportedAt: '2026-12-20T03:00:00Z' };
}

/** A ready 2048 GiB volume with 512 GiB used. */
export function mirrorVolume(overrides: Partial<MirrorVolume> = {}): MirrorVolume {
  return {
    instance: 'sdv-storage-mirror',
    tier: 'ZONAL',
    zone: 'europe-west1-d',
    requestedCapacityGb: 2048,
    actualCapacityGb: 2048,
    allowDestroy: false,
    status: {
      phase: 'Ready',
      usedBytes: 512 * GIB,
      availableBytes: 1536 * GIB,
      usageReportedAt: '2026-12-20T03:00:00Z',
    },
    conditions: [volumeCondition('VolumeReady', 'True', 'Ready')],
    ...overrides,
  };
}

/** A condition with a message that names type and reason, so that a test can see where a text comes from. */
export function volumeCondition(
  type: string,
  status: string,
  reason: string,
  lastTransitionTime = '2026-12-20T02:00:00Z'
): MirrorCondition {
  return { type, status, reason, message: `Message of ${type} ${reason}.`, lastTransitionTime };
}

/** A volume whose destroy is at `step`; `failed` is the reason of VolumeDestroyFailed. */
export function destroyingVolume(
  step: string,
  failed?: string,
  overrides: Partial<MirrorVolume> = {}
): MirrorVolume {
  return mirrorVolume({
    allowDestroy: true,
    status: { phase: 'Destroying' },
    conditions: [
      volumeCondition('VolumeReady', 'False', 'Destroying'),
      volumeCondition('VolumeDestroying', 'True', step),
      ...(failed ? [volumeCondition('VolumeDestroyFailed', 'True', failed)] : []),
    ],
    ...overrides,
  });
}

export function destroyedVolume(overrides: Partial<MirrorVolume> = {}): MirrorVolume {
  return mirrorVolume({
    allowDestroy: true,
    actualCapacityGb: null,
    status: { phase: 'Destroyed' },
    conditions: [volumeCondition('VolumeReady', 'False', 'Destroyed')],
    ...overrides,
  });
}
