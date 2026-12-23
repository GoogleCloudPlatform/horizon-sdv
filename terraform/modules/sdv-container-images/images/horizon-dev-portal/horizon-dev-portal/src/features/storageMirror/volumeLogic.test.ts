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
import { describe, expect, it } from 'vitest';
import {
  destroyedVolume,
  destroyingVolume,
  managedMirror,
  mirrorList,
  mirrorVolume,
  unmanagedMirror,
  volumeCondition,
} from '../../test/storageMirrorFixture';
import type { MirrorVolume } from './api';
import {
  actionApplies,
  actualCapacityText,
  canLeaveDestroy,
  destroyMovesOn,
  destroyStepLabel,
  mirrorsOnVolume,
  usageText,
  volumeAction,
  volumeIdentity,
  volumeProblems,
  volumeState,
} from './volumeLogic';

const notReady = (reason: string, overrides: Partial<MirrorVolume> = {}) =>
  mirrorVolume({
    status: { phase: 'Provisioning' },
    conditions: [volumeCondition('VolumeReady', 'False', reason)],
    ...overrides,
  });

const grows = { requestedCapacityGb: 2304, actualCapacityGb: 2048 };
const rejected = volumeCondition('ResizeAccepted', 'False', 'ResizeRejected');

const PAUSES = ['DestroyNotAllowed', 'DestroyNotConfirmed', 'InstanceInUse', 'OtherInstance'];

describe('volumeState', () => {
  it.each<[string, MirrorVolume, string, string]>([
    [
      'nothing reported yet',
      mirrorVolume({ status: {}, conditions: null }),
      'none',
      'No volume yet',
    ],
    ['a first creation', notReady('Provisioning'), 'provisioning', 'Provisioning'],
    [
      'a phase without conditions',
      mirrorVolume({ status: { phase: 'Provisioning' }, conditions: null }),
      'provisioning',
      'Provisioning',
    ],
    ['a ready volume', mirrorVolume(), 'ready', 'Ready'],
    ['a growing ready volume', mirrorVolume(grows), 'resizing', 'Resizing'],
    [
      'a growing volume that is not ready',
      notReady('InstanceNotReady', grows),
      'resizing',
      'Resizing',
    ],
    [
      'an instance error during a resize',
      notReady('InstanceError', grows),
      'notReady',
      'Not ready',
    ],
    [
      'an instance error that leaves the phase',
      notReady('InstanceError', { status: { phase: 'Ready' } }),
      'notReady',
      'Not ready',
    ],
    ['a refused resize', mirrorVolume({ ...grows, conditions: [rejected] }), 'ready', 'Ready'],
    [
      'a refused shrink',
      mirrorVolume({ requestedCapacityGb: 1024, conditions: [rejected] }),
      'ready',
      'Ready',
    ],
    [
      'an unknown capacity',
      notReady('InstanceNotReady', { actualCapacityGb: null }),
      'notReady',
      'Not ready',
    ],
    ['an unknown reason', notReady('Frozen'), 'notReady', 'Not ready'],
    ['an unknown phase', mirrorVolume({ status: { phase: 'Moving' } }), 'unknown', 'Moving'],
    ['a running destroy', destroyingVolume('DeletingClaims'), 'destroying', 'Destroying'],
    [
      'a failed step',
      destroyingVolume('DeletingClaims', 'DeletingClaims'),
      'destroyFailed',
      'Destroy failed',
    ],
    [
      'an unknown failure',
      destroyingVolume('DeletingClaims', 'toString'),
      'destroyFailed',
      'Destroy failed',
    ],
    ['a destroyed volume', destroyedVolume(), 'destroyed', 'Destroyed'],
  ])('names %s', (_, volume, kind, label) => {
    expect(volumeState(volume)).toMatchObject({ kind, label });
  });

  it.each(PAUSES)('shows %s as paused, not as failed', (reason) => {
    const state = volumeState(destroyingVolume('DeletingVolumes', reason, { allowDestroy: false }));
    expect(state).toMatchObject({
      kind: 'destroyPaused',
      severity: 'warning',
      step: 'DeletingVolumes',
      reason,
    });
    expect(state.messages[0]).toBe(`Message of VolumeDestroyFailed ${reason}.`);
  });

  it('asks for a new confirmation after OtherInstance, and not for a wait', () => {
    const { messages } = volumeState(destroyingVolume('SettingDeletionPolicy', 'OtherInstance'));
    expect(messages.join(' ')).toContain('stays paused until it is confirmed again');
    expect(messages.join(' ')).not.toContain('goes on by itself');
  });

  it('follows allowDestroy where the conditions are behind it', () => {
    const again = volumeState(destroyingVolume('DeletingVolumes', 'DestroyNotAllowed'));
    expect(again.kind).toBe('destroyPaused');
    expect(again.messages.join()).toContain('allowDestroy is true again');
    const taken = volumeState(
      destroyingVolume('DeletingClaims', undefined, { allowDestroy: false })
    );
    expect(taken.kind).toBe('destroying');
    expect(taken.messages[1]).toContain('pauses before it deletes more');
  });

  it('ignores a failure that is over', () => {
    const volume = destroyingVolume('DeletingClaims');
    volume.conditions?.push(volumeCondition('VolumeDestroyFailed', 'False', 'DeletingClaims'));
    expect(volumeState(volume).kind).toBe('destroying');
  });
});

