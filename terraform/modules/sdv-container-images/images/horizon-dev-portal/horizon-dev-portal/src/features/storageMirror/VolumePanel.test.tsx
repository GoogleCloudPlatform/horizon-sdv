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
  destroyedVolume,
  destroyingVolume,
  managedMirror,
  mirrorList,
  mirrorVolume,
  unmanagedMirror,
  volumeCondition,
} from '../../test/storageMirrorFixture';
import { apiHorizon } from '../../utils/api';
import type { PortalAccess } from '../../utils/portalAccess';
import type { MirrorVolume } from './api';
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
const VOLUME = `GET ${BASE}/volume`;
const DESTROY = `DELETE ${BASE}/volume?confirm=sdv-storage-mirror`;
const FORCE = `${DESTROY}&force=true`;
const RECREATE = `POST ${BASE}/volume/recreate?confirm=sdv-storage-mirror`;
const NAME = 'sdv-storage-mirror';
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

const unlocked = (overrides: Partial<MirrorVolume> = {}) =>
  mirrorVolume({ allowDestroy: true, ...overrides });

const LATER = '2026-12-22T09:00:00Z';

/** The volume of `unlocked` after a destroy and a recreate by somebody else: only the times differ. */
const replaced = () =>
  unlocked({ conditions: [volumeCondition('VolumeReady', 'True', 'Ready', LATER)] });

const runsActive = json(
  {
    detail: 'runs are active: aosp (aosp-sync-1); wait for them, or pass force=true to stop them',
    reason: 'RunsActive',
    runs: [{ mirror: 'aosp', runId: 'aosp-sync-1' }],
  },
  409
);

