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
import { MirrorApiError, type CreateMirrorBody, type Mirror, type MirrorPatch } from './api';

// Values, checks and request bodies of the create and edit form. The checks repeat those of the module
// (storage-mirror-module-app internal/api/mirrors.go, internal/dispatch/options.go, api/v1alpha1/types.go), so that most
// mistakes show before a request. The module decides in the end; its refusals are shown at the field they name.

export interface MirrorFormValues {
  name: string;
  kind: 'repo' | 'git';
  directory: string;
  manifestUrl: string;
  manifestRef: string;
  manifestFile: string;
  syncJobs: string;
  gitUrl: string;
  /** Separated by commas, spaces or lines. */
  branches: string;
  credentialsSecretName: string;
  lfs: string;
  /** Inherit, None or SCHEDULE_CRON, which takes the expression from `cron`. */
  schedule: string;
  cron: string;
  syncTimeout: string;
  /** Only for the create run. Empty: the default of the module. */
  gc: string;
  /** Only for the create run. */
  firstRunSyncTimeout: string;
}

export type MirrorField = keyof MirrorFormValues;
export type MirrorFormErrors = Partial<Record<MirrorField, string>>;

export const SCHEDULE_CRON = 'cron';
export const LFS_MODES = ['Inherit', 'Disabled', 'Enabled', 'Auto'];
export const GC_MODES = ['None', 'Auto', 'Aggressive'];
export const CREDENTIALS_PREFIX = 'storage-mirror-git-';

const MAX_INT32 = 2 ** 31 - 1;
const DNS_LABEL = /^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/;
const DIRECTORY = /^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$/;
const NUMBER = String.raw`(\d+(\.\d+)?|\.\d+)`;
/** A number with an optional unit, or a Go duration such as 1h30m. Only the first form knows days. */
const DURATION = new RegExp(`^(${NUMBER}[smhd]?|(${NUMBER}[hms])+)$`);

const EMPTY: MirrorFormValues = {
  name: '',
  kind: 'repo',
  directory: '',
  manifestUrl: '',
  manifestRef: '',
  manifestFile: '',
  syncJobs: '',
  gitUrl: '',
  branches: '',
  credentialsSecretName: '',
  lfs: 'Inherit',
  schedule: 'Inherit',
  cron: '',
  syncTimeout: '',
  gc: '',
  firstRunSyncTimeout: '',
};

/** The values of `mirror`, or those of an empty form. */
export function mirrorFormValues(mirror: Mirror | null): MirrorFormValues {
  if (!mirror) {
    return { ...EMPTY };
  }
  const { spec } = mirror;
  const schedule = spec?.schedule || 'Inherit';
  const isCron = schedule !== 'Inherit' && schedule !== 'None';
  return {
    ...EMPTY,
    name: mirror.name,
    kind: mirror.kind === 'git' ? 'git' : 'repo',
    directory: mirror.directory,
    manifestUrl: spec?.repo?.manifestUrl ?? '',
    manifestRef: spec?.repo?.manifestRef ?? '',
    manifestFile: spec?.repo?.manifestFile ?? '',
    syncJobs: spec?.repo?.syncJobs ? String(spec.repo.syncJobs) : '',
    gitUrl: spec?.git?.url ?? '',
    branches: (spec?.git?.branches ?? []).join(', '),
    credentialsSecretName: spec?.git?.credentialsSecretRef?.name ?? '',
    lfs: spec?.lfs || 'Inherit',
    schedule: isCron ? SCHEDULE_CRON : schedule,
    cron: isCron ? schedule : '',
    syncTimeout: spec?.syncTimeout ?? '',
  };
}

export function branchList(text: string): string[] {
  return text.split(/[\s,]+/).filter((branch) => branch !== '');
}

function scheduleOf(values: MirrorFormValues): string {
  return values.schedule === SCHEDULE_CRON ? values.cron.trim() : values.schedule;
}

function urlError(url: string): string | undefined {
  if (!/^https:\/\/[^/\s]\S*$/.test(url)) {
    return 'Enter a URL that starts with https://.';
  }
  // The URL is shown to everybody who can see the mirror.
  return /^https:\/\/[^/@]*:[^/@]*@/.test(url) ? 'Do not put a password in the URL.' : undefined;
}

/** Undefined for a timeout that the module accepts. */
export function timeoutError(timeout: string): string | undefined {
  return DURATION.test(timeout) && /[1-9]/.test(timeout)
    ? undefined
    : 'Enter a duration greater than zero, for example 6h or 90m.';
}

function cronError(cron: string): string | undefined {
  // A descriptor such as @daily is left to the module.
  if (!cron.startsWith('@') && cron.split(/\s+/).length !== 5) {
    return 'Enter a cron expression with 5 fields: minute, hour, day of month, month, day of week.';
  }
  return /(^|[^A-Za-z])H([^A-Za-z]|$)/.test(cron)
    ? 'H of Jenkins is not supported. Enter a fixed time.'
    : undefined;
}

/**
 * The errors of a form. With `initial`, the values of an existing mirror, only changed values are checked: the module can
 * have stored others than this portal would accept.
 */
