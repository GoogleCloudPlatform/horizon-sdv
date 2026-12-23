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
import { getMirrorStatus } from './api';
import { useVisiblePolling } from './useVisiblePolling';

const REQUEST_POLL_MS = 5_000;

/** A request normally gets its run within seconds. After this time only the list follows it. */
const REQUEST_WATCH_MS = 2 * 60_000;

/**
 * Follows an accepted request until it has a run, then or after 2 minutes calls `onEnd`.
 * Renders nothing. Mount one per request; `onEnd` must be stable.
 */
export function PendingRequestWatch({
  mirror,
  requestId,
  onEnd,
}: {
  mirror: string;
  requestId: string;
  onEnd: (requestId: string) => void;
}) {
  const [until] = useState(() => Date.now() + REQUEST_WATCH_MS);
  const task = useCallback(
    async (signal: AbortSignal) => {
      let pending = true;
      try {
        pending = (await getMirrorStatus(mirror, signal)).pendingRequestId === requestId;
      } catch {
        // The list shows a lasting failure. Here the next call tries again, until the time is over.
      }
      if (!signal.aborted && (!pending || Date.now() >= until)) {
        onEnd(requestId);
      }
    },
    [mirror, requestId, until, onEnd]
  );
  useVisiblePolling(task, REQUEST_POLL_MS);
  return null;
}
