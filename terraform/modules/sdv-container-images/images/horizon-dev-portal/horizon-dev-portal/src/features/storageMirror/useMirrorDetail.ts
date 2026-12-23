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
import {
  getMirrorRuns,
  getMirrorStatus,
  MirrorApiError,
  type MirrorRun,
  type MirrorStatus,
} from './api';
import { historyKey, isActive } from './mirrorDetailLogic';
import { useVisiblePolling } from './useVisiblePolling';

const ACTIVE_POLL_MS = 5_000;
const IDLE_POLL_MS = 15_000;

export interface MirrorDetail {
  status: MirrorStatus | null;
  /** Null until they were loaded once. */
  runs: MirrorRun[] | null;
  /** Message of the last failed call; the last loaded data stays. */
  error: string | null;
  /** The mirror was deleted. */
  gone: boolean;
}

/**
 * Status and run history of a managed mirror. The status is loaded every 5 s while a run is active or requested, else every
 * 15 s; the history once and after each end of a run.
 */
export function useMirrorDetail(name: string): MirrorDetail {
  const [detail, setDetail] = useState<MirrorDetail>({
    status: null,
    runs: null,
    error: null,
    gone: false,
  });
  const active = useRef(true);
  const loadedHistory = useRef<string | null>(null);

  const task = useCallback(
    async (signal: AbortSignal) => {
      try {
        const status = await getMirrorStatus(name, signal);
        if (signal.aborted) {
          return;
        }
        active.current = isActive(status);
        setDetail((d) => ({ ...d, status, error: null, gone: false }));
        const key = historyKey(status);
        if (key !== loadedHistory.current) {
          const runs = await getMirrorRuns(name, signal);
          if (!signal.aborted) {
            loadedHistory.current = key;
            setDetail((d) => ({ ...d, runs }));
          }
        }
      } catch (e: unknown) {
        if (!signal.aborted) {
          setDetail((d) => ({
            ...d,
            error: e instanceof Error ? e.message : 'load failed',
            gone: e instanceof MirrorApiError && e.status === 404,
          }));
        }
      }
    },
    [name]
  );
  const interval = useCallback(() => (active.current ? ACTIVE_POLL_MS : IDLE_POLL_MS), []);
  useVisiblePolling(task, interval);
  return detail;
}
