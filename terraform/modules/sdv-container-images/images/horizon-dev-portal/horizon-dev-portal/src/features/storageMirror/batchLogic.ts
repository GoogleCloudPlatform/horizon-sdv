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
import type { BatchView, SyncResult } from './api';

/** At most this many mirrors are named below the counts. */
const MAX_NOTES = 10;

export interface BatchSummary {
  severity: 'info' | 'success' | 'warning';
  text: string;
  /** Finished part in percent. */
  percent: number;
  /** What a user has to know about single mirrors: why one failed, or that it joined another run. */
  notes: { name: string; text: string }[];
  /** Number of notes that are left out. */
  moreNotes: number;
}

/** The counts and notes of a batch. `results` is the answer to the request, which also names mirrors without a part in it. */
export function batchSummary(view: BatchView, results: SyncResult[]): BatchSummary {
  const { state, total, running, succeeded, failed, missing } = view.aggregate;
  // The module counts missing parts as failed, also those of mirrors that were deleted after a good run.
  const counts = [
    `${succeeded} succeeded`,
    `${failed - missing} failed`,
    ...(running > 0 ? [`${running} running or waiting`] : []),
    ...(missing > 0 ? [`${missing} no longer available or not recorded`] : []),
  ];
  const notes = new Map<string, string>();
  results.forEach((r) => {
    if (r.detail) {
      notes.set(r.mirror, r.detail);
    }
  });
  view.mirrors.forEach((m) => {
    if (m.result === 'failed') {
      notes.set(m.name, m.message ? `${m.phase}: ${m.message}` : m.phase);
    }
  });
  const all = [...notes].map(([name, text]) => ({ name, text }));
  return {
    severity: state === 'running' ? 'info' : state === 'succeeded' ? 'success' : 'warning',
    text: `Sync of ${total} ${total === 1 ? 'mirror' : 'mirrors'}: ${counts.join(', ')}.`,
    percent: total > 0 ? Math.round(((total - running) / total) * 100) : 0,
    notes: all.slice(0, MAX_NOTES),
    moreNotes: Math.max(0, all.length - MAX_NOTES),
  };
}
