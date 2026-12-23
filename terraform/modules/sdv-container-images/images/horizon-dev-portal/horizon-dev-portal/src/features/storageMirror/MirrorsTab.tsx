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
import { useCallback, useState, type ReactNode } from 'react';
import AddIcon from '@mui/icons-material/Add';
import DeleteForeverIcon from '@mui/icons-material/DeleteForever';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import DownloadIcon from '@mui/icons-material/Download';
import EditIcon from '@mui/icons-material/Edit';
import PauseIcon from '@mui/icons-material/Pause';
import PlayArrowIcon from '@mui/icons-material/PlayArrow';
import RefreshIcon from '@mui/icons-material/Refresh';
import StopIcon from '@mui/icons-material/Stop';
import SyncIcon from '@mui/icons-material/Sync';
import {
  Alert,
  Box,
  Button,
  Checkbox,
  Chip,
  CircularProgress,
  IconButton,
  Link as MuiLink,
  MenuItem,
  Paper,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material';
import { formatLocaleDateTime, runningPhaseChipColor } from '../../pages/modulePageLogic';
import { usePortalAccess } from '../../rbac/AccessProvider';
import { CAP, hasGrant } from '../../utils/portalAccess';
import { cancelMirrorSync, deleteMirror, updateMirror, type Mirror, type SyncResult } from './api';
import { BatchStrip } from './BatchStrip';
import { CancelSyncDialog } from './CancelSyncDialog';
import { DeleteMirrorDialog, PurgeMirrorDialog } from './DeleteMirrorDialogs';
import { ImportDialog } from './ImportDialog';
import { MirrorDrawer } from './MirrorDrawer';
import { MirrorFormDialog } from './MirrorFormDialog';
import {
  cancellableRun,
  canSync,
  deleteFailed,
  FILTER_ALL,
  filterMirrors,
  filterOptions,
  kindLabel,
  lastSync,
  MIRROR_KINDS,
  MIRROR_PHASES,
  mirrorPhaseColor,
  scheduleLabel,
} from './mirrorsLogic';
import { PendingChip } from './PendingChip';
import { PendingRequestWatch } from './PendingRequestWatch';
import { SyncDialog, type SyncTarget } from './SyncDialog';
import { useMirrorActions } from './useMirrorActions';
import { useMirrorsData } from './useMirrorsData';
import { VolumePanel } from './VolumePanel';

/** An unmanaged directory can have the name of a managed mirror that uses another directory. */
function rowKey(mirror: Mirror): string {
  return mirror.managed ? mirrorKey(mirror.name) : `directory/${mirror.name}`;
}

/** rowKey of a managed mirror. */
function mirrorKey(name: string): string {
  return `mirror/${name}`;
}

/** A managed mirror can be selected for a sync, an unmanaged directory for an import. */
function canSelect(mirror: Mirror): boolean {
  return !mirror.managed || canSync(mirror);
}

/** An accepted request of a mirror that is followed until it has a run. */
interface PendingRequest {
  mirror: string;
  requestId: string;
}

/** Mirrors tab of the storage-mirror module page. */
export function MirrorsTab() {
  const { mirrors, volume } = useMirrorsData();
  const [kind, setKind] = useState(FILTER_ALL);
  const [phase, setPhase] = useState(FILTER_ALL);
  const canManage = hasGrant(usePortalAccess(), CAP.mirrorsAdmin);
  /** The open form: a mirror to edit, or null for a new one. */
  const [form, setForm] = useState<{ mirror: Mirror | null } | null>(null);
  /** The mirror whose details are open, as it was in the list then. */
  const [detail, setDetail] = useState<Mirror | null>(null);
  const [pending, setPending] = useState<PendingRequest[]>([]);
  /** rowKeys of the selected rows: managed mirrors to sync, unmanaged directories to import. */
  const [selection, setSelection] = useState<string[]>([]);
  /** The open delete dialog, with the mirror as it was in the list then. */
  const [remove, setRemove] = useState<{ mirror: Mirror; purge: boolean } | null>(null);
  const [importing, setImporting] = useState<string[] | null>(null);
  const [sync, setSync] = useState<SyncTarget | null>(null);
  const [cancel, setCancel] = useState<{ name: string; run: string } | null>(null);
  /** Runs that were told to stop. They stay the current run until they have ended. */
  const [stopping, setStopping] = useState<string[]>([]);
  const [batches, setBatches] = useState<{ id: string; results: SyncResult[] }[]>([]);
  const items = mirrors.data?.items ?? [];
  const shown = filterMirrors(items, kind, phase);
  // A row that has left the list must not come back selected.
  if (mirrors.data && selection.some((k) => !items.some((m) => rowKey(m) === k))) {
    setSelection(selection.filter((k) => items.some((m) => rowKey(m) === k)));
  }
  // A mirror that the filters hide, or that cannot be synced any more, is not synced with the others.
  const selected = shown.filter((m) => canSelect(m) && selection.includes(rowKey(m)));
  const toSync = selected.filter((m) => m.managed).map((m) => m.name);
  const toImport = selected.filter((m) => !m.managed).map((m) => m.directory);
  // The button follows the list only: a volume call that hangs must not block it.
  const { refreshing } = mirrors;

  const refresh = () => {
    if (!refreshing) {
      void mirrors.refresh();
      void volume.refresh();
    }
  };

  const { refresh: refreshMirrors } = mirrors;
  const { busy, notice, setNotice, run } = useMirrorActions(refreshMirrors);
  const onBatchEnd = useCallback(() => void refreshMirrors(), [refreshMirrors]);
  const endPending = useCallback(
    (requestId: string) => {
      setPending((all) => all.filter((p) => p.requestId !== requestId));
      void refreshMirrors();
    },
    [refreshMirrors]
  );

  return (
    <Stack spacing={2}>
      <VolumePanel volume={volume} mirrors={mirrors} />
      <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap" alignItems="center">
        <FilterSelect
          label="Kind"
          value={kind}
          options={filterOptions(
            MIRROR_KINDS,
            items.map((m) => m.kind),
            kind
          )}
          optionLabel={kindLabel}
          onChange={setKind}
        />
        <FilterSelect
          label="Phase"
          value={phase}
          options={filterOptions(
            MIRROR_PHASES,
            items.map((m) => m.status?.phase),
            phase
          )}
          onChange={setPhase}
        />
        {canManage && (
          <>
            <Button
              variant="outlined"
              disabled={toSync.length === 0}
              onClick={() => setSync({ mode: 'selected', names: toSync })}
              sx={{ ml: 'auto' }}
            >
              Sync selected{toSync.length > 0 ? ` (${toSync.length})` : ''}
            </Button>
            {items.some((m) => !m.managed) && (
              <Button
                variant="outlined"
                disabled={toImport.length === 0}
                onClick={() => setImporting(toImport)}
              >
                Import selected{toImport.length > 0 ? ` (${toImport.length})` : ''}
              </Button>
            )}
            <Button
              variant="outlined"
              disabled={!mirrors.data}
              onClick={() => setSync({ mode: 'all' })}
            >
              Sync all
            </Button>
            <Button
              variant="contained"
              startIcon={<AddIcon />}
              onClick={() => setForm({ mirror: null })}
            >
              Add mirror
            </Button>
          </>
        )}
        <Button
          variant="outlined"
          startIcon={<RefreshIcon />}
          // Not `disabled`: that would take the keyboard focus away.
          aria-disabled={refreshing}
          onClick={refresh}
          sx={{
            ml: canManage ? 0 : 'auto',
            '&[aria-disabled="true"]': { opacity: 0.6, cursor: 'default' },
          }}
        >
          {refreshing ? 'Refreshing…' : 'Refresh'}
        </Button>
      </Stack>
      {batches.map(({ id, results }) => (
        <BatchStrip
          key={id}
          batchId={id}
          results={results}
          onEnd={onBatchEnd}
          onClose={() => setBatches((all) => all.filter((b) => b.id !== id))}
        />
      ))}
      {notice && (
        <Alert
          severity={notice.severity}
          onClose={() => setNotice(null)}
          sx={{ overflowWrap: 'anywhere' }}
        >
          {notice.text}
        </Alert>
      )}
      {mirrors.error && (
        <Alert severity="error">
          Could not load the mirrors: {mirrors.error}
          {mirrors.data ? ' The table shows the last loaded data.' : ''}
        </Alert>
      )}
      {mirrors.data ? (
        <MirrorsTable
          mirrors={shown}
          pending={pending.map((p) => p.mirror)}
          onOpen={setDetail}
          actions={
            canManage
              ? {
                  busy,
                  stopping,
                  selected: selected.map(rowKey),
                  onSelect: (keys, on) =>
                    setSelection((all) => [
                      ...all.filter((k) => !keys.includes(k)),
                      ...(on ? keys : []),
                    ]),
                  onSync: (name) => setSync({ mode: 'one', name }),
                  onCancel: (name, workflow) => setCancel({ name, run: workflow }),
                  onSuspend: (name, suspend) =>
                    void run(name, `${suspend ? 'Suspend' : 'Resume'} ${name}`, () =>
                      updateMirror(name, { suspend })
                    ),
                  onEdit: (mirror) => setForm({ mirror }),
                  onDelete: (mirror, purge) => setRemove({ mirror, purge }),
                  onImport: (directory) => setImporting([directory]),
                }
              : undefined
          }
          emptyText={
            items.length === 0 ? 'There are no mirrors yet.' : 'No mirrors match the filters.'
          }
        />
      ) : !mirrors.error ? (
        <Box display="flex" justifyContent="center" py={4}>
          <CircularProgress size={32} aria-label="Loading mirrors" />
        </Box>
      ) : null}
      {detail && (
        <MirrorDrawer
          key={rowKey(detail)}
          mirror={items.find((m) => rowKey(m) === rowKey(detail)) ?? detail}
          pending={detail.managed && pending.some((p) => p.mirror === detail.name)}
          onClose={() => setDetail(null)}
        />
      )}
      {pending.map((p) => (
        <PendingRequestWatch key={p.requestId} {...p} onEnd={endPending} />
      ))}
      {sync && (
        <SyncDialog
          target={sync}
          mirrors={items}
          onSynced={({ mirror, requestId, runId, detail }) => {
            setSync(null);
            setNotice(detail ? { severity: 'info', text: `${mirror}: ${detail}` } : null);
            if (requestId && !runId) {
              setPending((all) => [
                ...all.filter((p) => p.requestId !== requestId),
                { mirror, requestId },
              ]);
            }
            void refreshMirrors();
          }}
          onBatch={({ batchId, results }) => {
            setSync(null);
            setSelection((all) =>
              all.filter((k) => !results.some((r) => k === mirrorKey(r.mirror)))
            );
            if (batchId) {
              setNotice(null);
              setBatches((all) => [...all, { id: batchId, results }]);
            } else {
              const causes = results.map((r) => `${r.mirror}: ${r.detail ?? 'not recorded'}`);
              setNotice({
                severity: 'warning',
                text: `The progress of this sync cannot be shown. ${causes.join('; ')}`,
              });
            }
            void refreshMirrors();
          }}
          onClose={() => setSync(null)}
        />
      )}
      {cancel && (
        <CancelSyncDialog
          name={cancel.name}
          onConfirm={() => {
            setCancel(null);
            void run(cancel.name, `Cancel the sync of ${cancel.name}`, async () => {
              await cancelMirrorSync(cancel.name);
              setStopping((all) => [...all, cancel.run]);
            });
          }}
          onClose={() => setCancel(null)}
        />
      )}
      {remove && !remove.purge && (
        <DeleteMirrorDialog
          mirror={remove.mirror}
          current={items.find((m) => rowKey(m) === rowKey(remove.mirror))}
          onConfirm={() => {
            const { name, uid } = remove.mirror;
            setRemove(null);
            void run(name, `Delete ${name}`, () => deleteMirror(name, { uid }));
          }}
          onClose={() => setRemove(null)}
        />
      )}
      {remove?.purge && (
        <PurgeMirrorDialog
          mirror={remove.mirror}
          current={items.find((m) => rowKey(m) === rowKey(remove.mirror))}
          onAccepted={() => {
            setRemove(null);
            setNotice({
              severity: 'info',
              text: `${remove.mirror.name} and its data are being deleted. The mirror leaves the table when that is done.`,
            });
            void refreshMirrors();
          }}
          onFailed={() => void refreshMirrors()}
          onClose={() => setRemove(null)}
        />
      )}
      {importing && (
        <ImportDialog
          directories={importing}
          onEnd={() => void refreshMirrors()}
          onImported={(names) => {
            setImporting(null);
            setNotice({ severity: 'info', text: `Imported: ${names.join(', ')}.` });
          }}
          onClose={() => setImporting(null)}
        />
      )}
      {form && (
        <MirrorFormDialog
          mirror={form.mirror}
          onSaved={(mirror, requestId) => {
            setForm(null);
            if (requestId) {
              setPending((all) => [...all, { mirror, requestId }]);
            }
            void refreshMirrors();
          }}
          onUnknown={() => void refreshMirrors()}
          onClose={() => setForm(null)}
        />
      )}
    </Stack>
  );
}

function FilterSelect({
  label,
  value,
  options,
  optionLabel = (option) => option,
  onChange,
}: {
  label: string;
  value: string;
  options: string[];
  optionLabel?: (option: string) => string;
  onChange: (value: string) => void;
}) {
  return (
    <TextField
      select
      id={`mirrors-filter-${label.toLowerCase()}`}
      size="small"
      label={label}
      value={value}
      onChange={(e) => onChange(e.target.value)}
      sx={{ minWidth: 150 }}
    >
      <MenuItem value={FILTER_ALL}>All</MenuItem>
      {options.map((option) => (
        <MenuItem key={option} value={option}>
          {optionLabel(option)}
        </MenuItem>
      ))}
    </TextField>
  );
}

/** What a user with mirrors.admin can do in the table. */
interface TableActions {
  /** Mirrors with a request of a row button. */
  busy: string[];
  stopping: string[];
  /** rowKeys of the selected rows. */
  selected: string[];
  onSelect: (keys: string[], on: boolean) => void;
  onSync: (name: string) => void;
  onCancel: (name: string, workflow: string) => void;
  onSuspend: (name: string, suspend: boolean) => void;
  onEdit: (mirror: Mirror) => void;
  onDelete: (mirror: Mirror, purge: boolean) => void;
  onImport: (directory: string) => void;
}

function MirrorsTable({
  mirrors,
  pending,
  emptyText,
  onOpen,
  actions,
}: {
  mirrors: Mirror[];
  /** Names of the mirrors whose request is followed; the list can be older than the request. */
  pending: string[];
  emptyText: string;
  onOpen: (mirror: Mirror) => void;
  /** Missing when the user cannot change mirrors. */
  actions?: TableActions;
}) {
  const selectable = mirrors.filter(canSelect).map(rowKey);
  const selected = actions?.selected.length ?? 0;
  if (mirrors.length === 0) {
    return <Typography color="text.secondary">{emptyText}</Typography>;
  }
  return (
    <TableContainer component={Paper} variant="outlined">
      <Table size="small" aria-label="Mirrors">
        <TableHead>
          <TableRow>
            {actions && (
              <TableCell padding="checkbox">
                <Checkbox
                  size="small"
                  disabled={selectable.length === 0}
                  checked={selected > 0 && selected === selectable.length}
                  indeterminate={selected > 0 && selected < selectable.length}
                  onChange={(e) => actions.onSelect(selectable, e.target.checked)}
                  slotProps={{ input: { 'aria-label': 'Select all shown mirrors' } }}
                />
              </TableCell>
            )}
            <TableCell>Name</TableCell>
            <TableCell>Kind</TableCell>
            <TableCell>Managed</TableCell>
            <TableCell>Phase</TableCell>
            <TableCell>Last sync</TableCell>
            <TableCell>Schedule</TableCell>
            <TableCell>Suspended</TableCell>
            {actions && <TableCell>Actions</TableCell>}
          </TableRow>
        </TableHead>
        <TableBody>
          {mirrors.map((m) => (
            <MirrorRow
              key={rowKey(m)}
              mirror={m}
              pending={m.managed && pending.includes(m.name)}
              onOpen={() => onOpen(m)}
              actions={actions}
            />
          ))}
        </TableBody>
      </Table>
    </TableContainer>
  );
}

function MirrorRow({
  mirror,
  pending,
  onOpen,
  actions,
}: {
  mirror: Mirror;
  pending: boolean;
  onOpen: () => void;
  actions?: TableActions;
}) {
  const { managed, status } = mirror;
  const sync = lastSync(mirror);
  // Unmanaged entries have no phase, only the status text of the catalog.
  const phase = managed ? status?.phase : mirror.catalog?.status;
  return (
    <TableRow hover onClick={onOpen} sx={{ cursor: 'pointer' }}>
      {actions && (
        <TableCell padding="checkbox" onClick={(e) => e.stopPropagation()}>
          <Checkbox
            size="small"
            disabled={!canSelect(mirror)}
            checked={actions.selected.includes(rowKey(mirror))}
            onChange={(e) => actions.onSelect([rowKey(mirror)], e.target.checked)}
            slotProps={{
              input: { 'aria-label': `Select ${managed ? '' : 'directory '}${mirror.name}` },
            }}
          />
        </TableCell>
      )}
      <TableCell sx={{ minWidth: 200 }}>
        <Typography fontWeight={500} sx={{ overflowWrap: 'anywhere' }}>
          {/* For the keyboard; its click is the click of the row. */}
          <MuiLink
            component="button"
            type="button"
            underline="hover"
            color="inherit"
            sx={{ font: 'inherit', textAlign: 'left', overflowWrap: 'anywhere' }}
          >
            {mirror.name}
          </MuiLink>
        </Typography>
        {mirror.directory !== mirror.name ? (
          <Typography variant="caption" color="text.secondary" sx={{ overflowWrap: 'anywhere' }}>
            Directory: {mirror.directory}
          </Typography>
        ) : null}
      </TableCell>
      <TableCell>{kindLabel(mirror.kind)}</TableCell>
      <TableCell>{managed ? 'Yes' : 'No'}</TableCell>
      <TableCell>
        <Stack direction="row" spacing={0.5} useFlexGap flexWrap="wrap">
          <Chip
            size="small"
            variant="outlined"
            label={phase || '—'}
            color={managed ? mirrorPhaseColor(phase) : 'default'}
          />
          {pending || status?.pendingRequestId ? <PendingChip /> : null}
        </Stack>
      </TableCell>
      <TableCell>
        {sync ? (
          <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap" alignItems="center">
            <span>{formatLocaleDateTime(sync.time)}</span>
            <Chip
              size="small"
              variant="outlined"
              label={sync.result}
              color={runningPhaseChipColor(sync.result)}
            />
          </Stack>
        ) : (
          'Never'
        )}
      </TableCell>
      <TableCell>{scheduleLabel(mirror)}</TableCell>
      <TableCell>{!managed ? '—' : mirror.spec?.suspend ? 'Yes' : 'No'}</TableCell>
      {actions && (
        <TableCell onClick={(e) => e.stopPropagation()}>
          {!managed ? (
            <RowButton
              label={`Import ${mirror.directory}`}
              icon={<DownloadIcon fontSize="small" />}
              disabled={false}
              onClick={() => actions.onImport(mirror.directory)}
            />
          ) : phase !== 'Deleting' ? (
            <RowActions mirror={mirror} actions={actions} />
          ) : deleteFailed(mirror) ? (
            <DeleteButton mirror={mirror} actions={actions} />
          ) : null}
        </TableCell>
      )}
    </TableRow>
  );
}

function RowActions({ mirror, actions }: { mirror: Mirror; actions: TableActions }) {
  const { name } = mirror;
  const workflow = cancellableRun(mirror);
  const suspended = mirror.spec?.suspend === true;
  const busy = actions.busy.includes(name);
  return (
    // Three buttons in a line, so that the table fits next to the sidebar at 1280 px.
    <Stack direction="row" flexWrap="wrap" sx={{ width: 90 }}>
      {workflow ? (
        <RowButton
          label={`Cancel the sync of ${name}`}
          icon={<StopIcon fontSize="small" />}
          disabled={busy || actions.stopping.includes(workflow)}
          onClick={() => actions.onCancel(name, workflow)}
        />
      ) : canSync(mirror) ? (
        <RowButton
          label={`Sync ${name}`}
          icon={<SyncIcon fontSize="small" />}
          disabled={busy}
          onClick={() => actions.onSync(name)}
        />
      ) : null}
      <RowButton
        label={`${suspended ? 'Resume' : 'Suspend'} ${name}`}
        icon={suspended ? <PlayArrowIcon fontSize="small" /> : <PauseIcon fontSize="small" />}
        disabled={busy}
        onClick={() => actions.onSuspend(name, !suspended)}
      />
      <RowButton
        label={`Edit ${name}`}
        icon={<EditIcon fontSize="small" />}
        disabled={false}
        onClick={() => actions.onEdit(mirror)}
      />
      <DeleteButton mirror={mirror} actions={actions} />
      <RowButton
        label={`Delete ${name} with its data`}
        icon={<DeleteForeverIcon fontSize="small" color="error" />}
        disabled={busy}
        onClick={() => actions.onDelete(mirror, true)}
      />
    </Stack>
  );
}

function DeleteButton({ mirror, actions }: { mirror: Mirror; actions: TableActions }) {
  return (
    <RowButton
      label={`Delete ${mirror.name} and keep its data`}
      icon={<DeleteOutlineIcon fontSize="small" />}
      disabled={actions.busy.includes(mirror.name)}
      onClick={() => actions.onDelete(mirror, false)}
    />
  );
}

function RowButton({
  label,
  icon,
  disabled,
  onClick,
}: {
  label: string;
  icon: ReactNode;
  disabled: boolean;
  onClick: () => void;
}) {
  return (
    <Tooltip title={label}>
      <IconButton
        size="small"
        aria-label={label}
        // Not `disabled`: that would take the keyboard focus and the tooltip away.
        aria-disabled={disabled}
        onClick={disabled ? undefined : onClick}
        sx={{ '&[aria-disabled="true"]': { opacity: 0.4, cursor: 'default' } }}
      >
        {icon}
      </IconButton>
    </Tooltip>
  );
}
