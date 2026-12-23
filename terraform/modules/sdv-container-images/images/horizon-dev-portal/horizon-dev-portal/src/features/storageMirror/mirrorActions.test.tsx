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
import { MirrorsTab } from './MirrorsTab';

const accessBox = vi.hoisted(() => ({ current: null as PortalAccess | null }));

vi.mock('../../rbac/AccessProvider', () => ({
  usePortalAccess: () => accessBox.current,
}));

vi.mock('../../utils/api', () => ({
  apiHorizon: vi.fn(),
}));

const BASE = '/v1/storage-mirror';
const LIST = `GET ${BASE}/mirrors`;
const SYNC = `POST ${BASE}/mirrors/aosp/sync`;
const CANCEL = `POST ${BASE}/mirrors/aosp/sync/cancel`;
const PATCH = `PATCH ${BASE}/mirrors/aosp`;
const BATCH = `POST ${BASE}/syncs`;
const PROGRESS = `GET ${BASE}/syncs/b1`;

type Answer = () => Response | Promise<Response>;

const json =
  (body: unknown, status = 200): Answer =>
  () =>
    new Response(JSON.stringify(body), { status });

const progress = (aggregate: Record<string, unknown>, mirrors: unknown[] = []) =>
  json({
    batchId: 'b1',
    aggregate: { total: 2, running: 0, succeeded: 0, failed: 0, missing: 0, ...aggregate },
    mirrors,
  });

const running = (name: string) =>
  managedMirror(name, {
    status: {
      phase: 'Syncing',
      currentRun: { workflowName: `${name}-2`, template: 'storage-mirror-sync', phase: 'Running' },
    },
  });
const suspended = (name: string) =>
  managedMirror(name, { spec: { kind: 'Repo', schedule: 'Inherit', suspend: true } });
const git = (name: string) => managedMirror(name, { kind: 'git', spec: { kind: 'Git' } });

