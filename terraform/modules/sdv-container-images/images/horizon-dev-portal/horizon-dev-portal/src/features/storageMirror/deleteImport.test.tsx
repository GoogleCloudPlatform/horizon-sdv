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
const KEEP = 'Delete aosp and keep its data';
const PURGE = 'Delete aosp with its data';

type Answer = () => Response | Promise<Response>;

const json =
  (body: unknown, status = 200): Answer =>
  () =>
    new Response(JSON.stringify(body), { status });

const aosp = (uid = 'uid-1', overrides: Partial<Mirror> = {}) =>
  managedMirror('aosp', { uid, directory: 'AOSP_main', ...overrides });

describe('delete and import', () => {
  let list: Mirror[];
  let onDelete: Answer;
  let onImport: Answer;

  const calls = (method: string) =>
    vi.mocked(apiHorizon).mock.calls.filter(([, init]) => init?.method === method);
  const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
  const renderTab = async (items: Mirror[], role = 'admin') => {
    accessBox.current = portalAccess(role);
    list = items;
    renderRouted(<MirrorsTab />);
    await advance(0);
  };
  const button = (name: string) => screen.getByRole('button', { name });
  const click = async (name: string) => {
    fireEvent.click(button(name));
    await advance(0);
  };
  const type = (text: string) =>
    fireEvent.change(screen.getByRole('textbox', { name: 'Directory name' }), {
      target: { value: text },
    });
  const select = (name: string) => fireEvent.click(screen.getByRole('checkbox', { name }));

  beforeEach(() => {
    vi.useFakeTimers();
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    onDelete = json({ mirror: 'aosp' }, 202);
    onImport = json({ imported: ['old'], skipped: [] });
    vi.mocked(apiHorizon).mockReset();
    vi.mocked(apiHorizon).mockImplementation(async (path, init) => {
      if (init?.method === 'DELETE') {
        return onDelete();
      }
      if (init?.method === 'POST') {
        return onImport();
      }
      return json(path === `${BASE}/volume` ? mirrorVolume() : mirrorList(...list))();
    });
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  it('offers neither to a developer', async () => {
    await renderTab([aosp(), unmanagedMirror('old')], 'developer');
    expect(screen.queryByRole('button', { name: /^(Delete|Import)/ })).toBeNull();
  });

  describe('delete without the data', () => {
    it('asks first, and then sends the identity but no purge', async () => {
      await renderTab([aosp()]);
      await click(KEEP);
      expect(screen.getByRole('dialog')).toHaveTextContent('AOSP_main stays on the volume');
      expect(screen.getByRole('dialog')).toHaveTextContent('Import it to manage it again');
      await click('Cancel');
      await advance(1000);
      expect(calls('DELETE')).toHaveLength(0);
      await click(KEEP);
      await click('Delete mirror');
      expect(calls('DELETE').map(([path]) => path)).toEqual([`${BASE}/mirrors/aosp?uid=uid-1`]);
    });

    it('shows a refusal above the table', async () => {
      onDelete = json({ detail: 'the configuration is being changed; try again' }, 409);
      await renderTab([aosp()]);
      await click(KEEP);
      await click('Delete mirror');
      await advance(1000);
      expect(screen.getByRole('alert')).toHaveTextContent(
        'Delete aosp: the configuration is being changed; try again'
      );
    });

    it.each([
      ['active', { currentRun: { workflowName: 'delete-2' } }],
      ['requested', { pendingRequestId: 'r2' }],
    ])('is not offered while another delete of the data is %s', async (_, extra) => {
      await renderTab([
        aosp('uid-1', {
          status: {
            phase: 'Deleting',
            conditions: [
              { type: 'Deleted', status: 'False', reason: 'DeleteFailed', message: 'exit code 1' },
            ],
            ...extra,
          },
        }),
      ]);
      expect(screen.queryByRole('button', { name: /^Delete/ })).toBeNull();
    });

    it.each([
      [
        'the data is being deleted',
        [aosp('uid-1', { status: { phase: 'Deleting' } })],
        /with its data was requested/,
      ],
      ['the mirror was replaced', [aosp('uid-2')], /This mirror has changed/],
      ['the mirror is gone', [], /This mirror has changed/],
    ])('cannot be confirmed any more when %s', async (_, next, text) => {
      await renderTab([aosp()]);
      await click(KEEP);
      list = next;
      await advance(15_000);
      expect(screen.getByRole('dialog')).toHaveTextContent(text);
      expect(button('Delete mirror')).toBeDisabled();
    });

    it('is not offered for a delete that has not failed', async () => {
      await renderTab([
        aosp('uid-1', {
          status: {
            phase: 'Deleting',
            conditions: [{ type: 'Ready', status: 'False', reason: 'Deleting', message: '' }],
          },
        }),
      ]);
      expect(screen.queryByRole('button', { name: /^Delete/ })).toBeNull();
    });

    it('is the way out of a failed delete of the data', async () => {
      const failed = (status: string) =>
        aosp('uid-1', {
          status: {
            phase: 'Deleting',
            conditions: [
              { type: 'Deleted', status, reason: 'DeleteFailed', message: 'exit code 1' },
            ],
          },
        });
      await renderTab([failed('False')]);
      expect(screen.queryByRole('button', { name: PURGE })).toBeNull();
      expect(screen.queryByRole('button', { name: 'Edit aosp' })).toBeNull();
      await click(KEEP);
      expect(screen.getByRole('dialog')).toHaveTextContent('a part of the data can be missing');
    });
  });

  describe('delete with the data', () => {
    it('needs the exact directory name and sends one request', async () => {
      await renderTab([aosp()]);
      await click(PURGE);
      const confirm = button('Delete mirror and data');
      type('aosp');
      expect(confirm).toBeDisabled();
      type('AOSP_main');
      fireEvent.click(confirm);
      fireEvent.click(confirm);
      await advance(1000);
      expect(calls('DELETE').map(([path]) => path)).toEqual([
        `${BASE}/mirrors/aosp?uid=uid-1&purge=true&confirm=AOSP_main`,
      ]);
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(screen.getByText(/aosp and its data are being deleted/)).toBeInTheDocument();
    });

    it.each([
      ['replaced', [aosp('uid-2')]],
      ['gone', []],
      ['unregistered', [unmanagedMirror('aosp')]],
      ['being deleted', [aosp('uid-1', { status: { phase: 'Deleting' } })]],
    ])('cannot be confirmed any more when the mirror is %s', async (_, next) => {
      await renderTab([aosp()]);
      await click(PURGE);
      type('AOSP_main');
      list = next;
      await advance(15_000);
      expect(screen.getByRole('dialog')).toHaveTextContent('This mirror has changed');
      expect(button('Delete mirror and data')).toBeDisabled();
      expect(calls('DELETE')).toHaveLength(0);
    });

    it('cannot be confirmed without an identity', async () => {
      await renderTab([aosp(undefined, { uid: undefined })]);
      await click(PURGE);
      type('AOSP_main');
      expect(button('Delete mirror and data')).toBeDisabled();
      expect(screen.getByRole('dialog')).toHaveTextContent('does not report the identity');
    });

    it('keeps a refusal and an unclear end in the dialog', async () => {
      onDelete = json({ detail: 'the volume is being destroyed' }, 409);
      await renderTab([aosp()]);
      await click(PURGE);
      type('AOSP_main');
      const loads = () =>
        vi.mocked(apiHorizon).mock.calls.filter(([path]) => path === `${BASE}/mirrors`).length;
      const before = loads();
      await click('Delete mirror and data');
      expect(loads()).toBe(before + 1);
      expect(screen.getByRole('dialog')).toHaveTextContent('the volume is being destroyed');
      expect(screen.getByRole('dialog')).not.toHaveTextContent('not known');
      onDelete = json({}, 200);
      await click('Delete mirror and data');
      expect(screen.getByRole('dialog')).toHaveTextContent('unexpected answer');
      onDelete = json({ error: 'bad gateway' }, 502);
      await click('Delete mirror and data');
      expect(screen.getByRole('dialog')).toHaveTextContent(
        'not known whether the delete has started'
      );
    });
  });

  describe('import', () => {
    it('imports one directory from its row', async () => {
      await renderTab([aosp(), unmanagedMirror('old')]);
      await click('Import old');
      const submit = button('Import');
      fireEvent.click(submit);
      fireEvent.click(submit);
      await advance(1000);
      expect(calls('POST')).toHaveLength(1);
      expect(calls('POST')[0][0]).toBe(`${BASE}/import`);
      expect(JSON.parse(String(calls('POST')[0][1]?.body))).toEqual({ mirrors: ['old'] });
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(screen.getByText('Imported: old.')).toBeInTheDocument();
    });

    it('keeps the selection for a sync and for an import apart, also with one name', async () => {
      await renderTab([managedMirror('same', { directory: 'x' }), unmanagedMirror('same')]);
      const [managed, unmanaged] = screen.getAllByRole('checkbox', {
        name: /^(Select|Select directory) same$/,
      });
      fireEvent.click(unmanaged);
      expect(managed).not.toBeChecked();
      expect(button('Sync selected')).toBeDisabled();
      expect(button('Import selected (1)')).toBeEnabled();
      select('Select all shown mirrors');
      expect(managed).toBeChecked();
      expect(button('Sync selected (1)')).toBeEnabled();
    });

    it('has no import button without unmanaged directories', async () => {
      await renderTab([aosp()]);
      expect(screen.queryByRole('button', { name: /^Import selected/ })).toBeNull();
    });

    it('forgets the selection of a row that has left the list', async () => {
      await renderTab([aosp(), unmanagedMirror('old')]);
      select('Select directory old');
      list = [aosp(), managedMirror('old')];
      await advance(15_000);
      list = [aosp(), unmanagedMirror('old')];
      await advance(15_000);
      expect(screen.getByRole('checkbox', { name: 'Select directory old' })).not.toBeChecked();
    });

    const importTwo = async () => {
      await renderTab([unmanagedMirror('My_Mirror'), unmanagedMirror('my-mirror')]);
      select('Select all shown mirrors');
      await click('Import selected (2)');
      await click('Import');
      return screen.getByRole('dialog');
    };

    it('shows both directories of a conflict', async () => {
      onImport = json(
        {
          detail: 'several directories map to the same mirror name',
          conflicts: [{ crName: 'my-mirror', directories: ['My_Mirror', 'my-mirror'] }],
          imported: [],
          skipped: [],
        },
        409
      );
      const dialog = await importTwo();
      expect(dialog).toHaveTextContent('Nothing was imported.');
      expect(dialog).toHaveTextContent('Mirror name my-mirror: directories My_Mirror, my-mirror');
      expect(within(dialog).queryByRole('button', { name: 'Import' })).toBeNull();
    });

    it('shows a partial result with the reasons', async () => {
      onImport = json({
        imported: ['my-mirror'],
        skipped: [
          { directory: 'My_Mirror', name: 'other', reason: 'Deleting' },
          { directory: 'z', reason: 'New' },
        ],
      });
      const dialog = await importTwo();
      expect(dialog).toHaveTextContent('Imported: my-mirror.');
      expect(dialog).toHaveTextContent(
        'My_Mirror is being deleted; try again when that is done (mirror other)'
      );
      expect(dialog).toHaveTextContent('z was skipped (New)');
    });

    it('says after an error that a part can be done, and loads the list', async () => {
      onImport = json({ detail: 'timeout' }, 500);
      const loads = () =>
        vi.mocked(apiHorizon).mock.calls.filter(([path]) => path === `${BASE}/mirrors`).length;
      const dialog = await importTwo();
      expect(dialog).toHaveTextContent('Some of the directories can be imported already');
      expect(loads()).toBe(2);
    });
  });
});
