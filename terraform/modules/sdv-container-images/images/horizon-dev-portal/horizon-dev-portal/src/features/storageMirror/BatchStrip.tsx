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
import { Alert, Box, LinearProgress, Typography } from '@mui/material';
import { getBatch, MirrorApiError, type BatchView, type SyncResult } from './api';
import { batchSummary } from './batchLogic';
import { useVisiblePolling } from './useVisiblePolling';

/** Each call lists all mirrors in the module, so not faster. */
const BATCH_POLL_MS = 10_000;

/**
 * Progress of a sync of several mirrors. It follows the batch until its end and then keeps the result it has seen: the
 * module changes it later, for example when a mirror is deleted.
 */
export function BatchStrip({
  batchId,
  results,
  onEnd,
  onClose,
}: {
  batchId: string;
  results: SyncResult[];
  /** The batch has ended. Must be stable. */
  onEnd: () => void;
  onClose: () => void;
}) {
  const [view, setView] = useState<BatchView | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [gone, setGone] = useState(false);
  const ended = gone || (view !== null && view.aggregate.state !== 'running');
  const summary = view && batchSummary(view, results);

  const onView = useCallback(
    (loaded: BatchView) => {
      setView(loaded);
      setError(null);
      if (loaded.aggregate.state !== 'running') {
        onEnd();
      }
    },
    [onEnd]
  );
  const onError = useCallback((e: unknown) => {
    setError(e instanceof Error ? e.message : 'load failed');
    setGone(e instanceof MirrorApiError && e.status === 404);
  }, []);

  return (
    <Alert
      severity={gone ? 'warning' : (summary?.severity ?? 'info')}
      role="status"
      aria-label="Batch sync"
      onClose={onClose}
      sx={{ overflowWrap: 'anywhere', '& .MuiAlert-message': { flex: 1, minWidth: 0 } }}
    >
      {!ended && <BatchWatch batchId={batchId} onView={onView} onError={onError} />}
      <Typography variant="body2">
        {summary?.text ?? `Sync of ${results.length} mirrors requested.`}
      </Typography>
      {!ended && (
        <LinearProgress
          aria-label="Finished mirrors"
          variant={summary ? 'determinate' : 'indeterminate'}
          value={summary?.percent}
          sx={{ my: 1 }}
        />
      )}
      {summary && summary.notes.length > 0 && (
        <Box component="ul" sx={{ my: 0.5, pl: 3 }}>
          {summary.notes.map((note) => (
            <li key={note.name}>
              <strong>{note.name}</strong>: {note.text}
            </li>
          ))}
          {summary.moreNotes > 0 && <li>and {summary.moreNotes} more</li>}
        </Box>
      )}
      {error !== null && (
        <Typography variant="body2">
          {gone
            ? 'The result is no longer available. The table shows the last sync of each mirror.'
            : `Could not load the progress: ${error} Trying again.`}
        </Typography>
      )}
    </Alert>
  );
}

function BatchWatch({
  batchId,
  onView,
  onError,
}: {
  batchId: string;
  onView: (view: BatchView) => void;
  onError: (error: unknown) => void;
}) {
  const task = useCallback(
    async (signal: AbortSignal) => {
      try {
        const view = await getBatch(batchId, signal);
        if (!signal.aborted) {
          onView(view);
        }
      } catch (e: unknown) {
        if (!signal.aborted) {
          onError(e);
        }
      }
    },
    [batchId, onView, onError]
  );
  useVisiblePolling(task, BATCH_POLL_MS);
  return null;
}
