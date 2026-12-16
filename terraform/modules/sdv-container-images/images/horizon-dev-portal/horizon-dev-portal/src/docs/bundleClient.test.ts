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
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { apiDocs } = vi.hoisted(() => ({
  apiDocs: vi.fn(),
}));

vi.mock('../utils/api', () => ({
  apiDocs,
}));

function makeResponse(body: string, init?: { status?: number; contentType?: string }): Response {
  const status = init?.status ?? 200;
  const headers = new Headers();
  if (init?.contentType) {
    headers.set('content-type', init.contentType);
  }
  return new Response(body, { status, headers });
}

describe('bundleClient', () => {
  beforeEach(() => {
    vi.resetModules();
    apiDocs.mockReset();
  });

  it('loads and caches the bundled manifest, and clears the cache on error', async () => {
    const { loadBundledManifest } = await import('./bundleClient');

    apiDocs.mockResolvedValueOnce(
      makeResponse('<html>not found</html>', { status: 200, contentType: 'text/html' })
    );
    await expect(loadBundledManifest()).rejects.toThrow('Documentation bundle is missing');

    // Cache was cleared after failure, so next call retries
    apiDocs.mockResolvedValueOnce(
      makeResponse(JSON.stringify({ files: ['docs/a.md', 'docs/b.md'] }), {
        contentType: 'application/json',
      })
    );
    const first = await loadBundledManifest();
    const second = await loadBundledManifest();
    expect(first).toEqual(['docs/a.md', 'docs/b.md']);
    expect(second).toBe(first);
    expect(apiDocs).toHaveBeenCalledTimes(2);
  });

  it('rejects an invalid manifest payload', async () => {
    const { loadBundledManifest } = await import('./bundleClient');
    apiDocs.mockResolvedValueOnce(
      makeResponse(JSON.stringify({ files: [123] }), { contentType: 'application/json' })
    );
    await expect(loadBundledManifest()).rejects.toThrow(
      'Documentation bundle manifest is invalid.'
    );
  });

  it('loads bundled markdown docs with encoded paths and rejects missing/HTML responses', async () => {
    const { loadBundledDoc } = await import('./bundleClient');

    apiDocs.mockResolvedValueOnce(makeResponse('# Hello', { contentType: 'text/markdown' }));
    await expect(loadBundledDoc('docs/my file.md')).resolves.toBe('# Hello');
    expect(apiDocs).toHaveBeenCalledWith('/v1/files/docs/my%20file.md', { signal: undefined });

    apiDocs.mockResolvedValueOnce(makeResponse('nope', { status: 404 }));
    await expect(loadBundledDoc('docs/missing.md')).rejects.toThrow('missing');
  });

  it('loads raster images as blob URLs and sanitizes SVG images before creating a blob URL', async () => {
    const { loadDocsImageUrl } = await import('./bundleClient');
    const createSpy = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:mock-url');

    apiDocs.mockResolvedValueOnce(makeResponse('png-bytes', { contentType: 'image/png' }));
    await expect(loadDocsImageUrl('docs/images/pic.png')).resolves.toBe('blob:mock-url');
    expect(apiDocs).toHaveBeenCalledWith('/v1/images/images/pic.png', { signal: undefined });

    apiDocs.mockResolvedValueOnce(
      makeResponse('<svg xmlns="http://www.w3.org/2000/svg"><script>x()</script></svg>', {
        contentType: 'image/svg+xml',
      })
    );
    await expect(loadDocsImageUrl('docs/images/diagram.svg')).resolves.toBe('blob:mock-url');
    const lastBlob = createSpy.mock.calls[1][0] as Blob;
    expect(lastBlob.type).toBe('image/svg+xml');
    const sanitized = await lastBlob.text();
    expect(sanitized).toContain('<svg');
    expect(sanitized).not.toContain('<script');
    expect(sanitized).not.toContain('x()');

    createSpy.mockRestore();
  });
});
