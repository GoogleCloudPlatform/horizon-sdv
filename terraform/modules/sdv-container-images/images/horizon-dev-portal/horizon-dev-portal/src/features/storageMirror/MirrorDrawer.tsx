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
import { useEffect, useId, useState, type ReactNode } from 'react';
import CloseIcon from '@mui/icons-material/Close';
import OpenInNewOutlinedIcon from '@mui/icons-material/OpenInNewOutlined';
import {
  Alert,
  Box,
  Button,
  Chip,
  CircularProgress,
  Drawer,
  IconButton,
  LinearProgress,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableRow,
  Typography,
} from '@mui/material';
import {
  argoWorkflowUiUrl,
  formatDurationBetween,
  formatLocaleDateTime,
  runningPhaseChipColor,
} from '../../pages/modulePageLogic';
import { usePortalAccess } from '../../rbac/AccessProvider';
import { CAP, hasGrant } from '../../utils/portalAccess';
import { getWorkflowNamespace, type Mirror, type MirrorRun } from './api';
import {
  mirrorFacts,
  progressFacts,
  progressPhaseLabel,
  runTypeLabel,
  type Fact,
} from './mirrorDetailLogic';
import { catalogSyncTime, kindLabel, mirrorPhaseColor } from './mirrorsLogic';
import { PendingChip } from './PendingChip';
import { useMirrorDetail } from './useMirrorDetail';

/** Details of one mirror, next to the table. Mount it to open it, with a key per mirror. */
export function MirrorDrawer({
  mirror,
  pending,
  onClose,
}: {
  mirror: Mirror;
  /** A request of this mirror is followed; the loaded status can be older. */
  pending: boolean;
  onClose: () => void;
}) {
  const titleId = useId();
  return (
    <Drawer
      open
      anchor="right"
      onClose={onClose}
      // Above the bar of the portal, which covers other drawers.
      sx={{ zIndex: 'modal' }}
      slotProps={{
        paper: {
          role: 'dialog',
          'aria-modal': true,
          'aria-labelledby': titleId,
          sx: { width: { xs: '100%', sm: 560 }, p: 3 },
        },
      }}
    >
      <Stack spacing={3}>
        <Stack direction="row" spacing={1} alignItems="flex-start">
          <Box sx={{ flex: 1, minWidth: 0 }}>
            <Typography id={titleId} variant="h6" component="h2" sx={{ overflowWrap: 'anywhere' }}>
              {mirror.name}
            </Typography>
            <Typography variant="body2" color="text.secondary">
              {kindLabel(mirror.kind)} mirror{mirror.managed ? '' : ', not managed by the module'}
            </Typography>
          </Box>
          <IconButton aria-label="Close the details" onClick={onClose}>
            <CloseIcon />
          </IconButton>
        </Stack>
        {mirror.managed && <LiveDetails mirror={mirror} pending={pending} />}
        <Section title={mirror.managed ? 'Settings' : 'Catalog entry'}>
          <Facts facts={mirrorFacts(mirror)} />
        </Section>
      </Stack>
    </Drawer>
  );
}

function LiveDetails({ mirror, pending }: { mirror: Mirror; pending: boolean }) {
  const { status, runs, error, gone } = useMirrorDetail(mirror.name);
  const canOpenArgo = hasGrant(usePortalAccess(), CAP.openArgoWorkflows);
  const run = status?.currentRun ?? status?.lastRun;
  const lastSuccess = status?.lastSuccessfulSyncTime || catalogSyncTime(mirror.catalog);
  const dispatched = status?.conditions?.find((c) => c.type === 'Dispatched');
  const isPending = Boolean(status?.pendingRequestId) || (pending && !status?.currentRun);

  return (
    <>
      {error !== null && (
        <Alert severity="warning" sx={{ overflowWrap: 'anywhere' }}>
          {gone
            ? 'This mirror does not exist any more.'
            : `Could not load the state: ${error}${status ? ' The last loaded state is shown.' : ''}`}
        </Alert>
      )}
      {status ? (
        <Section title="State">
          <Stack spacing={1.5}>
            <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap">
              <Chip
                size="small"
                variant="outlined"
                label={status.phase || '—'}
                color={mirrorPhaseColor(status.phase)}
              />
              {isPending && <PendingChip />}
            </Stack>
            <Typography variant="body2">
              Last successful sync: {lastSuccess ? formatLocaleDateTime(lastSuccess) : 'Never'}
            </Typography>
            {dispatched?.status === 'False' && (
              <Alert severity="warning" role="status" sx={{ overflowWrap: 'anywhere' }}>
                The last request has no run ({dispatched.reason}): {dispatched.message}
              </Alert>
            )}
            {run && <RunDetails kind={mirror.kind} run={run} active={!!status.currentRun} />}
            {run?.workflowName && canOpenArgo && (
              <ArgoLink key={run.workflowName} workflow={run.workflowName} />
            )}
          </Stack>
        </Section>
      ) : error === null ? (
        <Box display="flex" justifyContent="center">
          <CircularProgress size={28} aria-label="Loading the state" />
        </Box>
      ) : null}
      {runs && (
        <Section title="Runs">
          <RunHistory runs={runs} />
        </Section>
      )}
      {status?.conditions && status.conditions.length > 0 && (
        <Section title="Conditions">
          <Facts
            facts={status.conditions.map((c) => [
              c.type,
              `${c.status}, ${c.reason}${c.message ? `: ${c.message}` : ''}`,
            ])}
          />
        </Section>
      )}
    </>
  );
}

