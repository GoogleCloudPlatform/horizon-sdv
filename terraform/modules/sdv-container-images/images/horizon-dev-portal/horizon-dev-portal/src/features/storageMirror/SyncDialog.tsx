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
import { useId, useRef, useState } from 'react';
import {
  Alert,
  Button,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  MenuItem,
  Stack,
  TextField,
  Typography,
} from '@mui/material';
import {
  isRefusal,
  syncMirror,
  syncMirrors,
  type BatchAnswer,
  type Mirror,
  type SyncOptions,
  type SyncResult,
} from './api';
import { timeoutError } from './mirrorFormLogic';
import { canSync, kindLabel, MIRROR_KINDS } from './mirrorsLogic';
import { shortList } from './volumeLogic';

const ALL_KINDS = 'all';

/** What the dialog syncs: one mirror, the names of a selection, or every mirror that is not suspended. */
export type SyncTarget =
  { mode: 'one'; name: string } | { mode: 'selected'; names: string[] } | { mode: 'all' };

/** Asks for the options of a sync and requests it. Mount it to open it. */
export function SyncDialog({
  target,
  mirrors,
  onSynced,
  onBatch,
  onClose,
}: {
  target: SyncTarget;
  /** The current list, to show what "all" means. The module decides on its own list. */
  mirrors: Mirror[];
  /** The sync of one mirror was accepted. */
  onSynced: (result: SyncResult) => void;
  /** The sync of several mirrors was accepted, though maybe not for each of them. */
  onBatch: (answer: BatchAnswer) => void;
  onClose: () => void;
}) {
  const id = useId();
  const [kinds, setKinds] = useState('repo');
  const [timeout, setTimeoutText] = useState('');
  const [timeoutProblem, setTimeoutProblem] = useState<string | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  // The state of `busy` reaches a second click only after a render.
  const running = useRef(false);

  const names =
    target.mode === 'one'
      ? [target.name]
      : target.mode === 'selected'
        ? target.names
        : mirrors
            .filter((m) => canSync(m) && (kinds === ALL_KINDS || m.kind === kinds))
            .map((m) => m.name);
  const title =
    target.mode === 'one'
      ? `Sync ${target.name}`
      : target.mode === 'selected'
        ? 'Sync selected mirrors'
        : 'Sync all mirrors';

  const submit = async () => {
    if (running.current || names.length === 0) {
      return;
    }
    const syncTimeout = timeout.trim();
    const problem = syncTimeout === '' ? undefined : timeoutError(syncTimeout);
    setFailure(null);
    setTimeoutProblem(problem ?? null);
    if (problem) {
      return;
    }
    const options: SyncOptions = syncTimeout === '' ? {} : { syncTimeout };
    running.current = true;
    setBusy(true);
    try {
      if (target.mode === 'one') {
        onSynced(await syncMirror(target.name, options));
      } else if (target.mode === 'selected') {
        onBatch(await syncMirrors({ mirrors: target.names, ...options }));
      } else {
        onBatch(
          await syncMirrors({
            all: true,
            ...(kinds !== ALL_KINDS && { kinds: [kinds] }),
            ...options,
          })
        );
      }
    } catch (e: unknown) {
      const message = e instanceof Error ? e.message : 'the request failed';
      if (!isRefusal(e)) {
        setFailure(
          `The request ended with an error: ${message} It is not known whether a sync was requested. You can repeat it: a mirror whose sync is already requested or running does not get a second one.`
        );
      } else if (message.startsWith('syncTimeout:')) {
        setTimeoutProblem(message);
      } else {
        setFailure(message);
      }
    } finally {
      running.current = false;
      setBusy(false);
    }
  };

  return (
    <Dialog
      open
      onClose={busy ? undefined : onClose}
      maxWidth="sm"
      fullWidth
      aria-labelledby={`${id}-title`}
    >
      <DialogTitle id={`${id}-title`} sx={{ overflowWrap: 'anywhere' }}>
        {title}
      </DialogTitle>
      <DialogContent>
        <Stack
          component="form"
          id={`${id}-form`}
          noValidate
          spacing={2}
          sx={{ pt: 1 }}
          onSubmit={(e) => {
            e.preventDefault();
            void submit();
          }}
        >
          {target.mode === 'all' && (
            <TextField
              select
              id={`${id}-kinds`}
              fullWidth
              size="small"
              label="Kinds"
              value={kinds}
              onChange={(e) => setKinds(e.target.value)}
              slotProps={{ select: { readOnly: busy } }}
            >
              {MIRROR_KINDS.map((kind) => (
                <MenuItem key={kind} value={kind}>
                  {kindLabel(kind)} only
                </MenuItem>
              ))}
              <MenuItem value={ALL_KINDS}>All kinds</MenuItem>
            </TextField>
          )}
          {target.mode !== 'one' && (
            <Typography sx={{ overflowWrap: 'anywhere' }}>
              {names.length === 0
                ? 'There is no mirror to sync. Suspended mirrors are left out.'
                : `${names.length} ${names.length === 1 ? 'mirror' : 'mirrors'}: ${shortList(names)}.${
                    target.mode === 'all' ? ' Suspended mirrors are left out.' : ''
                  } A failed mirror does not stop the others.`}
            </Typography>
          )}
          <TextField
            id={`${id}-timeout`}
            fullWidth
            size="small"
            label="Timeout"
            value={timeout}
            onChange={(e) => {
              setTimeoutText(e.target.value);
              setTimeoutProblem(null);
            }}
            error={timeoutProblem !== null}
            helperText={
              timeoutProblem ??
              'For this sync only, for example 20h or 90m. Empty: the timeout of the mirror.'
            }
            autoComplete="off"
            slotProps={{ htmlInput: { readOnly: busy, autoCapitalize: 'none', spellCheck: false } }}
          />
          {/* Place of the garbage collection option: a further field of SyncOptions (gc). */}
          {failure !== null && (
            <Alert severity="error" sx={{ overflowWrap: 'anywhere' }}>
              {failure}
            </Alert>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={busy}>
          Close
        </Button>
        <Button
          type="submit"
          form={`${id}-form`}
          variant="contained"
          disabled={names.length === 0 && !busy}
          // Not `disabled` while busy: that would take the keyboard focus away.
          aria-disabled={busy}
          startIcon={busy ? <CircularProgress size={16} color="inherit" /> : undefined}
          sx={{ '&[aria-disabled="true"]': { opacity: 0.7, cursor: 'default' } }}
        >
          {busy ? 'Please wait…' : 'Start sync'}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
