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
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { managedMirror, mirrorList, mirrorVolume } from '../../test/storageMirrorFixture';
import { apiHorizon } from '../../utils/api';
import { getMirrorVolume, listMirrors } from './api';

vi.mock('../../utils/api', () => ({
  apiHorizon: vi.fn(),
}));

const apiHorizonMock = vi.mocked(apiHorizon);

function answer(body: unknown, status = 200): void {
  const text = typeof body === 'string' ? body : JSON.stringify(body);
  apiHorizonMock.mockImplementation(async () => new Response(text, { status }));
}

beforeEach(() => {
  apiHorizonMock.mockReset();
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe('storage mirror api', () => {
  it('reads the mirrors and the volume', async () => {
    const list = mirrorList(managedMirror('aosp'));
    answer(list);
    expect(await listMirrors()).toEqual(list);
    expect(apiHorizonMock.mock.calls[0][0]).toBe('/v1/storage-mirror/mirrors');

    const volume = mirrorVolume();
    answer(volume);
    expect(await getMirrorVolume()).toEqual(volume);
    expect(apiHorizonMock.mock.calls[1][0]).toBe('/v1/storage-mirror/volume');
  });

  it.each([
    ['the detail of the module', { detail: 'mirror not found' }, 404, 'mirror not found'],
    ['the error of the module', { error: 'not enabled in Git' }, 403, 'not enabled in Git'],
    [
      'the plain text of Horizon API',
      'storage-mirror module is not enabled\n',
      404,
      'storage-mirror module is not enabled',
    ],
    [
      'the sentence of a 403',
      { error: 'forbidden', requiredRole: 'viewer', currentRole: 'none', reason: 'No role.' },
      403,
      /^Viewer role required\..* No role\.$/,
    ],
    ['the status for an HTML page', '<!DOCTYPE html><html>Bad gateway</html>', 502, 'HTTP 502'],
    ['the status for an unknown object', { detail: { code: 7 } }, 409, 'HTTP 409'],
    ['the status for a list', [1, 2], 400, 'HTTP 400'],
    ['the status for an empty body', '', 503, 'HTTP 503'],
  ])('reports %s', async (_, body, status, message) => {
    answer(body, status);
    const error = await listMirrors().catch((e: unknown) => e);
    expect(error).toBeInstanceOf(Error);
    expect((error as Error).message).toEqual(
      typeof message === 'string' ? message : expect.stringMatching(message)
    );
  });

  it.each([
    ['HTML', '<html></html>'],
    ['null', 'null'],
    ['a body without the expected fields', '{"items":null}'],
  ])('refuses %s with status 200', async (_, body) => {
    answer(body);
    await expect(listMirrors()).rejects.toThrow('Horizon API sent an unexpected answer.');
    await expect(getMirrorVolume()).rejects.toThrow('Horizon API sent an unexpected answer.');
  });

  it('ends a request that gets no answer', async () => {
    const timeout = new AbortController();
    vi.spyOn(AbortSignal, 'timeout').mockReturnValue(timeout.signal);
    apiHorizonMock.mockImplementation(
      (_path, init) =>
        new Promise((_resolve, reject) => {
          init?.signal?.addEventListener('abort', () => reject(init.signal?.reason as Error));
        })
    );
    const request = listMirrors(new AbortController().signal);
    timeout.abort();
    await expect(request).rejects.toThrow('Horizon API did not answer in time.');
  });
});
