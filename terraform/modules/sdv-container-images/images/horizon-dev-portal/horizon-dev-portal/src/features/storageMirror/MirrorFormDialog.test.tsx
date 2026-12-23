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

const BASE = '/v1/storage-mirror/mirrors';
const LIST = `GET ${BASE}`;
const CREATE = `POST ${BASE}`;
const EDIT = `PATCH ${BASE}/aosp`;
const STATUS = `GET ${BASE}/new/status`;

type Answer = () => Response | Promise<Response>;

const json =
  (body: unknown, status = 200): Answer =>
  () =>
    new Response(JSON.stringify(body), { status });

describe('MirrorFormDialog', () => {
  let answers: Record<string, Answer>;

  const key = ([path, init]: [string, RequestInit?]) => `${init?.method ?? 'GET'} ${path}`;
  const requests = (name: string) =>
    vi.mocked(apiHorizon).mock.calls.filter((call) => key(call) === name);
  const body = (name: string) => JSON.parse(String(requests(name)[0][1]?.body));
  const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
  const renderTab = async (role = 'admin', ...items: Mirror[]) => {
    accessBox.current = portalAccess(role);
    answers[LIST] = json(mirrorList(...items));
    renderRouted(<MirrorsTab />);
    await advance(0);
  };
  const click = async (name: string) => {
    fireEvent.click(screen.getByRole('button', { name }));
    await advance(0);
  };
  const box = (name: string) => screen.getByRole('textbox', { name });
  const type = (name: string, value: string) => fireEvent.change(box(name), { target: { value } });
  const choose = (name: string, option: string) => {
    fireEvent.mouseDown(screen.getByRole('combobox', { name }));
    fireEvent.click(screen.getByRole('option', { name: option }));
  };
  const closeTransition = () => advance(1000);
  const submitNew = async () => {
    type('Name', 'new');
    await click('Create mirror');
  };

  beforeEach(() => {
    vi.useFakeTimers();
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    answers = {
      'GET /v1/storage-mirror/volume': json(mirrorVolume()),
      [CREATE]: json({ name: 'new', requestId: 'r1' }, 201),
      [EDIT]: json({ name: 'aosp' }),
      [STATUS]: json({ mirror: 'new', pendingRequestId: 'r1' }),
    };
    vi.mocked(apiHorizon).mockReset();
    vi.mocked(apiHorizon).mockImplementation(async (path, init) => answers[key([path, init])]());
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  it.each(['viewer', 'developer'])('offers no change to a %s', async (role) => {
    await renderTab(role, managedMirror('aosp'));
    expect(screen.queryByRole('button', { name: 'Add mirror' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Edit aosp' })).toBeNull();
    expect(screen.queryByRole('columnheader', { name: 'Actions' })).toBeNull();
  });

  it('offers Edit only for managed mirrors that are not being deleted', async () => {
    await renderTab(
      'admin',
      managedMirror('aosp'),
      managedMirror('leaving', { status: { phase: 'Deleting' } }),
      unmanagedMirror('old')
    );
    expect(screen.getAllByRole('button', { name: /^Edit/ }).map((b) => b.ariaLabel)).toEqual([
      'Edit aosp',
    ]);
  });

  describe('create', () => {
    it('sends the form once and closes', async () => {
      await renderTab();
      await click('Add mirror');
      type('Name', 'new');
      choose('Kind', 'Git');
      expect(screen.queryByRole('textbox', { name: 'Manifest URL' })).toBeNull();
      type('Git URL', 'https://git.example.com/a.git');
      choose('Schedule', 'Own schedule (cron)');
      type('Cron expression', '0 3 * * *');
      const save = screen.getByRole('button', { name: 'Create mirror' });
      fireEvent.click(save);
      fireEvent.click(save);
      await advance(0);
      expect(requests(CREATE)).toHaveLength(1);
      expect(body(CREATE)).toEqual({
        name: 'new',
        kind: 'git',
        git: { url: 'https://git.example.com/a.git' },
        lfs: 'Inherit',
        schedule: '0 3 * * *',
      });
      await closeTransition();
      expect(screen.queryByRole('dialog')).toBeNull();
    });

    it('shows wrong values at their field, goes to the first and sends nothing', async () => {
      await renderTab();
      await click('Add mirror');
      type('Name', 'Bad Name');
      type('Sync timeout', 'soon');
      await click('Create mirror');
      expect(box('Name')).toHaveAccessibleDescription(/lower case letters/);
      expect(box('Name')).toBeInvalid();
      expect(box('Name')).toHaveFocus();
      expect(box('Sync timeout')).toBeInvalid();
      expect(requests(CREATE)).toHaveLength(0);
      type('Name', 'good');
      expect(box('Name')).toBeValid();
    });

    it('shows a 422 at the field it names and keeps the input', async () => {
      answers[CREATE] = json({ detail: 'invalid directory' }, 422);
      await renderTab();
      await click('Add mirror');
      await submitNew();
      expect(box('Directory')).toHaveAccessibleDescription('invalid directory');
      expect(box('Directory')).toHaveFocus();
      expect(box('Name')).toHaveValue('new');
      expect(screen.queryByRole('alert')).toBeNull();
    });

    it('shows any other refusal as a message', async () => {
      answers[CREATE] = json({ detail: 'the volume is being destroyed' }, 409);
      await renderTab();
      await click('Add mirror');
      await submitNew();
      expect(screen.getByRole('alert')).toHaveTextContent(/^the volume is being destroyed$/);
    });

    it('says that the result is not known after a failure, and loads the list', async () => {
      answers[CREATE] = () => Promise.reject(new Error('network down'));
      await renderTab();
      await click('Add mirror');
      await submitNew();
      expect(screen.getByRole('alert')).toHaveTextContent(
        /not known whether the mirror was created/
      );
      expect(requests(LIST)).toHaveLength(2);
      expect(box('Name')).toHaveValue('new');
    });

    it('keeps the input after a click next to the dialog', async () => {
      await renderTab();
      await click('Add mirror');
      type('Name', 'new');
      const backdrop = document.querySelector('.MuiDialog-container')!;
      fireEvent.mouseDown(backdrop);
      fireEvent.click(backdrop);
      await closeTransition();
      expect(box('Name')).toHaveValue('new');
    });
  });

  describe('pending request', () => {
    const newRow = () => within(screen.getByText('new').closest('tr')!);
    const create = async () => {
      await renderTab();
      await click('Add mirror');
      // The list can come from a cache that does not have the request yet.
      answers[LIST] = json(mirrorList(managedMirror('new', { status: {} })));
      await submitNew();
      await closeTransition();
    };

    it('shows the new row as pending until the request has a run, then loads the list', async () => {
      await create();
      expect(newRow().getByText('Request pending')).toBeInTheDocument();
      await advance(5_000);
      expect(requests(STATUS)).toHaveLength(2);
      answers[STATUS] = json({ mirror: 'new', currentRun: { requestId: 'r1' } });
      const loads = requests(LIST).length;
      await advance(5_000);
      expect(newRow().queryByText('Request pending')).toBeNull();
      expect(requests(LIST).length).toBeGreaterThan(loads);
      const polls = requests(STATUS).length;
      await advance(20_000);
      expect(requests(STATUS)).toHaveLength(polls);
    });

    it('goes on after a failed call and stops after 2 minutes', async () => {
      await create();
      answers[STATUS] = json({ error: 'down' }, 502);
      await advance(60_000);
      expect(newRow().getByText('Request pending')).toBeInTheDocument();
      await advance(65_000);
      expect(newRow().queryByText('Request pending')).toBeNull();
      const polls = requests(STATUS).length;
      await advance(20_000);
      expect(requests(STATUS)).toHaveLength(polls);
    });
  });

  describe('edit', () => {
    const mirror = managedMirror('aosp', {
      spec: {
        kind: 'Repo',
        schedule: 'Inherit',
        repo: { manifestUrl: 'https://a.example/m', manifestRef: 'main' },
      },
    });

    it('sends only the changes; fixed fields are read-only', async () => {
      await renderTab('admin', mirror);
      await click('Edit aosp');
      expect(box('Directory')).toHaveAttribute('readonly');
      expect(box('Manifest URL')).toHaveAttribute('readonly');
      expect(box('Manifest URL')).toHaveValue('https://a.example/m');
      expect(screen.queryByRole('combobox', { name: 'Kind' })).not.toBeInTheDocument();
      expect(screen.queryByRole('textbox', { name: 'First sync timeout' })).toBeNull();
      expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
      type('Manifest ref', 'android-16');
      await click('Save');
      expect(body(EDIT)).toEqual({ manifestRef: 'android-16' });
      await closeTransition();
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(requests(LIST)).toHaveLength(2);
    });

    it('keeps the input when the list is loaded again', async () => {
      await renderTab('admin', mirror);
      await click('Edit aosp');
      type('Manifest ref', 'mine');
      answers[LIST] = json(mirrorList());
      await advance(16_000);
      expect(box('Manifest ref')).toHaveValue('mine');
    });

    it('shows a 422 at its field', async () => {
      answers[EDIT] = json({ detail: 'syncJobs must be at least 1' }, 422);
      await renderTab('admin', mirror);
      await click('Edit aosp');
      type('Sync jobs', '5');
      await click('Save');
      expect(box('Sync jobs')).toHaveAccessibleDescription('syncJobs must be at least 1');
    });
  });
});