export function validateMirrorForm(
  values: MirrorFormValues,
  initial: MirrorFormValues | null
): MirrorFormErrors {
  const errors: MirrorFormErrors = {};
  const check = (field: MirrorField, test: (value: string) => string | undefined) => {
    const value = values[field].trim();
    if (initial && value === initial[field].trim()) {
      return;
    }
    const error = test(value);
    if (error) {
      errors[field] = error;
    }
  };
  const optional = (test: (value: string) => string | undefined) => (value: string) =>
    value === '' ? undefined : test(value);

  if (!initial) {
    check('name', (v) =>
      DNS_LABEL.test(v)
        ? undefined
        : 'Use 1 to 63 lower case letters, digits and hyphens. Start and end with a letter or digit.'
    );
    check(
      'directory',
      optional((v) =>
        DIRECTORY.test(v) && v !== 'metadata.yaml'
          ? undefined
          : 'Use up to 100 letters, digits, dots, hyphens and underscores. Start with a letter or digit.'
      )
    );
    check('firstRunSyncTimeout', optional(timeoutError));
  }
  if (values.kind === 'repo') {
    if (!initial) {
      check('manifestUrl', optional(urlError));
    }
    check('syncJobs', (v) => {
      if (v === '') {
        // The API has no value that brings the default back.
        return initial ? 'A number that is set cannot be removed, only changed.' : undefined;
      }
      return /^\d+$/.test(v) && Number(v) >= 1 && Number(v) <= MAX_INT32
        ? undefined
        : 'Enter a whole number of at least 1.';
    });
  } else if (!initial) {
    check('gitUrl', urlError);
    check(
      'credentialsSecretName',
      optional((v) =>
        DNS_LABEL.test(v) && v.startsWith(CREDENTIALS_PREFIX) && v !== CREDENTIALS_PREFIX
          ? undefined
          : `Enter the name of a Secret that starts with ${CREDENTIALS_PREFIX}.`
      )
    );
  }
  if (values.schedule === SCHEDULE_CRON) {
    check('cron', cronError);
  }
  check('syncTimeout', optional(timeoutError));
  return errors;
}

/** Body of a create request. Empty fields are left out, so that the module uses its defaults. */
export function createMirrorBody(values: MirrorFormValues): CreateMirrorBody {
  const set = (field: MirrorField, key: string = field) => {
    const value = values[field].trim();
    return value === '' ? {} : { [key]: value };
  };
  const branches = branchList(values.branches);
  return {
    name: values.name.trim(),
    kind: values.kind,
    ...set('directory'),
    ...(values.kind === 'repo'
      ? {
          repo: {
            ...set('manifestUrl'),
            ...set('manifestRef'),
            ...set('manifestFile'),
            ...(values.syncJobs.trim() !== '' && { syncJobs: Number(values.syncJobs) }),
          },
        }
      : {
          git: {
            url: values.gitUrl.trim(),
            ...(branches.length > 0 && { branches }),
            ...set('credentialsSecretName'),
          },
        }),
    lfs: values.lfs,
    schedule: scheduleOf(values),
    ...set('syncTimeout'),
    ...set('gc'),
    ...set('firstRunSyncTimeout'),
  };
}

/** The changed values only, so that a change somebody else made meanwhile to another field stays. */
export function mirrorPatch(values: MirrorFormValues, initial: MirrorFormValues): MirrorPatch {
  const patch: MirrorPatch = {};
  const changed = (field: MirrorField) => values[field].trim() !== initial[field].trim();
  if (values.kind === 'repo') {
    if (changed('manifestRef')) {
      patch.manifestRef = values.manifestRef.trim();
    }
    if (changed('manifestFile')) {
      patch.manifestFile = values.manifestFile.trim();
    }
    if (changed('syncJobs')) {
      patch.syncJobs = Number(values.syncJobs);
    }
  } else {
    const branches = branchList(values.branches);
    if (branches.join() !== branchList(initial.branches).join()) {
      patch.branches = branches;
    }
  }
  if (changed('lfs')) {
    patch.lfs = values.lfs;
  }
  if (scheduleOf(values) !== scheduleOf(initial)) {
    patch.schedule = scheduleOf(values);
  }
  if (changed('syncTimeout')) {
    patch.syncTimeout = values.syncTimeout.trim();
  }
  return patch;
}

/** Which field a refusal is about, by the texts of the module and of the Kubernetes API. The first match counts. */
const REFUSED_FIELDS: [pattern: RegExp, field: MirrorField][] = [
  [/^name must|^mirror already exists|metadata\.name/, 'name'],
  [/credentialsSecret/, 'credentialsSecretName'],
  [/^gc:/, 'gc'],
  [/^firstRunSyncTimeout:/, 'firstRunSyncTimeout'],
  [/^schedule:|spec\.schedule/, 'cron'],
  [/^invalid lfs|^lfs must|spec\.lfs/, 'lfs'],
  [/^invalid directory|^directory |spec\.directory/, 'directory'],
  [/^syncJobs|spec\.repo\.syncJobs/, 'syncJobs'],
  [/^repo mirror needs manifestUrl|repo\.manifestUrl/, 'manifestUrl'],
  [/^git mirrors? needs? git\.url|spec\.git\.url/, 'gitUrl'],
];

/** The field that a refused request (422, or a 409 for a name or directory in use) names; undefined for none. */
export function refusedField(error: unknown): MirrorField | undefined {
  if (!(error instanceof MirrorApiError) || (error.status !== 422 && error.status !== 409)) {
    return undefined;
  }
  return REFUSED_FIELDS.find(([pattern]) => pattern.test(error.message))?.[1];
}