describe('mirror actions', () => {
  let answers: Record<string, Answer>;

  const key = ([path, init]: [string, RequestInit?]) => `${init?.method ?? 'GET'} ${path}`;
  const requests = (name: string) =>
    vi.mocked(apiHorizon).mock.calls.filter((call) => key(call) === name);
  const body = (name: string) => JSON.parse(String(requests(name)[0][1]?.body));
  const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
  const renderTab = async (items: Mirror[], role = 'admin') => {
    accessBox.current = portalAccess(role);
    answers[LIST] = json(mirrorList(...items));
    renderRouted(<MirrorsTab />);
    await advance(0);
  };
  const button = (name: string) => screen.getByRole('button', { name });
  const click = async (name: string) => {
    fireEvent.click(button(name));
    await advance(0);
  };
  const select = (name: string) => fireEvent.click(screen.getByRole('checkbox', { name }));
  const strip = () => screen.getByRole('status', { name: 'Batch sync' });

  beforeEach(() => {
    vi.useFakeTimers();
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    answers = {
      [`GET ${BASE}/volume`]: json(mirrorVolume()),
      [SYNC]: json({ mirror: 'aosp', requestId: 'r1' }, 202),
      [CANCEL]: json({ mirror: 'aosp', runId: 'aosp-2', status: 'stopping' }, 202),
      [PATCH]: json({ name: 'aosp' }),
      [`GET ${BASE}/mirrors/aosp/status`]: json({ mirror: 'aosp', pendingRequestId: 'r1' }),
      [BATCH]: json(
        {
          batchId: 'b1',
          results: [
            { mirror: 'aosp', requestId: 'r1' },
            { mirror: 'two', requestId: 'r2' },
          ],
        },
        202
      ),
      [PROGRESS]: progress({ state: 'running', running: 2 }),
    };
    vi.mocked(apiHorizon).mockReset();
    vi.mocked(apiHorizon).mockImplementation(async (path, init) => answers[key([path, init])]());
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  it('offers nothing to a developer', async () => {
    await renderTab([managedMirror('aosp'), running('busy')], 'developer');
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
    expect(screen.queryByRole('button', { name: /^(Sync|Cancel|Suspend|Resume)/ })).toBeNull();
  });

  it('offers per row only what can work there', async () => {
    await renderTab([
      managedMirror('aosp'),
      running('busy'),
      suspended('off'),
      managedMirror('leaving', {
        status: { phase: 'Deleting', currentRun: { workflowName: 'd' } },
      }),
      unmanagedMirror('old'),
    ]);
    const labels = (name: string) =>
      within(screen.getByText(name).closest('tr')!)
        .queryAllByRole('button')
        .map((b) => b.getAttribute('aria-label'))
        // The name itself is a button too.
        .filter((label) => label !== null);
    expect(labels('aosp')).toEqual([
      'Sync aosp',
      'Suspend aosp',
      'Edit aosp',
      'Delete aosp and keep its data',
      'Delete aosp with its data',
    ]);
    expect(labels('busy')).toEqual([
      'Cancel the sync of busy',
      'Suspend busy',
      'Edit busy',
      'Delete busy and keep its data',
      'Delete busy with its data',
    ]);
    expect(labels('off')).toEqual([
      'Resume off',
      'Edit off',
      'Delete off and keep its data',
      'Delete off with its data',
    ]);
    expect(labels('leaving')).toEqual([]);
    expect(labels('old')).toEqual(['Import old']);
    expect(
      screen
        .getAllByRole('checkbox')
        .filter((c) => !(c as HTMLInputElement).disabled)
        .map((c) => c.getAttribute('aria-label'))
    ).toEqual(['Select all shown mirrors', 'Select aosp', 'Select busy', 'Select directory old']);
  });

  describe('one mirror', () => {
    it('sends one sync with its timeout and shows it as pending', async () => {
      await renderTab([managedMirror('aosp')]);
      await click('Sync aosp');
      fireEvent.change(screen.getByRole('textbox', { name: 'Timeout' }), {
        target: { value: '30h' },
      });
      const start = button('Start sync');
      fireEvent.click(start);
      fireEvent.click(start);
      await advance(1000);
      expect(requests(SYNC)).toHaveLength(1);
      expect(body(SYNC)).toEqual({ syncTimeout: '30h' });
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(screen.getByText('Request pending')).toBeInTheDocument();
    });

    it('sends no wrong timeout', async () => {
      await renderTab([managedMirror('aosp')]);
      await click('Sync aosp');
      const field = screen.getByRole('textbox', { name: 'Timeout' });
      fireEvent.change(field, { target: { value: 'soon' } });
      await click('Start sync');
      expect(field).toBeInvalid();
      expect(requests(SYNC)).toHaveLength(0);
    });

    it('says when it joined another run', async () => {
      answers[SYNC] = json(
        {
          mirror: 'aosp',
          requestId: 'r0',
          runId: 'aosp-1',
          detail: 'a run is already active; not applied: syncTimeout',
        },
        202
      );
      await renderTab([managedMirror('aosp')]);
      await click('Sync aosp');
      await click('Start sync');
      await advance(1000);
      expect(
        screen.getByText('aosp: a run is already active; not applied: syncTimeout')
      ).toBeInTheDocument();
      expect(screen.queryByText('Request pending')).toBeNull();
    });

    it('keeps a refusal and an unclear end in the dialog', async () => {
      answers[SYNC] = json({ mirror: 'aosp', detail: 'mirror is suspended' }, 409);
      await renderTab([managedMirror('aosp')]);
      await click('Sync aosp');
      await click('Start sync');
      expect(screen.getByRole('alert')).toHaveTextContent(/^mirror is suspended$/);
      answers[SYNC] = json({ error: 'bad gateway' }, 502);
      await click('Start sync');
      expect(screen.getByRole('alert')).toHaveTextContent(/not known whether a sync was requested/);
    });
  });

  describe('several mirrors', () => {
    it('syncs the selected mirrors that are shown', async () => {
      await renderTab([managedMirror('aosp'), managedMirror('two'), git('three')]);
      expect(button('Sync selected')).toBeDisabled();
      select('Select all shown mirrors');
      fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Kind' }));
      fireEvent.click(screen.getByRole('option', { name: 'Repo' }));
      await advance(1000);
      await click('Sync selected (2)');
      expect(screen.getByRole('dialog')).toHaveTextContent('2 mirrors: aosp, two.');
      await click('Start sync');
      expect(body(BATCH)).toEqual({ mirrors: ['aosp', 'two'] });
      await advance(1000);
      expect(button('Sync selected')).toBeDisabled();
    });

    it('syncs all repo mirrors by default, and every kind on request', async () => {
      await renderTab([managedMirror('aosp'), suspended('off'), git('three')]);
      await click('Sync all');
      expect(screen.getByRole('dialog')).toHaveTextContent('1 mirror: aosp.');
      await click('Start sync');
      expect(body(BATCH)).toEqual({ all: true, kinds: ['repo'] });
      await advance(1000);
      vi.mocked(apiHorizon).mockClear();
      await click('Sync all');
      fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Kinds' }));
      fireEvent.click(screen.getByRole('option', { name: 'All kinds' }));
      await advance(1000);
      expect(screen.getByRole('dialog')).toHaveTextContent('2 mirrors: aosp, three.');
      await click('Start sync');
      expect(body(BATCH)).toEqual({ all: true });
    });

    it('keeps the directories that are selected for an import', async () => {
      await renderTab([managedMirror('aosp'), managedMirror('two'), unmanagedMirror('old')]);
      select('Select all shown mirrors');
      await click('Sync selected (2)');
      await click('Start sync');
      await advance(1000);
      expect(button('Sync selected')).toBeDisabled();
      expect(button('Import selected (1)')).toBeEnabled();
    });

    it('waits for the list before all mirrors can be synced', async () => {
      accessBox.current = portalAccess('admin');
      answers[LIST] = json({ error: 'down' }, 502);
      renderRouted(<MirrorsTab />);
      await advance(0);
      expect(button('Sync all')).toBeDisabled();
    });

    const start = async () => {
      await renderTab([managedMirror('aosp'), managedMirror('two')]);
      await click('Sync all');
      await click('Start sync');
      await advance(1000);
    };

    it('shows the progress until the end, then stops asking and loads the list', async () => {
      await start();
      expect(strip()).toHaveTextContent('0 succeeded, 0 failed, 2 running or waiting');
      answers[PROGRESS] = progress({ state: 'running', running: 1, failed: 1 }, [
        { name: 'two', phase: 'Failed', result: 'failed', message: 'exit code 1' },
      ]);
      await advance(10_000);
      expect(strip()).toHaveTextContent('two: Failed: exit code 1');
      expect(within(strip()).getByRole('progressbar')).toHaveAttribute('aria-valuenow', '50');
      answers[PROGRESS] = progress({ state: 'failed', failed: 1, succeeded: 1 });
      const loads = requests(LIST).length;
      await advance(9_500);
      expect(strip()).toHaveTextContent('1 succeeded, 1 failed.');
      expect(requests(LIST).length).toBeGreaterThan(loads);
      const polls = requests(PROGRESS).length;
      answers[PROGRESS] = progress({ state: 'running', running: 2 });
      await advance(30_000);
      expect(requests(PROGRESS)).toHaveLength(polls);
      expect(strip()).toHaveTextContent('1 succeeded, 1 failed.');
      fireEvent.click(within(strip()).getByRole('button', { name: 'Close' }));
      expect(screen.queryByRole('status', { name: 'Batch sync' })).toBeNull();
    });

    it('goes on after a failed call and ends when the batch is gone', async () => {
      await start();
      answers[PROGRESS] = json({ error: 'down' }, 502);
      await advance(10_000);
      expect(strip()).toHaveTextContent('2 running or waiting');
      expect(strip()).toHaveTextContent('Could not load the progress: down');
      answers[PROGRESS] = json({ detail: 'batch not found or expired' }, 404);
      await advance(10_000);
      expect(strip()).toHaveTextContent('The result is no longer available');
      const polls = requests(PROGRESS).length;
      await advance(30_000);
      expect(requests(PROGRESS)).toHaveLength(polls);
    });

    it('names the causes when no mirror could be synced', async () => {
      answers[BATCH] = json({ results: [{ mirror: 'aosp', detail: 'mirror not found' }] }, 202);
      await start();
      expect(screen.getByRole('alert')).toHaveTextContent('aosp: mirror not found');
      expect(screen.queryByRole('status', { name: 'Batch sync' })).toBeNull();
    });
  });

  describe('cancel and suspend', () => {
    it('cancels only after a confirmation, once', async () => {
      await renderTab([running('aosp')]);
      await click('Cancel the sync of aosp');
      await click('Keep running');
      await advance(1000);
      expect(requests(CANCEL)).toHaveLength(0);
      await click('Cancel the sync of aosp');
      await click('Cancel sync');
      await advance(1000);
      expect(requests(CANCEL)).toHaveLength(1);
      // The run needs some time to stop.
      expect(button('Cancel the sync of aosp')).toHaveAttribute('aria-disabled', 'true');
      fireEvent.click(button('Cancel the sync of aosp'));
      expect(screen.queryByRole('dialog')).toBeNull();
    });

    it('shows a refused cancel and can try again', async () => {
      answers[CANCEL] = json({ detail: 'no active run' }, 409);
      await renderTab([running('aosp')]);
      await click('Cancel the sync of aosp');
      await click('Cancel sync');
      await advance(1000);
      expect(screen.getByRole('alert')).toHaveTextContent('Cancel the sync of aosp: no active run');
      expect(button('Cancel the sync of aosp')).toHaveAttribute('aria-disabled', 'false');
    });

    it('says when it is not known whether a request had an effect', async () => {
      answers[PATCH] = json({ error: 'bad gateway' }, 502);
      await renderTab([managedMirror('aosp')]);
      await click('Suspend aosp');
      expect(screen.getByRole('alert')).toHaveTextContent(
        /^Suspend aosp: .*bad gateway.*not known whether it had an effect/
      );
    });

    it('suspends and resumes with one request each', async () => {
      await renderTab([managedMirror('aosp')]);
      answers[LIST] = json(mirrorList(suspended('aosp')));
      const suspend = button('Suspend aosp');
      fireEvent.click(suspend);
      fireEvent.click(suspend);
      await advance(0);
      expect(requests(PATCH)).toHaveLength(1);
      expect(body(PATCH)).toEqual({ suspend: true });
      vi.mocked(apiHorizon).mockClear();
      await click('Resume aosp');
      expect(body(PATCH)).toEqual({ suspend: false });
    });
  });
});
