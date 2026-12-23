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
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import { managedMirror } from '../../test/storageMirrorFixture';
import { MirrorApiError } from './api';
import {
  createMirrorBody,
  mirrorFormValues,
  mirrorPatch,
  refusedField,
  validateMirrorForm,
  type MirrorFormValues,
} from './mirrorFormLogic';

const form = (values: Partial<MirrorFormValues> = {}) => ({
  ...mirrorFormValues(null),
  name: 'aosp',
  ...values,
});
const git = (values: Partial<MirrorFormValues> = {}) =>
  form({ kind: 'git', gitUrl: 'https://git.example.com/a.git', ...values });
const wrong = (values: MirrorFormValues, initial: MirrorFormValues | null = null) =>
  Object.keys(validateMirrorForm(values, initial));

describe('validateMirrorForm', () => {
  it('accepts a name alone for a repo mirror, because the module has defaults', () => {
    expect(wrong(form())).toEqual([]);
    expect(wrong(git())).toEqual([]);
  });

  it.each<[keyof MirrorFormValues, string[], string[]]>([
    ['name', ['a', 'a-1', 'a'.repeat(63)], ['', 'A', '-a', 'a-', 'a_b', 'a.b', 'a'.repeat(64)]],
    ['directory', ['', 'A_b.c', 'x'.repeat(100)], ['.a', 'a/b', 'metadata.yaml', 'x'.repeat(101)]],
    [
      'manifestUrl',
      ['', 'https://a.example/m', 'https://user@a.example/m'],
      ['http://a.example', 'https://', 'https://u:secret@a.example/m', 'https://a b'],
    ],
    ['syncJobs', ['', '1', '16'], ['0', '-1', '1.5', 'x', '3000000000']],
    [
      'syncTimeout',
      ['', '6h', '90m', '1h30m', '2d', '1.5h', '3600'],
      ['0', '0h', '-1h', '1d2h', 'x', '6 h'],
    ],
    ['firstRunSyncTimeout', ['', '30h'], ['0', 'long']],
  ])('checks %s', (field, good, bad) => {
    good.forEach((value) => expect(wrong(form({ [field]: value })), value).toEqual([]));
    bad.forEach((value) => expect(wrong(form({ [field]: value })), value).toEqual([field]));
  });

  it('checks the fields of a git mirror only for that kind', () => {
    expect(wrong(git({ gitUrl: '' }))).toEqual(['gitUrl']);
    expect(wrong(git({ credentialsSecretName: 'other' }))).toEqual(['credentialsSecretName']);
    expect(wrong(git({ credentialsSecretName: 'storage-mirror-git-' }))).toEqual([
      'credentialsSecretName',
    ]);
    expect(wrong(git({ credentialsSecretName: 'storage-mirror-git-a' }))).toEqual([]);
    expect(wrong(git({ manifestUrl: 'x', syncJobs: 'x' }))).toEqual([]);
    expect(wrong(form({ gitUrl: 'x', credentialsSecretName: 'x' }))).toEqual([]);
  });

  it('checks a cron expression only when it is used', () => {
    const cron = (text: string, schedule = 'cron') => wrong(form({ schedule, cron: text }));
    expect(cron('0 3 * * 1-5')).toEqual([]);
    expect(cron('0 3 * * THU')).toEqual([]);
    expect(cron('@daily')).toEqual([]);
    expect(cron('')).toEqual(['cron']);
    expect(cron('0 3 * *')).toEqual(['cron']);
    expect(cron('H 3 * * *')).toEqual(['cron']);
    expect(cron('H/15 * * * *')).toEqual(['cron']);
    expect(cron('bad', 'None')).toEqual([]);
  });

  it('leaves stored values alone and checks changed ones', () => {
    const initial = mirrorFormValues(
      managedMirror('aosp', {
        spec: { kind: 'Repo', syncTimeout: 'odd', schedule: 'odd', repo: { syncJobs: 4 } },
      })
    );
    expect(wrong(initial, initial)).toEqual([]);
    expect(wrong({ ...initial, syncTimeout: 'other', cron: 'other' }, initial)).toEqual([
      'cron',
      'syncTimeout',
    ]);
    expect(wrong({ ...initial, syncJobs: '' }, initial)).toEqual(['syncJobs']);
  });
});

