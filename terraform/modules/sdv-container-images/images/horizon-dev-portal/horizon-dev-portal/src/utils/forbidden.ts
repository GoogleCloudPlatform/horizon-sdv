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
import { roleLabel } from './portalAccess';

/** Body of a 403 from Horizon API when a caller is below the minimum role. */
export interface ForbiddenBody {
  error: string;
  requiredRole: string;
  currentRole: string;
  reason: string;
}

export function parseForbidden(text: string): ForbiddenBody | null {
  try {
    const body: unknown = JSON.parse(text);
    if (!body || typeof body !== 'object') {
      return null;
    }
    const raw = body as Record<string, unknown>;
    if (
      raw.error !== 'forbidden' ||
      typeof raw.requiredRole !== 'string' ||
      typeof raw.currentRole !== 'string'
    ) {
      return null;
    }
    return {
      error: raw.error,
      requiredRole: raw.requiredRole,
      currentRole: raw.currentRole,
      reason: typeof raw.reason === 'string' ? raw.reason : '',
    };
  } catch {
    return null;
  }
}

/** Message for the user: the role that is needed, the caller's role, and Horizon API's reason. */
export function forbiddenMessage(body: ForbiddenBody): string {
  const head = `${roleLabel(body.requiredRole)} role required. You are signed in as ${roleLabel(body.currentRole)}.`;
  return body.reason ? `${head} ${body.reason}` : head;
}

/** Error text for a failed Horizon API response. A 403 body is shown as the sentence it carries. */
export async function responseErrorText(resp: Response, fallback: string): Promise<string> {
  const text = await resp.text();
  if (resp.status === 403) {
    const forbidden = parseForbidden(text);
    if (forbidden) {
      return forbiddenMessage(forbidden);
    }
  }
  return text || `${fallback} ${resp.status}`;
}
