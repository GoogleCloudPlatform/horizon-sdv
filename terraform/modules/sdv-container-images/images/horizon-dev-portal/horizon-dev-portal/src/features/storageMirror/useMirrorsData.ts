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
import { useCallback, useRef, useState } from 'react';
import { getMirrorVolume, listMirrors, type MirrorList, type MirrorVolume } from './api';
import { useVisiblePolling } from './useVisiblePolling';
import { destroyMovesOn } from './volumeLogic';

const MIRRORS_POLL_MS = 15_000;

/** The interval in which the module looks again at a destroy that waits. One call is a few reads of single objects. */
const DESTROY_POLL_MS = 5_000;

const mirrorsInterval = () => MIRRORS_POLL_MS;

const volumeInterval = (volume: MirrorVolume | null) =>
  volume && destroyMovesOn(volume) ? DESTROY_POLL_MS : MIRRORS_POLL_MS;

/** Last loaded data and the error of the last call. After a failed refresh both are set. */
export interface Loaded<T> {
  data: T | null;
  error: string | null;
}

export interface Polled<T> extends Loaded<T> {
  /** Loads only this data now. The result is never older than the call; null when the component is gone. */
  refresh: () => Promise<Loaded<T> | null>;
  refreshing: boolean;
}

/** Loads and polls one kind of data. `request` and `interval`, which gets the last loaded data, must be stable. */
function usePolled<T>(
  request: (signal: AbortSignal) => Promise<T>,
  interval: (data: T | null) => number
): Polled<T> {
  const [loaded, setLoaded] = useState<Loaded<T>>({ data: null, error: null });
  const latest = useRef(loaded);

  const load = useCallback(
    async (signal: AbortSignal) => {
      try {
        const data = await request(signal);
        if (!signal.aborted) {
          latest.current = { data, error: null };
          setLoaded(latest.current);
        }
      } catch (e: unknown) {
        if (!signal.aborted) {
          const error = e instanceof Error ? e.message : 'load failed';
          latest.current = { ...latest.current, error };
          setLoaded(latest.current);
        }
      }
    },
    [request]
  );

  const nextInterval = useCallback(() => interval(latest.current.data), [interval]);
  const { refresh: run, refreshing } = useVisiblePolling(load, nextInterval);
  const refresh = useCallback(async () => ((await run()) ? latest.current : null), [run]);

  return { ...loaded, refresh, refreshing };
}

/**
 * Mirrors and volume for the Mirrors tab. Each is polled on its own every 15 s while the browser tab is visible, so a
 * failed or slow call does not hold back the other one. The volume is polled every 5 s while a destroy moves on.
 */
export function useMirrorsData(): {
  mirrors: Polled<MirrorList>;
  volume: Polled<MirrorVolume>;
} {
  return {
    mirrors: usePolled(listMirrors, mirrorsInterval),
    volume: usePolled(getMirrorVolume, volumeInterval),
  };
}
