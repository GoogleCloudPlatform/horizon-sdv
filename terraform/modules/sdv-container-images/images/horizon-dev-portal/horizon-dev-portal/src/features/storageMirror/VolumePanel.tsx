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
import { useEffect, useRef, useState, type ReactNode } from 'react';
import {
  Alert,
  Box,
  Button,
  Chip,
  CircularProgress,
  Link as MuiLink,
  Paper,
  Stack,
  Typography,
} from '@mui/material';
import { Link } from 'react-router-dom';
import { formatLocaleDateTime } from '../../pages/modulePageLogic';
import { usePortalAccess } from '../../rbac/AccessProvider';
import { CAP, hasGrant } from '../../utils/portalAccess';
import type { MirrorList, MirrorVolume } from './api';
import type { Polled } from './useMirrorsData';
import { DestroyVolumeDialog, RecreateVolumeDialog } from './VolumeDialogs';
import {
  actualCapacityText,
  canLeaveDestroy,
  destroyStepLabel,
  formatGiB,
  usageText,
  volumeAction,
  volumeIdentity,
  volumeProblems,
  volumeState,
  type VolumeAction,
} from './volumeLogic';

/** The end of a request whose dialog is closed. `error` is null when the API accepted it. */
interface Outcome {
  action: VolumeAction;
  error: string | null;
}

/** State of the mirror volume, and for users with mirrors.admin its destroy and recreate. */
export function VolumePanel({
  volume,
  mirrors,
}: {
  volume: Polled<MirrorVolume>;
  mirrors: Polled<MirrorList>;
}) {
  const access = usePortalAccess();
  const [dialog, setDialog] = useState<{
    action: VolumeAction;
    instance: string;
    identity: string | null;
  } | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const [finished, setFinished] = useState(0);
  const panel = useRef<HTMLDivElement>(null);
  const { data, error } = volume;

  // The button that opened the dialog is usually gone with the state it belonged to.
  useEffect(() => {
    if (finished > 0) {
      panel.current?.focus();
    }
  }, [finished]);

  // An accepted request needs no message of its own once the new state is loaded.
  if (outcome && outcome.error === null && error === null) {
    setOutcome(null);
  }

  const open = (action: VolumeAction, shown: MirrorVolume) => {
    setOutcome(null);
    setDialog({ action, instance: shown.instance, identity: volumeIdentity(shown) });
    // The dialog names the mirrors that are lost.
    void volume.refresh();
    void mirrors.refresh();
  };

  const dialogProps = dialog && {
    instance: dialog.instance,
    identity: dialog.identity,
    volume,
    mirrors,
    refresh: volume.refresh,
    onDone: (requestError: string | null) => {
      setDialog(null);
      setOutcome({ action: dialog.action, error: requestError });
      setFinished((n) => n + 1);
      void mirrors.refresh();
    },
    onClose: () => setDialog(null),
  };

  return (
    <Paper
      ref={panel}
      variant="outlined"
      component="section"
      aria-label="Volume"
      tabIndex={-1}
      sx={{ p: 2, '&:focus': { outline: 'none' } }}
    >
      <Stack spacing={2}>
        {outcome && (
          <OutcomeAlert outcome={outcome} volume={volume} onClose={() => setOutcome(null)} />
        )}
        {error !== null && (
          <Alert severity="warning">
            Could not load the volume: {error}
            {data ? ' The last loaded values are shown; they can be out of date.' : ''}
          </Alert>
        )}
        {data ? (
          <>
            <VolumeDetails
              volume={data}
              outdated={error !== null}
              canManage={hasGrant(access, CAP.mirrorsAdmin)}
            />
            <VolumeActions
              volume={data}
              outdated={error !== null}
              canManage={hasGrant(access, CAP.mirrorsAdmin)}
              canOpenModules={hasGrant(access, CAP.modules)}
              onOpen={(action) => open(action, data)}
            />
          </>
        ) : error === null ? (
          <Stack direction="row" spacing={1} alignItems="center">
            <CircularProgress size={20} aria-label="Loading the volume" />
            <Typography color="text.secondary">Loading the volume…</Typography>
          </Stack>
        ) : null}
      </Stack>
      {dialog && dialogProps ? (
        dialog.action === 'recreate' ? (
          <RecreateVolumeDialog {...dialogProps} />
        ) : (
          <DestroyVolumeDialog again={dialog.action === 'confirmDestroyAgain'} {...dialogProps} />
        )
      ) : null}
    </Paper>
  );
}

/** What is known after a request that failed without a refusal, or whose new state could not be loaded. */
function OutcomeAlert({
  outcome: { action, error },
  volume,
  onClose,
}: {
  outcome: Outcome;
  volume: Polled<MirrorVolume>;
  onClose: () => void;
}) {
  const name = action === 'recreate' ? 'recreate' : 'destroy';
  if (error === null) {
    return (
      <Alert severity="info">
        The {name} was accepted, but the new state could not be loaded yet.
      </Alert>
    );
  }
  // The state that the request was for is over.
  const started =
    volume.error === null && volume.data !== null && volumeAction(volume.data) !== action;
  return (
    <Alert severity="warning" onClose={onClose}>
      The {name} request ended with an error: {error}{' '}
      {started
        ? `The ${name} has started all the same; the state below is current.`
        : `It is not known whether the ${name} has started. Check the state below again before you repeat it.`}
    </Alert>
  );
}

