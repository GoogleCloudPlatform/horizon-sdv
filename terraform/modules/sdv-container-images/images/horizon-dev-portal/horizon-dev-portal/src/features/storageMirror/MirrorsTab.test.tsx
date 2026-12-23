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
import { renderThemed } from '../../test/render';
import {
  managedMirror,
  mirrorList,
  mirrorVolume,
  unmanagedMirror,
} from '../../test/storageMirrorFixture';
import { apiHorizon } from '../../utils/api';
import { MirrorsTab } from './MirrorsTab';

vi.mock('../../utils/api', () => ({
  apiHorizon: vi.fn(),
}));

const LIST = '/v1/storage-mirror/mirrors';
const VOLUME = '/v1/storage-mirror/volume';
const POLL_MS = 15_000;

type Answer = () => Response | Promise<Response>;

function json(body: unknown, status = 200): Answer {
  return () => new Response(JSON.stringify(body), { status });
}

/** An answer that is held back until `send` is called. */
function held(answer: Answer): { answer: Answer; send: () => void } {
  let send = () => {};
  const gate = new Promise<void>((resolve) => {
    send = resolve;
  });
  return { answer: () => gate.then(answer), send: () => send() };
}

describe('MirrorsTab', () => {
  let answers: Record<string, Answer>;
  let visibility: DocumentVisibilityState;

  const calls = (path: string) =>
    vi.mocked(apiHorizon).mock.calls.filter(([called]) => called === path).length;
  const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
  const show = (state: DocumentVisibilityState) => {
    visibility = state;
    fireEvent(document, new Event('visibilitychange'));
  };
  const renderTab = async () => {
    const view = renderThemed(<MirrorsTab />);
    await advance(0);
    return view;
  };
  const row = (name: string) => screen.getByText(name).closest('tr')!;
  const cells = (name: string) =>
    within(row(name))
      .getAllByRole('cell')
      .map((cell) => cell.textContent);
  const volumeFact = (label: string) =>
    within(screen.getByRole('region', { name: 'Volume' })).getByText(label).nextSibling
      ?.textContent;
  const choose = (filter: string, option: string) => {
    fireEvent.mouseDown(screen.getByRole('combobox', { name: filter }));
    fireEvent.click(screen.getByRole('option', { name: option }));
  };

  beforeEach(() => {
    vi.useFakeTimers();
    visibility = 'visible';
    vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility);
    answers = {
      [LIST]: json(mirrorList(managedMirror('aosp'))),
      [VOLUME]: json(mirrorVolume()),
    };
    vi.mocked(apiHorizon).mockReset();
    vi.mocked(apiHorizon).mockImplementation(async (path: string) => answers[path]());
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  describe('list', () => {
    it('shows every column of a mirror and the volume usage', async () => {
      await renderTab();
      const table = screen.getByRole('table', { name: 'Mirrors' });
      expect(
        within(table)
          .getAllByRole('columnheader')
          .map((h) => h.textContent)
      ).toEqual(['Name', 'Kind', 'Managed', 'Phase', 'Last sync', 'Schedule', 'Suspended']);
      expect(cells('aosp')).toEqual([
        'aosp',
        'Repo',
        'Yes',
        'Ready',
        `${new Date('2026-12-20T03:00:00Z').toLocaleString()}Succeeded`,
        'Inherited',
        'No',
      ]);
      expect(volumeFact('Used')).toBe('512 GiB');
    });

    it('shows mirrors in unusual states', async () => {
      answers[LIST] = json(
        mirrorList(
          managedMirror('new', { status: { phase: 'Pending', pendingRequestId: 'r1' } }),
          managedMirror('bare', { status: {}, spec: undefined }),
          managedMirror('future', { kind: 'svn', status: { phase: 'Paused' } }),
          managedMirror('kernel', {
            directory: 'Kernel_Dir',
            kind: 'git',
            spec: { kind: 'Git', schedule: '0 3 * * *', suspend: true },
          }),
          unmanagedMirror('kernel', { status: 'error' }),
          unmanagedMirror('old')
        )
      );
      await renderTab();
      expect(cells('new')).toEqual([
        'new',
        'Repo',
        'Yes',
        'PendingRequest pending',
        'Never',
        'Inherited',
        'No',
      ]);
      expect(cells('bare')).toEqual(['bare', 'Repo', 'Yes', '—', 'Never', 'Inherited', 'No']);
      expect(cells('future').slice(1, 4)).toEqual(['svn', 'Yes', 'Paused']);
      expect(cells('old')).toEqual(['old', 'Repo', 'No', 'ready', 'Never', '—', '—']);

      // A mirror and an unmanaged directory with the same name are two rows.
      const [managed, unmanaged] = screen.getAllByText('kernel').map((e) => e.closest('tr')!);
      expect(managed).toHaveTextContent('Directory: Kernel_Dir');
      expect(managed).toHaveTextContent('0 3 * * * (UTC)Yes');
      expect(unmanaged).toHaveTextContent('kernelRepoNoerrorNever');
    });

    it('keeps the row of a mirror when an unmanaged directory with its name goes away', async () => {
      const mirror = managedMirror('kernel', { directory: 'Kernel_Dir' });
      answers[LIST] = json(mirrorList(unmanagedMirror('kernel'), mirror));
      await renderTab();
      const mirrorRow = screen.getByText('Directory: Kernel_Dir').closest('tr');
      answers[LIST] = json(mirrorList(mirror));
      await advance(POLL_MS);
      expect(row('kernel')).toBe(mirrorRow);
    });

    it('says when there are no mirrors', async () => {
      answers[LIST] = json(mirrorList());
      await renderTab();
      expect(screen.getByText('There are no mirrors yet.')).toBeInTheDocument();
      expect(screen.queryByRole('table')).not.toBeInTheDocument();
    });

    it('filters by kind and phase', async () => {
      answers[LIST] = json(
        mirrorList(
          managedMirror('aosp'),
          managedMirror('broken', { status: { phase: 'Error' } }),
          managedMirror('kernel', { kind: 'git' })
        )
      );
      await renderTab();
      choose('Kind', 'Repo');
      expect(screen.getByText('aosp')).toBeInTheDocument();
      expect(screen.queryByText('kernel')).not.toBeInTheDocument();
      choose('Phase', 'Error');
      expect(screen.getByText('broken')).toBeInTheDocument();
      expect(screen.queryByText('aosp')).not.toBeInTheDocument();
      choose('Kind', 'Git');
      expect(screen.getByText('No mirrors match the filters.')).toBeInTheDocument();
    });
  });

  describe('errors', () => {
    it('shows the message of the API and no table', async () => {
      answers[LIST] = json({ detail: 'the catalog cannot be read' }, 409);
      await renderTab();
      expect(screen.getByRole('alert')).toHaveTextContent(
        /^Could not load the mirrors: the catalog cannot be read$/
      );
      expect(screen.queryByRole('table')).not.toBeInTheDocument();
      expect(screen.queryByText('There are no mirrors yet.')).not.toBeInTheDocument();
      expect(volumeFact('Used')).toBe('512 GiB');
    });

    it('shows the list when the volume call fails', async () => {
      answers[VOLUME] = () => new Response('storage-mirror module error\n', { status: 502 });
      await renderTab();
      expect(screen.getByText('aosp')).toBeInTheDocument();
      expect(screen.getByRole('alert')).toHaveTextContent(
        /^Could not load the volume: storage-mirror module error$/
      );
    });

    it('shows the list while the volume call is still waiting', async () => {
      const slow = held(json(mirrorVolume()));
      answers[VOLUME] = slow.answer;
      await renderTab();
      expect(screen.getByText('aosp')).toBeInTheDocument();
      expect(screen.getByText('Loading the volume…')).toBeInTheDocument();
      slow.send();
      await advance(0);
      expect(volumeFact('Used')).toBe('512 GiB');
    });

    it('keeps the last data after a failed refresh and recovers', async () => {
      await renderTab();
      const works = { ...answers };
      answers[LIST] = json({ detail: 'try later' }, 409);
      answers[VOLUME] = json({ detail: 'try later' }, 409);
      await advance(POLL_MS);
      expect(screen.getByText('aosp')).toBeInTheDocument();
      expect(volumeFact('Used')).toBe('512 GiB');
      expect(
        screen.getByText(
          'Could not load the mirrors: try later The table shows the last loaded data.'
        )
      ).toBeInTheDocument();
      expect(screen.getAllByRole('alert')).toHaveLength(2);

      answers = works;
      await advance(POLL_MS);
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    });
  });

  describe('refresh', () => {
    it('polls every 15 s and keeps the filters and the table', async () => {
      await renderTab();
      choose('Kind', 'Repo');
      const slow = held(json(mirrorList(managedMirror('aosp'), managedMirror('second'))));
      answers[LIST] = slow.answer;
      await advance(POLL_MS - 1);
      expect(calls(LIST)).toBe(1);
      await advance(1);
      expect(calls(LIST)).toBe(2);
      // While the request runs nothing changes on the page.
      expect(screen.getByText('aosp')).toBeInTheDocument();
      expect(screen.queryByRole('progressbar')).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Refresh' })).toBeEnabled();
      slow.send();
      await advance(0);
      expect(screen.getByText('second')).toBeInTheDocument();
      expect(screen.getByRole('combobox', { name: 'Kind' })).toHaveTextContent('Repo');
    });

    it('does not start a request while one is running', async () => {
      const slow = held(json(mirrorList(managedMirror('aosp'))));
      answers[LIST] = slow.answer;
      await renderTab();
      await advance(3 * POLL_MS);
      show('hidden');
      show('visible');
      expect(calls(LIST)).toBe(1);

      // A refresh by the user waits for the running request and then loads again.
      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      await advance(0);
      expect(calls(LIST)).toBe(1);
      slow.send();
      await advance(0);
      expect(calls(LIST)).toBe(2);
    });

    it('keeps the focus on the button and ignores it while it runs', async () => {
      await renderTab();
      const slow = held(json(mirrorList(managedMirror('aosp'))));
      answers[LIST] = slow.answer;
      const button = screen.getByRole('button', { name: 'Refresh' });
      button.focus();
      fireEvent.click(button);
      await advance(0);
      expect(button).toHaveTextContent('Refreshing…');
      expect(button).toHaveAttribute('aria-disabled', 'true');
      expect(button).toHaveFocus();
      fireEvent.click(button);
      slow.send();
      await advance(0);
      expect(calls(LIST)).toBe(2);
      expect(button).toHaveTextContent(/^Refresh$/);
      expect(button).toHaveAttribute('aria-disabled', 'false');
      expect(button).toHaveFocus();
    });

    it.each([
      ['list', 'volume', LIST, VOLUME],
      ['volume', 'list', VOLUME, LIST],
    ])('polls and refreshes the %s while the %s call hangs', async (_, _other, path, hanging) => {
      const slow = held(answers[hanging]);
      answers[hanging] = slow.answer;
      await renderTab();
      await advance(POLL_MS);
      expect(calls(path)).toBe(2);
      await advance(POLL_MS);
      expect(calls(path)).toBe(3);
      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      await advance(0);
      expect(calls(path)).toBe(4);
      expect(calls(hanging)).toBe(1);
      slow.send();
      await advance(0);
      expect(calls(hanging)).toBe(2);
      expect(calls(path)).toBe(4);
    });

    it('is ready for the next refresh when only the volume call hangs', async () => {
      await renderTab();
      answers[VOLUME] = held(json(mirrorVolume())).answer;
      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      await advance(0);
      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      await advance(0);
      expect(calls(LIST)).toBe(3);
      expect(calls(VOLUME)).toBe(2);
    });

    it('loads at once with the button and starts the 15 s again', async () => {
      await renderTab();
      await advance(10_000);
      fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
      await advance(0);
      expect(calls(LIST)).toBe(2);
      expect(calls(VOLUME)).toBe(2);
      await advance(POLL_MS - 1);
      expect(calls(LIST)).toBe(2);
      await advance(1);
      expect(calls(LIST)).toBe(3);
    });

    it('stops while the browser tab is hidden and loads on return', async () => {
      await renderTab();
      show('hidden');
      await advance(4 * POLL_MS);
      expect(calls(LIST)).toBe(1);
      show('visible');
      await advance(0);
      expect(calls(LIST)).toBe(2);
      await advance(POLL_MS);
      expect(calls(LIST)).toBe(3);
    });

    it('uses the running request when the user returns to the tab', async () => {
      const slow = held(json(mirrorList(managedMirror('aosp'))));
      answers[LIST] = slow.answer;
      await renderTab();
      show('hidden');
      show('visible');
      slow.send();
      await advance(POLL_MS - 1);
      expect(calls(LIST)).toBe(1);
      await advance(1);
      expect(calls(LIST)).toBe(2);
    });

    it('does not go on after a request that ends in a hidden tab', async () => {
      const slow = held(json(mirrorList(managedMirror('aosp'))));
      answers[LIST] = slow.answer;
      await renderTab();
      show('hidden');
      slow.send();
      await advance(4 * POLL_MS);
      expect(calls(LIST)).toBe(1);
      expect(screen.getByText('aosp')).toBeInTheDocument();
    });

    it('stops on unmount and cancels the running request', async () => {
      const { unmount } = await renderTab();
      const slow = held(json(mirrorList()));
      answers[LIST] = slow.answer;
      await advance(POLL_MS);
      const signal = vi.mocked(apiHorizon).mock.lastCall?.[1]?.signal;
      expect(signal?.aborted).toBe(false);
      unmount();
      expect(signal?.aborted).toBe(true);
      slow.send();
      await advance(4 * POLL_MS);
      show('hidden');
      show('visible');
      await advance(0);
      expect(calls(LIST)).toBe(2);
    });
  });
});
