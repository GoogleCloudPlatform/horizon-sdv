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
import { describe, expect, it } from 'vitest';
import type { BatchView } from './api';
import { batchSummary } from './batchLogic';

const batch = (
  aggregate: Partial<BatchView['aggregate']>,
  mirrors: BatchView['mirrors'] = []
): BatchView => ({
  batchId: 'b1',
  aggregate: {
    state: 'running',
    total: 0,
    running: 0,
    succeeded: 0,
    failed: 0,
    missing: 0,
    ...aggregate,
  },
  mirrors,
});

describe('batchSummary', () => {
  it('counts what runs, and the finished part', () => {
    const s = batchSummary(batch({ total: 4, running: 3, succeeded: 1 }), []);
    expect(s).toMatchObject({ severity: 'info', percent: 25, notes: [] });
    expect(s.text).toBe('Sync of 4 mirrors: 1 succeeded, 0 failed, 3 running or waiting.');
  });

  it('does not call a missing part failed', () => {
    const s = batchSummary(
      batch({ state: 'failed', total: 2, succeeded: 1, failed: 1, missing: 1 }),
      []
    );
    expect(s.severity).toBe('warning');
    expect(s.text).toBe(
      'Sync of 2 mirrors: 1 succeeded, 0 failed, 1 no longer available or not recorded.'
    );
  });

  it('gives the cause of a failure, and names joined and unknown mirrors', () => {
    const s = batchSummary(
      batch({ state: 'failed', total: 4, succeeded: 1, failed: 3, missing: 1 }, [
        { name: 'a', phase: 'Refused', result: 'failed', message: 'mirror is suspended' },
        { name: 'b', phase: 'Failed', result: 'failed' },
        { name: 'c', phase: 'Succeeded', result: 'succeeded' },
      ]),
      [
        { mirror: 'a', detail: 'old text' },
        { mirror: 'b', requestId: 'r' },
        { mirror: 'c', requestId: 'r', detail: 'a run is already active' },
        { mirror: 'd', detail: 'mirror not found' },
      ]
    );
    expect(s.notes).toEqual([
      { name: 'a', text: 'Refused: mirror is suspended' },
      { name: 'c', text: 'a run is already active' },
      { name: 'd', text: 'mirror not found' },
      { name: 'b', text: 'Failed' },
    ]);
  });

  it('names at most ten mirrors', () => {
    const results = Array.from({ length: 13 }, (_, i) => ({ mirror: `m${i}`, detail: 'x' }));
    const s = batchSummary(batch({ total: 13, running: 13 }), results);
    expect(s.notes).toHaveLength(10);
    expect(s.moreNotes).toBe(3);
  });
});