describe('VolumePanel', () => {
  let answers: Record<string, Answer>;

  const sent = () =>
    vi
      .mocked(apiHorizon)
      .mock.calls.map(([path, init]) => `${init?.method ?? 'GET'} ${path}`)
      .filter((call) => !call.startsWith('GET '));
  const calls = (key: string) =>
    vi
      .mocked(apiHorizon)
      .mock.calls.filter(([path, init]) => `${init?.method ?? 'GET'} ${path}` === key).length;
  const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
  const showTab = async (visible: boolean) => {
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(visible ? 'visible' : 'hidden');
    fireEvent(document, new Event('visibilitychange'));
    await advance(0);
  };
  const renderPanel = async (volume: MirrorVolume, role = 'admin') => {
    accessBox.current = portalAccess(role);
    answers[VOLUME] = json(volume);
    const view = renderRouted(<MirrorsTab />);
    await advance(0);
    return view;
  };
  const panel = () => within(screen.getByRole('region', { name: 'Volume', hidden: true }));
  const fact = (label: string) => panel().getByText(label).nextSibling?.textContent;
  const button = (name: string) => screen.getByRole('button', { name });
  const click = async (name: string) => {
    fireEvent.click(button(name));
    await advance(0);
  };
  const field = () => screen.getByRole('textbox', { name: 'Instance name' });
  const type = (text: string) => fireEvent.change(field(), { target: { value: text } });
  const openDestroy = async (volume = unlocked()) => {
    const view = await renderPanel(volume);
    await click('Destroy volume');
    return view;
  };
  const dialog = () => screen.getByRole('dialog');
  const confirmDestroy = async () => {
    type(NAME);
    await click('Destroy volume');
  };

  beforeEach(() => {
    vi.useFakeTimers();
    answers = {
      [LIST]: json(mirrorList(managedMirror('aosp'), unmanagedMirror('old'))),
      [VOLUME]: json(mirrorVolume()),
    };
    vi.mocked(apiHorizon).mockReset();
    vi.mocked(apiHorizon).mockImplementation(async (path, init) => {
      const key = `${init?.method ?? 'GET'} ${path}`;
      if (!answers[key]) {
        throw new Error(`not expected: ${key}`);
      }
      return answers[key]();
    });
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  describe('states', () => {
    it('shows a ready volume', async () => {
      await renderPanel(unlocked());
      expect(panel().getByText('Ready')).toBeInTheDocument();
      expect(
        ['Instance', 'Tier', 'Requested capacity', 'Actual capacity', 'Used', 'Available'].map(fact)
      ).toEqual([
        NAME,
        'ZONAL',
        `${(2048).toLocaleString()} GiB`,
        `${(2048).toLocaleString()} GiB`,
        '512 GiB',
        `${(1536).toLocaleString()} GiB`,
      ]);
      expect(panel().queryByRole('status')).not.toBeInTheDocument();
    });

    it('shows a volume that is being provisioned', async () => {
      await renderPanel(
        mirrorVolume({
          actualCapacityGb: null,
          status: { phase: 'Provisioning' },
          conditions: [volumeCondition('VolumeReady', 'False', 'Provisioning')],
        })
      );
      expect(panel().getByText('Provisioning')).toBeInTheDocument();
      expect(panel().getByRole('status')).toHaveTextContent('Message of VolumeReady Provisioning.');
      expect(fact('Actual capacity')).toBe('Not known yet');
      expect(fact('Used')).toBe('Not reported yet');
    });

    it('shows why a volume is not ready, also for an unknown reason', async () => {
      await renderPanel(
        mirrorVolume({ conditions: [volumeCondition('VolumeReady', 'False', 'Frozen')] })
      );
      expect(panel().getByText('Not ready')).toBeInTheDocument();
      expect(panel().getByRole('status')).toHaveTextContent(
        'Message of VolumeReady Frozen.Reason: Frozen'
      );
    });

    it('shows both capacities during a resize', async () => {
      await renderPanel(mirrorVolume({ requestedCapacityGb: 2304 }));
      expect(panel().getByText('Resizing')).toBeInTheDocument();
      expect(fact('Requested capacity')).toBe(`${(2304).toLocaleString()} GiB`);
      expect(fact('Actual capacity')).toBe(`${(2048).toLocaleString()} GiB`);
    });

    it('shows the step of a destroy and offers nothing', async () => {
      await renderPanel(destroyingVolume('DeletingClaims'));
      expect(panel().getByText('Destroying')).toBeInTheDocument();
      expect(panel().getByRole('status')).toHaveTextContent(
        'Step 2 of 6, Deleting the claimsMessage of VolumeDestroying DeletingClaims.'
      );
      expect(panel().queryByRole('button')).not.toBeInTheDocument();
      expect(panel().queryByRole('link')).not.toBeInTheDocument();
    });

    it('shows a failed destroy with its step', async () => {
      await renderPanel(destroyingVolume('DeletingVolumes', 'DeletingVolumes'));
      expect(panel().getByText('Destroy failed')).toBeInTheDocument();
      expect(panel().getByRole('status')).toHaveTextContent(
        /Step 3 of 6.*Message of VolumeDestroyFailed DeletingVolumes\./
      );
      expect(panel().queryByRole('button')).not.toBeInTheDocument();
    });

    it('shows a paused destroy with the way back, but not in the last step', async () => {
      await renderPanel(destroyingVolume('SettingDeletionPolicy', 'InstanceInUse'));
      expect(panel().getByText('Destroy paused')).toBeInTheDocument();
      expect(panel().getByRole('status')).toHaveTextContent('Remove the PersistentVolumes');
      expect(panel().getByText(/To keep the data instead/)).toBeInTheDocument();
      answers[VOLUME] = json(destroyingVolume('DeletingInstance', 'InstanceInUse'));
      await advance(POLL_MS);
      expect(panel().getByText('Destroy paused')).toBeInTheDocument();
      expect(panel().queryByText(/To keep the data instead/)).not.toBeInTheDocument();
    });

    it('shows a viewer a paused destroy without the way back', async () => {
      await renderPanel(destroyingVolume('SettingDeletionPolicy', 'InstanceInUse'), 'viewer');
      expect(panel().getByRole('status')).toHaveTextContent('Remove the PersistentVolumes');
      expect(panel().queryByText(/To keep the data instead/)).not.toBeInTheDocument();
    });

    it('says when the volume cannot be loaded, and offers nothing on old data', async () => {
      await renderPanel(unlocked());
      answers[VOLUME] = () => new Response('storage-mirror module error', { status: 502 });
      await advance(POLL_MS);
      expect(panel().getByRole('alert')).toHaveTextContent(
        'Could not load the volume: storage-mirror module error The last loaded values are shown'
      );
      expect(panel().getByText('Ready (last known)')).toBeInTheDocument();
      expect(button('Destroy volume')).toBeDisabled();
    });

    it('shows only the error when nothing was loaded', async () => {
      accessBox.current = portalAccess('admin');
      answers[VOLUME] = json({ detail: 'not found' }, 404);
      renderRouted(<MirrorsTab />);
      await advance(0);
      expect(panel().getByRole('alert')).toHaveTextContent(
        /^Could not load the volume: not found$/
      );
      expect(panel().queryByRole('button')).not.toBeInTheDocument();
    });
  });

  describe('access', () => {
    it.each(['viewer', 'developer'])('shows a %s the panel without actions', async (role) => {
      await renderPanel(unlocked(), role);
      expect(panel().getByText('Ready')).toBeInTheDocument();
      expect(panel().queryByRole('button')).not.toBeInTheDocument();
      expect(panel().queryByRole('link')).not.toBeInTheDocument();
      answers[VOLUME] = json(destroyedVolume());
      await advance(POLL_MS);
      expect(panel().getByText('Destroyed')).toBeInTheDocument();
      expect(panel().queryByRole('button')).not.toBeInTheDocument();
    });

    it('locks the destroy without allowDestroy and says why', async () => {
      await renderPanel(mirrorVolume());
      expect(button('Destroy volume')).toBeDisabled();
      expect(panel().getByText(/allowDestroy is not true in Git/)).toBeInTheDocument();
    });

    it('links to the modules page for users who can change modules', async () => {
      await renderPanel(mirrorVolume());
      expect(panel().getByRole('link', { name: 'Change capacity' })).toHaveAttribute(
        'href',
        '/admin/modules'
      );
    });

    it('shows the 403 of the API in the dialog', async () => {
      await openDestroy();
      answers[DESTROY] = json(
        { error: 'forbidden', requiredRole: 'admin', currentRole: 'viewer', reason: 'No.' },
        403
      );
      await confirmDestroy();
      expect(within(dialog()).getByText(/^Admin role required\./)).toBeInTheDocument();
      expect(field()).toHaveValue(NAME);
    });

    it('loads the state again at once after a refusal', async () => {
      await openDestroy();
      const detail = 'volume destroy needs spec.volume.allowDestroy=true in Git';
      answers[DESTROY] = () => {
        answers[VOLUME] = json(mirrorVolume());
        return json({ detail }, 403)();
      };
      await confirmDestroy();
      expect(within(dialog()).getByText(detail)).toBeInTheDocument();
      expect(within(dialog()).getByText(/has changed since/)).toBeInTheDocument();
      expect(button('Destroy volume')).toBeDisabled();
    });
  });

  describe('destroy dialog', () => {
    it('explains the loss before the confirmation', async () => {
      await openDestroy();
      expect(dialog()).toHaveTextContent(
        '2 mirrors, 1 of them not managed (aosp, old) will be lost'
      );
      expect(dialog()).toHaveTextContent('A destroy cannot be aborted.');
      expect(dialog()).toHaveTextContent('deletes all mirror data for good');
    });

    it('does not state a number of mirrors that it does not know', async () => {
      answers[LIST] = json({ detail: 'no catalog' }, 409);
      await openDestroy();
      expect(dialog()).toHaveTextContent('The number of mirrors is not known');
    });

    it('needs the exact name, and Enter in the field does not confirm', async () => {
      await openDestroy();
      expect(field()).toHaveValue('');
      for (const text of ['', 'sdv', `${NAME} `, ` ${NAME}`, NAME.toUpperCase()]) {
        type(text);
        expect(button('Destroy volume')).toBeDisabled();
      }
      type(NAME);
      expect(button('Destroy volume')).toBeEnabled();
      fireEvent.keyDown(field(), { key: 'Enter' });
      await advance(0);
      expect(sent()).toEqual([]);
    });

    it('starts the destroy, loads the state and closes', async () => {
      await openDestroy();
      answers[DESTROY] = () => {
        answers[VOLUME] = json(destroyingVolume('StoppingRuns'));
        return json({ instance: NAME, status: 'destroying', step: 'StoppingRuns' }, 202)();
      };
      await confirmDestroy();
      expect(sent()).toEqual([DESTROY]);
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
      expect(panel().getByText('Destroying')).toBeInTheDocument();
      expect(panel().queryByRole('alert')).not.toBeInTheDocument();
      expect(screen.getByRole('region', { name: 'Volume' })).toHaveFocus();
    });

    it('sends one request for a double click and cannot be closed during it', async () => {
      await openDestroy();
      const slow = held(json({ status: 'destroying' }, 202));
      answers[DESTROY] = slow.answer;
      type(NAME);
      const confirm = button('Destroy volume');
      fireEvent.click(confirm);
      fireEvent.click(confirm);
      await advance(0);
      expect(confirm).toHaveTextContent('Please wait…');
      fireEvent.click(confirm);
      expect(button('Cancel')).toBeDisabled();
      fireEvent.keyDown(dialog(), { key: 'Escape' });
      await advance(2 * POLL_MS);
      expect(dialog()).toBeInTheDocument();
      expect(sent()).toEqual([DESTROY]);
      slow.send();
      await advance(0);
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
      expect(sent()).toEqual([DESTROY]);
    });

    it('sends one request for two clicks before the next render', async () => {
      await openDestroy();
      answers[DESTROY] = held(json({ status: 'destroying' }, 202)).answer;
      type(NAME);
      const confirm = button('Destroy volume');
      act(() => {
        confirm.click();
        confirm.click();
      });
      await advance(0);
      expect(sent()).toEqual([DESTROY]);
    });

    it('keeps the typed text over polls and starts empty the next time', async () => {
      await openDestroy();
      type('sdv-sto');
      const before = calls(VOLUME);
      answers[VOLUME] = json(unlocked({ status: { phase: 'Ready', usedBytes: 0 } }));
      await advance(2 * POLL_MS);
      expect(calls(VOLUME)).toBe(before + 2);
      expect(field()).toHaveValue('sdv-sto');
      fireEvent.keyDown(dialog(), { key: 'Escape' });
      await advance(0);
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
      await click('Destroy volume');
      expect(field()).toHaveValue('');
    });

    it.each<[string, MirrorVolume]>([
      ['the instance has another name', unlocked({ instance: 'other' })],
      ['allowDestroy is taken back', mirrorVolume()],
      ['somebody else started the destroy', destroyingVolume('StoppingRuns')],
      ['the volume is destroyed', destroyedVolume()],
    ])('confirms nothing any more when %s', async (_, next) => {
      await openDestroy();
      type(NAME);
      answers[VOLUME] = json(next);
      await advance(POLL_MS);
      expect(
        within(dialog()).getByText(/has changed since this dialog was opened/)
      ).toBeInTheDocument();
      expect(within(dialog()).getByText(NAME, { selector: 'strong' })).toBeInTheDocument();
      expect(button('Destroy volume')).toBeDisabled();
      // Also not when it looks the same again: it can be a new volume with the old name.
      answers[VOLUME] = json(unlocked());
      await advance(POLL_MS);
      expect(button('Destroy volume')).toBeDisabled();
      expect(field()).toHaveValue(NAME);
      expect(sent()).toEqual([]);
    });

    it('waits while the state cannot be loaded and keeps the text', async () => {
      await openDestroy();
      type(NAME);
      answers[VOLUME] = () => Promise.reject(new Error('offline'));
      await advance(POLL_MS);
      expect(within(dialog()).getByText(/could not be loaded/)).toBeInTheDocument();
      expect(button('Destroy volume')).toBeDisabled();
      answers[VOLUME] = json(unlocked());
      await advance(POLL_MS);
      expect(button('Destroy volume')).toBeEnabled();
      expect(field()).toHaveValue(NAME);
    });
  });

  describe('a volume that was replaced by a new one with the same name', () => {
    const expectBlocked = (action = 'Destroy volume') => {
      expect(sent()).toEqual([]);
      expect(button(action)).toBeDisabled();
      expect(within(dialog()).getByText(/can be a new volume with the same/)).toBeInTheDocument();
      expect(field()).toHaveValue(NAME);
    };

    it('is not confirmed after the browser tab was hidden', async () => {
      await openDestroy();
      type(NAME);
      await showTab(false);
      answers[VOLUME] = json(replaced());
      await advance(4 * POLL_MS);
      await showTab(true);
      expectBlocked();
      // A new dialog is for the new volume.
      await click('Cancel');
      await advance(1_000);
      await click('Destroy volume');
      answers[DESTROY] = json({ status: 'destroying' }, 202);
      await confirmDestroy();
      expect(sent()).toEqual([DESTROY]);
    });

    it('is not confirmed after an outage', async () => {
      await openDestroy();
      type(NAME);
      answers[VOLUME] = () => Promise.reject(new Error('offline'));
      await advance(2 * POLL_MS);
      expect(within(dialog()).getByText(/could not be loaded/)).toBeInTheDocument();
      answers[VOLUME] = json(replaced());
      await advance(POLL_MS);
      expectBlocked();
    });

    it('is not destroyed by a click before the hidden tab has loaded it', async () => {
      await openDestroy();
      type(NAME);
      await showTab(false);
      const slow = held(json(replaced()));
      answers[VOLUME] = slow.answer;
      answers[DESTROY] = json({ status: 'destroying' }, 202);
      await showTab(true);
      await click('Destroy volume');
      expect(sent()).toEqual([]);
      slow.send();
      await advance(0);
      expectBlocked();
    });

    it('is found by the load before the request, also between two polls', async () => {
      await openDestroy();
      answers[VOLUME] = json(replaced());
      answers[DESTROY] = json({ status: 'destroying' }, 202);
      await confirmDestroy();
      expectBlocked();
      await advance(2 * POLL_MS);
      expectBlocked();
    });

    it('is found when neither volume was ever ready', async () => {
      const creating = (time: string) =>
        unlocked({
          status: { phase: 'Provisioning' },
          conditions: [
            volumeCondition('VolumeReady', 'False', 'Provisioning'),
            volumeCondition('ResizeAccepted', 'True', 'Steady', time),
          ],
        });
      await openDestroy(creating('2026-12-20T02:00:00Z'));
      type(NAME);
      answers[VOLUME] = json(creating(LATER));
      await advance(POLL_MS);
      expectBlocked();
    });

    it('is not recreated by the confirmation for an earlier destroy', async () => {
      await renderPanel(destroyedVolume());
      await click('Recreate volume');
      answers[VOLUME] = json(
        destroyedVolume({
          conditions: [volumeCondition('VolumeReady', 'False', 'Destroyed', LATER)],
        })
      );
      answers[RECREATE] = json({ status: 'recreating' }, 202);
      type(NAME);
      await click('Recreate volume');
      expectBlocked('Recreate volume');
    });
  });

  describe('load before the request', () => {
    it('sends nothing when it fails, and can be confirmed again later', async () => {
      await openDestroy();
      answers[VOLUME] = () => new Response('storage-mirror module error', { status: 502 });
      answers[DESTROY] = json({ status: 'destroying' }, 202);
      await confirmDestroy();
      expect(sent()).toEqual([]);
      expect(within(dialog()).getByText(/nothing is sent without it/)).toBeInTheDocument();
      expect(button('Destroy volume')).toBeDisabled();
      expect(button('Cancel')).toBeEnabled();
      expect(field()).toHaveValue(NAME);
      answers[VOLUME] = json(unlocked());
      await advance(POLL_MS);
      await click('Destroy volume');
      expect(sent()).toEqual([DESTROY]);
    });

    it('sends one request for clicks during it', async () => {
      await openDestroy();
      type(NAME);
      const slow = held(json(unlocked()));
      answers[VOLUME] = slow.answer;
      answers[DESTROY] = held(json({ status: 'destroying' }, 202)).answer;
      const before = calls(VOLUME);
      const confirm = button('Destroy volume');
      act(() => {
        confirm.click();
        confirm.click();
      });
      await advance(0);
      fireEvent.click(confirm);
      await advance(0);
      expect(confirm).toHaveTextContent('Please wait…');
      expect(button('Cancel')).toBeDisabled();
      expect(sent()).toEqual([]);
      slow.send();
      await advance(0);
      expect(sent()).toEqual([DESTROY]);
      expect(calls(VOLUME)).toBe(before + 1);
    });

    it('sends nothing when the user leaves the page during it', async () => {
      const view = await openDestroy();
      type(NAME);
      const slow = held(json(unlocked()));
      answers[VOLUME] = slow.answer;
      answers[DESTROY] = json({ status: 'destroying' }, 202);
      await click('Destroy volume');
      view.unmount();
      slow.send();
      await advance(0);
      expect(sent()).toEqual([]);
    });

    it('confirms nothing for a volume without the time of its state', async () => {
      await openDestroy(unlocked({ conditions: null }));
      type(NAME);
      expect(within(dialog()).getByText(/cannot be told from a new volume/)).toBeInTheDocument();
      expect(button('Destroy volume')).toBeDisabled();
      expect(sent()).toEqual([]);
    });
  });

  describe('active runs', () => {
    it('forces only after a second confirmation', async () => {
      await openDestroy();
      answers[DESTROY] = runsActive;
      await confirmDestroy();
      expect(within(dialog()).getByRole('alert')).toHaveTextContent('runs are active: aosp');
      const stop = screen.getByRole('checkbox', { name: /Stop all active and requested runs/ });
      expect(stop).not.toBeChecked();

      // Without it the same request goes out again.
      await click('Destroy volume');
      expect(sent()).toEqual([DESTROY, DESTROY]);

      fireEvent.click(screen.getByRole('checkbox'));
      expect(sent()).toHaveLength(2);
      answers[FORCE] = () => {
        answers[VOLUME] = json(destroyingVolume('StoppingRuns'));
        return json({ status: 'destroying' }, 202)();
      };
      await click('Stop the runs and destroy');
      expect(sent()).toEqual([DESTROY, DESTROY, FORCE]);
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    });

    it('asks again for force after another refusal', async () => {
      await openDestroy();
      answers[DESTROY] = runsActive;
      await confirmDestroy();
      fireEvent.click(screen.getByRole('checkbox'));
      answers[FORCE] = json({ detail: 'in use', reason: 'InstanceInUse' }, 409);
      await click('Stop the runs and destroy');
      expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
      await click('Destroy volume');
      expect(sent()).toEqual([DESTROY, FORCE, DESTROY]);
      expect(screen.getByRole('checkbox')).not.toBeChecked();
    });

    it.each<[string, object]>([
      ['InstanceInUse', { detail: 'PVs use the instance: pv-1', reason: 'InstanceInUse' }],
      ['OtherInstance', { detail: 'another instance', reason: 'OtherInstance' }],
      ['a write conflict', { detail: 'the configuration is being changed; try again' }],
    ])('offers no force for %s', async (_, body) => {
      await openDestroy();
      answers[DESTROY] = json(body, 409);
      await confirmDestroy();
      expect(within(dialog()).getByRole('alert')).toHaveTextContent(
        (body as { detail: string }).detail
      );
      expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
      expect(button('Destroy volume')).toBeEnabled();
      expect(field()).toHaveValue(NAME);
    });
  });

  describe('failures without a refusal', () => {
    const badGateway: Answer = () => new Response('storage-mirror module error\n', { status: 502 });

    it('shows after a 502 that the destroy has started', async () => {
      await openDestroy();
      answers[DESTROY] = () => {
        answers[VOLUME] = json(destroyingVolume('DeletingClaims', 'DeletingClaims'));
        return badGateway();
      };
      await confirmDestroy();
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
      expect(panel().getByRole('alert')).toHaveTextContent(
        /storage-mirror module error The destroy has started all the same/
      );
      expect(panel().getByText('Destroy failed')).toBeInTheDocument();
      fireEvent.click(button('Close'));
      expect(panel().queryByRole('alert')).not.toBeInTheDocument();
    });

    it('does not claim that nothing happened when the state is still the old one', async () => {
      await openDestroy();
      answers[DESTROY] = () => Promise.reject(new TypeError('Failed to fetch'));
      await confirmDestroy();
      expect(panel().getByRole('alert')).toHaveTextContent(
        /Failed to fetch It is not known whether the destroy has started/
      );
      answers[VOLUME] = json(destroyingVolume('StoppingRuns'));
      await advance(POLL_MS);
      expect(panel().getByRole('alert')).toHaveTextContent(/has started all the same/);
    });

    it('says so when the state cannot be loaded after an accepted request', async () => {
      await openDestroy();
      answers[DESTROY] = () => {
        answers[VOLUME] = badGateway;
        return json({ status: 'destroying' }, 202)();
      };
      await confirmDestroy();
      expect(panel().getByText(/The destroy was accepted, but the new state/)).toBeInTheDocument();
      expect(panel().getByText('Ready (last known)')).toBeInTheDocument();
      expect(button('Destroy volume')).toBeDisabled();
      answers[VOLUME] = json(destroyingVolume('StoppingRuns'));
      await advance(POLL_MS);
      expect(panel().queryByText(/was accepted/)).not.toBeInTheDocument();
      expect(panel().getByText('Destroying')).toBeInTheDocument();
    });
  });

  it('confirms a destroy again that has lost its confirmation', async () => {
    await renderPanel(destroyingVolume('StoppingRuns', 'DestroyNotConfirmed'));
    await click('Confirm the destroy again');
    expect(dialog()).toHaveTextContent('was not confirmed for the instance that is configured now');
    answers[DESTROY] = () => {
      answers[VOLUME] = json(destroyingVolume('StoppingRuns'));
      return json({ status: 'destroying' }, 202)();
    };
    await confirmDestroy();
    expect(sent()).toEqual([DESTROY]);
    expect(panel().getByText('Destroying')).toBeInTheDocument();
  });

  describe('recreate', () => {
    const recreate = async () => {
      type(NAME);
      await click('Recreate volume');
    };

    it('is offered only for a destroyed volume and needs the name', async () => {
      await renderPanel(unlocked());
      expect(screen.queryByRole('button', { name: 'Recreate volume' })).not.toBeInTheDocument();
      answers[VOLUME] = json(destroyedVolume({ allowDestroy: false }));
      answers[LIST] = json(mirrorList());
      await advance(POLL_MS);
      expect(screen.queryByRole('button', { name: 'Destroy volume' })).not.toBeInTheDocument();
      await click('Recreate volume');
      expect(button('Recreate volume')).toBeDisabled();
      answers[RECREATE] = () => {
        answers[VOLUME] = json(mirrorVolume({ status: { phase: 'Provisioning' } }));
        return json({ instance: NAME, status: 'recreating' }, 202)();
      };
      await recreate();
      expect(sent()).toEqual([RECREATE]);
      expect(panel().getByText('Provisioning')).toBeInTheDocument();
    });

    it('shows why it is refused while mirrors exist, and the way out', async () => {
      await renderPanel(destroyedVolume());
      await click('Recreate volume');
      expect(dialog()).toHaveTextContent(
        'cannot be recreated while mirrors exist: aosp. Delete them first, without purge'
      );
      const detail = 'mirrors still exist: aosp; delete them first, without purge';
      answers[RECREATE] = json({ detail }, 409);
      await recreate();
      expect(within(dialog()).getByRole('alert')).toHaveTextContent(detail);
      expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
      expect(field()).toHaveValue(NAME);
    });

    it('confirms nothing when somebody else has recreated the volume', async () => {
      await renderPanel(destroyedVolume());
      await click('Recreate volume');
      type(NAME);
      answers[VOLUME] = json(mirrorVolume({ status: { phase: 'Provisioning' } }));
      await advance(POLL_MS);
      expect(button('Recreate volume')).toBeDisabled();
      expect(within(dialog()).getByText(/has changed since/)).toBeInTheDocument();
    });
  });

  describe('polling', () => {
    it('is faster only while a destroy moves on', async () => {
      await renderPanel(destroyingVolume('DeletingClaims'));
      await advance(5_000);
      expect(calls(VOLUME)).toBe(2);
      expect(calls(LIST)).toBe(1);
      answers[VOLUME] = json(destroyingVolume('DeletingClaims', 'InstanceInUse'));
      await advance(5_000);
      expect(calls(VOLUME)).toBe(3);
      await advance(POLL_MS - 1);
      expect(calls(VOLUME)).toBe(3);
      await advance(1);
      expect(calls(VOLUME)).toBe(4);
    });
  });
});