describe('destroy', () => {
  it('names the steps with their place, and unknown ones as they are', () => {
    expect(destroyStepLabel('DeletingClaims')).toBe('2 of 6, Deleting the claims');
    expect(destroyStepLabel('Shredding')).toBe('Shredding');
  });

  it('has a way back only for a pause before the last step', () => {
    const leaves = (step: string, failed?: string) =>
      canLeaveDestroy(volumeState(destroyingVolume(step, failed)));
    expect(leaves('SettingDeletionPolicy', 'InstanceInUse')).toBe(true);
    expect(leaves('DeletingInstance', 'DestroyNotConfirmed')).toBe(false);
    expect(leaves('Shredding', 'InstanceInUse')).toBe(false);
    expect(leaves('DeletingClaims', 'DeletingClaims')).toBe(false);
    expect(leaves('DeletingClaims')).toBe(false);
  });

  it('moves on only without a pause or a failure', () => {
    expect(destroyMovesOn(destroyingVolume('DeletingClaims'))).toBe(true);
    expect(destroyMovesOn(destroyingVolume('DeletingClaims', 'InstanceInUse'))).toBe(false);
    expect(destroyMovesOn(destroyedVolume())).toBe(false);
    expect(destroyMovesOn(mirrorVolume())).toBe(false);
  });
});

describe('volumeAction', () => {
  it('offers what the state allows', () => {
    expect(volumeAction(mirrorVolume())).toBe('destroy');
    expect(volumeAction(notReady('InstanceError'))).toBe('destroy');
    expect(volumeAction(mirrorVolume({ status: {}, conditions: null }))).toBeNull();
    expect(volumeAction(mirrorVolume({ status: { phase: 'Moving' } }))).toBeNull();
    expect(volumeAction(destroyingVolume('DeletingClaims'))).toBeNull();
    expect(volumeAction(destroyingVolume('DeletingClaims', 'DeletingClaims'))).toBeNull();
    expect(PAUSES.map((p) => volumeAction(destroyingVolume('DeletingClaims', p)))).toEqual([
      null,
      'confirmDestroyAgain',
      null,
      null,
    ]);
    expect(volumeAction(destroyedVolume())).toBe('recreate');
  });

  it('applies only to the same instance in the same state', () => {
    const open = mirrorVolume({ allowDestroy: true });
    expect(actionApplies(open, 'destroy', open.instance)).toBe(true);
    expect(actionApplies({ ...open, ...grows }, 'destroy', open.instance)).toBe(true);
    expect(actionApplies(open, 'destroy', 'other')).toBe(false);
    expect(actionApplies(mirrorVolume(), 'destroy', open.instance)).toBe(false);
    expect(actionApplies(destroyedVolume(), 'destroy', open.instance)).toBe(false);
    expect(actionApplies(open, 'recreate', open.instance)).toBe(false);
    expect(actionApplies(destroyedVolume({ allowDestroy: false }), 'recreate', open.instance)).toBe(
      true
    );
  });
});

