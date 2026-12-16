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
import {
  DEFAULT_GUIDE_PATH,
  PORTAL_GUIDES,
  documentationHref,
  guideForPath,
  guideKey,
  guideMatchesQuery,
  isExternalGuide,
  sectionForPath,
} from './catalog';

describe('catalog', () => {
  it('identifies external guides and returns stable keys', () => {
    const ext = PORTAL_GUIDES.find(isExternalGuide);
    const md = PORTAL_GUIDES.find((g) => !isExternalGuide(g));
    expect(ext).toBeDefined();
    expect(md).toBeDefined();
    if (ext && md && !isExternalGuide(md)) {
      expect(guideKey(ext)).toBe(ext.url);
      expect(guideKey(md)).toBe(md.path);
    }
  });

  it('looks up exact markdown guides by path and ignores external guides', () => {
    expect(guideForPath(DEFAULT_GUIDE_PATH)?.title).toBe('Deployment Guide');
    expect(guideForPath('docs/nonexistent.md')).toBeUndefined();
    expect(guideForPath('/mtk-connect/docs/')).toBeUndefined();
  });

  it('maps linked sub-documents to their parent section', () => {
    expect(sectionForPath(DEFAULT_GUIDE_PATH)?.path).toBe(DEFAULT_GUIDE_PATH);
    expect(sectionForPath('docs/extended-release-notes/v5.md')?.path).toBe('release-notes.md');
    expect(sectionForPath('docs/workloads/guides/pipeline_guide.md')?.path).toBe(
      'docs/workloads/guides/pipeline_guide.md'
    );
    expect(sectionForPath('docs/workloads/aaos.md')?.path).toBe('docs/workloads/guides/README.md');
    expect(sectionForPath('docs/guides/upgrade-5.0.md')?.path).toBe('docs/guides/README.md');
    expect(sectionForPath('docs/guides/mcp_setup.md')?.path).toBe('docs/guides/mcp_setup.md');
    expect(sectionForPath('docs/architecture/03_horizon-cli.md')?.path).toBe(
      'docs/architecture/02_horizon-portal.md'
    );
    expect(sectionForPath('docs/architecture/01_overview.md')?.path).toBe(
      'docs/architecture/04_module-architecture.md'
    );
    expect(sectionForPath('docs/architecture/06_interfaces.md')?.path).toBe(
      'docs/architecture/04_module-architecture.md'
    );
    expect(sectionForPath('other/file.md')).toBeUndefined();
  });

  it('encodes path segments in documentationHref and preserves hash', () => {
    expect(documentationHref('docs/my guide/file name.md')).toBe(
      '/documentation/docs/my%20guide/file%20name.md'
    );
    expect(documentationHref('docs/deployment_guide.md', '#setup')).toBe(
      '/documentation/docs/deployment_guide.md#setup'
    );
  });

  it('filters guides by title, summary, category label, and path/url', () => {
    const deploy = guideForPath(DEFAULT_GUIDE_PATH)!;
    expect(guideMatchesQuery(deploy, '')).toBe(true);
    expect(guideMatchesQuery(deploy, '   ')).toBe(true);
    expect(guideMatchesQuery(deploy, 'DEPLOYMENT')).toBe(true);
    expect(guideMatchesQuery(deploy, 'end-to-end')).toBe(true);
    expect(guideMatchesQuery(deploy, 'deploy')).toBe(true);
    expect(guideMatchesQuery(deploy, 'deployment_guide.md')).toBe(true);
    expect(guideMatchesQuery(deploy, 'no-such-match')).toBe(false);

    const ext = PORTAL_GUIDES.find(isExternalGuide)!;
    expect(guideMatchesQuery(ext, 'external')).toBe(true);
    expect(guideMatchesQuery(ext, '/mtk-connect/')).toBe(true);
  });
});
