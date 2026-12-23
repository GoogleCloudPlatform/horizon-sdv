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
import { useEffect, useState } from 'react';
import { apiMm } from '../../utils/api';
import type { StorageMirrorUiDTO } from '../../types';

const SETTING_PATH = '/settings/storage-mirror-ui';

/** Reads the setting. Throws when Module Manager does not answer with 200, for example an older one with 404. */
export async function readStorageMirrorUi(): Promise<boolean> {
  const r = await apiMm(SETTING_PATH);
  if (!r.ok) {
    throw new Error(`HTTP ${r.status}`);
  }
  const body = (await r.json()) as Partial<StorageMirrorUiDTO> | null;
  return body?.storageMirrorUi === true;
}

/** Saves the setting for every user. Needs Admin. */
export async function saveStorageMirrorUi(enabled: boolean): Promise<void> {
  const body: StorageMirrorUiDTO = { storageMirrorUi: enabled };
  const r = await apiMm(SETTING_PATH, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  if (!r.ok) {
    const t = await r.text();
    throw new Error(t || `save ${r.status}`);
  }
}

/**
 * Whether to show the Mirrors pages. Any signed-in user can read it. False while loading, when
 * nothing is stored and when the setting cannot be read. Read once per mount.
 */
export function useStorageMirrorUi(): boolean {
  const [enabled, setEnabled] = useState(false);

  useEffect(() => {
    let cancelled = false;
    readStorageMirrorUi().then(
      (v) => {
        if (!cancelled) {
          setEnabled(v);
        }
      },
      () => {
        if (!cancelled) {
          setEnabled(false);
        }
      }
    );
    return () => {
      cancelled = true;
    };
  }, []);

  return enabled;
}
