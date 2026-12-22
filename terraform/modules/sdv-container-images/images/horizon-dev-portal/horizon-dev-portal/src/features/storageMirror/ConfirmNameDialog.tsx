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
import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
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
  TextField,
  Typography,
} from '@mui/material';

/**
 * Dialog for a change that deletes data or cannot be undone: the button works only after the user has typed `name` exactly.
 * Mount it to open it, so that every opening starts with an empty field. The typed text stays while the dialog is open,
 * whatever its props do. Enter in the field does not confirm.
 *
 * The caller owns the request: while `busy` the dialog can neither be confirmed again nor closed, and its result decides
 * whether the dialog is closed or shows `error`.
 */
export function ConfirmNameDialog({
  title,
  name,
  nameLabel,
  confirmLabel,
  busyLabel,
  busy,
  blocked,
  error,
  extra,
  confirmColor = 'error',
  onConfirm,
  onClose,
  children,
}: {
  title: string;
  /** The text to type. It must be the one the request will use. */
  name: string;
  /** What `name` is, for example "instance name". */
  nameLabel: string;
  confirmLabel: string;
  busyLabel: string;
  busy: boolean;
  /** Why the action cannot be confirmed now, or null. */
  blocked: string | null;
  /** Message of the last refused request, or null. */
  error: string | null;
  /** Shown below `error`, for a further choice that it asks for. */
  extra?: ReactNode;
  confirmColor?: 'error' | 'primary';
  onConfirm: () => void;
  onClose: () => void;
  children: ReactNode;
}) {
  const titleId = useId();
  const promptId = useId();
  const [typed, setTyped] = useState('');
  const answer = useRef<HTMLDivElement>(null);
  const confirmed = name !== '' && typed === name && blocked === null;

  // On a small screen the answer is below the visible part of the dialog.
  useEffect(() => {
    if (error !== null || blocked !== null) {
      answer.current?.scrollIntoView?.({ block: 'nearest' });
    }
  }, [error, blocked]);

  return (
    <Dialog
      open
      onClose={busy ? undefined : onClose}
      maxWidth="sm"
      fullWidth
      aria-labelledby={titleId}
    >
      <DialogTitle id={titleId} sx={{ overflowWrap: 'anywhere' }}>
        {title}
      </DialogTitle>
      <DialogContent>
        <Stack spacing={2}>
          {children}
          <Box>
            <Typography id={promptId} sx={{ mb: 1 }}>
              To confirm, type the {nameLabel}:{' '}
              <Box component="strong" sx={{ overflowWrap: 'anywhere' }}>
                {name}
              </Box>
            </Typography>
            <TextField
              fullWidth
              size="small"
              label={nameLabel.charAt(0).toUpperCase() + nameLabel.slice(1)}
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              autoComplete="off"
              slotProps={{
                htmlInput: {
                  'aria-describedby': promptId,
                  autoCapitalize: 'none',
                  autoCorrect: 'off',
                  spellCheck: false,
                  readOnly: busy,
                },
              }}
            />
          </Box>
          {(error !== null || blocked !== null) && (
            <Stack ref={answer} spacing={2} sx={{ overflowWrap: 'anywhere' }}>
              {error !== null && <Alert severity="error">{error}</Alert>}
              {error !== null && extra}
              {blocked !== null && <Alert severity="warning">{blocked}</Alert>}
            </Stack>
          )}
        </Stack>
      </DialogContent>
      <DialogActions sx={{ flexWrap: 'wrap', gap: 1 }}>
        <Button onClick={onClose} disabled={busy}>
          Cancel
        </Button>
        <Button
          variant="contained"
          color={confirmColor}
          disabled={!confirmed && !busy}
          // Not `disabled` while busy: that would take the keyboard focus away.
          aria-disabled={busy}
          startIcon={busy ? <CircularProgress size={16} color="inherit" /> : undefined}
          onClick={() => {
            if (confirmed && !busy) {
              onConfirm();
            }
          }}
          sx={{ '&[aria-disabled="true"]': { opacity: 0.7, cursor: 'default' } }}
        >
          {busy ? busyLabel : confirmLabel}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
