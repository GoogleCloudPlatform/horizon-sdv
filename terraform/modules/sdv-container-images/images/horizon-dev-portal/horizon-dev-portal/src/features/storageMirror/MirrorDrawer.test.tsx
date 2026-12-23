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
import { act, fireEvent, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { portalAccess } from '../../test/portalAccessFixture';
import { renderRouted } from '../../test/render';
import {
  managedMirror,
  mirrorList,
  mirrorVolume,
  unmanagedMirror,
} from '../../test/storageMirrorFixture';
import { apiHorizon } from '../../utils/api';
import type { PortalAccess } from '../../utils/portalAccess';
import type { Mirror } from './api';
import { mirrorFacts, progressFacts } from './mirrorDetailLogic';
import { MirrorsTab } from './MirrorsTab';

const accessBox = vi.hoisted(() => ({ current: null as PortalAccess | null }));

vi.mock('../../rbac/AccessProvider', () => ({
  usePortalAccess: () => accessBox.current,
}));

vi.mock('../../utils/api', () => ({
  apiHorizon: vi.fn(),
}));

const BASE = '/v1/storage-mirror/mirrors';
const STATUS = `${BASE}/aosp/status`;
const RUNS = `${BASE}/aosp/runs`;
const WORKFLOW = '/v1/workflows/aosp-2';

type Answer = () => Response | Promise<Response>;

const json =
  (body: unknown, status = 200): Answer =>
  () =>
    new Response(JSON.stringify(body), { status });

const lastRun = {
  workflowName: 'aosp-1',
  template: 'storage-mirror-sync',
  phase: 'Succeeded',
  startedAt: '2026-12-20T02:00:00Z',
  finishedAt: '2026-12-20T03:00:00Z',
};
const currentRun = {
  workflowName: 'aosp-2',
  template: 'storage-mirror-sync',
  phase: 'Running',
  progress: {
    phase: 'fetch',
    state: 'running',
    overallPercent: 41,
    projectsDone: 500,
    projectsTotal: 1000,
    currentProject: 'platform/art',
    elapsedSeconds: 3900,
    etaSeconds: 90,
  },
};
const idle = { mirror: 'aosp', phase: 'Ready', lastRun };
const syncing = { mirror: 'aosp', phase: 'Syncing', currentRun, lastRun };

describe('MirrorDrawer', () => {
  let answers: Record<string, Answer>;

  const requests = (path: string) =>
    vi.mocked(apiHorizon).mock.calls.filter(([called]) => called === path).length;
  const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
  const open = async (status: unknown, role = 'viewer', mirror: Mirror = managedMirror('aosp')) => {
    accessBox.current = portalAccess(role);
    answers[BASE] = json(mirrorList(mirror));
    answers[STATUS] = json(status);
    renderRouted(<MirrorsTab />);
    await advance(0);
    fireEvent.click(screen.getByRole('button', { name: mirror.name }));
    await advance(0);
  };
  const drawer = () => screen.getByRole('dialog', { name: 'aosp' });
  const section = (name: string) => within(drawer()).getByRole('region', { name });
  const argo = () => screen.queryByRole('link', { name: 'Open in Argo Workflows' });

  beforeEach(() => {
    vi.useFakeTimers();
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    answers = {
      '/v1/storage-mirror/volume': json(mirrorVolume()),
      [RUNS]: json({ mirror: 'aosp', items: [lastRun] }),
      [WORKFLOW]: json({ name: 'aosp-2', namespace: 'dev-workflows' }),
    };
    vi.mocked(apiHorizon).mockReset();
    vi.mocked(apiHorizon).mockImplementation(async (path) => answers[path]());
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  it('shows the progress of an active run and follows it every 5 s', async () => {
    await open(syncing);
    const state = section('State');
    expect(state).toHaveTextContent('Sync: Fetching41%');
    expect(state).toHaveTextContent('Projects500 of 1,000');
    expect(state).toHaveTextContent('Current projectplatform/art');
    expect(state).toHaveTextContent('Elapsed1h 5m');
    expect(state).toHaveTextContent('Left in this phaseabout 1m 30s');
    expect(within(state).getByRole('progressbar')).toHaveAttribute('aria-valuenow', '41');
    expect(requests(RUNS)).toBe(1);
    await advance(5_000);
    expect(requests(STATUS)).toBe(2);
    expect(requests(RUNS)).toBe(1);
  });

  it('loads the runs again when the run has ended, and then asks less often', async () => {
    await open(syncing);
    const failed = {
      ...currentRun,
      phase: 'Failed',
      message: 'exit code 1',
      progress: undefined,
      startedAt: '2026-12-21T02:00:00Z',
      finishedAt: '2026-12-21T02:01:30Z',
    };
    answers[STATUS] = json({ mirror: 'aosp', phase: 'Error', lastRun: failed });
    answers[RUNS] = json({ mirror: 'aosp', items: [failed, lastRun] });
    await advance(5_000);
    expect(within(section('State')).queryByRole('progressbar')).toBeNull();
    expect(section('State')).toHaveTextContent('Sync ended with Failed: exit code 1');
    const rows = within(section('Runs')).getAllByRole('row');
    expect(rows).toHaveLength(3);
    expect(rows[1]).toHaveTextContent(/^Failed.*1m 30s.*aosp-2exit code 1$/);
    const polls = requests(STATUS);
    await advance(10_000);
    expect(requests(STATUS)).toBe(polls);
    await advance(5_000);
    expect(requests(STATUS)).toBe(polls + 1);
  });

  it('shows a pending request with the cause why it has no run', async () => {
    await open({
      ...idle,
      pendingRequestId: 'r1',
      conditions: [
        {
          type: 'Dispatched',
          status: 'False',
          reason: 'DispatchFailed',
          message: 'webhook is down',
        },
      ],
    });
    expect(within(section('State')).getByText('Request pending')).toBeInTheDocument();
    expect(section('State')).toHaveTextContent(
      'The last request has no run (DispatchFailed): webhook is down'
    );
    expect(section('Conditions')).toHaveTextContent('False, DispatchFailed: webhook is down');
    await advance(5_000);
    expect(requests(STATUS)).toBe(2);
  });

  it('shows a run without progress and a first sync without runs', async () => {
    answers[RUNS] = json({ mirror: 'aosp', current: {}, items: null });
    await open({
      mirror: 'aosp',
      phase: 'Initializing',
      currentRun: { workflowName: 'aosp-2', template: 'storage-mirror-create', phase: 'Pending' },
    });
    expect(section('State')).toHaveTextContent('First sync is active and has not reported');
    expect(section('State')).toHaveTextContent('Last successful sync: Never');
    expect(section('Runs')).toHaveTextContent('No run has ended yet.');
  });

  it('shows the last sync of the catalog for an imported mirror without runs', async () => {
    answers[RUNS] = json({ mirror: 'aosp', items: null });
    const imported = managedMirror('aosp', {
      status: { phase: 'Ready' },
      catalog: { last_successful_sync_time_rfc3339: '2026-12-19T03:00:00Z' },
    });
    await open(
      { mirror: 'aosp', phase: 'Ready', lastSuccessfulSyncTime: null },
      'viewer',
      imported
    );
    expect(section('State')).toHaveTextContent(
      `Last successful sync: ${new Date('2026-12-19T03:00:00Z').toLocaleString()}`
    );
  });

  describe('Argo link', () => {
    it('leads to the active run with the capability', async () => {
      await open(syncing, 'developer');
      expect(argo()?.getAttribute('href')).toMatch(
        /\/workflows\/workflows\/dev-workflows\/aosp-2$/
      );
      await advance(5_000);
      expect(requests(WORKFLOW)).toBe(1);
    });

    it('is neither shown nor prepared without the capability', async () => {
      await open(syncing, 'viewer');
      expect(argo()).toBeNull();
      expect(requests(WORKFLOW)).toBe(0);
    });

    it('is missing when the run was cleaned up', async () => {
      answers[WORKFLOW] = json({ error: 'not found' }, 404);
      await open(syncing, 'developer');
      expect(argo()).toBeNull();
    });
  });

  it('keeps the last state after a failure and says when the mirror is gone', async () => {
    await open(syncing);
    answers[STATUS] = json({ error: 'down' }, 502);
    await advance(5_000);
    expect(drawer()).toHaveTextContent('Could not load the state: down');
    expect(section('State')).toHaveTextContent('41%');
    answers[STATUS] = json({ detail: 'not found' }, 404);
    await advance(5_000);
    expect(drawer()).toHaveTextContent('This mirror does not exist any more.');
  });

  it('stops asking after it is closed', async () => {
    await open(syncing);
    fireEvent.click(screen.getByRole('button', { name: 'Close the details' }));
    await advance(1_000);
    expect(screen.queryByRole('dialog')).toBeNull();
    const polls = requests(STATUS);
    await advance(20_000);
    expect(requests(STATUS)).toBe(polls);
  });

  it('shows the catalog entry of an unmanaged directory without a status call', async () => {
    await open(null, 'admin', unmanagedMirror('old', { repo_url: 'https://a.example/m' }));
    expect(screen.getByRole('dialog', { name: 'old' })).toHaveTextContent(
      'repo_urlhttps://a.example/m'
    );
    expect(requests(`${BASE}/old/status`)).toBe(0);
  });

  it('opens with a click on the row, but not with its buttons and checkbox', async () => {
    accessBox.current = portalAccess('admin');
    answers[BASE] = json(mirrorList(managedMirror('aosp')));
    answers[STATUS] = json(idle);
    renderRouted(<MirrorsTab />);
    await advance(0);
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select aosp' }));
    fireEvent.click(screen.getByRole('button', { name: 'Edit aosp' }));
    await advance(0);
    expect(screen.queryByRole('dialog', { name: 'aosp' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await advance(1_000);
    fireEvent.click(screen.getByText('Inherited'));
    await advance(0);
    expect(drawer()).toBeInTheDocument();
  });
});

describe('facts', () => {
  const value = (facts: [string, string][], label: string) =>
    facts.find(([name]) => name === label)?.[1];

  it('names the numbers of a git run', () => {
    const facts = progressFacts('git', {
      objectsReceived: 10,
      objectsTotal: 40,
      attempt: 2,
      maxAttempts: 3,
      lfsObjectsTotal: 5,
    });
    expect(facts).toEqual([
      ['Objects', '10 of 40'],
      ['Refs updated', '0'],
      ['LFS objects', '0 of 5'],
      ['Attempt', '2 of 3'],
    ]);
  });

  it('names no numbers without a report of the agent', () => {
    expect(progressFacts('repo', { projectsDone: 0, projectsTotal: 1, stale: true })).toEqual([]);
  });

  it('shows settings and says where the default applies', () => {
    const facts = mirrorFacts(
      managedMirror('g', {
        kind: 'git',
        spec: {
          kind: 'Git',
          schedule: '0 3 * * *',
          suspend: true,
          git: { url: 'https://a.example/g', branches: ['main', 'dev'] },
        },
      })
    );
    expect(value(facts, 'Git URL')).toBe('https://a.example/g');
    expect(value(facts, 'Branches')).toBe('main, dev');
    expect(value(facts, 'Sync timeout')).toBe('Default of the module');
    expect(value(facts, 'Suspended')).toBe('Yes');
    expect(value(mirrorFacts(managedMirror('r')), 'Manifest URL')).toBe('Default of the module');
  });
});