describe('volumeIdentity', () => {
  const T1 = '2026-12-20T02:00:00Z';
  const T2 = '2026-12-22T09:00:00Z';
  const identity = (...times: [type: string, time?: string][]) =>
    volumeIdentity(
      mirrorVolume({
        conditions: times.map(([type, time]) => ({
          ...volumeCondition(type, 'True', 'Any'),
          lastTransitionTime: time,
        })),
      })
    );
  const ready: [string, string][] = [
    ['VolumeReady', T1],
    ['VolumeInitialized', T1],
    ['ResizeAccepted', T1],
  ];

  it('stays the same for other values, conditions and orders', () => {
    const same = identity(...ready);
    expect(same).not.toBeNull();
    expect(identity(['ConsumersReady', T2], ...[...ready].reverse())).toBe(same);
    expect(identity(['VolumeDestroyFailed', T2], ...ready)).toBe(same);
  });

  it.each(['VolumeReady', 'VolumeInitialized', 'ResizeAccepted'])(
    'differs when the time of %s does',
    (type) => {
      const later = ready.map(([t, time]): [string, string] => [t, t === type ? T2 : time]);
      expect(identity(...later)).not.toBe(identity(...ready));
    }
  );

  it('differs when a condition is missing on one side', () => {
    expect(identity(['VolumeReady', T1])).not.toBe(identity(...ready));
    expect(identity(['VolumeReady', T1], ['VolumeInitialized', T1])).not.toBe(
      identity(['VolumeReady', T1], ['ResizeAccepted', T1])
    );
    expect(identity(['VolumeReady', T1], ['VolumeDestroying', T1])).not.toBe(
      identity(['VolumeReady', T1], ['VolumeDestroying', T2])
    );
  });

  it('is not known without the time of VolumeReady', () => {
    expect(volumeIdentity(mirrorVolume({ conditions: null }))).toBeNull();
    expect(identity(['VolumeInitialized', T1])).toBeNull();
    expect(identity(['VolumeReady', undefined], ['VolumeInitialized', T1])).toBeNull();
  });
});

describe('values', () => {
  it('tells 0, not reported and not known apart', () => {
    expect(usageText(mirrorVolume(), 'usedBytes')).toBe('512 GiB');
    expect(usageText(mirrorVolume({ status: { phase: 'Ready' } }), 'usedBytes')).toBe(
      'Not reported yet'
    );
    // The API leaves out usedBytes when it is 0.
    const empty = mirrorVolume({
      status: { phase: 'Ready', usageReportedAt: '2026-12-20T03:00:00Z' },
    });
    expect(usageText(empty, 'usedBytes')).toBe('0 GiB');
    expect(usageText(destroyedVolume(), 'usedBytes')).toBe('—');
    expect(actualCapacityText(mirrorVolume())).toBe(`${(2048).toLocaleString()} GiB`);
    expect(actualCapacityText(mirrorVolume({ actualCapacityGb: null }))).toBe('Not known yet');
    expect(actualCapacityText(destroyedVolume())).toBe('—');
  });

  it('shows ConsumersReady only as a problem', () => {
    const problems = (...conditions: MirrorVolume['conditions'] & object) =>
      volumeProblems(mirrorVolume({ conditions })).map((c) => c.reason);
    expect(problems(volumeCondition('ConsumersReady', 'True', 'Bound'))).toEqual([]);
    expect(problems(volumeCondition('ConsumersReady', 'False', 'Error'), rejected)).toEqual([
      'Error',
      'ResizeRejected',
    ]);
    expect(problems(volumeCondition('SchedulesValid', 'False', 'InvalidSchedule'))).toEqual([]);
    const pending = volumeCondition('VolumeInitialized', 'False', 'Pending');
    expect(problems(pending)).toEqual(['Pending']);
    expect(volumeProblems(notReady('Provisioning', { conditions: [pending] }))).toEqual([]);
  });

  it('counts managed and unmanaged mirrors and shortens the names', () => {
    expect(mirrorsOnVolume(mirrorList(managedMirror('a')))).toEqual({
      count: 1,
      text: '1 mirror (a)',
    });
    const many = ['a', 'b', 'c', 'd', 'e', 'f'].map((n) => managedMirror(n));
    expect(mirrorsOnVolume(mirrorList(...many, unmanagedMirror('g'))).text).toBe(
      '7 mirrors, 1 of them not managed (a, b, c, d, e and 2 more)'
    );
  });
});
