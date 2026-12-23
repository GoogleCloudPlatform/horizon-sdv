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
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Typography,
} from '@mui/material';
import { deleteMirror, isRefusal, type Mirror } from './api';
import { ConfirmNameDialog } from './ConfirmNameDialog';
import { deleteFailed } from './mirrorsLogic';

const CHANGED =
  'This mirror has changed since the dialog was opened: it was deleted, or replaced by a new one with the same name. Close the dialog and check the table before you start again.';
const PURGING =
  'A delete of this mirror with its data was requested since the dialog was opened. Close the dialog and check the table.';
const NO_IDENTITY =
  'The API does not report the identity of this mirror, so it cannot be told from a new one with the same name. Its data cannot be deleted here.';

/** Asks before a mirror is unregistered. Its data stays. Mount it to open it. */
export function DeleteMirrorDialog({
  mirror,
  current,
  onConfirm,
  onClose,
}: {
  /** The mirror as it was shown when the dialog was opened. */
  mirror: Mirror;
  /** The mirror that has the name now. */
  current: Mirror | undefined;
  onConfirm: () => void;
  onClose: () => void;
}) {
  const titleId = useId();
  const purging = current?.status?.phase === 'Deleting' && !deleteFailed(current);
  const blocked = !current || current.uid !== mirror.uid ? CHANGED : purging ? PURGING : null;
  return (
    <Dialog open onClose={onClose} maxWidth="sm" fullWidth aria-labelledby={titleId}>
      <DialogTitle id={titleId} sx={{ overflowWrap: 'anywhere' }}>
        Delete {mirror.name} and keep its data?
      </DialogTitle>
      <DialogContent>
        <Box component="ul" sx={{ m: 0, pl: 3, '& li + li': { mt: 1 }, overflowWrap: 'anywhere' }}>
          <li>
            The module stops managing the mirror: it is not synced any more, and its settings are
            lost.
          </li>
          <li>
            The directory <strong>{mirror.directory}</strong> stays on the volume and keeps using
            space. The table then shows it as not managed.
          </li>
          <li>It does not come back by itself. Import it to manage it again.</li>
          {deleteFailed(mirror) && (
            <li>
              The delete of its data has failed before. It is given up, and a part of the data can
              be missing already.
            </li>
          )}
        </Box>
        {blocked !== null && (
          <Alert severity="warning" sx={{ mt: 2 }}>
            {blocked}
          </Alert>
        )}
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>Cancel</Button>
        <Button variant="contained" color="error" disabled={blocked !== null} onClick={onConfirm}>
          Delete mirror
        </Button>
      </DialogActions>
    </Dialog>
  );
}

/** Typed confirmation to delete a mirror together with its data. Mount it to open it. */
export function PurgeMirrorDialog({
  mirror,
  current,
  onAccepted,
  onFailed,
  onClose,
}: {
  /** The mirror as it was shown when the dialog was opened. Only this one is deleted. */
  mirror: Mirror;
  /** The mirror that has the name now. */
  current: Mirror | undefined;
  onAccepted: () => void;
  /** The request was refused, or it is not known what it did: the list can be out of date. */
  onFailed: () => void;
  onClose: () => void;
}) {
  // The state of `busy` reaches a second click only after a render.
  const running = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const { uid, directory } = mirror;
  const same = current !== undefined && current.uid === uid && current.status?.phase !== 'Deleting';
  const blocked = !uid ? NO_IDENTITY : !same && !busy ? CHANGED : null;

  const purge = async () => {
    if (running.current || !uid) {
      return;
    }
    running.current = true;
    setBusy(true);
    setError(null);
    try {
      await deleteMirror(mirror.name, { uid, purge: directory });
      onAccepted();
    } catch (e: unknown) {
      const message = e instanceof Error ? e.message : 'the request failed';
      setError(
        isRefusal(e)
          ? message
          : `The request ended with an error: ${message} It is not known whether the delete has started. Check the table.`
      );
      onFailed();
    } finally {
      running.current = false;
      setBusy(false);
    }
  };

  return (
    <ConfirmNameDialog
      title={`Delete ${mirror.name} with its data?`}
      name={directory}
      nameLabel="directory name"
      confirmLabel="Delete mirror and data"
      busyLabel="Please wait…"
      busy={busy}
      blocked={blocked}
      error={error}
      onConfirm={() => void purge()}
      onClose={onClose}
    >
      <Alert severity="error" role="note" sx={{ overflowWrap: 'anywhere' }}>
        This deletes the directory {directory} on the volume for good. It cannot be brought back.
      </Alert>
      <Typography>
        A new mirror needs a full first sync, which can take many hours. Builds that use this mirror
        lose it. If a sync is active, the delete starts after it.
      </Typography>
    </ConfirmNameDialog>
  );
}
