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

export interface Polled<T> extends Loaded<T> {
  /** Loads only this data now. See useVisiblePolling. */
  refresh: () => Promise<void>;
  refreshing: boolean;
}

/** Loads and polls one kind of data. `request` must be stable. */
function usePolled<T>(request: (signal: AbortSignal) => Promise<T>): Polled<T> {
  const [loaded, setLoaded] = useState<Loaded<T>>({ data: null, error: null });

  const load = useCallback(
    async (signal: AbortSignal) => {
      try {
        const data = await request(signal);
        if (!signal.aborted) {
          setLoaded({ data, error: null });
        }
      } catch (e: unknown) {
        if (!signal.aborted) {
          const error = e instanceof Error ? e.message : 'load failed';
          setLoaded((prev) => ({ ...prev, error }));
        }
      }
    },
    [request]
  );

  return { ...loaded, ...useVisiblePolling(load, MIRRORS_POLL_MS) };
}

/**
 * Mirrors and volume for the Mirrors tab. Each is polled on its own every 15 s while the browser tab is visible, so a
 * failed or slow call does not hold back the other one.
 */
export function useMirrorsData(): {
  mirrors: Polled<MirrorList>;
  volume: Polled<MirrorVolume>;
} {
  return { mirrors: usePolled(listMirrors), volume: usePolled(getMirrorVolume) };
}
