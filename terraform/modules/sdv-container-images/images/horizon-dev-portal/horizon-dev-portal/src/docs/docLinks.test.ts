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
import { describe, expect, it } from 'vitest';
import { DEFAULT_DOCS_REPO, normalizeRepoPath, resolveDocHref, resolveDocsRepo } from './docLinks';

const BUNDLED = new Set([
  'docs/deployment_guide.md',
  'docs/guides/README.md',
  'docs/architecture/02_horizon-portal.md',
]);

describe('normalizeRepoPath', () => {
  it('resolves dots, parent segments, and redundant slashes', () => {
    expect(normalizeRepoPath('docs/./guides/../deployment_guide.md')).toBe(
      'docs/deployment_guide.md'
    );
    expect(normalizeRepoPath('/docs//a/b/../../c.md')).toBe('docs/c.md');
    expect(normalizeRepoPath('../../outside.md')).toBe('outside.md');
  });
});

describe('resolveDocsRepo', () => {
  it('normalizes valid https repo URLs and refs', () => {
    expect(resolveDocsRepo('https://github.com/acme/repo.git/', 'feature/docs')).toEqual({
      url: 'https://github.com/acme/repo',
      ref: 'feature/docs',
    });
  });

  it('falls back to DEFAULT_DOCS_REPO on invalid URL or ref', () => {
    expect(resolveDocsRepo('', 'main')).toBe(DEFAULT_DOCS_REPO);
    expect(resolveDocsRepo('http://github.com/acme/repo', 'main')).toBe(DEFAULT_DOCS_REPO);
    expect(resolveDocsRepo('https://user:pass@github.com/acme/repo', 'main')).toBe(
      DEFAULT_DOCS_REPO
    );
    expect(resolveDocsRepo('https://github.com/acme/repo?x=1', 'main')).toBe(DEFAULT_DOCS_REPO);
    expect(resolveDocsRepo('https://github.com/acme/repo/../x', 'main')).toBe(DEFAULT_DOCS_REPO);
    expect(resolveDocsRepo('https://github.com/acme/repo', '')).toBe(DEFAULT_DOCS_REPO);
    expect(resolveDocsRepo('https://github.com/acme/repo', 'feat/../bad')).toBe(DEFAULT_DOCS_REPO);
    expect(resolveDocsRepo('https://github.com/acme/repo', 'feat/./bad')).toBe(DEFAULT_DOCS_REPO);
    expect(resolveDocsRepo('https://github.com/acme/repo', 'feat bad')).toBe(DEFAULT_DOCS_REPO);
  });
});

describe('resolveDocHref', () => {
  it('handles hash-only and empty-path links', () => {
    expect(resolveDocHref('docs/deployment_guide.md', '#intro', BUNDLED)).toEqual({
      kind: 'hash',
      hash: '#intro',
    });
    expect(resolveDocHref('docs/deployment_guide.md', '?tab=1#sec', BUNDLED)).toEqual({
      kind: 'hash',
      hash: '#sec',
    });
  });

  it('maps repo blob URLs to bundled docs when present and external otherwise', () => {
    expect(
      resolveDocHref(
        'docs/deployment_guide.md',
        'https://github.com/GoogleCloudPlatform/horizon-sdv/blob/main/docs/guides/README.md#top',
        BUNDLED
      )
    ).toEqual({
      kind: 'doc',
      path: 'docs/guides/README.md',
      hash: '#top',
    });

    expect(
      resolveDocHref(
        'docs/deployment_guide.md',
        'https://github.com/GoogleCloudPlatform/horizon-sdv/blob/main/README.md',
        BUNDLED
      )
    ).toEqual({
      kind: 'external',
      url: 'https://github.com/GoogleCloudPlatform/horizon-sdv/blob/main/README.md',
    });
  });

  it('resolves relative and rooted links to bundled docs, directory READMEs, and docs images', () => {
    expect(resolveDocHref('docs/deployment_guide.md', './guides#up', BUNDLED)).toEqual({
      kind: 'doc',
      path: 'docs/guides/README.md',
      hash: '#up',
    });
    expect(
      resolveDocHref('docs/guides/README.md', '/docs/architecture/02_horizon-portal.md', BUNDLED)
    ).toEqual({
      kind: 'doc',
      path: 'docs/architecture/02_horizon-portal.md',
      hash: '',
    });
    expect(resolveDocHref('docs/deployment_guide.md', './images/arch.png', BUNDLED)).toEqual({
      kind: 'asset',
      imagePath: 'docs/images/arch.png',
    });
    expect(resolveDocHref('release-notes.md', '/docs/images/logo.svg', BUNDLED)).toEqual({
      kind: 'asset',
      imagePath: 'docs/images/logo.svg',
    });
  });

  it('builds GitHub/GitLab URLs for unbundled files and directories, and plain text for unknown hosts', () => {
    expect(resolveDocHref('docs/deployment_guide.md', '../Makefile', BUNDLED)).toEqual({
      kind: 'external',
      url: 'https://github.com/GoogleCloudPlatform/horizon-sdv/blob/main/Makefile',
    });
    expect(resolveDocHref('docs/deployment_guide.md', '../terraform/modules', BUNDLED)).toEqual({
      kind: 'external',
      url: 'https://github.com/GoogleCloudPlatform/horizon-sdv/tree/main/terraform/modules',
    });

    const gitlabRepo = { url: 'https://gitlab.example.com/team/horizon', ref: 'release/5.0' };
    expect(
      resolveDocHref('docs/deployment_guide.md', '../versions.yaml', BUNDLED, gitlabRepo)
    ).toEqual({
      kind: 'external',
      url: 'https://gitlab.example.com/team/horizon/-/blob/release/5.0/versions.yaml',
    });

    const otherRepo = { url: 'https://git.internal.corp/team/horizon', ref: 'main' };
    expect(
      resolveDocHref('docs/deployment_guide.md', '../versions.yaml', BUNDLED, otherRepo)
    ).toEqual({
      kind: 'plain',
      path: 'versions.yaml',
    });
  });

  it('passes through external schemes and protocol-relative URLs', () => {
    expect(resolveDocHref('docs/deployment_guide.md', 'https://example.com/a', BUNDLED)).toEqual({
      kind: 'external',
      url: 'https://example.com/a',
    });
    expect(resolveDocHref('docs/deployment_guide.md', '//cdn.example.com/x', BUNDLED)).toEqual({
      kind: 'external',
      url: '//cdn.example.com/x',
    });
  });
});
