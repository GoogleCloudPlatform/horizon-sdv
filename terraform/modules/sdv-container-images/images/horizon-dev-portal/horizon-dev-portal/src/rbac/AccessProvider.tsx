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
import { createContext, useContext, useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { apiHorizon } from '../utils/api';
import { parsePortalAccess } from '../utils/portalAccess';
import type { PortalAccess } from '../utils/portalAccess';

const AccessContext = createContext<PortalAccess | null>(null);

/** Waits between attempts for transient failures (network errors, 429, 5xx, unreadable JSON). */
const RETRY_DELAYS_MS = [500, 1500, 3000];

/**
 * Loads GET /v1/me from Horizon API once the user is signed in.
 * Only a 200 body that matches the contract is shown. HTTP 401 is left to
 * the API client, which refreshes or sends the user to login. Any other
 * response, including 403, 4xx, and a body that is not the contract, leaves
 * access unknown so the UI stays closed instead of inventing grants from the token.
 * Transient failures are retried with a short backoff, so a slow or
 * restarting API on first load does not leave the portal locked until a reload.
 */
export function AccessProvider({
  children,
  retryDelaysMs = RETRY_DELAYS_MS,
}: {
  children: ReactNode;
  retryDelaysMs?: number[];
}) {
  const [access, setAccess] = useState<PortalAccess | null>(null);
  /** Bumped when the user returns to the tab while access is still unknown, to ask again. */
  const [retryKey, setRetryKey] = useState(0);

  // Access that failed to load (retries used up, a 403, or a token that was not ready) stays
  // unknown until something asks again. Returning to the window is that moment, so no full
  // reload is needed. Once access is known the listeners go away.
  useEffect(() => {
    if (access) {
      return;
    }
    const onReturn = () => {
      if (document.visibilityState === 'visible') {
        setRetryKey((k) => k + 1);
      }
    };
    window.addEventListener('focus', onReturn);
    document.addEventListener('visibilitychange', onReturn);
    return () => {
      window.removeEventListener('focus', onReturn);
      document.removeEventListener('visibilitychange', onReturn);
    };
  }, [access]);

  useEffect(() => {
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const attempt = async (remainingDelays: number[]) => {
      let transient = false;
      try {
        const resp = await apiHorizon('/v1/me');
        if (cancelled) {
          return;
        }
        if (resp.ok) {
          const parsed = parsePortalAccess((await resp.json()) as unknown);
          if (parsed) {
            if (!cancelled) {
              setAccess(parsed);
            }
            return;
          }
          // A 200 whose body does not match the contract may be a partly ready or skewed API. Retry it too.
          transient = true;
        } else {
          transient = resp.status === 429 || resp.status >= 500;
        }
      } catch {
        if (cancelled) {
          return;
        }
        transient = true;
      }

      const [delay, ...rest] = remainingDelays;
      if (transient && delay !== undefined) {
        timer = setTimeout(() => void attempt(rest), delay);
      }
      // Otherwise leave access unknown. A client-built matrix can grant more than the server.
    };

    void attempt(retryDelaysMs);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [retryDelaysMs, retryKey]);

  return <AccessContext.Provider value={access}>{children}</AccessContext.Provider>;
}

// eslint-disable-next-line react-refresh/only-export-components -- hook is tied to this provider module
export function usePortalAccess(): PortalAccess | null {
  return useContext(AccessContext);
}
