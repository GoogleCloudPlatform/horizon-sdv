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
import { createMirror, isRefusal, updateMirror, type Mirror } from './api';
import { kindLabel, MIRROR_KINDS } from './mirrorsLogic';
import {
  createMirrorBody,
  CREDENTIALS_PREFIX,
  GC_MODES,
  LFS_MODES,
  mirrorFormValues,
  mirrorPatch,
  refusedField,
  SCHEDULE_CRON,
  validateMirrorForm,
  type MirrorField,
  type MirrorFormErrors,
  type MirrorFormValues,
} from './mirrorFormLogic';

const FIXED = 'Cannot be changed after the mirror was created.';

const optionsOf = (values: string[]): [string, string][] => values.map((v) => [v, v]);

/**
 * Form for a new mirror, or for the changeable settings of `mirror`. Mount it to open it. The values are those of the
 * moment it was opened: a later refresh of the list does not touch what the user types.
 */
export function MirrorFormDialog({
  mirror,
  onSaved,
  onUnknown,
  onClose,
}: {
  /** Null for a new mirror. */
  mirror: Mirror | null;
  /** The API accepted it. `requestId` is the first sync of a new mirror. */
  onSaved: (name: string, requestId?: string) => void;
  /** A request ended without a clear answer; the form stays open. */
  onUnknown: () => void;
  onClose: () => void;
}) {
  const id = useId();
  const [initial] = useState(() => mirrorFormValues(mirror));
  const [values, setValues] = useState(initial);
  const [errors, setErrors] = useState<MirrorFormErrors>({});
  const [failure, setFailure] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  // The state of `busy` reaches a second click only after a render.
  const running = useRef(false);
  const form = useRef<HTMLFormElement>(null);
  const alert = useRef<HTMLDivElement>(null);
  const [refused, setRefused] = useState(0);
  const editing = mirror !== null;
  const isRepo = values.kind === 'repo';
  const unchanged = editing && Object.keys(mirrorPatch(values, initial)).length === 0;

  // To the first wrong field, or to the message when no field is wrong.
  useEffect(() => {
    if (refused > 0) {
      const wrong = form.current?.querySelector<HTMLElement>('[data-invalid="true"]');
      const input = wrong?.querySelector<HTMLElement>(
        'input:not([aria-hidden]), textarea, [role="combobox"]'
      );
      if (input) {
        input.focus();
      } else {
        alert.current?.scrollIntoView?.({ block: 'nearest' });
      }
    }
  }, [refused]);

  const change = (field: MirrorField, value: string) => {
    setValues((v) => ({ ...v, [field]: value }) as MirrorFormValues);
    setErrors((e) => ({ ...e, [field]: undefined }));
  };

  const submit = async () => {
    if (running.current || unchanged) {
      return;
    }
    setFailure(null);
    const found = validateMirrorForm(values, editing ? initial : null);
    setErrors(found);
    if (Object.keys(found).length > 0) {
      setRefused((n) => n + 1);
      return;
    }
    running.current = true;
    setBusy(true);
    try {
      if (mirror) {
        await updateMirror(mirror.name, mirrorPatch(values, initial));
        onSaved(mirror.name);
      } else {
        const created = await createMirror(createMirrorBody(values));
        onSaved(created.name, created.requestId);
      }
    } catch (e: unknown) {
      const message = e instanceof Error ? e.message : 'the request failed';
      const field = refusedField(e);
      // `cron` is there only for a schedule of its own.
      if (field && (field !== 'cron' || values.schedule === SCHEDULE_CRON)) {
        setErrors({ [field]: message });
      } else if (isRefusal(e)) {
        setFailure(message);
      } else {
        setFailure(
          `The request ended with an error: ${message} It is not known whether the mirror was ${editing ? 'changed' : 'created'}. Check the list before you try again.`
        );
        onUnknown();
      }
      setRefused((n) => n + 1);
    } finally {
      running.current = false;
      setBusy(false);
    }
  };

  const field = (
    name: MirrorField,
    label: string,
    help: ReactNode = '',
    more: { required?: boolean; multiline?: boolean; fixed?: boolean; numeric?: boolean } = {}
  ) => (
    <TextField
      id={`${id}-${name}`}
      data-invalid={errors[name] !== undefined}
      fullWidth
      size="small"
      label={label}
      value={values[name]}
      onChange={(e) => change(name, e.target.value)}
      // Not `required`: the browser would show its own message.
      error={errors[name] !== undefined}
      helperText={errors[name] ?? (more.fixed ? FIXED : help)}
      multiline={more.multiline}
      autoComplete="off"
      slotProps={{
        htmlInput: {
          'aria-required': more.required,
          autoCapitalize: 'none',
          autoCorrect: 'off',
          spellCheck: false,
          readOnly: busy || more.fixed,
          inputMode: more.numeric ? 'numeric' : undefined,
        },
        formHelperText: { sx: { overflowWrap: 'anywhere' } },
      }}
    />
  );

  const select = (name: MirrorField, label: string, options: [string, string][], help = '') => (
    <TextField
      select
      id={`${id}-${name}`}
      data-invalid={errors[name] !== undefined}
      fullWidth
      size="small"
      label={label}
      value={values[name]}
      onChange={(e) => change(name, e.target.value)}
      error={errors[name] !== undefined}
      helperText={errors[name] ?? help}
      slotProps={{
        select: { readOnly: busy, displayEmpty: true },
        inputLabel: { shrink: true },
      }}
    >
      {options.map(([value, text]) => (
        <MenuItem key={value} value={value}>
          {text}
        </MenuItem>
      ))}
    </TextField>
  );

  return (
    <Dialog
      open
      // A click next to the dialog must not throw the input away.
      onClose={(_, reason) => {
        if (!busy && reason !== 'backdropClick') {
          onClose();
        }
      }}
      maxWidth="sm"
      fullWidth
      aria-labelledby={`${id}-title`}
    >
      <DialogTitle id={`${id}-title`} sx={{ overflowWrap: 'anywhere' }}>
        {mirror ? `Edit mirror ${mirror.name}` : 'Add mirror'}
      </DialogTitle>
      <DialogContent>
        <Stack
          ref={form}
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
          {editing ? (
            <Typography variant="body2" color="text.secondary">
              Changes apply from the next sync on. This does not start a sync.
            </Typography>
          ) : (
            <>
              {field('name', 'Name', 'Lower case letters, digits and hyphens.', { required: true })}
              {select(
                'kind',
                'Kind',
                MIRROR_KINDS.map((kind) => [kind, kindLabel(kind)]),
                isRepo ? 'All projects of a repo manifest.' : 'One Git repository.'
              )}
            </>
          )}
          {field('directory', 'Directory', 'Directory on the volume. Empty: the name.', {
            fixed: editing,
          })}
          {isRepo ? (
            <>
              {field(
                'manifestUrl',
                'Manifest URL',
                'https only. Empty: the default of the module.',
                {
                  fixed: editing,
                }
              )}
              {field(
                'manifestRef',
                'Manifest ref',
                'Branch or tag. Empty: the default of the module.'
              )}
              {field('manifestFile', 'Manifest file', 'Empty: the default of the module.')}
              {field('syncJobs', 'Sync jobs', 'Parallel jobs. Empty: the default of the module.', {
                numeric: true,
              })}
            </>
          ) : (
            <>
              {field('gitUrl', 'Git URL', 'https only, without a password.', {
                required: true,
                fixed: editing,
              })}
              {field(
                'branches',
                'Branches',
                'Separated by commas or lines. Empty: the default of the module.',
                { multiline: true }
              )}
              {field(
                'credentialsSecretName',
                'Credentials Secret',
                `Name of an existing Secret in the workflows namespace, starting with ${CREDENTIALS_PREFIX}. Empty: no credentials.`,
                { fixed: editing }
              )}
            </>
          )}
          {select('lfs', 'Git LFS', optionsOf(LFS_MODES))}
          {select(
            'schedule',
            'Schedule',
            [
              ['Inherit', 'Inherit'],
              ['None', 'None'],
              [SCHEDULE_CRON, 'Own schedule (cron)'],
            ],
            'Inherit: the schedules of the module. None: only syncs that somebody starts.'
          )}
          {values.schedule === SCHEDULE_CRON &&
            field('cron', 'Cron expression', 'In UTC, for example 0 3 * * 1-5.', {
              required: true,
            })}
          {field(
            'syncTimeout',
            'Sync timeout',
            'For every sync of this mirror, for example 20h or 90m. Empty: the default of the module.'
          )}
          {!editing && (
            <>
              <Typography variant="subtitle2" component="h3">
                First sync only
              </Typography>
              {select('gc', 'Garbage collection', [
                ['', 'Default of the module'],
                ...optionsOf(GC_MODES),
              ])}
              {field(
                'firstRunSyncTimeout',
                'First sync timeout',
                'The first sync copies everything and can need more time. Empty: the sync timeout.'
              )}
            </>
          )}
          {failure !== null && (
            <Alert ref={alert} severity="error" sx={{ overflowWrap: 'anywhere' }}>
              {failure}
            </Alert>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={busy}>
          Cancel
        </Button>
        <Button
          type="submit"
          form={`${id}-form`}
          variant="contained"
          disabled={unchanged && !busy}
          // Not `disabled` while busy: that would take the keyboard focus away.
          aria-disabled={busy}
          startIcon={busy ? <CircularProgress size={16} color="inherit" /> : undefined}
          sx={{ '&[aria-disabled="true"]': { opacity: 0.7, cursor: 'default' } }}
        >
          {busy ? 'Please wait…' : editing ? 'Save' : 'Create mirror'}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
