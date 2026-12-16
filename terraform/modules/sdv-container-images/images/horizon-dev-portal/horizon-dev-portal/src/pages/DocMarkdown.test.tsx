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
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderRouted } from '../test/render';
import { DocMarkdown } from './DocMarkdown';

const { loadDocsImageUrl, renderMermaidSvg } = vi.hoisted(() => ({
  loadDocsImageUrl: vi.fn(),
  renderMermaidSvg: vi.fn(),
}));

vi.mock('../docs/bundleClient', () => ({
  loadDocsImageUrl,
}));

vi.mock('../docs/mermaidRender', () => ({
  renderMermaidSvg,
}));

const REPO = {
  url: 'https://github.com/GoogleCloudPlatform/horizon-sdv',
  ref: 'main',
};

const BUNDLED = ['docs/deployment_guide.md', 'docs/other.md'];
const PAGE_HREF = '/developer-portal/documentation/docs/deployment_guide.md';

describe('DocMarkdown', () => {
  beforeEach(() => {
    loadDocsImageUrl.mockReset();
    renderMermaidSvg.mockReset();
  });

  it('renders headings, inline code, GFM tables, and highlighted fenced code blocks', () => {
    const md = [
      '## Overview',
      '',
      'Use `horizon version` to check.',
      '',
      '| Name | Value |',
      '| --- | --- |',
      '| foo | bar |',
      '',
      '```sh',
      'echo "hello"',
      '```',
      '',
      '```unknownlang',
      'plain text line',
      '```',
    ].join('\n');

    const { container } = renderRouted(
      <DocMarkdown
        docPath="docs/deployment_guide.md"
        markdown={md}
        bundled={BUNDLED}
        repo={REPO}
        pageHref={PAGE_HREF}
      />
    );

    expect(screen.getByRole('heading', { name: 'Overview', level: 2 })).toBeInTheDocument();
    expect(screen.getByText('horizon version').tagName).toBe('CODE');
    expect(screen.getByRole('table')).toBeInTheDocument();
    expect(screen.getByRole('cell', { name: 'foo' })).toBeInTheDocument();
    expect(screen.getByRole('cell', { name: 'bar' })).toBeInTheDocument();

    const codeBlocks = container.querySelectorAll('pre code.hljs');
    expect(codeBlocks).toHaveLength(2);
    expect(codeBlocks[0].textContent).toContain('echo "hello"');
    expect(codeBlocks[1].textContent).toContain('plain text line');
  });

  it('resolves internal doc links, same-page hash links, anchor targets, and external links', () => {
    const md = [
      '<a id="custom-anchor">Target</a>',
      '',
      '[Other Guide](./other.md#details)',
      '',
      '[Jump](#custom-anchor)',
      '',
      '[External](https://example.com/docs)',
    ].join('\n');

    const { container } = renderRouted(
      <DocMarkdown
        docPath="docs/deployment_guide.md"
        markdown={md}
        bundled={BUNDLED}
        repo={REPO}
        pageHref={PAGE_HREF}
      />
    );

    const anchorSpan = container.querySelector('#user-content-custom-anchor');
    expect(anchorSpan).toBeTruthy();
    expect(anchorSpan?.textContent).toBe('Target');

    const docLink = screen.getByRole('link', { name: 'Other Guide' });
    expect(docLink).toHaveAttribute('href', '/documentation/docs/other.md#details');

    const hashLink = screen.getByRole('link', { name: 'Jump' });
    expect(hashLink).toHaveAttribute('href', `${PAGE_HREF}#custom-anchor`);

    const extLink = screen.getByRole('link', { name: 'External' });
    expect(extLink).toHaveAttribute('href', 'https://example.com/docs');
    expect(extLink).toHaveAttribute('target', '_blank');
    expect(extLink).toHaveAttribute('rel', 'noopener noreferrer');
  });

  it('renders mermaid diagrams after async render and falls back to code block on failure', async () => {
    let resolveSvg!: (svg: string) => void;
    renderMermaidSvg.mockReturnValueOnce(
      new Promise<string>((resolve) => {
        resolveSvg = resolve;
      })
    );

    const { container } = renderRouted(
      <DocMarkdown
        docPath="docs/deployment_guide.md"
        markdown={'```mermaid\ngraph TD;\n  A-->B;\n```'}
        bundled={BUNDLED}
        repo={REPO}
        pageHref={PAGE_HREF}
      />
    );

    expect(screen.getByText('Rendering diagram…')).toBeInTheDocument();

    resolveSvg('<svg data-testid="rendered-mermaid"><g /></svg>');
    await waitFor(() => {
      expect(container.querySelector('svg[data-testid="rendered-mermaid"]')).toBeInTheDocument();
    });

    // Failure fallback
    renderMermaidSvg.mockRejectedValueOnce(new Error('syntax error'));
    renderRouted(
      <DocMarkdown
        docPath="docs/deployment_guide.md"
        markdown={'```mermaid\ninvalid diagram\n```'}
        bundled={BUNDLED}
        repo={REPO}
        pageHref={PAGE_HREF}
      />
    );

    await waitFor(() => {
      expect(screen.getByText('invalid diagram')).toBeInTheDocument();
    });
  });

  it('loads bundled images via loadDocsImageUrl, revokes blob URL on unmount, and falls back to alt text on error', async () => {
    const revokeSpy = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    loadDocsImageUrl.mockResolvedValueOnce('blob:http://localhost/img-1');

    const { unmount } = renderRouted(
      <DocMarkdown
        docPath="docs/deployment_guide.md"
        markdown={'![Architecture](./images/arch.png)'}
        bundled={BUNDLED}
        repo={REPO}
        pageHref={PAGE_HREF}
      />
    );

    const img = await screen.findByRole('img', { name: 'Architecture' });
    expect(img).toHaveAttribute('src', 'blob:http://localhost/img-1');
    expect(loadDocsImageUrl).toHaveBeenCalledWith('docs/images/arch.png', expect.any(AbortSignal));

    unmount();
    expect(revokeSpy).toHaveBeenCalledWith('blob:http://localhost/img-1');

    // Error fallback shows alt text
    loadDocsImageUrl.mockRejectedValueOnce(new Error('404'));
    renderRouted(
      <DocMarkdown
        docPath="docs/deployment_guide.md"
        markdown={'![Missing Diagram](./images/missing.png)'}
        bundled={BUNDLED}
        repo={REPO}
        pageHref={PAGE_HREF}
      />
    );

    expect(await screen.findByText('Missing Diagram')).toBeInTheDocument();
    revokeSpy.mockRestore();
  });

  it('opens bundled asset links in a blank window with opener cleared', async () => {
    const user = userEvent.setup();
    loadDocsImageUrl.mockResolvedValueOnce('blob:http://localhost/diagram-full');

    const fakeBody = document.createElement('body');
    const fakeDoc = {
      title: '',
      body: fakeBody,
      createElement: (tag: string) => document.createElement(tag),
    };
    const fakeWin = {
      opener: window,
      document: fakeDoc,
      close: vi.fn(),
    };
    const openSpy = vi.spyOn(window, 'open').mockReturnValue(fakeWin as unknown as Window);

    renderRouted(
      <DocMarkdown
        docPath="docs/deployment_guide.md"
        markdown={'[Open diagram](./images/diagram.svg)'}
        bundled={BUNDLED}
        repo={REPO}
        pageHref={PAGE_HREF}
      />
    );

    await user.click(screen.getByRole('link', { name: 'Open diagram' }));

    expect(openSpy).toHaveBeenCalledWith('', '_blank');
    expect(fakeWin.opener).toBeNull();
    await waitFor(() => {
      const img = fakeBody.querySelector('img');
      expect(img).not.toBeNull();
      expect(img?.getAttribute('src')).toBe('blob:http://localhost/diagram-full');
      expect(fakeDoc.title).toBe('diagram.svg');
    });

    openSpy.mockRestore();
  });

  it('renders external images directly without calling loadDocsImageUrl', () => {
    renderRouted(
      <DocMarkdown
        docPath="docs/deployment_guide.md"
        markdown={'![External Badge](https://example.com/badge.svg)'}
        bundled={BUNDLED}
        repo={REPO}
        pageHref={PAGE_HREF}
      />
    );

    const img = screen.getByRole('img', { name: 'External Badge' });
    expect(img).toHaveAttribute('src', 'https://example.com/badge.svg');
    expect(loadDocsImageUrl).not.toHaveBeenCalled();
  });
});