function VolumeDetails({
  volume,
  outdated,
  canManage,
}: {
  volume: MirrorVolume;
  outdated: boolean;
  canManage: boolean;
}) {
  const state = volumeState(volume);
  const problems = volumeProblems(volume);
  const { usageReportedAt } = volume.status;
  const usageTime = usageReportedAt && volume.status.phase !== 'Destroyed';
  return (
    <>
      <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap" alignItems="center">
        <Typography variant="h6" component="h2">
          Volume
        </Typography>
        <Chip
          size="small"
          variant="outlined"
          color={state.kind === 'destroyed' || state.kind === 'none' ? 'default' : state.severity}
          label={outdated ? `${state.label} (last known)` : state.label}
        />
      </Stack>
      {(state.messages.length > 0 || state.step) && (
        // Polite, unlike the errors: the state is no answer to something the user did.
        <Alert severity={state.severity} role="status" sx={{ overflowWrap: 'anywhere' }}>
          {state.step && (
            <Typography variant="body2" fontWeight={600}>
              Step {destroyStepLabel(state.step)}
            </Typography>
          )}
          {state.messages.map((message) => (
            <Typography key={message} variant="body2">
              {message}
            </Typography>
          ))}
          {canManage && canLeaveDestroy(state) && (
            <Typography variant="body2">
              To keep the data instead: set mirror.volume.allowDestroy to false in Git, then disable
              and enable the module. Mirrors that are already removed come back with an import.
            </Typography>
          )}
          {state.reason && (
            <Typography variant="caption" component="p">
              Reason: {state.reason}
            </Typography>
          )}
        </Alert>
      )}
      {problems.map((c) => (
        <Alert
          key={c.type}
          severity={c.type === 'VolumeInitialized' ? 'info' : 'warning'}
          role="status"
          sx={{ overflowWrap: 'anywhere' }}
        >
          {c.message}
          <Typography variant="caption" component="p">
            Reason: {c.reason}
          </Typography>
        </Alert>
      ))}
      <Box
        component="dl"
        sx={{
          display: 'grid',
          gridTemplateColumns: { xs: 'repeat(2, 1fr)', md: 'repeat(3, 1fr)' },
          gap: 2,
          m: 0,
        }}
      >
        <Fact label="Instance">{volume.instance}</Fact>
        <Fact label="Tier">{volume.tier || '—'}</Fact>
        <Fact label="Requested capacity">{formatGiB(volume.requestedCapacityGb)}</Fact>
        <Fact label="Actual capacity">{actualCapacityText(volume)}</Fact>
        <Fact label="Used">{usageText(volume, 'usedBytes')}</Fact>
        <Fact label="Available">{usageText(volume, 'availableBytes')}</Fact>
      </Box>
      {usageTime && (
        <Typography variant="caption" color="text.secondary">
          Usage reported {formatLocaleDateTime(usageReportedAt)}
        </Typography>
      )}
    </>
  );
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Box sx={{ minWidth: 0 }}>
      <Typography component="dt" variant="caption" color="text.secondary">
        {label}
      </Typography>
      <Typography component="dd" variant="body2" sx={{ m: 0, overflowWrap: 'anywhere' }}>
        {children}
      </Typography>
    </Box>
  );
}

function VolumeActions({
  volume,
  outdated,
  canManage,
  canOpenModules,
  onOpen,
}: {
  volume: MirrorVolume;
  outdated: boolean;
  canManage: boolean;
  canOpenModules: boolean;
  onOpen: (action: VolumeAction) => void;
}) {
  const action = canManage ? volumeAction(volume) : null;
  const capacity = canOpenModules && volume.status.phase !== 'Destroying';
  if (!action && !capacity) {
    return null;
  }
  const locked = action !== null && action !== 'recreate' && volume.allowDestroy !== true;
  const label = {
    destroy: 'Destroy volume',
    confirmDestroyAgain: 'Confirm the destroy again',
    recreate: 'Recreate volume',
  };
  return (
    <Stack spacing={1} alignItems="flex-start">
      {action && (
        <Button
          variant="outlined"
          color={action === 'recreate' ? 'primary' : 'error'}
          disabled={locked || outdated}
          onClick={() => onOpen(action)}
        >
          {label[action]}
        </Button>
      )}
      {action && (locked || outdated) && (
        <Typography variant="body2" color="text.secondary">
          {locked
            ? 'The destroy is locked: mirror.volume.allowDestroy is not true in Git.'
            : 'Available again when the state of the volume can be loaded.'}
        </Typography>
      )}
      {capacity && (
        <Typography variant="body2" color="text.secondary">
          <MuiLink component={Link} to="/admin/modules">
            Change capacity
          </MuiLink>{' '}
          opens Administration → Modules. The value is mirror.volume.capacityGb in the module
          configuration in Git.
        </Typography>
      )}
    </Stack>
  );
}
