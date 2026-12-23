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
import AddIcon from '@mui/icons-material/Add';
import RefreshIcon from '@mui/icons-material/Refresh';
import {
  Alert,
  Box,
  Button,
  Chip,
  CircularProgress,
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
  Typography,
} from '@mui/material';
import { formatLocaleDateTime, runningPhaseChipColor } from '../../pages/modulePageLogic';
import { usePortalAccess } from '../../rbac/AccessProvider';
import { CAP, hasGrant } from '../../utils/portalAccess';
import type { Mirror } from './api';
import { MirrorFormDialog } from './MirrorFormDialog';
import {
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
import { PendingRequestWatch } from './PendingRequestWatch';
import { useMirrorsData } from './useMirrorsData';
import { VolumePanel } from './VolumePanel';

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
  const [pending, setPending] = useState<PendingRequest[]>([]);
  const items = mirrors.data?.items ?? [];
  // The button follows the list only: a volume call that hangs must not block it.
  const { refreshing } = mirrors;

  const refresh = () => {
    if (!refreshing) {
      void mirrors.refresh();
      void volume.refresh();
    }
  };

  const { refresh: refreshMirrors } = mirrors;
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
          <Button
            variant="contained"
            startIcon={<AddIcon />}
            onClick={() => setForm({ mirror: null })}
            sx={{ ml: 'auto' }}
          >
            Add mirror
          </Button>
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
      {mirrors.error && (
        <Alert severity="error">
          Could not load the mirrors: {mirrors.error}
          {mirrors.data ? ' The table shows the last loaded data.' : ''}
        </Alert>
      )}
      {mirrors.data ? (
        <MirrorsTable
          mirrors={filterMirrors(items, kind, phase)}
          pending={pending.map((p) => p.mirror)}
          onEdit={canManage ? (mirror) => setForm({ mirror }) : undefined}
          emptyText={
            items.length === 0 ? 'There are no mirrors yet.' : 'No mirrors match the filters.'
          }
        />
      ) : !mirrors.error ? (
        <Box display="flex" justifyContent="center" py={4}>
          <CircularProgress size={32} aria-label="Loading mirrors" />
        </Box>
      ) : null}
      {pending.map((p) => (
        <PendingRequestWatch key={p.requestId} {...p} onEnd={endPending} />
      ))}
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

function MirrorsTable({
  mirrors,
  pending,
  emptyText,
  onEdit,
}: {
  mirrors: Mirror[];
  /** Names of the mirrors whose request is followed; the list can be older than the request. */
  pending: string[];
  emptyText: string;
  /** Missing when the user cannot change mirrors. */
  onEdit?: (mirror: Mirror) => void;
}) {
  if (mirrors.length === 0) {
    return <Typography color="text.secondary">{emptyText}</Typography>;
  }
  return (
    <TableContainer component={Paper} variant="outlined">
      <Table size="small" aria-label="Mirrors">
        <TableHead>
          <TableRow>
            <TableCell>Name</TableCell>
            <TableCell>Kind</TableCell>
            <TableCell>Managed</TableCell>
            <TableCell>Phase</TableCell>
            <TableCell>Last sync</TableCell>
            <TableCell>Schedule</TableCell>
            <TableCell>Suspended</TableCell>
            {onEdit && <TableCell>Actions</TableCell>}
          </TableRow>
        </TableHead>
        <TableBody>
          {mirrors.map((m) => (
            // An unmanaged directory can have the name of a managed mirror that uses another directory.
            <MirrorRow
              key={`${m.managed ? 'mirror' : 'directory'}/${m.name}`}
              mirror={m}
              pending={m.managed && pending.includes(m.name)}
              onEdit={onEdit}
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
  onEdit,
}: {
  mirror: Mirror;
  pending: boolean;
  onEdit?: (mirror: Mirror) => void;
}) {
  const { managed, status } = mirror;
  const sync = lastSync(mirror);
  // Unmanaged entries have no phase, only the status text of the catalog.
  const phase = managed ? status?.phase : mirror.catalog?.status;
  return (
    <TableRow hover>
      <TableCell sx={{ minWidth: 200 }}>
        <Typography fontWeight={500} sx={{ overflowWrap: 'anywhere' }}>
          {mirror.name}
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
          {pending || status?.pendingRequestId ? (
            <Chip size="small" variant="outlined" label="Request pending" />
          ) : null}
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
      {onEdit && (
        <TableCell>
          {managed && phase !== 'Deleting' && (
            <Button size="small" aria-label={`Edit ${mirror.name}`} onClick={() => onEdit(mirror)}>
              Edit
            </Button>
          )}
        </TableCell>
      )}
    </TableRow>
  );
}
