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
import { useCallback, useEffect, useRef, useState } from 'react';

/**
 * Runs `task` at once and then `intervalMs` after each run has ended, only while the browser tab is visible. It runs again
 * when the user returns to the tab. Runs never overlap, and the signal is aborted on unmount: the task must not change
 * state after that. Keep `task` stable (useCallback); a new one starts the polling again. The same holds for `intervalMs`
 * when it is a function; it is asked after each run, so the interval can follow what the run has loaded.
 *
 * `refresh` runs the task now, also in a hidden tab. During a run it asks for one more run after it, so the result is never
 * older than the call. The promise ends with that run; it is false when the component is gone, because the run can have been
 * broken off then. `refreshing` covers only these calls, not the polling.
 */
export function useVisiblePolling(
  task: (signal: AbortSignal) => Promise<void>,
  intervalMs: number | (() => number)
): { refresh: () => Promise<boolean>; refreshing: boolean } {
  const [refreshing, setRefreshing] = useState(false);
  const refreshRef = useRef<() => Promise<boolean>>(async () => false);

  useEffect(() => {
    const unmount = new AbortController();
    const { signal } = unmount;
    let timer: number | undefined;
    let current: Promise<void> | null = null;
    let again = false;

    const loop = async () => {
      try {
        do {
          again = false;
          await task(signal);
        } while (again && !signal.aborted);
      } finally {
        current = null;
        if (!signal.aborted && document.visibilityState === 'visible') {
          const wait = typeof intervalMs === 'function' ? intervalMs() : intervalMs;
          timer = window.setTimeout(() => void run(), wait);
        }
      }
    };

    const run = (): Promise<void> => {
      window.clearTimeout(timer);
      if (current) {
        again = true;
      } else {
        current = loop();
      }
      return current;
    };

    const onVisibilityChange = () => {
      if (document.visibilityState !== 'visible') {
        window.clearTimeout(timer);
      } else if (!current) {
        void run();
      }
    };

    refreshRef.current = async () => {
      if (signal.aborted) {
        return false;
      }
      setRefreshing(true);
      try {
        await run();
      } finally {
        if (!signal.aborted) {
          setRefreshing(false);
        }
      }
      return !signal.aborted;
    };

    document.addEventListener('visibilitychange', onVisibilityChange);
    onVisibilityChange();
    return () => {
      unmount.abort();
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', onVisibilityChange);
    };
  }, [task, intervalMs]);

  const refresh = useCallback(() => refreshRef.current(), []);
  return { refresh, refreshing };
}
