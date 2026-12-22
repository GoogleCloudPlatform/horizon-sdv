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
import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { apiMm } from '../../utils/api';
import { saveStorageMirrorUi, useStorageMirrorUi } from './useStorageMirrorUi';

vi.mock('../../utils/api', () => ({
  apiMm: vi.fn(),
}));

const apiMmMock = vi.mocked(apiMm);

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

/** Renders the hook and waits until the answer has been handled. */
async function settledValue(): Promise<boolean> {
  const { result } = renderHook(() => useStorageMirrorUi());
  expect(result.current).toBe(false);
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
  expect(apiMmMock).toHaveBeenCalledWith('/settings/storage-mirror-ui');
  return result.current;
}

describe('useStorageMirrorUi', () => {
  beforeEach(() => {
    apiMmMock.mockReset();
  });

  it.each([
    ['nothing is stored', () => json({ storageMirrorUi: false })],
    ['the field is missing', () => json({})],
    ['the body is null', () => json(null)],
    ['the field is not a boolean', () => json({ storageMirrorUi: 'true' })],
    ['the body is not JSON', () => new Response('<html></html>')],
    ['Module Manager does not know the setting', () => new Response('not found', { status: 404 })],
    ['Module Manager fails', () => json({ storageMirrorUi: true }, 500)],
  ])('is false when %s', async (_, answer) => {
    apiMmMock.mockImplementation(async () => answer());
    expect(await settledValue()).toBe(false);
  });

  it('is false when the request fails', async () => {
    apiMmMock.mockRejectedValue(new Error('offline'));
    expect(await settledValue()).toBe(false);
  });

  it('is true after the setting is saved', async () => {
    let stored = false;
    apiMmMock.mockImplementation(async (_path, init) => {
      if (init?.method === 'PUT') {
        stored = (JSON.parse(String(init.body)) as { storageMirrorUi: boolean }).storageMirrorUi;
        return json({ status: 'ok' });
      }
      return json({ storageMirrorUi: stored });
    });
    expect(await settledValue()).toBe(false);

    await saveStorageMirrorUi(true);
    const { result } = renderHook(() => useStorageMirrorUi());
    await waitFor(() => expect(result.current).toBe(true));
  });

  it('reports why a save was refused', async () => {
    apiMmMock.mockResolvedValue(new Response('admin only', { status: 403 }));
    await expect(saveStorageMirrorUi(true)).rejects.toThrow('admin only');
  });
});
