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
import type { MirrorCondition, MirrorList, MirrorVolume } from './api';

// What GET /v1/storage-mirror/volume means for a user. Phases, conditions, reasons and steps come from the module:
// storage-mirror-module-app internal/controller (config_controller.go, conditions.go, destroy.go). A value that this portal
// does not know is shown as it is.

const BYTES_PER_GIB = 1024 ** 3;

const STEP_DELETE_INSTANCE = 'DeletingInstance';

/** Steps of a destroy in their order, with the text for the user. */
const DESTROY_STEPS: [step: string, label: string][] = [
  ['StoppingRuns', 'Stopping active runs'],
  ['DeletingClaims', 'Deleting the claims'],
  ['DeletingVolumes', 'Deleting the PersistentVolumes'],
  ['ReleasingMirrors', 'Removing the mirrors and the catalog'],
  ['SettingDeletionPolicy', 'Releasing the Filestore instance for deletion'],
  [STEP_DELETE_INSTANCE, 'Deleting the Filestore instance'],
];

/**
 * Reasons of VolumeDestroyFailed that pause a destroy instead of failing it, with what to do beyond the message of the
 * module. The message of DestroyNotAllowed says it already.
 */
const PAUSE_ADVICE: Record<string, string> = {
  DestroyNotAllowed: '',
  DestroyNotConfirmed:
    'Confirm the destroy again to go on. When mirror.volume was changed in Git, undoing that change lets the destroy go on as well.',
  InstanceInUse:
    'Remove the PersistentVolumes that use the instance and do not belong to the module. The destroy then goes on by itself within 30 seconds.',
  OtherInstance:
    'The destroy was confirmed for the configured instance. After the correction in Git it stays paused until it is confirmed again for the new name.',
};

export type VolumeStateKind =
  | 'none'
  | 'provisioning'
  | 'ready'
  | 'resizing'
  | 'notReady'
  | 'destroying'
  | 'destroyPaused'
  | 'destroyFailed'
  | 'destroyed'
  | 'unknown';

export interface VolumeState {
  kind: VolumeStateKind;
  /** Short name of the state. */
  label: string;
  severity: 'success' | 'info' | 'warning' | 'error';
  /** Why the volume is in this state and what happens next. */
  messages: string[];
  /** Reason of the condition behind the state, when it is a problem. */
  reason?: string;
  /** Only during a destroy. */
  step?: string;
}

function condition(volume: MirrorVolume, type: string): MirrorCondition | undefined {
  return (volume.conditions ?? []).find((c) => c.type === type);
}

/** Label of a destroy step with its place in the order. Unknown steps are shown as they are. */
export function destroyStepLabel(step: string): string {
  const i = DESTROY_STEPS.findIndex(([name]) => name === step);
  return i < 0 ? step : `${i + 1} of ${DESTROY_STEPS.length}, ${DESTROY_STEPS[i][1]}`;
}

function pauseAdvice(volume: MirrorVolume, failed: MirrorCondition): string[] {
  if (failed.reason === 'DestroyNotAllowed' && volume.allowDestroy === true) {
    // The condition is from the last attempt. Its message still asks for what has been done.
    return [
      'The destroy is paused, but allowDestroy is true again. It goes on by itself within 30 seconds.',
    ];
  }
  return [failed.message, PAUSE_ADVICE[failed.reason]].filter((text) => !!text);
}