function RunDetails({
  kind,
  run,
  active,
}: {
  kind: string | undefined;
  run: MirrorRun;
  active: boolean;
}) {
  if (!active) {
    return run.phase !== 'Succeeded' && run.message ? (
      <Alert severity="error" role="note" sx={{ overflowWrap: 'anywhere' }}>
        {runTypeLabel(run)} ended with {run.phase}: {run.message}
      </Alert>
    ) : null;
  }
  const { progress } = run;
  if (!progress) {
    return (
      <Typography variant="body2" color="text.secondary">
        {runTypeLabel(run)} is active and has not reported any progress yet.
      </Typography>
    );
  }
  const percent = Math.min(100, Math.max(0, progress.overallPercent ?? 0));
  return (
    <Box>
      <Stack direction="row" justifyContent="space-between">
        <Typography variant="body2">
          {runTypeLabel(run)}: {progressPhaseLabel(progress.phase)}
          {progress.state === 'retrying' ? ' (retrying)' : ''}
        </Typography>
        <Typography variant="body2">{percent}%</Typography>
      </Stack>
      <LinearProgress
        variant="determinate"
        value={percent}
        aria-label="Progress of the run"
        sx={{ my: 1 }}
      />
      <Facts facts={progressFacts(kind, progress)} />
      {(progress.stale || progress.updatedAt) && (
        <Typography variant="caption" color="text.secondary" component="p" sx={{ mt: 1 }}>
          {progress.stale ? 'These numbers can be out of date. ' : ''}
          {progress.updatedAt ? `Reported ${formatLocaleDateTime(progress.updatedAt)}` : ''}
        </Typography>
      )}
    </Box>
  );
}

/** Link to a run in Argo Workflows. Nothing while its namespace is not known, also when the run was cleaned up. */
function ArgoLink({ workflow }: { workflow: string }) {
  const [namespace, setNamespace] = useState<string | null>(null);
  useEffect(() => {
    const unmount = new AbortController();
    void getWorkflowNamespace(workflow, unmount.signal).then((found) => {
      if (!unmount.signal.aborted) {
        setNamespace(found);
      }
    });
    return () => unmount.abort();
  }, [workflow]);
  return namespace ? (
    <Button
      size="small"
      href={argoWorkflowUiUrl(workflow, namespace)}
      target="_blank"
      rel="noopener noreferrer"
      startIcon={<OpenInNewOutlinedIcon />}
      sx={{ alignSelf: 'flex-start' }}
    >
      Open in Argo Workflows
    </Button>
  ) : null;
}

function RunHistory({ runs }: { runs: MirrorRun[] }) {
  if (runs.length === 0) {
    return <Typography color="text.secondary">No run has ended yet.</Typography>;
  }
  return (
    <Box sx={{ overflowX: 'auto' }}>
      <Table size="small" aria-label="Runs">
        <TableHead>
          <TableRow>
            <TableCell>Result</TableCell>
            <TableCell>Started</TableCell>
            <TableCell>Duration</TableCell>
            <TableCell>Run</TableCell>
          </TableRow>
        </TableHead>
        <TableBody>
          {runs.map((run, i) => (
            <TableRow key={run.workflowName ?? i}>
              <TableCell>
                <Chip
                  size="small"
                  variant="outlined"
                  label={run.phase || 'Unknown'}
                  color={runningPhaseChipColor(run.phase)}
                />
              </TableCell>
              <TableCell>{formatLocaleDateTime(run.startedAt)}</TableCell>
              <TableCell>{formatDurationBetween(run.startedAt, run.finishedAt)}</TableCell>
              <TableCell sx={{ minWidth: 140, overflowWrap: 'anywhere' }}>
                {runTypeLabel(run)}
                <Typography variant="caption" color="text.secondary" component="p">
                  {run.workflowName}
                </Typography>
                {run.phase !== 'Succeeded' && run.message ? (
                  <Typography variant="caption" component="p">
                    {run.message}
                  </Typography>
                ) : null}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </Box>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Box component="section" aria-label={title}>
      <Typography variant="subtitle1" component="h3" fontWeight={600} sx={{ mb: 1 }}>
        {title}
      </Typography>
      {children}
    </Box>
  );
}

function Facts({ facts }: { facts: Fact[] }) {
  return (
    <Box
      component="dl"
      sx={{ display: 'grid', gridTemplateColumns: '150px 1fr', columnGap: 2, rowGap: 0.5, m: 0 }}
    >
      {facts.map(([label, value]) => (
        <Box key={label} sx={{ display: 'contents' }}>
          <Typography
            component="dt"
            variant="body2"
            color="text.secondary"
            sx={{ overflowWrap: 'anywhere' }}
          >
            {label}
          </Typography>
          <Typography
            component="dd"
            variant="body2"
            sx={{ m: 0, minWidth: 0, overflowWrap: 'anywhere' }}
          >
            {value}
          </Typography>
        </Box>
      ))}
    </Box>
  );
}
