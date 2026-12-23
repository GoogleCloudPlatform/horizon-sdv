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
import { act, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes, useLocation } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { PortalAccess } from '../utils/portalAccess';
import { apiHorizon, apiMm } from '../utils/api';
import { renderRouted } from '../test/render';
import { portalAccess } from '../test/portalAccessFixture';
import { managedMirror, mirrorList, mirrorVolume } from '../test/storageMirrorFixture';
import { ModulePage } from './ModulePage';

const accessBox = vi.hoisted(() => ({ current: null as PortalAccess | null }));

vi.mock('../utils/api', () => ({
  apiHorizon: vi.fn(),
  apiMm: vi.fn(),
}));

vi.mock('../utils/auth', () => ({
  authService: {
    getUsername: () => 'ada',
    getOAuthClientId: () => 'horizon-dev-portal',
  },
}));

vi.mock('../rbac/AccessProvider', () => ({
  usePortalAccess: () => accessBox.current,
}));

function json(body: unknown, status = 200): Response {
  return new Response(status === 200 ? JSON.stringify(body) : String(body), {
    status,
    headers: status === 200 ? { 'Content-Type': 'application/json' } : undefined,
  });
}

const moduleBody = {
  name: 'aaos',
  enabled: true,
  applications: [{ id: 'console', title: 'Console', url: '/console' }],
};

function renderModule() {
  return renderRouted(
    <Routes>
      <Route path="/module/:name" element={<ModulePage />} />
    </Routes>,
    { initialEntries: ['/module/aaos'] }
  );
}

const FORBIDDEN_BODY = {
  error: 'forbidden',
  requiredRole: 'admin',
  currentRole: 'developer',
  reason: "Aborting someone else's workflow stops their run.",
};

