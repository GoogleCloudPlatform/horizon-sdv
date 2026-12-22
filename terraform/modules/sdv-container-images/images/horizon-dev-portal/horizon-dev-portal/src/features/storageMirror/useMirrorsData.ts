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
import { useCallback, useState } from 'react';
import { getMirrorVolume, listMirrors, type MirrorList, type MirrorVolume } from './api';
import { useVisiblePolling } from './useVisiblePolling';

const MIRRORS_POLL_MS = 15_000;

/** Last loaded data and the error of the last call. After a failed refresh both are set. */
export interface Loaded<T> {
  data: T | null;
  error: string | null;
}

/** Stores the outcome of one call on its own, so a failed or slow call does not hold back the other one. */
async function settle<T>(
  request: Promise<T>,
  signal: AbortSignal,
  set: (update: (prev: Loaded<T>) => Loaded<T>) => void
): Promise<void> {
  try {
    const data = await request;
    if (!signal.aborted) {
      set(() => ({ data, error: null }));
    }
  } catch (e: unknown) {
    if (!signal.aborted) {
      const error = e instanceof Error ? e.message : 'load failed';
      set((prev) => ({ ...prev, error }));
    }
  }
}

/** Mirrors and volume for the Mirrors tab, refreshed every 15 s while the browser tab is visible. */
export function useMirrorsData() {
  const [mirrors, setMirrors] = useState<Loaded<MirrorList>>({ data: null, error: null });
  const [volume, setVolume] = useState<Loaded<MirrorVolume>>({ data: null, error: null });

  const load = useCallback(async (signal: AbortSignal) => {
    await Promise.all([
      settle(listMirrors(signal), signal, setMirrors),
      settle(getMirrorVolume(signal), signal, setVolume),
    ]);
  }, []);

  const { refresh, refreshing } = useVisiblePolling(load, MIRRORS_POLL_MS);
  return { mirrors, volume, refresh, refreshing };
}