function destroyState(volume: MirrorVolume): VolumeState {
  const running = condition(volume, 'VolumeDestroying');
  const failed = condition(volume, 'VolumeDestroyFailed');
  const step = running?.reason;
  if (failed?.status === 'True') {
    return Object.hasOwn(PAUSE_ADVICE, failed.reason)
      ? {
          kind: 'destroyPaused',
          label: 'Destroy paused',
          severity: 'warning',
          messages: pauseAdvice(volume, failed),
          reason: failed.reason,
          step,
        }
      : {
          kind: 'destroyFailed',
          label: 'Destroy failed',
          severity: 'error',
          messages: [failed.message],
          reason: failed.reason,
          step: step ?? failed.reason,
        };
  }
  return {
    kind: 'destroying',
    label: 'Destroying',
    severity: 'warning',
    messages: [
      running?.message || 'The volume is being destroyed.',
      // The module notices this only when the step that waits has ended.
      ...(volume.allowDestroy === true
        ? []
        : ['allowDestroy is no longer true in Git: the destroy pauses before it deletes more.']),
    ],
    step,
  };
}

/** The state of the volume. Phase and conditions of one answer belong together, so nothing older is needed. */
export function volumeState(volume: MirrorVolume): VolumeState {
  const { phase } = volume.status;
  const ready = condition(volume, 'VolumeReady');
  if (phase === 'Destroying') {
    return destroyState(volume);
  }
  if (phase === 'Destroyed') {
    return {
      kind: 'destroyed',
      label: 'Destroyed',
      severity: 'info',
      messages: [ready?.message || 'The volume was destroyed.'],
    };
  }
  if (!phase && !ready) {
    return {
      kind: 'none',
      label: 'No volume yet',
      severity: 'info',
      messages: ['The module has not started to create the volume yet.'],
    };
  }

  const { actualCapacityGb: actual, requestedCapacityGb: requested } = volume;
  const refused = condition(volume, 'ResizeAccepted')?.status === 'False';
  const grows = typeof actual === 'number' && actual < requested && !refused;
  const resizing: VolumeState = {
    kind: 'resizing',
    label: 'Resizing',
    severity: 'info',
    messages: ['The new capacity is requested, but not confirmed yet.'],
  };
  if (ready?.status === 'False' && ready.reason !== 'Provisioning') {
    // Config Connector reports the instance as not ready while it applies a change, and also when the change has failed.
    return grows && ready.reason === 'InstanceNotReady'
      ? { ...resizing, messages: [...resizing.messages, ready.message], reason: ready.reason }
      : {
          kind: 'notReady',
          label: 'Not ready',
          severity: ready.reason === 'InstanceError' ? 'error' : 'warning',
          messages: [ready.message],
          reason: ready.reason,
        };
  }
  if (phase === 'Provisioning' || ready?.status === 'False') {
    return {
      kind: 'provisioning',
      label: 'Provisioning',
      severity: 'info',
      messages: [ready?.message || 'The volume is being created.'],
    };
  }
  if (phase === 'Ready') {
    return grows ? resizing : { kind: 'ready', label: 'Ready', severity: 'success', messages: [] };
  }
  return {
    kind: 'unknown',
    label: phase || 'Unknown',
    severity: 'info',
    messages: ready ? [ready.message] : [],
    reason: ready?.reason,
  };
}

/**
 * Problems next to the state of the volume, each with its message. ConsumersReady is shown only when it reports a problem:
 * its True does not prove that the claims are bound.
 */
export function volumeProblems(volume: MirrorVolume): MirrorCondition[] {
  return (volume.conditions ?? []).filter(
    (c) =>
      c.status === 'False' &&
      (c.type === 'ResizeAccepted' ||
        c.type === 'ConsumersReady' ||
        // Before the volume is ready this is only the normal order.
        (c.type === 'VolumeInitialized' && volume.status.phase === 'Ready'))
  );
}

/** True while a destroy goes on without a pause or a failure, so that its step can change at any moment. */
export function destroyMovesOn(volume: MirrorVolume): boolean {
  return volumeState(volume).kind === 'destroying';
}

/**
 * How a paused destroy can still be left with the data kept. Not in the last step: the instance can be gone already. Not in
 * an unknown step either.
 */
export function canLeaveDestroy(state: VolumeState): boolean {
  return (
    state.kind === 'destroyPaused' &&
    state.step !== STEP_DELETE_INSTANCE &&
    DESTROY_STEPS.some(([name]) => name === state.step)
  );
}

