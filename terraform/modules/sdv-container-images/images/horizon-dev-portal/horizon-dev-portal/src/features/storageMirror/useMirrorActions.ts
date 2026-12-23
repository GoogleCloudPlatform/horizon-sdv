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
import { isRefusal } from './api';

export interface Notice {
  severity: 'info' | 'warning' | 'error';
  text: string;
}

/**
 * Requests of the row buttons: one at a time per mirror. A failure becomes the notice, and the list is loaded after every
 * request. `what` names the change in the message, for example "Suspend aosp".
 */
export function useMirrorActions(refresh: () => Promise<unknown>): {
  busy: string[];
  notice: Notice | null;
  setNotice: (notice: Notice | null) => void;
  run: (name: string, what: string, send: () => Promise<void>) => Promise<void>;
} {
  // The state reaches a second click only after a render.
  const running = useRef(new Set<string>());
  const [busy, setBusy] = useState<string[]>([]);
  const [notice, setNotice] = useState<Notice | null>(null);

  const run = useCallback(
    async (name: string, what: string, send: () => Promise<void>) => {
      if (running.current.has(name)) {
        return;
      }
      running.current.add(name);
      setBusy([...running.current]);
      setNotice(null);
      try {
        await send();
      } catch (e: unknown) {
        const message = e instanceof Error ? e.message : 'the request failed';
        setNotice({
          severity: 'error',
          text: isRefusal(e)
            ? `${what}: ${message}`
            : `${what}: the request ended with an error: ${message} It is not known whether it had an effect. Check the table.`,
        });
      }
      // The button shows the old state until the list is there.
      await refresh();
      running.current.delete(name);
      setBusy([...running.current]);
    },
    [refresh]
  );

  return { busy, notice, setNotice, run };
}
