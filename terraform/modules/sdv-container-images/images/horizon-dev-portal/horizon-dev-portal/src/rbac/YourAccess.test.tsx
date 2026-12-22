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
import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { PortalAccess } from '../utils/portalAccess';
import { renderThemed } from '../test/render';
import { portalAccess } from '../test/portalAccessFixture';
import { YourAccessButton } from './YourAccess';

const accessBox = vi.hoisted(() => ({ current: null as PortalAccess | null }));

vi.mock('./AccessProvider', () => ({
  usePortalAccess: () => accessBox.current,
}));

describe('YourAccessButton', () => {
  beforeEach(() => {
    accessBox.current = null;
  });

  it('renders nothing while access is still loading', () => {
    const { container } = renderThemed(<YourAccessButton />);
    expect(container).toBeEmptyDOMElement();
  });

  it('opens the permission matrix for the signed-in role and closes it again', async () => {
    const user = userEvent.setup();
    accessBox.current = portalAccess('developer');
    renderThemed(<YourAccessButton />);

    await user.click(
      screen.getByRole('button', { name: 'Your role is Developer. Open your access' })
    );
    expect(screen.getByRole('heading', { name: 'Your access' })).toBeInTheDocument();
    expect(screen.getByText('Signed in as ada@example.com')).toBeInTheDocument();
    expect(screen.getByText('Developer (you)')).toBeInTheDocument();
    expect(screen.getByText('Portal settings (workflow visibility)')).toBeInTheDocument();
    expect(screen.getAllByLabelText('allowed').length).toBeGreaterThan(0);
    expect(screen.getAllByLabelText('denied').length).toBeGreaterThan(0);

    await user.keyboard('{Escape}');
    expect(screen.queryByRole('heading', { name: 'Your access' })).not.toBeInTheDocument();
  });

  it('lists the capabilities of Horizon API by group, and what each role may do', async () => {
    const user = userEvent.setup();
    accessBox.current = portalAccess('developer');
    renderThemed(<YourAccessButton />);
    await user.click(screen.getByRole('button', { name: /Your role is Developer/ }));

    expect(screen.getByText('PLATFORM')).toBeInTheDocument();
    expect(screen.getByText('MIRRORS')).toBeInTheDocument();
    expect(screen.getByText('WORKFLOWS')).toBeInTheDocument();
    expect(screen.getByText('Delete workflow record (history, logs)')).toBeInTheDocument();
    // 10 capabilities x 3 roles: viewer 1, developer 4, admin 10 allowed.
    expect(screen.getAllByLabelText('allowed')).toHaveLength(15);
    expect(screen.getAllByLabelText('denied')).toHaveLength(15);
    expect(screen.getByText(/Your role is Developer\. Each role includes/)).toBeInTheDocument();
  });

  it('tells the user when Horizon API does not enforce roles', async () => {
    const user = userEvent.setup();
    accessBox.current = portalAccess('viewer', { roleChecks: false });
    renderThemed(<YourAccessButton />);
    await user.click(screen.getByRole('button', { name: /Your role is Admin/ }));
    expect(screen.getByText(/Role checks are off on this platform/)).toBeInTheDocument();
  });

  it('shows the name of the caller and the order of a longer role list', async () => {
    const user = userEvent.setup();
    accessBox.current = {
      ...portalAccess('developer', { name: 'qa-developer' }),
      role: 'qa',
      roleLabel: 'Qa',
      roles: ['viewer', 'qa', 'developer', 'admin'],
    };
    renderThemed(<YourAccessButton />);
    await user.click(screen.getByRole('button', { name: /Your role is Qa/ }));
    expect(screen.getByText('Signed in as qa-developer')).toBeInTheDocument();
    expect(screen.getByText('Qa (you)')).toBeInTheDocument();
    // Each role is a chip and a matrix column.
    expect(screen.getAllByText('Developer')).toHaveLength(2);
    expect(screen.getAllByText('Viewer')).toHaveLength(2);
  });

  it.each(['light', 'dark'] as const)(
    'draws an outlined translucent-white chip on the %s app bar',
    async (mode) => {
      const user = userEvent.setup();
      accessBox.current = portalAccess('admin');
      renderThemed(<YourAccessButton />, { mode });

      const button = screen.getByRole('button', { name: 'Your role is Admin. Open your access' });
      expect(button).toHaveClass('MuiButton-outlined');
      const style = getComputedStyle(button);
      expect(style.color).toBe('rgb(255, 255, 255)');
      expect(style.borderColor).toBe('rgba(255, 255, 255, 0.6)');
      expect(style.backgroundColor).toBe('rgba(255, 255, 255, 0.14)');

      await user.click(button);
      const paper = document.querySelector('.MuiPopover-paper');
      expect(paper).not.toBeNull();
      expect(getComputedStyle(paper as Element).backgroundImage).toBe('none');
    }
  );
});