describe('createMirrorBody', () => {
  it('leaves out what is empty', () => {
    expect(createMirrorBody(form({ name: ' aosp ' }))).toEqual({
      name: 'aosp',
      kind: 'repo',
      repo: {},
      lfs: 'Inherit',
      schedule: 'Inherit',
    });
  });

  it('sends every field of a repo mirror and none of a git mirror', () => {
    expect(
      createMirrorBody(
        form({
          directory: 'dir',
          manifestUrl: 'https://a.example/m',
          manifestRef: 'main',
          manifestFile: 'x.xml',
          syncJobs: '8',
          gitUrl: 'https://left.over',
          lfs: 'Auto',
          schedule: 'cron',
          cron: ' 0 3 * * * ',
          syncTimeout: '20h',
          gc: 'Aggressive',
          firstRunSyncTimeout: '24h',
        })
      )
    ).toEqual({
      name: 'aosp',
      kind: 'repo',
      directory: 'dir',
      repo: {
        manifestUrl: 'https://a.example/m',
        manifestRef: 'main',
        manifestFile: 'x.xml',
        syncJobs: 8,
      },
      lfs: 'Auto',
      schedule: '0 3 * * *',
      syncTimeout: '20h',
      gc: 'Aggressive',
      firstRunSyncTimeout: '24h',
    });
  });

  it('sends the fields of a git mirror', () => {
    const body = createMirrorBody(
      git({ branches: 'main, dev\nrel/1', credentialsSecretName: 'storage-mirror-git-a' })
    );
    expect(body.repo).toBeUndefined();
    expect(body.git).toEqual({
      url: 'https://git.example.com/a.git',
      branches: ['main', 'dev', 'rel/1'],
      credentialsSecretName: 'storage-mirror-git-a',
    });
  });
});

describe('mirrorPatch', () => {
  const repo = mirrorFormValues(
    managedMirror('aosp', {
      spec: {
        kind: 'Repo',
        schedule: '0 3 * * *',
        syncTimeout: '20h',
        repo: { manifestRef: 'main', manifestFile: 'x.xml', syncJobs: 4 },
      },
    })
  );

  it('is empty without a change', () => {
    expect(mirrorPatch(repo, repo)).toEqual({});
  });

  it('holds only the changes; an empty text brings the default back', () => {
    expect(mirrorPatch({ ...repo, manifestRef: '', syncJobs: '6' }, repo)).toEqual({
      manifestRef: '',
      syncJobs: 6,
    });
    expect(mirrorPatch({ ...repo, manifestFile: '', syncTimeout: '', lfs: 'Auto' }, repo)).toEqual({
      manifestFile: '',
      syncTimeout: '',
      lfs: 'Auto',
    });
    expect(mirrorPatch({ ...repo, schedule: 'None' }, repo)).toEqual({ schedule: 'None' });
    expect(mirrorPatch({ ...repo, cron: '0 4 * * *' }, repo)).toEqual({ schedule: '0 4 * * *' });
  });

  it('compares branches as a list and can empty it', () => {
    const initial = mirrorFormValues(
      managedMirror('g', {
        kind: 'git',
        spec: { kind: 'Git', git: { url: 'https://a.example/g', branches: ['main', 'dev'] } },
      })
    );
    expect(mirrorPatch({ ...initial, branches: 'main\ndev' }, initial)).toEqual({});
    expect(mirrorPatch({ ...initial, branches: '' }, initial)).toEqual({ branches: [] });
  });
});

describe('refusedField', () => {
  it.each([
    ['name must be a DNS-1123 label of at most 63 characters', 'name'],
    ['mirror already exists', 'name'],
    ['invalid directory', 'directory'],
    ['directory already used by mirror schedule', 'directory'],
    ['repo.manifestUrl must start with https://', 'manifestUrl'],
    [
      'repo mirror needs manifestUrl and manifestRef (in the request or in StorageMirrorConfig defaults.repo)',
      'manifestUrl',
    ],
    ['git mirrors need git.url starting with https://', 'gitUrl'],
    [
      'git.credentialsSecretName must be a DNS-1123 label starting with storage-mirror-git-',
      'credentialsSecretName',
    ],
    ['schedule: cron "x" never fires', 'cron'],
    ['syncJobs must be at least 1', 'syncJobs'],
    ['lfs must be inherit, disabled, enabled or auto', 'lfs'],
    ['gc: must be None, Auto or Aggressive', 'gc'],
    ['firstRunSyncTimeout: must be a duration greater than zero', 'firstRunSyncTimeout'],
    [
      'StorageMirror.storagemirror.horizon-sdv.io "a" is invalid: spec.directory: Invalid value: "a b"',
      'directory',
    ],
    ['git mirrors need consumers.jenkins.readOnly=true (Jenkins mirror jobs)', undefined],
    ['the volume is being destroyed', undefined],
  ])('%s', (message, field) => {
    expect(refusedField(new MirrorApiError(message, 422))).toBe(field);
    expect(refusedField(new MirrorApiError(message, 409))).toBe(field);
    expect(refusedField(new MirrorApiError(message, 500))).toBeUndefined();
    expect(refusedField(new Error(message))).toBeUndefined();
  });
});
