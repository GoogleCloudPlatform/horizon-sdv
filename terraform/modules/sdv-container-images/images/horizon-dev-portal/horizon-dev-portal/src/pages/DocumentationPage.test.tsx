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
import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes, useLocation } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DEFAULT_GUIDE_PATH } from '../docs/catalog';
import { renderRouted } from '../test/render';
import { DocumentationPage } from './DocumentationPage';

const { loadBundledManifest, loadBundledDoc, getString } = vi.hoisted(() => ({
  loadBundledManifest: vi.fn(),
  loadBundledDoc: vi.fn(),
  getString: vi.fn(),
}));

vi.mock('../docs/bundleClient', () => ({
  loadBundledManifest,
  loadBundledDoc,
  loadDocsImageUrl: vi.fn(),
}));

vi.mock('../docs/mermaidRender', () => ({
  renderMermaidSvg: vi.fn(),
}));

vi.mock('../utils/config', () => ({
  config: {
    getString,
  },
}));

function LocationEcho() {
  const { pathname } = useLocation();
  return <div data-testid="location-path">{pathname}</div>;
}

function renderDocsAt(initialEntry: string) {
  return renderRouted(
    <>
      <LocationEcho />
      <Routes>
        <Route path="/documentation/*" element={<DocumentationPage />} />
      </Routes>
    </>,
    { initialEntries: [initialEntry] }
  );
}

const originalScrollIntoView = Element.prototype.scrollIntoView;
const originalScrollTo = window.scrollTo;

describe('DocumentationPage', () => {
  beforeEach(() => {
    loadBundledManifest.mockReset();
    loadBundledDoc.mockReset();
    getString.mockReset();
    getString.mockImplementation((_key: string, fallback = '') => fallback);

    // jsdom does not implement scrollIntoView or scrollTo
    Element.prototype.scrollIntoView = vi.fn();
    window.scrollTo = vi.fn();
  });

  afterEach(() => {
    Element.prototype.scrollIntoView = originalScrollIntoView;
    window.scrollTo = originalScrollTo;
  });

  it('redirects /documentation with no path to the default deployment guide', async () => {
    loadBundledManifest.mockResolvedValue([DEFAULT_GUIDE_PATH]);
    loadBundledDoc.mockResolvedValue('# Deployment Guide\n\nWelcome.');

    renderDocsAt('/documentation');

    await waitFor(() => {
      expect(screen.getByTestId('location-path')).toHaveTextContent(
        `/documentation/${DEFAULT_GUIDE_PATH}`
      );
    });
  });

  it('shows a loading spinner while the guide is loading, then renders title, version, TOC, and markdown', async () => {
    getString.mockImplementation((key: string, fallback = '') =>
      key === 'horizonVersion' ? '5.1.0' : fallback
    );

    let resolveDoc!: (md: string) => void;
    loadBundledManifest.mockResolvedValue([DEFAULT_GUIDE_PATH]);
    loadBundledDoc.mockReturnValue(
      new Promise<string>((resolve) => {
        resolveDoc = resolve;
      })
    );

    renderDocsAt(`/documentation/${DEFAULT_GUIDE_PATH}`);

    expect(screen.getByRole('progressbar')).toBeInTheDocument();

    resolveDoc('# Deployment Guide\n\n## Prerequisites\n\n### Cluster\n\nInstall instructions.');

    expect(await screen.findByText('Install instructions.')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Documentation', level: 1 })).toBeInTheDocument();
    expect(
      screen.getByText(`${DEFAULT_GUIDE_PATH} · bundled with Horizon 5.1.0`)
    ).toBeInTheDocument();

    // ContentsList renders H2 and H3 links (present in both mobile and desktop containers)
    const prereqLinks = screen.getAllByRole('link', { name: 'Prerequisites' });
    expect(prereqLinks.length).toBeGreaterThan(0);
    expect(prereqLinks[0]).toHaveAttribute(
      'href',
      `/documentation/${DEFAULT_GUIDE_PATH}#prerequisites`
    );
    expect(screen.getAllByRole('link', { name: 'Cluster' })[0]).toHaveAttribute(
      'href',
      `/documentation/${DEFAULT_GUIDE_PATH}#cluster`
    );
  });

  it('renders a warning alert when the requested document is not in the bundle', async () => {
    loadBundledManifest.mockResolvedValue([DEFAULT_GUIDE_PATH]);

    renderDocsAt('/documentation/docs/nonexistent.md');

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('This document is not in the bundle for this deployment.');
    expect(screen.getByRole('link', { name: 'Open the deployment guide' })).toHaveAttribute(
      'href',
      `/documentation/${DEFAULT_GUIDE_PATH}`
    );
    expect(loadBundledDoc).not.toHaveBeenCalled();
  });

  it('renders an error alert when loading the bundle fails', async () => {
    loadBundledManifest.mockRejectedValue(new Error('Network offline'));

    renderDocsAt(`/documentation/${DEFAULT_GUIDE_PATH}`);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Network offline');
  });

  it('filters guides by query and shows empty status while keeping the active guide visible', async () => {
    const user = userEvent.setup();
    loadBundledManifest.mockResolvedValue([DEFAULT_GUIDE_PATH]);
    loadBundledDoc.mockResolvedValue('# Deployment Guide\n\nContent.');

    renderDocsAt(`/documentation/${DEFAULT_GUIDE_PATH}`);
    await screen.findByText('Content.');

    const filterInput = screen.getByPlaceholderText('Filter documents ...');
    await user.type(filterInput, 'zzzz-no-such-guide');

    expect(screen.getByRole('status')).toHaveTextContent('No documents match.');
    // Active guide row remains listed
    const activeRow = document.querySelector('[data-active="true"]');
    expect(activeRow).not.toBeNull();
    expect(activeRow?.textContent).toContain('Deployment Guide');
  });

  it('scrolls to the target heading when the URL contains a hash fragment', async () => {
    loadBundledManifest.mockResolvedValue([DEFAULT_GUIDE_PATH]);
    loadBundledDoc.mockResolvedValue('# Deployment Guide\n\n## Setup Steps\n\nDetails.');

    renderDocsAt(`/documentation/${DEFAULT_GUIDE_PATH}#setup-steps`);

    await screen.findByText('Details.');
    await waitFor(() => {
      expect(Element.prototype.scrollIntoView).toHaveBeenCalled();
    });
  });
});
