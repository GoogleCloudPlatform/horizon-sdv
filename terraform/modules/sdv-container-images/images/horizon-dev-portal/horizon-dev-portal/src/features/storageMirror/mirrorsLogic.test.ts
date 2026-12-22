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
import { managedMirror, mirrorVolume, unmanagedMirror } from '../../test/storageMirrorFixture';
import {
  FILTER_ALL,
  filterMirrors,
  filterOptions,
  kindLabel,
  lastSync,
  mirrorPhaseColor,
  scheduleLabel,
  volumeSummary,
} from './mirrorsLogic';

const GIB = 1024 ** 3;

describe('labels', () => {
  it('shows unknown kinds and phases as they are', () => {
    expect(kindLabel('repo')).toBe('Repo');
    expect(kindLabel('git')).toBe('Git');
    expect(kindLabel('svn')).toBe('svn');
    expect(kindLabel(undefined)).toBe('—');
    expect(mirrorPhaseColor('Ready')).toBe('success');
    expect(mirrorPhaseColor('Paused')).toBe('default');
    expect(mirrorPhaseColor(undefined)).toBe('default');
  });

  it('names inherited, own and no schedule', () => {
    const withSchedule = (schedule?: string) =>
      scheduleLabel(managedMirror('a', { spec: { kind: 'Repo', schedule } }));
    expect(withSchedule('Inherit')).toBe('Inherited');
    expect(withSchedule(undefined)).toBe('Inherited');
    expect(withSchedule('None')).toBe('None');
    expect(withSchedule('0 3 * * *')).toBe('0 3 * * * (UTC)');
    expect(scheduleLabel(unmanagedMirror('old'))).toBe('—');
  });
});

describe('lastSync', () => {
  const failed = {
    template: 'storage-mirror-sync',
    phase: 'Failed',
    finishedAt: '2026-12-21T03:00:00Z',
  };

  it('uses the last run, not the last successful one', () => {
    const mirror = managedMirror('a', {
      status: { lastSuccessfulSyncTime: '2026-12-20T03:00:00Z', lastRun: failed },
    });
    expect(lastSync(mirror)).toEqual({ time: '2026-12-21T03:00:00Z', result: 'Failed' });
  });

  it('does not count a delete run as a sync', () => {
    const deleteRun = { ...failed, template: 'storage-mirror-delete', phase: 'Error' };
    expect(
      lastSync(managedMirror('a', { status: { lastRun: deleteRun, history: [deleteRun, failed] } }))
        ?.result
    ).toBe('Failed');
    expect(lastSync(managedMirror('a', { status: { lastRun: deleteRun } }))).toBeNull();
  });

  it('falls back to the catalog for imported and unmanaged mirrors', () => {
    const jenkins = { last_successful_sync_time: 'Sun Dec 20 03:00:00 UTC 2026' };
    const agent = { ...jenkins, last_successful_sync_time_rfc3339: '2026-12-20T03:00:00Z' };
    expect(lastSync(managedMirror('a', { status: {}, catalog: agent }))).toEqual({
      time: '2026-12-20T03:00:00Z',
      result: 'Succeeded',
    });
    expect(lastSync(unmanagedMirror('old', jenkins))?.time).toBe('Sun Dec 20 03:00:00 UTC 2026');
  });

  it('is null for a mirror that never synced', () => {
    expect(lastSync(managedMirror('a', { status: { phase: 'Pending' } }))).toBeNull();
    expect(lastSync(managedMirror('a', { status: undefined }))).toBeNull();
    expect(lastSync(unmanagedMirror('old', { last_successful_sync_time: '' }))).toBeNull();
  });
});

describe('filters', () => {
  it('offers unknown values and keeps the selected one', () => {
    expect(filterOptions(['repo', 'git'], ['svn', 'repo', undefined, 'svn'], FILTER_ALL)).toEqual([
      'repo',
      'git',
      'svn',
    ]);
    expect(filterOptions(['repo', 'git'], [], 'svn')).toEqual(['repo', 'git', 'svn']);
  });

  it('combines kind and phase; a phase leaves unmanaged entries out', () => {
    const mirrors = [
      managedMirror('a'),
      managedMirror('b', { kind: 'git' }),
      managedMirror('c', { status: { phase: 'Error' } }),
      unmanagedMirror('d'),
    ];
    const names = (kind: string, phase: string) =>
      filterMirrors(mirrors, kind, phase).map((m) => m.name);
    expect(names(FILTER_ALL, FILTER_ALL)).toEqual(['a', 'b', 'c', 'd']);
    expect(names('repo', FILTER_ALL)).toEqual(['a', 'c', 'd']);
    expect(names(FILTER_ALL, 'Ready')).toEqual(['a', 'b']);
    expect(names('repo', 'Ready')).toEqual(['a']);
  });
});

describe('volumeSummary', () => {
  it('shows used and total size', () => {
    expect(volumeSummary(mirrorVolume())).toBe(
      `512 GiB used / ${(2048).toLocaleString()} GiB total`
    );
  });

  it('handles values that are missing on their own', () => {
    const total = `${(2048).toLocaleString()} GiB total`;
    expect(volumeSummary(mirrorVolume({ status: { phase: 'Ready' } }))).toBe(
      `usage not reported yet / ${total}`
    );
    // The API leaves out usedBytes when it is 0.
    expect(
      volumeSummary(
        mirrorVolume({ status: { phase: 'Ready', usageReportedAt: '2026-12-20T03:00:00Z' } })
      )
    ).toBe(`0 GiB used / ${total}`);
    expect(
      volumeSummary(mirrorVolume({ actualCapacityGb: null, status: { usedBytes: 1.5 * GIB } }))
    ).toBe(`${(1.5).toLocaleString()} GiB used / total size not known yet`);
  });

  it('names a volume that is not ready', () => {
    const at = (phase: string) =>
      volumeSummary(mirrorVolume({ actualCapacityGb: null, status: { phase } }));
    expect(at('Provisioning')).toBe(
      'usage not reported yet / total size not known yet (Provisioning)'
    );
    expect(at('Moving')).toContain('(Moving)');
    expect(at('Destroyed')).toBe('destroyed');
  });
});