/** What a typed confirmation is for. */
export type VolumeAction = 'destroy' | 'confirmDestroyAgain' | 'recreate';

/**
 * The action that the state offers. A destroy that runs or has failed goes on by itself, and only one that lost its
 * confirmation needs the user. Nothing is offered in a state without a volume or one that this portal does not know.
 * Whether allowDestroy permits a destroy is a question of its own.
 */
export function volumeAction(volume: MirrorVolume): VolumeAction | null {
  const state = volumeState(volume);
  switch (state.kind) {
    case 'destroyed':
      return 'recreate';
    case 'destroyPaused':
      return state.reason === 'DestroyNotConfirmed' ? 'confirmDestroyAgain' : null;
    case 'provisioning':
    case 'ready':
    case 'resizing':
    case 'notReady':
      return 'destroy';
    default:
      return null;
  }
}

/**
 * Conditions whose times tell a volume from a later one with the same name; the API has no id for it. A destroy sets
 * VolumeReady to False and removes the others (AlignDestroyStatus in destroy.go). VolumeReady alone is not enough: for a
 * volume that was never ready it stays False, with its old time, until the next volume is ready.
 */
const IDENTITY_CONDITIONS = [
  'VolumeReady',
  'VolumeInitialized',
  'ResizeAccepted',
  'VolumeDestroying',
];

/**
 * Differs for a volume that was destroyed and recreated. It can also change for the same volume, for example when that
 * becomes ready. A missing condition is a value of its own. null when VolumeReady has no time: such a volume cannot be told
 * from a new one.
 */
export function volumeIdentity(volume: MirrorVolume): string | null {
  const times = IDENTITY_CONDITIONS.map(
    (type) => condition(volume, type)?.lastTransitionTime ?? null
  );
  return times[0] ? times.join() : null;
}

/** Whether the volume has the name and the state that a dialog was opened for. See volumeIdentity for a new volume. */
export function actionApplies(
  volume: MirrorVolume,
  action: VolumeAction,
  instance: string
): boolean {
  return (
    volume.instance === instance &&
    volumeAction(volume) === action &&
    (action === 'recreate' || volume.allowDestroy === true)
  );
}

export function formatGiB(gib: number): string {
  return `${gib.toLocaleString(undefined, { maximumFractionDigits: 1 })} GiB`;
}

/** The API leaves out 0. A missing value is 0 only when the usage was reported. */
export function usageText(volume: MirrorVolume, field: 'usedBytes' | 'availableBytes'): string {
  const { status } = volume;
  const bytes = status[field];
  if (status.phase === 'Destroyed') {
    return '—';
  }
  return bytes !== undefined || status.usageReportedAt
    ? formatGiB((bytes ?? 0) / BYTES_PER_GIB)
    : 'Not reported yet';
}

export function actualCapacityText(volume: MirrorVolume): string {
  if (typeof volume.actualCapacityGb === 'number') {
    return formatGiB(volume.actualCapacityGb);
  }
  return volume.status.phase === 'Destroyed' ? '—' : 'Not known yet';
}

/** Up to five names, and how many more there are. */
export function shortList(names: string[]): string {
  const most = 5;
  return names.length > most
    ? `${names.slice(0, most).join(', ')} and ${names.length - most} more`
    : names.join(', ');
}

/** The mirrors whose data a destroy deletes: managed ones and directories that exist only on the volume. */
export function mirrorsOnVolume(list: MirrorList): { count: number; text: string } {
  const { items } = list;
  const unmanaged = items.filter((m) => !m.managed).length;
  const count = items.length;
  const kinds = unmanaged > 0 ? `, ${unmanaged} of them not managed` : '';
  return {
    count,
    text: `${count} ${count === 1 ? 'mirror' : 'mirrors'}${kinds}${count > 0 ? ` (${shortList(items.map((m) => m.name))})` : ''}`,
  };
}