describe('ModulePage', () => {
  let catalogEntry: Record<string, unknown>;
  let detailExtra: Record<string, unknown>;
  let postResponse: Response | null;
  let moduleApps: { id: string; title: string; url: string }[];

  beforeEach(() => {
    accessBox.current = portalAccess('developer');
    catalogEntry = {};
    detailExtra = {};
    postResponse = null;
    moduleApps = moduleBody.applications;
    vi.mocked(apiHorizon).mockReset();
    vi.mocked(apiMm).mockReset();
    vi.mocked(apiMm).mockImplementation(async (path: string) => {
      if (path === '/settings/workflows-visibility') {
        return json({});
      }
      if (path === '/modules/aaos') {
        return json({ ...moduleBody, applications: moduleApps });
      }
      return json('missing', 404);
    });
    vi.mocked(apiHorizon).mockImplementation(async (path: string, init?: RequestInit) => {
      if (init?.method === 'POST' && postResponse) {
        return postResponse;
      }
      if (path === '/v1/catalog') {
        return json({
          entries: [
            {
              module: 'aaos',
              templateName: 'aaos-builder',
              namespace: 'argo',
              parameters: [{ name: 'branch', default: 'main' }],
              requiredRole: 'developer',
              ...catalogEntry,
            },
          ],
        });
      }
      if (path.startsWith('/v1/workflows/running')) {
        return json({
          items: [
            {
              name: 'wf-1',
              namespace: 'argo',
              phase: 'Running',
              workflowTemplate: 'aaos-builder',
              startedBy: 'ada',
              submittedFrom: 'developer-portal',
            },
          ],
        });
      }
      if (path.startsWith('/v1/workflows/history')) {
        return json({ items: [] });
      }
      if (path === '/v1/workflows/wf-1') {
        return json({
          name: 'wf-1',
          namespace: 'argo',
          module: 'aaos',
          phase: 'Running',
          workflowTemplate: 'aaos-builder',
          nodes: [],
          ...detailExtra,
        });
      }
      return json('missing', 404);
    });
  });

  it('shows the overview gap and the module applications', async () => {
    const user = userEvent.setup();
    renderModule();

    expect(await screen.findByRole('heading', { name: 'Module: aaos' })).toBeInTheDocument();
    expect(await screen.findByText(/No overview is configured/)).toBeInTheDocument();

    await user.click(await screen.findByRole('tab', { name: 'Applications' }));
    expect(screen.getByText('Console')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open' })).toHaveAttribute(
      'href',
      'http://localhost:3000/console'
    );
  });

  it('opens the submit dialog for a workflow template', async () => {
    const user = userEvent.setup();
    renderModule();

    await user.click(await screen.findByRole('tab', { name: 'Workflow Templates' }));
    expect(screen.getByRole('heading', { name: 'aaos-builder' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Configure & submit' }));
    expect(
      await screen.findByRole('heading', { name: 'Submit: aaos-builder' })
    ).toBeInTheDocument();
    expect(screen.getByLabelText('branch')).toBeInTheDocument();
  });

  it('opens a running workflow', async () => {
    const user = userEvent.setup();
    renderModule();

    await user.click(await screen.findByRole('tab', { name: 'Running Workflows' }));
    expect(await screen.findByText('Developer portal')).toBeInTheDocument();
    await user.click(screen.getByText('aaos-builder'));
    expect(await screen.findByRole('link', { name: 'Open in Argo Workflows' })).toBeInTheDocument();
    expect(screen.getByText('WT: aaos-builder')).toBeInTheDocument();
  });

  it('locks the Argo Workflows link in a run for a viewer', async () => {
    accessBox.current = portalAccess('viewer');
    const user = userEvent.setup();
    renderModule();

    await user.click(await screen.findByRole('tab', { name: 'Running Workflows' }));
    await user.click(await screen.findByText('aaos-builder'));
    const link = await screen.findByRole('button', { name: 'Open in Argo Workflows' });
    expect(link).toBeDisabled();
    expect(screen.queryByRole('link', { name: 'Open in Argo Workflows' })).not.toBeInTheDocument();
    await user.hover(link.parentElement!);
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'Argo Workflows gives direct control over every workflow on the platform.'
    );
  });

  describe('module applications', () => {
    it('opens a module application for a viewer when the grant is view', async () => {
      accessBox.current = portalAccess('viewer');
      const user = userEvent.setup();
      renderModule();
      await user.click(await screen.findByRole('tab', { name: 'Applications' }));
      expect(screen.getByRole('link', { name: 'Open' })).toBeEnabled();
    });

    it('locks an Argo Workflows module application for a viewer', async () => {
      accessBox.current = portalAccess('viewer');
      moduleApps = [{ id: 'argo-workflows', title: 'Argo', url: '/argo' }];
      const user = userEvent.setup();
      renderModule();
      await user.click(await screen.findByRole('tab', { name: 'Applications' }));
      const open = screen.getByRole('button', { name: 'Open' });
      expect(open).toBeDisabled();
      await user.hover(open.parentElement!);
      expect(await screen.findByRole('tooltip')).toHaveTextContent(
        'Argo Workflows gives direct control over every workflow on the platform.'
      );
    });

    it('does not link a module application whose URL is not http(s)', async () => {
      moduleApps = [{ id: 'grafana', title: 'Grafana', url: 'javascript:alert(1)' }];
      const user = userEvent.setup();
      renderModule();
      await user.click(await screen.findByRole('tab', { name: 'Applications' }));
      const open = screen.getByRole('button', { name: 'Open' });
      expect(open).toBeDisabled();
      expect(screen.queryByRole('link', { name: 'Open' })).not.toBeInTheDocument();
      await user.hover(open.parentElement!);
      expect(await screen.findByRole('tooltip')).toHaveTextContent(
        'This application has no valid link.'
      );
    });

    it('keeps module applications closed while access is unknown', async () => {
      accessBox.current = null;
      const user = userEvent.setup();
      renderModule();
      await user.click(await screen.findByRole('tab', { name: 'Applications' }));
      expect(screen.getByRole('button', { name: 'Open' })).toBeDisabled();
    });
  });

  describe('template required role', () => {
    const adminOnly = {
      requiredRole: 'admin',
      requiredRoleReason: 'Deletes the shared instance template for everyone.',
    };

    async function openSubmitDialog() {
      const user = userEvent.setup();
      renderModule();
      await user.click(await screen.findByRole('tab', { name: 'Workflow Templates' }));
      await user.click(await screen.findByRole('button', { name: 'Configure & submit' }));
      return {
        user,
        dialog: await screen.findByRole('dialog'),
      };
    }

    it('keeps a developer from opening an admin-only template', async () => {
      catalogEntry = adminOnly;
      const user = userEvent.setup();
      renderModule();
      await user.click(await screen.findByRole('tab', { name: 'Workflow Templates' }));
      const open = await screen.findByRole('button', { name: 'Configure & submit' });
      expect(open).toBeDisabled();
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
      await user.hover(open.parentElement!);
      expect(await screen.findByRole('tooltip')).toHaveTextContent(
        'Admin only. Deletes the shared instance template for everyone.'
      );
    });

    it('marks the template card with the role it needs', async () => {
      catalogEntry = adminOnly;
      const user = userEvent.setup();
      renderModule();
      await user.click(await screen.findByRole('tab', { name: 'Workflow Templates' }));
      expect(await screen.findByText('Admin')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Configure & submit' })).toBeDisabled();
    });

    it('lets an admin submit an admin-only template', async () => {
      accessBox.current = portalAccess('admin');
      catalogEntry = adminOnly;
      const { dialog } = await openSubmitDialog();
      expect(within(dialog).getByRole('button', { name: 'SUBMIT' })).toBeEnabled();
    });

    it('lets a developer submit a template that needs the developer role', async () => {
      const { dialog } = await openSubmitDialog();
      expect(within(dialog).getByRole('button', { name: 'SUBMIT' })).toBeEnabled();
      expect(within(dialog).queryByText('Admin')).not.toBeInTheDocument();
    });

    it('keeps a viewer from opening the form', async () => {
      accessBox.current = portalAccess('viewer');
      const user = userEvent.setup();
      renderModule();
      await user.click(await screen.findByRole('tab', { name: 'Workflow Templates' }));
      expect(await screen.findByRole('button', { name: 'Configure & submit' })).toBeDisabled();
      expect(screen.getByText('Developer')).toBeInTheDocument();
    });

    it('shows the reason of Horizon API when it refuses the submit', async () => {
      postResponse = new Response(
        JSON.stringify({
          ...FORBIDDEN_BODY,
          reason: 'Submitting a workflow uses shared build and test capacity.',
        }),
        { status: 403 }
      );
      const { user, dialog } = await openSubmitDialog();
      await user.click(within(dialog).getByRole('button', { name: 'SUBMIT' }));
      expect(await within(dialog).findByRole('alert')).toHaveTextContent(
        'Admin role required. You are signed in as Developer. Submitting a workflow uses shared build and test capacity.'
      );
    });
  });

  describe('abort and delete', () => {
    async function openRunningWorkflow() {
      const user = userEvent.setup();
      renderModule();
      await user.click(await screen.findByRole('tab', { name: 'Running Workflows' }));
      await user.click(await screen.findByText('aaos-builder'));
      return user;
    }

    it('lets a developer abort a workflow they own', async () => {
      accessBox.current = portalAccess('developer', { subject: 'sub-ada', name: 'ada' });
      detailExtra = { owner: 'sub-ada', startedBy: 'ada' };
      await openRunningWorkflow();
      expect(await screen.findByRole('button', { name: 'Abort' })).toBeEnabled();
    });

    it('keeps a developer from aborting another user’s workflow', async () => {
      accessBox.current = portalAccess('developer', { subject: 'sub-ada', name: 'ada' });
      detailExtra = { owner: 'sub-bob', startedBy: 'bob' };
      const user = await openRunningWorkflow();
      const abort = await screen.findByRole('button', { name: 'Abort' });
      expect(abort).toBeDisabled();
      await user.hover(abort.parentElement!);
      expect(await screen.findByRole('tooltip')).toHaveTextContent(
        'You can only abort workflows you started. This one was started by bob.'
      );
    });

    it('keeps a developer from aborting a workflow with no recorded owner', async () => {
      accessBox.current = portalAccess('developer', { subject: 'sub-ada', name: 'ada' });
      const user = await openRunningWorkflow();
      const abort = await screen.findByRole('button', { name: 'Abort' });
      expect(abort).toBeDisabled();
      await user.hover(abort.parentElement!);
      expect(await screen.findByRole('tooltip')).toHaveTextContent('no recorded owner');
    });

    it('lets an admin abort any workflow', async () => {
      accessBox.current = portalAccess('admin', { subject: 'sub-root', name: 'root' });
      detailExtra = { owner: 'sub-bob', startedBy: 'bob' };
      await openRunningWorkflow();
      expect(await screen.findByRole('button', { name: 'Abort' })).toBeEnabled();
    });

    it('shows the reason of Horizon API when it refuses the abort', async () => {
      accessBox.current = portalAccess('developer', { subject: 'sub-ada', name: 'ada' });
      detailExtra = { owner: 'sub-ada', startedBy: 'ada' };
      postResponse = new Response(JSON.stringify(FORBIDDEN_BODY), { status: 403 });
      vi.spyOn(window, 'confirm').mockReturnValue(true);
      const user = await openRunningWorkflow();
      await user.click(await screen.findByRole('button', { name: 'Abort' }));
      expect(
        await screen.findByText(/Admin role required\. You are signed in as Developer\./)
      ).toBeInTheDocument();
      expect(
        screen.getByText(/Aborting someone else's workflow stops their run\./)
      ).toBeInTheDocument();
    });

    it('locks Delete for a developer and explains that it needs an admin', async () => {
      detailExtra = { phase: 'Succeeded' };
      const user = userEvent.setup();
      renderModule();
      await user.click(await screen.findByRole('tab', { name: 'Running Workflows' }));
      await user.click(await screen.findByText('aaos-builder'));
      const del = await screen.findByRole('button', { name: 'Delete' });
      expect(del).toBeDisabled();
      await user.hover(del.parentElement!);
      expect(await screen.findByRole('tooltip')).toHaveTextContent(
        'Admin only. Deleting removes the workflow record and its logs for everyone'
      );
    });

    it('enables Delete for an admin', async () => {
      accessBox.current = portalAccess('admin');
      detailExtra = { phase: 'Succeeded' };
      const user = userEvent.setup();
      renderModule();
      await user.click(await screen.findByRole('tab', { name: 'Running Workflows' }));
      await user.click(await screen.findByText('aaos-builder'));
      expect(await screen.findByRole('button', { name: 'Delete' })).toBeEnabled();
    });
  });

  describe('mirrors tab', () => {
    let flag: () => Promise<Response>;
    let enabled: boolean;

    function LocationProbe() {
      return <output aria-label="search">{useLocation().search}</output>;
    }

    async function openMirrors(module = 'storage-mirror') {
      renderRouted(
        <>
          <Routes>
            <Route path="/module/:name" element={<ModulePage />} />
          </Routes>
          <LocationProbe />
        </>,
        { initialEntries: [`/module/${module}?tab=mirrors`] }
      );
      // Lets the module metadata and the flag arrive.
      await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 0));
      });
    }

    const selectedTab = () => screen.getByRole('tab', { selected: true }).textContent;
    const mirrorCalls = () =>
      vi.mocked(apiHorizon).mock.calls.filter(([path]) => path.startsWith('/v1/storage-mirror/'));

    beforeEach(() => {
      flag = async () => json({ storageMirrorUi: true });
      enabled = true;
      vi.mocked(apiMm).mockImplementation(async (path: string) => {
        if (path === '/settings/storage-mirror-ui') {
          return flag();
        }
        if (path.startsWith('/modules/')) {
          return json({ name: path.slice('/modules/'.length), enabled });
        }
        return json({});
      });
      vi.mocked(apiHorizon).mockImplementation(async (path: string) => {
        if (path === '/v1/storage-mirror/mirrors') {
          return json(mirrorList(managedMirror('aosp')));
        }
        if (path === '/v1/storage-mirror/volume') {
          return json(mirrorVolume());
        }
        return json({ entries: [] });
      });
    });

    it('opens from a direct link when the flag is on', async () => {
      await openMirrors();
      expect(await screen.findByText('aosp')).toBeInTheDocument();
      expect(selectedTab()).toBe('Mirrors');
    });

    it('shows Overview while the flag loads and then the tab of the link', async () => {
      let answer: (r: Response) => void = () => {};
      flag = () =>
        new Promise((resolve) => {
          answer = resolve;
        });
      await openMirrors();
      expect(selectedTab()).toBe('Overview');
      expect(screen.getByText(/No overview is configured/)).toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: 'Mirrors' })).not.toBeInTheDocument();
      await act(async () => answer(json({ storageMirrorUi: true })));
      expect(await screen.findByText('aosp')).toBeInTheDocument();
      expect(selectedTab()).toBe('Mirrors');
    });

    it.each([
      ['the flag is off', 'storage-mirror', false, true],
      ['the module is another one', 'aaos', true, true],
      ['the module is disabled', 'storage-mirror', true, false],
    ])('is hidden when %s', async (_, module, flagOn, moduleEnabled) => {
      flag = async () => json({ storageMirrorUi: flagOn });
      enabled = moduleEnabled;
      await openMirrors(module);
      expect(await screen.findByText(/No overview is configured/)).toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: 'Mirrors' })).not.toBeInTheDocument();
      expect(selectedTab()).toBe('Overview');
      // As for an unknown tab, the URL is left alone.
      expect(screen.getByLabelText('search')).toHaveTextContent('?tab=mirrors');
      expect(mirrorCalls()).toHaveLength(0);
    });

    it('closes when the module is disabled while the tab is open', async () => {
      vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
      try {
        await openMirrors();
        expect(selectedTab()).toBe('Mirrors');
        enabled = false;
        await act(() => vi.advanceTimersByTimeAsync(15_000));
        expect(selectedTab()).toBe('Overview');
        expect(screen.queryByRole('tab', { name: 'Mirrors' })).not.toBeInTheDocument();
      } finally {
        vi.useRealTimers();
      }
    });
  });

  it('warns when the catalog cannot be loaded', async () => {
    vi.mocked(apiHorizon).mockImplementation(async (path: string) => {
      if (path === '/v1/catalog') {
        return json('nope', 500);
      }
      return json({ items: [] });
    });
    renderModule();
    expect(await screen.findByText('catalog 500')).toBeInTheDocument();
  });
});
