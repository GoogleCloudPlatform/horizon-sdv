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
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Stack,
  Typography,
} from '@mui/material';
import {
  importConflictsOf,
  importMirrors,
  isRefusal,
  type ImportConflict,
  type ImportResult,
} from './api';

const SKIP_REASONS: Record<string, string> = {
  AlreadyManaged: 'is managed already',
  Deleting: 'is being deleted; try again when that is done',
  NotInCatalog: 'is not in the catalog any more',
  NoRepositoryURL: 'has no repository URL in the catalog',
  Invalid: 'has a catalog entry that the module does not accept',
};

/** Outcome that needs to be read: something was not imported. */
interface Outcome extends ImportResult {
  conflicts: ImportConflict[];
}

/** Takes unmanaged directories under management. Mount it to open it. */
export function ImportDialog({
  directories,
  onEnd,
  onImported,
  onClose,
}: {
  directories: string[];
  /** A request has ended, whatever its result: the list can have changed. */
  onEnd: () => void;
  /** All directories were imported. */
  onImported: (names: string[]) => void;
  onClose: () => void;
}) {
  const titleId = useId();
  // The state of `busy` reaches a second click only after a render.
  const running = useRef(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);

  const submit = async () => {
    if (running.current) {
      return;
    }
    running.current = true;
    setBusy(true);
    setFailure(null);
    try {
      const result = await importMirrors(directories);
      if (result.skipped.length === 0) {
        onImported(result.imported);
      } else {
        setOutcome({ ...result, conflicts: [] });
      }
    } catch (e: unknown) {
      const conflicts = importConflictsOf(e);
      const message = e instanceof Error ? e.message : 'the request failed';
      if (conflicts) {
        setOutcome(conflicts);
      } else {
        setFailure(
          isRefusal(e)
            ? message
            : `The request ended with an error: ${message} Some of the directories can be imported already. You can repeat it: they are left out then.`
        );
      }
    } finally {
      running.current = false;
      setBusy(false);
      onEnd();
    }
  };

  return (
    <Dialog
      open
      onClose={busy ? undefined : onClose}
      maxWidth="sm"
      fullWidth
      aria-labelledby={titleId}
    >
      <DialogTitle id={titleId} sx={{ overflowWrap: 'anywhere' }}>
        {directories.length === 1
          ? `Import ${directories[0]}?`
          : `Import ${directories.length} directories?`}
      </DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ overflowWrap: 'anywhere' }}>
          {outcome ? (
            <OutcomeView outcome={outcome} />
          ) : (
            <>
              <Typography>
                The module manages{' '}
                {directories.length === 1 ? 'the directory' : 'these directories'} as{' '}
                {directories.length === 1 ? 'a mirror' : 'mirrors'} from then on, with the source
                from the catalog and the default schedule. The data on the volume stays as it is
                until the next sync.
              </Typography>
              {directories.length > 1 && (
                <Box component="ul" sx={{ m: 0, pl: 3, maxHeight: 200, overflowY: 'auto' }}>
                  {directories.map((d) => (
                    <li key={d}>{d}</li>
                  ))}
                </Box>
              )}
            </>
          )}
          {failure !== null && <Alert severity="error">{failure}</Alert>}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={busy}>
          {outcome ? 'Close' : 'Cancel'}
        </Button>
        {!outcome && (
          <Button
            variant="contained"
            // Not `disabled`: that would take the keyboard focus away.
            aria-disabled={busy}
            onClick={() => void submit()}
            startIcon={busy ? <CircularProgress size={16} color="inherit" /> : undefined}
            sx={{ '&[aria-disabled="true"]': { opacity: 0.7, cursor: 'default' } }}
          >
            {busy ? 'Please wait…' : 'Import'}
          </Button>
        )}
      </DialogActions>
    </Dialog>
  );
}

function OutcomeView({ outcome: { imported, skipped, conflicts } }: { outcome: Outcome }) {
  return (
    <>
      <Alert severity="warning">
        {imported.length === 0 ? 'Nothing was imported.' : `Imported: ${imported.join(', ')}.`}
      </Alert>
      {conflicts.length > 0 && (
        <Box>
          <Typography>
            Several directories lead to the same mirror name. Only one of them can be managed, and
            one conflict stops the whole import. Leave out the others and import again.
          </Typography>
          <Box component="ul" sx={{ mb: 0, pl: 3 }}>
            {conflicts.map((c) => (
              <li key={c.crName}>
                Mirror name <strong>{c.crName}</strong>: directories {c.directories.join(', ')}
              </li>
            ))}
          </Box>
        </Box>
      )}
      {skipped.length > 0 && (
        <Box>
          <Typography>Left out:</Typography>
          <Box component="ul" sx={{ my: 0, pl: 3 }}>
            {skipped.map((s) => (
              <li key={s.directory}>
                <strong>{s.directory}</strong>{' '}
                {SKIP_REASONS[s.reason] ?? `was skipped (${s.reason})`}
                {s.name && s.name !== s.directory ? ` (mirror ${s.name})` : ''}
              </li>
            ))}
          </Box>
        </Box>
      )}
    </>
  );
}
