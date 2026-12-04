// Copyright (c) 2024-2026 Accenture, All Rights Reserved.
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
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import CloudOutlinedIcon from '@mui/icons-material/CloudOutlined';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import HelpOutlineIcon from '@mui/icons-material/HelpOutline';
import DownloadOutlinedIcon from '@mui/icons-material/DownloadOutlined';
import Inventory2OutlinedIcon from '@mui/icons-material/Inventory2Outlined';
import OpenInNewOutlinedIcon from '@mui/icons-material/OpenInNewOutlined';
import StopOutlinedIcon from '@mui/icons-material/StopOutlined';
import LockOutlinedIcon from '@mui/icons-material/LockOutlined';
import TerminalOutlinedIcon from '@mui/icons-material/TerminalOutlined';
import {
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  Chip,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  FormHelperText,
  IconButton,
  InputAdornment,
  InputLabel,
  MenuItem,
  Select,
  Stack,
  Tab,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Tabs,
  TextField,
  Tooltip,
  Typography,
  Paper,
} from '@mui/material';
import { useTheme } from '@mui/material/styles';
import { useParams, useSearchParams } from 'react-router-dom';
import { apiHorizon, apiMm } from '../utils/api';
import { authService } from '../utils/auth';
import { formatMiBToDecimalGBAdornment } from '../utils/formatMiBSize';
import {
  DIALOG_LAYOUT_COOKIE_WORKFLOW_DETAIL,
  DIALOG_LAYOUT_COOKIE_WORKFLOW_LOGS,
  useResizableDialogSize,
} from '../utils/dialogLayoutCookie';
import { useMaxWorkflowLogLines } from '../utils/logBufferSettings';
import { injectOverviewPortalTheme } from '../utils/overviewPortalTheme';
import { workflowPassesSubmittedFromFilter } from '../utils/workflowVisibilityDiscovery';
import { usePortalAccess } from '../rbac/AccessProvider';
import { HoverTooltip, RoleBadge } from '../rbac/GatedControl';
import { responseErrorText } from '../utils/forbidden';
import {
  abortDecision,
  applicationAllowed,
  applicationGrantId,
  CAP,
  gatedTooltip,
  hasGrant,
  submitDecision,
} from '../utils/portalAccess';
import type {
  CatalogEntry,
  CatalogResponse,
  ModuleApplication,
  ModuleResponse,
  WorkflowDetail,
  WorkflowListResponse,
  WorkflowSummary,
  WorkflowsVisibilityDTO,
} from '../types';
import {
  appendWorkflowLogLine,
  buildWorkflowLogUrl,
  dropdownLabel,
  dropdownOptions,
  downloadArtifact,
  formatDurationBetween,
  formatLocaleDateTime,
  formatStartedByLabel,
  formatSubmittedFromLabel,
  hasArchivedLogLinks,
  horizonArtifactInlineText,
  isLogArtifactName,
  isTerminalWorkflowPhase,
  isYamlWorkflowParam,
  nodeArchivedLogLinks,
  parseIsoMs,
  parseTabKey,
  resolveActiveTab,
  resolveApplicationHref,
  runningPhaseChipColor,
  sortWorkflowsForHistory,
  sortWorkflowsForRunning,
  templateNames,
  visibleParamDescription,
  workflowParamHelperText,
  argoWorkflowUiUrl,
  type TabKey,
  submittedWorkflowParamValue,
  cfInstanceTemplateSubmitWarning,
} from './modulePageLogic';

function useCatalogEntries(module: string | undefined) {
  const [entries, setEntries] = useState<CatalogEntry[]>([]);
  const [err, setErr] = useState<string | null>(null);
  const load = useCallback(async () => {
    if (!module) {
      return;
    }
    try {
      const r = await apiHorizon('/v1/catalog');
      if (!r.ok) {
        throw new Error(`catalog ${r.status}`);
      }
      const j = (await r.json()) as CatalogResponse;
      setEntries((j.entries || []).filter((e) => e.module === module));
      setErr(null);
    } catch (e: unknown) {
      setErr(e instanceof Error ? e.message : 'catalog');
    }
  }, [module]);
  useEffect(() => {
    void load();
    const id = window.setInterval(load, 15000);
    return () => window.clearInterval(id);
  }, [load]);
  return { entries, err, reload: load };
}

export function ModulePage() {
  const { name: moduleName = '' } = useParams<{ name: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const tabFromUrl = parseTabKey(searchParams.get('tab'));
  const setTab = (k: TabKey) => {
    const n = new URLSearchParams(searchParams);
    n.set('tab', k);
    setSearchParams(n);
  };

  const { entries, err: catErr, reload: reloadCatalog } = useCatalogEntries(moduleName);
  const names = useMemo(() => templateNames(entries), [entries]);
  const hasTemplates = entries.length > 0;

  const [moduleApplications, setModuleApplications] = useState<ModuleApplication[]>([]);
  const access = usePortalAccess();
  const [moduleMetaLoaded, setModuleMetaLoaded] = useState(false);
  const hasApplications = moduleApplications.length > 0;

  // Must match a rendered Tab — MUI Tabs breaks when value has no matching Tab.
  const activeTab: TabKey = useMemo(
    () => resolveActiveTab(tabFromUrl, { moduleMetaLoaded, hasApplications, hasTemplates }),
    [tabFromUrl, hasApplications, hasTemplates, moduleMetaLoaded]
  );

  useEffect(() => {
    if (!moduleMetaLoaded) {
      return;
    }
    if (activeTab !== tabFromUrl) {
      setTab(activeTab);
    }
  }, [moduleMetaLoaded, activeTab, tabFromUrl, setTab]);

  const [runList, setRunList] = useState<WorkflowSummary[]>([]);
  const [histList, setHistList] = useState<WorkflowSummary[]>([]);
  /** Workflow names currently undergoing DELETE (blocking); History Result shows "Deletion in progress". */
  const [deletingWorkflows, setDeletingWorkflows] = useState<Record<string, boolean>>({});
  const [listErr, setListErr] = useState<string | null>(null);
  /** True when ModuleCatalog lists an in-cluster overview Service (Module Manager proxies GET /modules/{name}/overview). */
  const [overviewInCluster, setOverviewInCluster] = useState(false);
  /** Raw HTML from Module Manager (theme applied in useMemo from MUI mode). */
  const [overviewHtmlRaw, setOverviewHtmlRaw] = useState<string | null>(null);
  const [overviewErr, setOverviewErr] = useState<string | null>(null);
  const [overviewLoading, setOverviewLoading] = useState(false);
  const theme = useTheme();
  const overviewSrcDoc = useMemo(() => {
    if (!overviewHtmlRaw) {
      return null;
    }
    return injectOverviewPortalTheme(overviewHtmlRaw, theme.palette.mode);
  }, [overviewHtmlRaw, theme.palette.mode]);
  /** null = no filter (show all sources). */
  const [submittedFromAllowlist, setSubmittedFromAllowlist] = useState<string[] | null>(null);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const r = await apiMm('/settings/workflows-visibility');
        if (!r.ok || cancelled) {
          return;
        }
        const j = (await r.json()) as WorkflowsVisibilityDTO;
        if (j.allowedSubmittedFrom === undefined) {
          setSubmittedFromAllowlist(null);
        } else {
          setSubmittedFromAllowlist(j.allowedSubmittedFrom ?? []);
        }
      } catch {
        if (!cancelled) {
          setSubmittedFromAllowlist(null);
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => {
    if (!moduleName) {
      setOverviewInCluster(false);
      setOverviewHtmlRaw(null);
      setModuleApplications([]);
      setModuleMetaLoaded(true);
      return;
    }
    let cancelled = false;

    const loadModuleMeta = (initial: boolean) => {
      if (initial) {
        setModuleMetaLoaded(false);
        setOverviewInCluster(false);
        setOverviewErr(null);
      }
      void (async () => {
        try {
          const r = await apiMm(`/modules/${encodeURIComponent(moduleName)}`);
          if (!r.ok || cancelled) {
            return;
          }
          const m = (await r.json()) as ModuleResponse;
          if (!cancelled) {
            const svc = (m.overviewService ?? '').trim();
            const ns = (m.overviewServiceNamespace ?? '').trim();
            setOverviewInCluster(!!(svc && ns));
            setModuleApplications(m.applications ?? []);
          }
        } catch {
          if (!cancelled && initial) {
            setOverviewInCluster(false);
            setModuleApplications([]);
          }
        } finally {
          if (!cancelled && initial) {
            setModuleMetaLoaded(true);
          }
        }
      })();
    };

    loadModuleMeta(true);
    const pollId = window.setInterval(() => loadModuleMeta(false), 15000);
    return () => {
      cancelled = true;
      window.clearInterval(pollId);
    };
  }, [moduleName]);

  useEffect(() => {
    if (!moduleName || !overviewInCluster) {
      setOverviewHtmlRaw(null);
      setOverviewErr(null);
      setOverviewLoading(false);
      return;
    }
    let cancelled = false;
    setOverviewLoading(true);
    setOverviewErr(null);
    setOverviewHtmlRaw(null);
    (async () => {
      try {
        const r = await apiMm(`/modules/${encodeURIComponent(moduleName)}/overview`);
        if (cancelled) {
          return;
        }
        if (!r.ok) {
          const t = await r.text().catch(() => '');
          setOverviewErr(t.trim() || `HTTP ${r.status}`);
          return;
        }
        const text = await r.text();
        if (!cancelled) {
          setOverviewHtmlRaw(text);
        }
      } catch (e: unknown) {
        if (!cancelled) {
          setOverviewErr(e instanceof Error ? e.message : 'overview fetch failed');
        }
      } finally {
        if (!cancelled) {
          setOverviewLoading(false);
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [moduleName, overviewInCluster]);

  const loadRunning = useCallback(async () => {
    try {
      const r = await apiHorizon('/v1/workflows/running?limit=200');
      if (!r.ok) {
        throw new Error(`running ${r.status}`);
      }
      const j = (await r.json()) as WorkflowListResponse;
      const items = (j.items || [])
        .filter((w) => (w.workflowTemplate ? names.has(w.workflowTemplate) : false))
        .filter((w) => workflowPassesSubmittedFromFilter(w, submittedFromAllowlist));
      setRunList(items);
      setListErr(null);
    } catch (e: unknown) {
      setListErr(e instanceof Error ? e.message : 'running');
    }
  }, [names, submittedFromAllowlist]);

  const loadHistory = useCallback(async () => {
    try {
      const r = await apiHorizon('/v1/workflows/history?limit=200');
      if (!r.ok) {
        throw new Error(`history ${r.status}`);
      }
      const j = (await r.json()) as WorkflowListResponse;
      const items = (j.items || [])
        .filter((w) => (w.workflowTemplate ? names.has(w.workflowTemplate) : false))
        .filter((w) => workflowPassesSubmittedFromFilter(w, submittedFromAllowlist));
      setHistList(items);
      setListErr(null);
    } catch (e: unknown) {
      setListErr(e instanceof Error ? e.message : 'history');
    }
  }, [names, submittedFromAllowlist]);

  useEffect(() => {
    if (activeTab === 'running') {
      if (names.size === 0) {
        setRunList([]);
        return;
      }
      void loadRunning();
      // Short interval so phase (Running → Pending → Running, etc.) feels live while workflows execute.
      const id = window.setInterval(loadRunning, 3000);
      return () => window.clearInterval(id);
    }
    if (activeTab === 'history') {
      if (names.size === 0) {
        setHistList([]);
        return;
      }
      void loadHistory();
      const id = window.setInterval(loadHistory, 4000);
      return () => window.clearInterval(id);
    }
  }, [activeTab, names, loadRunning, loadHistory]);

  // After long idle / background tab, timers are throttled and the user's token may have expired;
  // refresh when the user comes back so we clear stale 401s without a full page reload.
  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState !== 'visible') {
        return;
      }
      void reloadCatalog();
      if (names.size === 0) {
        return;
      }
      if (activeTab === 'running') {
        void loadRunning();
      } else if (activeTab === 'history') {
        void loadHistory();
      }
    };
    document.addEventListener('visibilitychange', onVisible);
    return () => document.removeEventListener('visibilitychange', onVisible);
  }, [reloadCatalog, loadRunning, loadHistory, activeTab, names.size]);

  const [selTpl, setSelTpl] = useState<CatalogEntry | null>(null);
  const [detailName, setDetailName] = useState<string | null>(null);
  const [detailOpen, setDetailOpen] = useState(false);

  return (
    <Box>
      <Typography variant="h4" gutterBottom sx={{ overflowWrap: 'anywhere' }}>
        Module: {moduleName}
      </Typography>
      {/* MUI Tabs must not wrap <Tab> in Fragment — cloneElement only hits direct children. */}
      <Tabs
        value={activeTab}
        onChange={(_, v) => setTab(v as TabKey)}
        variant="scrollable"
        scrollButtons="auto"
        allowScrollButtonsMobile
        sx={{ mb: 2 }}
      >
        <Tab label="Overview" value="overview" />
        {hasApplications ? <Tab label="Applications" value="applications" /> : null}
        {hasTemplates ? <Tab label="Workflow Templates" value="templates" /> : null}
        {hasTemplates ? <Tab label="Running Workflows" value="running" /> : null}
        {hasTemplates ? <Tab label="History" value="history" /> : null}
      </Tabs>

      {catErr && (
        <Alert severity="warning" sx={{ mb: 2 }}>
          {catErr}
        </Alert>
      )}
      {listErr && (
        <Alert severity="error" sx={{ mb: 2 }}>
          {listErr}
        </Alert>
      )}

      {activeTab === 'overview' && (
        <Card
          variant="outlined"
          sx={{
            display: 'flex',
            flexDirection: 'column',
            minHeight: 'calc(100vh - 235px)',
            overflow: 'hidden',
          }}
        >
          <CardContent
            sx={{
              flex: 1,
              display: 'flex',
              flexDirection: 'column',
              minHeight: 'calc(100vh - 235px)',
              p: overviewSrcDoc ? 0 : 2,
              '&:last-child': { pb: overviewSrcDoc ? 0 : 2 },
            }}
          >
            {!overviewSrcDoc && (
              <Typography variant="subtitle1" gutterBottom>
                About this module
              </Typography>
            )}
            {!moduleMetaLoaded && moduleName ? (
              <Box display="flex" justifyContent="center" py={4}>
                <CircularProgress size={32} />
              </Box>
            ) : !overviewInCluster ? (
              <Typography color="text.secondary">
                No overview is configured: add <code>overviewService</code> and{' '}
                <code>overviewServiceNamespace</code> for this module in the ModuleCatalog so Module
                Manager can fetch HTML from the in-cluster overview workload (see module Helm chart{' '}
                <code>portal/overview.html</code>).
              </Typography>
            ) : overviewLoading ? (
              <Box display="flex" justifyContent="center" py={4}>
                <CircularProgress size={32} />
              </Box>
            ) : overviewErr ? (
              <Alert severity="warning">{overviewErr}</Alert>
            ) : overviewSrcDoc ? (
              <Box
                component="iframe"
                title="Module overview"
                srcDoc={overviewSrcDoc}
                sandbox="allow-scripts"
                sx={{
                  width: '100%',
                  height: '100%',
                  flex: 1,
                  border: 0,
                  bgcolor: 'background.default',
                  alignSelf: 'stretch',
                }}
              />
            ) : null}
          </CardContent>
        </Card>
      )}
      {activeTab === 'applications' && hasApplications && (
        <Box
          sx={{
            display: 'grid',
            gridTemplateColumns: { xs: '1fr', sm: 'repeat(auto-fill, minmax(260px, 1fr))' },
            gap: 2,
          }}
        >
          {moduleApplications.map((app) => {
            const href = resolveApplicationHref(app.url);
            const label = (app.title ?? app.id).trim() || app.id;
            // Same rule as the landing page: the card's grant is the one for its audience, and
            // unknown access keeps the link closed.
            const allowed = applicationAllowed(access, app.id, 'developer');
            const openable = allowed && href !== null;
            const tip = !access
              ? 'Checking your access…'
              : !allowed
                ? gatedTooltip(access, applicationGrantId(app.id, 'developer'))
                : href === null
                  ? 'This application has no valid link.'
                  : '';
            return (
              <Card key={app.id} variant="outlined">
                <CardContent>
                  <Typography variant="subtitle1" gutterBottom>
                    {label}
                  </Typography>
                  <HoverTooltip title={tip} fullWidth>
                    <Button
                      component={openable ? 'a' : 'button'}
                      href={openable ? href : undefined}
                      target={openable ? '_blank' : undefined}
                      rel={openable ? 'noopener noreferrer' : undefined}
                      variant="contained"
                      disabled={!openable}
                      startIcon={!allowed ? <LockOutlinedIcon /> : undefined}
                      endIcon={openable ? <OpenInNewOutlinedIcon /> : undefined}
                      fullWidth
                    >
                      Open
                    </Button>
                  </HoverTooltip>
                </CardContent>
              </Card>
            );
          })}
        </Box>
      )}
      {activeTab === 'templates' && hasTemplates && (
        <TemplatesTab entries={entries} onOpenSubmit={(e) => setSelTpl(e)} />
      )}
      {activeTab === 'running' && hasTemplates && (
        <RunningTab
          items={runList}
          onOpen={(n) => {
            setDetailName(n);
            setDetailOpen(true);
          }}
        />
      )}
      {activeTab === 'history' && hasTemplates && (
        <HistoryTab
          items={histList}
          deletingNames={deletingWorkflows}
          onOpen={(n) => {
            setDetailName(n);
            setDetailOpen(true);
          }}
        />
      )}

      {selTpl && (
        <SubmitDialog
          entry={selTpl}
          moduleName={moduleName}
          onClose={() => setSelTpl(null)}
          onSubmitted={() => {
            setSelTpl(null);
            setTab('running');
            void loadRunning();
          }}
        />
      )}

      {detailOpen && detailName && (
        <WorkflowDetailDialog
          workflowName={detailName}
          listDeletionPending={!!deletingWorkflows[detailName]}
          open={detailOpen}
          onClose={() => setDetailOpen(false)}
          onMutated={() => {
            void loadRunning();
            void loadHistory();
          }}
          onDeleteStarted={(n) => setDeletingWorkflows((p) => ({ ...p, [n]: true }))}
          onDeleteFinished={(n) =>
            setDeletingWorkflows((p) => {
              const q = { ...p };
              delete q[n];
              return q;
            })
          }
        />
      )}
    </Box>
  );
}

function TemplatesTab({
  entries,
  onOpenSubmit,
}: {
  entries: CatalogEntry[];
  onOpenSubmit: (e: CatalogEntry) => void;
}) {
  const access = usePortalAccess();
  if (entries.length === 0) {
    return (
      <Typography color="text.secondary">
        No exposed workflow templates for this module (see Horizon catalog).
      </Typography>
    );
  }
  const sortedEntries = [...entries].sort((a, b) => a.templateName.localeCompare(b.templateName));

  return (
    <Box
      sx={{
        display: 'grid',
        gridTemplateColumns: { xs: '1fr', sm: 'repeat(2,1fr)', md: 'repeat(3,1fr)' },
        gap: 2,
      }}
    >
      {sortedEntries.map((e) => {
        const decision = submitDecision(access, e);
        // The card opens the form only when the caller may submit this template, so a developer
        // cannot open an admin-only form at all. The dialog's Submit uses the same rule.
        const openAllowed = decision.canSubmit;
        const tip = decision.tooltip;
        const headerBadge = decision.badge;
        return (
          <Card key={`${e.module}/${e.templateName}`} variant="outlined">
            <CardContent>
              <Box
                sx={{
                  display: 'grid',
                  gridTemplateColumns: headerBadge ? 'minmax(0, 1fr) auto' : 'minmax(0, 1fr)',
                  alignItems: 'center',
                  columnGap: 1.5,
                }}
              >
                <Typography variant="h6" sx={{ minWidth: 0, overflowWrap: 'anywhere' }}>
                  {e.templateName}
                </Typography>
                {headerBadge ? <RoleBadge label={headerBadge} /> : null}
              </Box>
              <Typography variant="caption" color="text.secondary" display="block">
                {e.namespace}
              </Typography>
              <Box sx={{ mt: 2 }}>
                <HoverTooltip title={tip}>
                  <Button
                    variant="contained"
                    disabled={!openAllowed}
                    startIcon={!openAllowed ? <LockOutlinedIcon /> : undefined}
                    onClick={() => onOpenSubmit(e)}
                  >
                    Configure &amp; submit
                  </Button>
                </HoverTooltip>
              </Box>
            </CardContent>
          </Card>
        );
      })}
    </Box>
  );
}

function RunningTab({
  items,
  onOpen,
}: {
  items: WorkflowSummary[];
  onOpen: (name: string) => void;
}) {
  const rows = useMemo(() => sortWorkflowsForRunning(items), [items]);
  if (rows.length === 0) {
    return <Typography color="text.secondary">No running workflows for this module.</Typography>;
  }
  return (
    <TableContainer component={Paper} variant="outlined">
      <Table size="small">
        <TableHead>
          <TableRow>
            <TableCell>Template</TableCell>
            <TableCell>Started</TableCell>
            <TableCell>Duration</TableCell>
            <TableCell>Triggered from</TableCell>
            <TableCell>Submitted by</TableCell>
            <TableCell>Phase</TableCell>
          </TableRow>
        </TableHead>
        <TableBody>
          {rows.map((w) => (
            <TableRow
              key={w.name}
              hover
              sx={{ cursor: 'pointer' }}
              onClick={() => onOpen(w.name)}
              title={w.name}
            >
              <TableCell>
                <Typography fontWeight={500}>{w.workflowTemplate ?? '—'}</Typography>
              </TableCell>
              <TableCell>{formatLocaleDateTime(w.startedAt)}</TableCell>
              <TableCell>{formatDurationBetween(w.startedAt, w.finishedAt, true)}</TableCell>
              <TableCell>{formatSubmittedFromLabel(w.submittedFrom)}</TableCell>
              <TableCell title={formatStartedByLabel(w.startedBy)}>
                <Typography
                  variant="body2"
                  sx={{
                    fontFamily: 'monospace',
                    fontSize: 12,
                    maxWidth: 220,
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                    whiteSpace: 'nowrap',
                  }}
                >
                  {formatStartedByLabel(w.startedBy)}
                </Typography>
              </TableCell>
              <TableCell>
                <Chip
                  size="small"
                  label={w.phase?.trim() || '—'}
                  color={runningPhaseChipColor(w.phase)}
                  variant="outlined"
                />
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </TableContainer>
  );
}

function HistoryTab({
  items,
  onOpen,
  deletingNames,
}: {
  items: WorkflowSummary[];
  onOpen: (name: string) => void;
  deletingNames?: Record<string, boolean>;
}) {
  const rows = useMemo(() => sortWorkflowsForHistory(items), [items]);
  if (rows.length === 0) {
    return <Typography color="text.secondary">No history for this module yet.</Typography>;
  }
  return (
    <TableContainer component={Paper} variant="outlined">
      <Table size="small">
        <TableHead>
          <TableRow>
            <TableCell>Template</TableCell>
            <TableCell>Started</TableCell>
            <TableCell>Finished</TableCell>
            <TableCell>Duration</TableCell>
            <TableCell>Triggered from</TableCell>
            <TableCell>Submitted by</TableCell>
            <TableCell>Result</TableCell>
          </TableRow>
        </TableHead>
        <TableBody>
          {rows.map((w) => (
            <TableRow
              key={w.name}
              hover
              sx={{
                cursor: 'pointer',
                ...(deletingNames?.[w.name]
                  ? { bgcolor: 'action.selected', '&:hover': { bgcolor: 'action.selected' } }
                  : {}),
              }}
              onClick={() => onOpen(w.name)}
              title={`Instance: ${w.name}`}
            >
              <TableCell>
                <Typography fontWeight={500}>{w.workflowTemplate ?? '—'}</Typography>
              </TableCell>
              <TableCell>{formatLocaleDateTime(w.startedAt)}</TableCell>
              <TableCell>{formatLocaleDateTime(w.finishedAt)}</TableCell>
              <TableCell>{formatDurationBetween(w.startedAt, w.finishedAt, false)}</TableCell>
              <TableCell>{formatSubmittedFromLabel(w.submittedFrom)}</TableCell>
              <TableCell title={formatStartedByLabel(w.startedBy)}>
                <Typography
                  variant="body2"
                  sx={{
                    fontFamily: 'monospace',
                    fontSize: 12,
                    maxWidth: 220,
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                    whiteSpace: 'nowrap',
                  }}
                >
                  {formatStartedByLabel(w.startedBy)}
                </Typography>
              </TableCell>
              <TableCell>
                {deletingNames?.[w.name] ? (
                  <Chip
                    size="small"
                    label="Deletion in progress"
                    color="default"
                    variant="outlined"
                    disabled
                  />
                ) : (
                  <Chip
                    size="small"
                    label={w.phase?.trim() || '—'}
                    color={runningPhaseChipColor(w.phase)}
                    variant="outlined"
                  />
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </TableContainer>
  );
}

function workflowParamInputProps(
  p: { name: string; description?: string },
  value: string,
  templateName: string
): { endAdornment?: React.ReactNode } | undefined {
  const adornments: React.ReactNode[] = [];
  if (p.name === 'largeUploadSizeMiB' && templateName === 'sample-smoke-test') {
    const gbLabel = formatMiBToDecimalGBAdornment(value);
    if (gbLabel) {
      adornments.push(
        <Typography
          key="gb"
          component="span"
          variant="body2"
          color="text.secondary"
          sx={{ whiteSpace: 'nowrap', mr: 0.5 }}
        >
          {gbLabel}
        </Typography>
      );
    }
  }
  const visibleDescription = visibleParamDescription(p.description);
  if (visibleDescription && visibleDescription.length > 72) {
    adornments.push(
      <Tooltip
        key="help"
        title={visibleDescription}
        placement="left"
        slotProps={{
          tooltip: { sx: { maxWidth: 320, whiteSpace: 'normal' } },
        }}
      >
        <IconButton size="small" edge="end" aria-label={`Help for ${p.name}`} tabIndex={-1}>
          <HelpOutlineIcon fontSize="small" />
        </IconButton>
      </Tooltip>
    );
  }
  if (adornments.length === 0) {
    return undefined;
  }
  return {
    endAdornment: <InputAdornment position="end">{adornments}</InputAdornment>,
  };
}

/** Choices for a workflow parameter that declares an enum. */
function dropdownOptions(p: { enum?: string[] }): string[] {
  return (p.enum ?? []).map((value) => value.trim()).filter((value) => value !== '');
}

/** `Name (branch)` is one dropdown value. `Name` is both the menu label and the stored row. */
function dropdownChoice(choice: string): { name: string; detail: string } | null {
  const match = choice.match(/^([A-Za-z][A-Za-z0-9_-]*) \(([^)]+)\)$/);
  if (!match) {
    return null;
  }
  return { name: match[1], detail: match[2] };
}

function dropdownLabel(choice: string): string {
  return dropdownChoice(choice)?.name ?? choice;
}

function isCustomChoice(choice: string): boolean {
  return dropdownLabel(choice) === 'AndroidCustom';
}

const PREDEFINED_TEMPLATE_MARKER = '# predefined-template';

function replaceYamlScalar(text: string, key: string, next: string): string {
  return text.replace(
    new RegExp(`^(\\s*(?:-\\s*)?${key}:\\s*)(?:"[^"]*"|'[^']*'|\\S+)`, 'm'),
    `$1${next}`
  );
}

/** Returns only the help sentence before # predefined-template in workflow parameter description.*/
function visibleParamDescription(description?: string): string | undefined {
  const text = description?.split(PREDEFINED_TEMPLATE_MARKER)[0]?.trim();
  return text || undefined;
}

/** Predefined repo block rendered into the workflow parameter from uploader values. */
function predefinedTemplate(description?: string): string {
  const at = description?.indexOf(PREDEFINED_TEMPLATE_MARKER) ?? -1;
  if (at < 0) {
    return '';
  }
  return description!.slice(at + PREDEFINED_TEMPLATE_MARKER.length).trim();
}

/** Fill `name` and `branch` in the predefined template. url, file, and fetch-ref-spec stay as rendered. */
function configForChoice(template: string, choice: string): string {
  const parsed = dropdownChoice(choice);
  if (!parsed) {
    return template;
  }
  return replaceYamlScalar(
    replaceYamlScalar(template, 'name', parsed.name),
    'branch',
    parsed.detail
  );
}

function workflowParamHelperText(p: { description?: string }): string | undefined {
  const desc = visibleParamDescription(p.description);
  return desc && desc.length <= 72 ? desc : undefined;
}

/** A parameter value that already contains newlines is a YAML document. */
function isYamlWorkflowParam(value: string): boolean {
  return value.includes('\n');
}

const CF_INSTANCE_TEMPLATE_SUBMIT_WARNING =
  'WARNING Never run parallel with Jenkins Instance Template creation jobs';

function cfInstanceTemplateSubmitWarning(templateName: string): string | undefined {
  if (
    templateName === 'cf-instance-template-x86' ||
    templateName === 'cf-instance-template-arm64' ||
    templateName === 'cf-instance-template-x86-delete' ||
    templateName === 'cf-instance-template-arm64-delete' ||
    templateName === 'cf-instance-template-x86-update-ssh-keys' ||
    templateName === 'cf-instance-template-arm64-update-ssh-keys'
  ) {
    return CF_INSTANCE_TEMPLATE_SUBMIT_WARNING;
  }
  return undefined;
}

type WorkflowFormParam = { name: string; default?: string; description?: string; enum?: string[] };

/**
 * Value submitted for one workflow parameter. A predefined uploader row shows a read-only
 * Configuration built from the description template; that block must be the submitted value
 * so the Argo workflow page shows the selected row rather than the custom default.
 */
function submittedWorkflowParamValue(
  p: WorkflowFormParam,
  params: Record<string, string>,
  parameters: WorkflowFormParam[],
): { value: string; readOnly: boolean } {
  const stored = params[p.name] ?? '';
  if (dropdownOptions(p).length > 0) {
    return { value: stored, readOnly: false };
  }
  const choiceParam = parameters.find((item) =>
    dropdownOptions(item).some((option) => isCustomChoice(option)),
  );
  const choiceOptions = choiceParam ? dropdownOptions(choiceParam) : [];
  const chosenRaw = choiceParam ? (params[choiceParam.name] ?? '') : '';
  const chosen = choiceOptions.includes(chosenRaw) ? chosenRaw : (choiceOptions[0] ?? '');
  const readOnly =
    choiceOptions.some((option) => isCustomChoice(option)) &&
    !isCustomChoice(chosen) &&
    (p.default ?? stored).includes('\n');
  if (!readOnly) {
    return { value: stored, readOnly: false };
  }
  const filled = configForChoice(predefinedTemplate(p.description), chosen);
  return { value: filled || (p.default ?? stored), readOnly: true };
}

function SubmitDialog({
  entry,
  moduleName,
  onClose,
  onSubmitted,
}: {
  entry: CatalogEntry;
  moduleName: string;
  onClose: () => void;
  onSubmitted: () => void;
}) {
  const [params, setParams] = useState<Record<string, string>>(() => {
    const o: Record<string, string> = {};
    for (const p of entry.parameters) {
      const initial = p.default ?? '';
      const options = dropdownOptions(p);
      o[p.name] = options.length > 0 && !options.includes(initial) ? options[0] : initial;
    }
    return o;
  });
  const [err, setErr] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const access = usePortalAccess();
  const decision = submitDecision(access, entry);
  const permitted = decision.canSubmit;
  const submitTip = decision.tooltip;

  const submit = async () => {
    if (!permitted) {
      return;
    }
    setLoading(true);
    setErr(null);
    const ctrl = new AbortController();
    const tid = window.setTimeout(() => ctrl.abort(), 45000);
    try {
      const path = `/v1/modules/${encodeURIComponent(moduleName)}/workflowTemplates/${encodeURIComponent(entry.templateName)}/submit`;
      const submitParams = { ...params };
      for (const p of entry.parameters) {
        if (p.name === 'submittedBy') {
          continue;
        }
        submitParams[p.name] = submittedWorkflowParamValue(p, params, entry.parameters).value;
      }
      const username = authService.getUsername();
      const hasSubmittedBy = entry.parameters.some((p) => p.name === 'submittedBy');
      if (hasSubmittedBy && username) {
        submitParams.submittedBy = username;
      }
      const submitHeaders: Record<string, string> = {
        'Content-Type': 'application/json',
        'X-Horizon-Submitted-From': 'developer-portal',
      };
      if (username) {
        submitHeaders['X-Horizon-Submitted-By'] = username;
      }
      const r = await apiHorizon(path, {
        method: 'POST',
        headers: submitHeaders,
        body: JSON.stringify({ parameters: submitParams }),
        signal: ctrl.signal,
      });
      if (!r.ok) {
        throw new Error(await responseErrorText(r, 'submit'));
      }
      onSubmitted();
    } catch (e: unknown) {
      if (e instanceof DOMException && e.name === 'AbortError') {
        setErr(
          'Submit timed out waiting for Horizon API (check Argo Events webhook and cluster connectivity).'
        );
      } else {
        setErr(e instanceof Error ? e.message : 'submit failed');
      }
    } finally {
      window.clearTimeout(tid);
      setLoading(false);
    }
  };

  const hasYamlField = entry.parameters.some(
    (p) => p.name !== 'submittedBy' && isYamlWorkflowParam(params[p.name] ?? p.default ?? '')
  );
  const submitWarning = cfInstanceTemplateSubmitWarning(entry.templateName);

  const submitBadge = decision.badge;

  return (
    <Dialog open onClose={onClose} maxWidth={hasYamlField ? 'md' : 'sm'} fullWidth>
      <DialogTitle>
        <Box
          sx={{
            display: 'grid',
            gridTemplateColumns: submitBadge ? 'minmax(0, 1fr) auto' : 'minmax(0, 1fr)',
            alignItems: 'center',
            columnGap: 1.5,
          }}
        >
          <Box sx={{ minWidth: 0, overflowWrap: 'anywhere' }}>Submit: {entry.templateName}</Box>
          {submitBadge ? <RoleBadge label={submitBadge} /> : null}
        </Box>
      </DialogTitle>
      <DialogContent>
        {submitWarning && (
          <Alert severity="warning" sx={{ mb: 1 }}>
            {submitWarning}
          </Alert>
        )}
        {entry.parameters
          .filter((p) => p.name !== 'submittedBy')
          .map((p) => {
            const value = params[p.name] ?? '';
            const options = dropdownOptions(p);
            if (options.length > 0) {
              const selected = options.includes(value) ? value : options[0];
              const helper = workflowParamHelperText(p);
              return (
                <FormControl key={p.name} margin="dense" fullWidth required={!p.default}>
                  <InputLabel id={`${entry.templateName}-${p.name}-label`}>{p.name}</InputLabel>
                  <Select
                    labelId={`${entry.templateName}-${p.name}-label`}
                    label={p.name}
                    value={selected}
                    renderValue={(selectedValue) => dropdownLabel(String(selectedValue))}
                    onChange={(e) => setParams((prev) => ({ ...prev, [p.name]: e.target.value }))}
                  >
                    {options.map((option) => (
                      <MenuItem key={option} value={option}>
                        {dropdownLabel(option)}
                      </MenuItem>
                    ))}
                  </Select>
                  {helper && <FormHelperText>{helper}</FormHelperText>}
                </FormControl>
              );
            }
            const { value: shown, readOnly: readOnlyConfig } = submittedWorkflowParamValue(
              p,
              params,
              entry.parameters
            );
            const yaml = isYamlWorkflowParam(shown || (p.default ?? ''));
            return (
              <TextField
                key={p.name}
                margin="dense"
                label={p.name}
                helperText={workflowParamHelperText(p)}
                fullWidth
                required={!p.default}
                multiline={yaml}
                minRows={yaml ? Math.max(8, shown.split('\n').length) : undefined}
                spellCheck={yaml ? false : undefined}
                value={shown}
                onChange={(e) => {
                  if (!readOnlyConfig) {
                    setParams((prev) => ({ ...prev, [p.name]: e.target.value }));
                  }
                }}
                InputProps={{
                  ...workflowParamInputProps(p, shown, entry.templateName),
                  readOnly: readOnlyConfig,
                  sx: yaml
                    ? {
                        fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
                        fontSize: 13,
                        lineHeight: 1.5,
                      }
                    : undefined,
                }}
              />
            );
          })}
        {err && (
          <Alert severity="error" sx={{ mt: 1 }}>
            {err}
          </Alert>
        )}
      </DialogContent>
      <DialogActions sx={{ flexWrap: 'wrap', gap: 1 }}>
        <Button onClick={onClose}>Cancel</Button>
        <HoverTooltip title={submitTip}>
          <Button
            variant="contained"
            disabled={!permitted || loading}
            startIcon={!permitted ? <LockOutlinedIcon /> : undefined}
            onClick={() => void submit()}
          >
            {loading ? 'Submitting…' : 'SUBMIT'}
          </Button>
        </HoverTooltip>
      </DialogActions>
    </Dialog>
  );
}

/** Poll workflow GET so phase, DAG nodes, and archived log links stay current; slower interval when terminal (TTL detection). */
const WORKFLOW_DETAIL_POLL_MS = 4000;

function WorkflowDetailDialog({
  workflowName,
  listDeletionPending,
  open,
  onClose,
  onMutated,
  onDeleteStarted,
  onDeleteFinished,
}: {
  workflowName: string;
  /** Parent still has this workflow in deleting set (blocking DELETE may continue after dialog closes). */
  listDeletionPending: boolean;
  open: boolean;
  onClose: () => void;
  /** Refresh running/history tables after delete or abort. */
  onMutated?: () => void;
  /** Called after the user confirms delete, before the blocking DELETE request. */
  onDeleteStarted?: (name: string) => void;
  /** Always called when the delete attempt finishes (success, HTTP error, or thrown). */
  onDeleteFinished?: (name: string) => void;
}) {
  const [detail, setDetail] = useState<WorkflowDetail | null>(null);
  const [err, setErr] = useState<string | null>(null);
  /** Abort request in flight only — does not block closing the dialog during a long DELETE. */
  const [abortBusy, setAbortBusy] = useState(false);
  /** This dialog instance is awaiting the blocking DELETE response. */
  const [deleteBusy, setDeleteBusy] = useState(false);
  const access = usePortalAccess();
  const deletionPendingUi = deleteBusy || listDeletionPending;
  /** null = unknown; true = Workflow CR still in cluster; false = deleted/TTL (Argo UI has nothing to open). */
  const [argoReachable, setArgoReachable] = useState<boolean | null>(null);
  /** `null` = closed; `{}` = whole workflow; otherwise pod logs or archived step log fetch. */
  const [logDialog, setLogDialog] = useState<null | {
    podName?: string;
    stageLabel?: string;
    /** When pods are gone (e.g. podGC), load main archived log via signed GCS URL. */
    archivedArtifact?: { artifactName: string; nodeId: string; templateName?: string };
  }>(null);

  const dlgLayout = useResizableDialogSize({
    storageKey: DIALOG_LAYOUT_COOKIE_WORKFLOW_DETAIL,
    defaultWidth: () =>
      typeof window !== 'undefined' ? Math.min(1200, Math.floor(window.innerWidth * 0.96)) : 1200,
    defaultHeight: () =>
      typeof window !== 'undefined' ? Math.min(720, Math.floor(window.innerHeight * 0.88)) : 720,
    minWidth: 720,
    minHeight: 400,
  });

  useEffect(() => {
    if (!open) {
      return;
    }
    let cancelled = false;
    setDetail(null);
    setErr(null);
    setArgoReachable(null);
    (async () => {
      try {
        const r = await apiHorizon(`/v1/workflows/${encodeURIComponent(workflowName)}`);
        if (!r.ok) {
          if (r.status === 404) {
            setArgoReachable(false);
          }
          throw new Error(`get workflow ${r.status}`);
        }
        if (cancelled) {
          return;
        }
        setArgoReachable(true);
        setDetail((await r.json()) as WorkflowDetail);
        setErr(null);
      } catch (e: unknown) {
        if (!cancelled) {
          setErr(e instanceof Error ? e.message : 'load');
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [open, workflowName]);

  useEffect(() => {
    if (!open || !detail) {
      return;
    }
    const terminal = isTerminalWorkflowPhase(detail.phase);
    const period = terminal ? 20000 : WORKFLOW_DETAIL_POLL_MS;

    const tick = async () => {
      try {
        const r = await apiHorizon(`/v1/workflows/${encodeURIComponent(workflowName)}`);
        if (!r.ok) {
          if (r.status === 404) {
            setArgoReachable(false);
          }
          return;
        }
        setArgoReachable(true);
        const next = (await r.json()) as WorkflowDetail;
        setDetail(next);
        setErr(null);
      } catch {
        /* keep last successful detail on transient errors */
      }
    };

    const id = window.setInterval(() => {
      void tick();
    }, period);

    return () => {
      clearInterval(id);
    };
  }, [open, workflowName, detail?.phase]);

  // Argo Workflows gives direct control over every workflow, so the link follows the same grant
  // as the landing page card. Unknown access keeps it closed.
  const argoAllowed = hasGrant(access, CAP.openArgoWorkflows);
  const argoLocked = !argoAllowed || argoReachable === false;
  const argoTooltip = !access
    ? 'Checking your access…'
    : !argoAllowed
      ? gatedTooltip(access, CAP.openArgoWorkflows)
      : argoReachable === false
        ? 'This workflow is no longer in the cluster (TTL or delete). It will not appear in Argo Workflows.'
        : 'Open workflow in Argo Workflows UI';

  const argoUrl =
    detail?.namespace && !argoLocked
      ? argoWorkflowUiUrl(workflowName, detail.namespace)
      : undefined;

  const terminal = detail ? isTerminalWorkflowPhase(detail.phase) : false;
  const abort = abortDecision(access, detail ?? undefined);
  const canDelete = hasGrant(access, CAP.delete);
  const deleteTip = !access
    ? 'Checking your access…'
    : canDelete
      ? 'Remove workflow record from the cluster (terminal workflows only)'
      : gatedTooltip(access, CAP.delete);
  const detailBadge = !detail
    ? null
    : !terminal && !abort.allowed && abort.badge
      ? abort.badge
      : terminal && access && !canDelete
        ? 'Admin'
        : null;
  const detailTitle = detail
    ? (() => {
        const root = detail.workflowTemplate?.trim() || 'Workflow';
        const deps = (detail.dependentWorkflowTemplates || [])
          .map((v) => v.template.trim())
          .filter((v) => v.length > 0);
        if (deps.length === 0) {
          return root;
        }
        return `${root} (${deps.join(', ')})`;
      })()
    : 'Workflow';

  const doAbort = async () => {
    if (!abortDecision(access, detail ?? undefined).allowed) {
      return;
    }
    if (
      !window.confirm(
        `Abort workflow "${workflowName}"? The run will stop gracefully (shutdown Stop) and may show as Aborted when finished.`
      )
    ) {
      return;
    }
    setAbortBusy(true);
    setErr(null);
    try {
      const r = await apiHorizon(`/v1/workflows/${encodeURIComponent(workflowName)}/abort`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: '{}',
      });
      if (!r.ok) {
        throw new Error(await responseErrorText(r, 'abort'));
      }
      onMutated?.();
      const rr = await apiHorizon(`/v1/workflows/${encodeURIComponent(workflowName)}`);
      if (rr.ok) {
        setDetail((await rr.json()) as WorkflowDetail);
      }
    } catch (e: unknown) {
      setErr(e instanceof Error ? e.message : 'abort failed');
    } finally {
      setAbortBusy(false);
    }
  };

  const doDelete = async () => {
    if (!hasGrant(access, CAP.delete)) {
      return;
    }
    if (
      !window.confirm(
        `Permanently delete workflow "${workflowName}" from the cluster? This cannot be undone.`
      )
    ) {
      return;
    }
    onDeleteStarted?.(workflowName);
    setDeleteBusy(true);
    setErr(null);
    try {
      const r = await apiHorizon(`/v1/workflows/${encodeURIComponent(workflowName)}`, {
        method: 'DELETE',
      });
      if (!r.ok) {
        throw new Error(await responseErrorText(r, 'delete'));
      }
      onMutated?.();
      onClose();
    } catch (e: unknown) {
      setErr(e instanceof Error ? e.message : 'delete failed');
    } finally {
      setDeleteBusy(false);
      onDeleteFinished?.(workflowName);
    }
  };

  const handleDialogClose = () => {
    if (abortBusy) {
      return;
    }
    onClose();
  };

  return (
    <>
      <Dialog
        open={open}
        onClose={handleDialogClose}
        disableEscapeKeyDown={abortBusy}
        maxWidth={false}
        fullWidth={false}
        scroll="paper"
        PaperProps={{ sx: dlgLayout.paperSx }}
      >
        <DialogTitle>
          <Stack
            direction={{ xs: 'column', sm: 'row' }}
            justifyContent="space-between"
            alignItems="flex-start"
            spacing={1}
          >
            <Stack spacing={0.75} sx={{ flex: 1, minWidth: 0 }}>
              {detail?.namespace ? (
                <Tooltip title={argoTooltip}>
                  <span style={{ alignSelf: 'flex-start' }}>
                    <Button
                      size="small"
                      variant="text"
                      startIcon={
                        argoLocked ? (
                          <LockOutlinedIcon sx={{ fontSize: 18 }} />
                        ) : (
                          <OpenInNewOutlinedIcon sx={{ fontSize: 18 }} />
                        )
                      }
                      href={argoUrl}
                      component={argoLocked ? 'button' : 'a'}
                      target={argoLocked ? undefined : '_blank'}
                      rel={argoLocked ? undefined : 'noopener noreferrer'}
                      disabled={argoLocked}
                      sx={{
                        textTransform: 'none',
                        color: argoLocked ? 'text.disabled' : undefined,
                      }}
                    >
                      Open in Argo Workflows
                    </Button>
                  </span>
                </Tooltip>
              ) : null}
              <Typography variant="h6" component="div" sx={{ overflowWrap: 'anywhere' }}>
                {detailTitle}
              </Typography>
              {detail ? (
                <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
                  {detail.module ? (
                    <Chip
                      size="small"
                      variant="outlined"
                      color="primary"
                      label={`MOD: ${detail.module}`}
                    />
                  ) : null}
                  {detail.workflowTemplate ? (
                    <Chip
                      size="small"
                      variant="outlined"
                      label={`WT: ${detail.workflowTemplate}`}
                    />
                  ) : null}
                  {(detail.dependentWorkflowTemplates || []).map((dep) => (
                    <Stack
                      key={`${dep.module || 'unknown'}:${dep.template}`}
                      direction="row"
                      spacing={0.5}
                      useFlexGap
                    >
                      {dep.module ? (
                        <Chip
                          size="small"
                          variant="outlined"
                          color="primary"
                          label={`MOD: ${dep.module}`}
                        />
                      ) : null}
                      <Chip size="small" variant="outlined" label={`WT: ${dep.template}`} />
                    </Stack>
                  ))}
                </Stack>
              ) : null}
              <Typography
                variant="caption"
                color="text.secondary"
                sx={{ fontFamily: 'monospace', wordBreak: 'break-all' }}
              >
                {workflowName}
              </Typography>
              {deletionPendingUi ? (
                <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
                  Deletion in progress (waiting for cluster and artifact cleanup)…
                </Typography>
              ) : null}
            </Stack>
            {detail && (
              <Stack
                direction="row"
                spacing={0.75}
                useFlexGap
                flexWrap="wrap"
                alignItems="center"
                sx={{ flexShrink: 0, maxWidth: '100%' }}
              >
                {!terminal && (
                  <>
                    {detailBadge ? <RoleBadge label={detailBadge} /> : null}
                    <HoverTooltip title={abort.tooltip}>
                      <Button
                        size="small"
                        color={abort.allowed ? 'warning' : 'inherit'}
                        variant="outlined"
                        startIcon={abort.allowed ? <StopOutlinedIcon /> : <LockOutlinedIcon />}
                        disabled={!abort.allowed || abortBusy || deleteBusy || listDeletionPending}
                        onClick={() => void doAbort()}
                      >
                        Abort
                      </Button>
                    </HoverTooltip>
                  </>
                )}
                {terminal && (
                  <>
                    {detailBadge ? <RoleBadge label={detailBadge} /> : null}
                    <HoverTooltip title={deleteTip}>
                      <Button
                        size="small"
                        color={canDelete && !deletionPendingUi ? 'error' : 'inherit'}
                        variant="outlined"
                        startIcon={
                          deletionPendingUi ? (
                            <CircularProgress color="inherit" size={14} sx={{ ml: 0.25 }} />
                          ) : !canDelete ? (
                            <LockOutlinedIcon />
                          ) : (
                            <DeleteOutlineIcon />
                          )
                        }
                        disabled={!canDelete || abortBusy || deleteBusy || listDeletionPending}
                        sx={
                          !canDelete || deletionPendingUi
                            ? { color: 'text.disabled', borderColor: 'action.disabled' }
                            : undefined
                        }
                        onClick={() => void doDelete()}
                      >
                        Delete
                      </Button>
                    </HoverTooltip>
                  </>
                )}
              </Stack>
            )}
          </Stack>
        </DialogTitle>
        <DialogContent dividers sx={{ flex: 1, minHeight: 0, overflow: 'auto' }}>
          {err && (
            <Alert severity="error" sx={{ mb: 1 }}>
              {err}
            </Alert>
          )}
          {!detail && !err && (
            <Box display="flex" justifyContent="center" p={2}>
              <CircularProgress size={28} />
            </Box>
          )}
          {detail && (
            <WorkflowDetailSections
              wf={workflowName}
              detail={detail}
              onOpenClusterLogs={() => setLogDialog({})}
              onShowNodeLogs={(opts) => setLogDialog(opts)}
            />
          )}
        </DialogContent>
        <DialogActions>
          <Button onClick={handleDialogClose} disabled={abortBusy}>
            Close
          </Button>
        </DialogActions>
        {dlgLayout.ResizeHandle}
      </Dialog>
      {logDialog !== null && (
        <LogStreamDialog
          workflowName={workflowName}
          phase={detail?.phase}
          archivedLogs={detail?.archivedLogs}
          podName={logDialog.podName}
          stageLabel={logDialog.stageLabel}
          archivedArtifact={logDialog.archivedArtifact}
          onClose={() => setLogDialog(null)}
        />
      )}
    </>
  );
}

function WorkflowDetailSections({
  wf,
  detail,
  onOpenClusterLogs,
  onShowNodeLogs,
}: {
  wf: string;
  detail: WorkflowDetail;
  onOpenClusterLogs: () => void;
  onShowNodeLogs: (opts: {
    podName?: string;
    stageLabel: string;
    archivedArtifact?: { artifactName: string; nodeId: string; templateName?: string };
  }) => void;
}) {
  const arts = detail.outputArtifacts || [];
  const fileArtifacts = arts.filter((a) => !isLogArtifactName(a.name));
  const logOutputArtifacts = arts.filter((a) => isLogArtifactName(a.name));
  const archived = detail.archivedLogs;
  const terminal = isTerminalWorkflowPhase(detail.phase);
  // Pod rows only for large DAGs; sort by startedAt + id so polling phase updates do not reshuffle rows.
  const dagNodesForLogs = useMemo(() => {
    const all = detail.nodes || [];
    const pods = all.filter((n) => n.type === 'Pod');
    const rows = pods.length > 0 ? pods : all;
    return [...rows].sort((a, b) => {
      const ta = parseIsoMs(a.startedAt);
      const tb = parseIsoMs(b.startedAt);
      if (Number.isFinite(ta) && Number.isFinite(tb) && ta !== tb) {
        return ta - tb;
      }
      if (Number.isFinite(ta) !== Number.isFinite(tb)) {
        return Number.isFinite(ta) ? -1 : 1;
      }
      return (a.id || '').localeCompare(b.id || '');
    });
  }, [detail.nodes]);

  return (
    <Stack spacing={2}>
      <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
        <Chip size="small" label={detail.phase} color="primary" variant="outlined" />
        <Typography variant="body2" color="text.secondary" component="span">
          {detail.workflowTemplate ?? '—'}
        </Typography>
      </Stack>

      <Typography variant="body2" color="text.secondary">
        Triggered from: <strong>{formatSubmittedFromLabel(detail.submittedFrom)}</strong>
        {' · '}
        Submitted by:{' '}
        <Box
          component="code"
          title={formatStartedByLabel(detail.startedBy)}
          sx={{ fontSize: 12, wordBreak: 'break-all' }}
        >
          {formatStartedByLabel(detail.startedBy)}
        </Box>
      </Typography>

      <Card variant="outlined" sx={{ bgcolor: 'action.hover' }}>
        <CardContent sx={{ py: 1.5, '&:last-child': { pb: 1.5 } }}>
          <Typography variant="body2" color="text.secondary">
            Horizon API OAuth client:{' '}
            <Box component="code" sx={{ fontSize: 12 }}>
              {authService.getOAuthClientId() ?? 'horizon-dev-portal'}
            </Box>
          </Typography>
        </CardContent>
      </Card>

      <Card variant="outlined">
        <CardContent sx={{ py: 1.5, '&:last-child': { pb: 1.5 } }}>
          <Stack direction="row" alignItems="center" spacing={1} sx={{ mb: 1 }}>
            <Inventory2OutlinedIcon fontSize="small" color="action" />
            <Typography variant="subtitle1">Artifacts (files)</Typography>
          </Stack>
          <Typography variant="caption" color="text.secondary" display="block" sx={{ mb: 1 }}>
            Non-log outputs from all steps — GCS location and signed download.
          </Typography>
          {fileArtifacts.length === 0 ? (
            <Typography variant="body2" color="text.secondary">
              None
            </Typography>
          ) : (
            <Stack spacing={1}>
              {fileArtifacts.map((a) => (
                <Stack
                  key={`${a.nodeId}-${a.name}-${a.templateName}`}
                  direction="row"
                  alignItems="center"
                  spacing={1}
                  flexWrap="wrap"
                  useFlexGap
                >
                  <Typography variant="body2" fontWeight={500} component="span">
                    {a.fileName ?? a.name}
                  </Typography>
                  {(a.displayName || a.templateName) && (
                    <Chip size="small" variant="outlined" label={a.displayName || a.templateName} />
                  )}
                  {a.module && (
                    <Chip
                      size="small"
                      variant="outlined"
                      label={`MOD: ${a.module}`}
                      color="primary"
                    />
                  )}
                  {a.workflowTemplate && (
                    <Chip
                      size="small"
                      variant="outlined"
                      label={`WT: ${a.workflowTemplate}`}
                      color="primary"
                    />
                  )}
                  {a.gcsUri && (
                    <Tooltip title="Open GCS URI">
                      <Button
                        size="small"
                        startIcon={<CloudOutlinedIcon />}
                        href={a.gcsUri}
                        target="_blank"
                        rel="noreferrer"
                      >
                        GCS
                      </Button>
                    </Tooltip>
                  )}
                  <Button
                    size="small"
                    variant="contained"
                    disableElevation
                    startIcon={<DownloadOutlinedIcon />}
                    onClick={() => void downloadArtifact(wf, a)}
                  >
                    Download
                  </Button>
                </Stack>
              ))}
            </Stack>
          )}
        </CardContent>
      </Card>

      <Card variant="outlined">
        <CardContent sx={{ py: 1.5, '&:last-child': { pb: 1.5 } }}>
          <Stack direction="row" alignItems="center" spacing={1} sx={{ mb: 1 }}>
            <TerminalOutlinedIcon fontSize="small" color="action" />
            <Typography variant="subtitle1">Cluster log stream</Typography>
          </Stack>
          <Typography variant="caption" color="text.secondary" display="block" sx={{ mb: 1 }}>
            Live NDJSON from Horizon (all stages; tagged lines). Distinct from GCS log archives in
            the DAG nodes table.
          </Typography>
          <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
            <Button
              variant="contained"
              startIcon={<TerminalOutlinedIcon />}
              onClick={onOpenClusterLogs}
            >
              {terminal ? 'Open stream' : 'Open live stream'}
            </Button>
            {terminal && <Chip size="small" label="Workflow finished" />}
          </Stack>
        </CardContent>
      </Card>

      <Box>
        <Typography variant="subtitle2" sx={{ mb: 0.5 }}>
          DAG nodes
        </Typography>
        <Typography variant="caption" color="text.secondary" display="block" sx={{ mb: 1 }}>
          Show uses the live cluster log stream while the workflow is running. For finished
          workflows, Show loads archived main logs from GCS in the same dialog when available. GCS /
          Download are the same archive objects (not file/build artifacts). Module and Template list
          per-node fields from the API only — no workflow-level fallback — so blanks mean the
          backend did not set them for that row.
        </Typography>
        <TableContainer component={Paper} variant="outlined">
          <Table size="small">
            <TableHead>
              <TableRow>
                <TableCell>Module</TableCell>
                <TableCell>Template</TableCell>
                <TableCell>Stage</TableCell>
                <TableCell>Phase</TableCell>
                <TableCell>Pod</TableCell>
                <TableCell align="center">Show</TableCell>
                <TableCell align="center">GCS</TableCell>
                <TableCell align="center">Download</TableCell>
              </TableRow>
            </TableHead>
            <TableBody>
              {dagNodesForLogs.map((n) => {
                const { gcsUri, download, artifactName } = nodeArchivedLogLinks(
                  n,
                  archived,
                  logOutputArtifacts
                );
                const stageLabel = n.displayName || n.id;
                const archivedArtifactResolved = download
                  ? {
                      artifactName: download.name,
                      nodeId: download.nodeId ?? n.id,
                      templateName: download.templateName ?? n.templateName,
                    }
                  : artifactName
                    ? { artifactName, nodeId: n.id, templateName: n.templateName }
                    : undefined;
                const archivedArtifactWhenNoPod =
                  !n.podName && archivedArtifactResolved ? archivedArtifactResolved : undefined;
                const canShow = Boolean(n.podName) || Boolean(archivedArtifactResolved);
                const showTitle =
                  terminal && archivedArtifactResolved
                    ? 'Archived main container log from GCS (finished workflow)'
                    : n.podName
                      ? 'Cluster logs for this pod (Horizon NDJSON stream)'
                      : archivedArtifactResolved
                        ? 'Archived main container log from GCS (pod may have been removed by podGC)'
                        : 'No pod yet — logs open when the step schedules a pod, or when archived logs appear in status';
                return (
                  <TableRow key={n.id}>
                    <TableCell>{n.module?.trim() || '—'}</TableCell>
                    <TableCell>{n.workflowTemplate?.trim() || '—'}</TableCell>
                    <TableCell>{stageLabel}</TableCell>
                    <TableCell>{n.phase ?? '—'}</TableCell>
                    <TableCell sx={{ fontFamily: 'monospace', fontSize: 12 }}>
                      {n.podName ?? '—'}
                    </TableCell>
                    <TableCell align="center">
                      {canShow ? (
                        <Tooltip title={showTitle}>
                          <Button
                            size="small"
                            variant="outlined"
                            onClick={() =>
                              terminal && archivedArtifactResolved
                                ? onShowNodeLogs({
                                    stageLabel,
                                    archivedArtifact: archivedArtifactResolved,
                                  })
                                : onShowNodeLogs({
                                    podName: n.podName || undefined,
                                    stageLabel,
                                    archivedArtifact: archivedArtifactWhenNoPod,
                                  })
                            }
                          >
                            Show
                          </Button>
                        </Tooltip>
                      ) : (
                        <Tooltip title={showTitle}>
                          <span>
                            <Button size="small" variant="outlined" disabled>
                              Show
                            </Button>
                          </span>
                        </Tooltip>
                      )}
                    </TableCell>
                    <TableCell align="center">
                      {gcsUri ? (
                        <Tooltip title="Open in GCS">
                          <Button
                            size="small"
                            startIcon={<CloudOutlinedIcon />}
                            href={gcsUri}
                            target="_blank"
                            rel="noreferrer"
                          >
                            GCS
                          </Button>
                        </Tooltip>
                      ) : (
                        '—'
                      )}
                    </TableCell>
                    <TableCell align="center">
                      {download ? (
                        <Button
                          size="small"
                          variant="outlined"
                          startIcon={<DownloadOutlinedIcon />}
                          onClick={() => void downloadArtifact(wf, download)}
                        >
                          Download
                        </Button>
                      ) : (
                        '—'
                      )}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </TableContainer>
      </Box>
    </Stack>
  );
}

function LogStreamDialog({
  workflowName,
  phase,
  archivedLogs,
  podName,
  stageLabel,
  archivedArtifact,
  onClose,
}: {
  workflowName: string;
  phase?: string;
  archivedLogs?: WorkflowSummary['archivedLogs'];
  /** When set, stream only this pod’s logs (Horizon `podName` query). */
  podName?: string;
  /** Shown under the title for context (stage / node label). */
  stageLabel?: string;
  /** When pods are gone, fetch archived main log text from GCS via Horizon-signed URL. */
  archivedArtifact?: { artifactName: string; nodeId: string; templateName?: string };
  onClose: () => void;
}) {
  const [lines, setLines] = useState<string[]>([]);
  const [err, setErr] = useState<string | null>(null);
  const [emptyHint, setEmptyHint] = useState(false);
  const [fromArchive, setFromArchive] = useState(false);
  const maxLines = useMaxWorkflowLogLines();
  const maxLinesRef = useRef(maxLines);
  maxLinesRef.current = maxLines;

  const logDlgLayout = useResizableDialogSize({
    storageKey: DIALOG_LAYOUT_COOKIE_WORKFLOW_LOGS,
    defaultWidth: () =>
      typeof window !== 'undefined' ? Math.min(1280, Math.floor(window.innerWidth * 0.96)) : 1280,
    defaultHeight: () =>
      typeof window !== 'undefined' ? Math.min(820, Math.floor(window.innerHeight * 0.9)) : 820,
    minWidth: 720,
    minHeight: 400,
  });

  const terminal = isTerminalWorkflowPhase(phase);

  useEffect(() => {
    const ac = new AbortController();
    let cancelled = false;
    setLines([]);
    setErr(null);
    setEmptyHint(false);
    setFromArchive(false);

    if (!podName && archivedArtifact) {
      (async () => {
        try {
          const text = await horizonArtifactInlineText(workflowName, archivedArtifact, ac.signal);
          if (cancelled) {
            return;
          }
          const raw = text.split('\n');
          const cap = maxLinesRef.current;
          setLines(raw.length > cap ? raw.slice(-cap) : raw);
          setFromArchive(true);
          if (!text.trim()) {
            setEmptyHint(true);
          }
        } catch (e: unknown) {
          if ((e as Error).name === 'AbortError') {
            return;
          }
          setErr(e instanceof Error ? e.message : 'archived log load');
        }
      })();
      return () => {
        cancelled = true;
        ac.abort();
      };
    }

    void (async () => {
      let sawLogLine = false;
      let reportedUpstream = false;
      try {
        const url = buildWorkflowLogUrl(workflowName, !terminal, podName);
        const r = await apiHorizon(url, { signal: ac.signal });
        if (!r.ok) {
          throw new Error(`logs ${r.status}`);
        }
        const reader = r.body?.getReader();
        if (!reader) {
          throw new Error('no stream');
        }
        const dec = new TextDecoder();
        let buf = '';
        while (!cancelled) {
          const { done, value } = await reader.read();
          if (done) {
            break;
          }
          buf += dec.decode(value, { stream: true });
          const parts = buf.split('\n');
          buf = parts.pop() ?? '';
          for (const line of parts) {
            const t = line.trim();
            if (!t) {
              continue;
            }
            try {
              const o = JSON.parse(t) as {
                heartbeat?: boolean;
                result?: string;
                reason?: string;
                detail?: string;
                msg?: string;
                line?: string;
                message?: string;
                displayName?: string;
                templateName?: string;
                podName?: string;
                nodeId?: string;
              };
              if (o.heartbeat) {
                continue;
              }
              if (o.result === 'done') {
                if (o.reason === 'upstream_error' && o.detail) {
                  reportedUpstream = true;
                  setErr(o.detail);
                }
                continue;
              }
              const label =
                o.displayName?.trim() ||
                o.templateName?.trim() ||
                o.podName?.trim() ||
                o.nodeId?.trim() ||
                '';
              const body = o.msg ?? o.line ?? o.message ?? t;
              const text = label ? `[${label}] ${body}` : body;
              sawLogLine = true;
              setLines((prev) => appendWorkflowLogLine(prev, text, maxLinesRef.current));
            } catch {
              sawLogLine = true;
              setLines((prev) => appendWorkflowLogLine(prev, t, maxLinesRef.current));
            }
          }
        }
        if (!cancelled && terminal && !sawLogLine && !reportedUpstream) {
          setEmptyHint(true);
        }
      } catch (e: unknown) {
        if ((e as Error).name === 'AbortError') {
          return;
        }
        setErr(e instanceof Error ? e.message : 'log stream');
      }
    })();
    return () => {
      cancelled = true;
      ac.abort();
    };
  }, [
    workflowName,
    phase,
    podName,
    archivedArtifact?.artifactName,
    archivedArtifact?.nodeId,
    archivedArtifact?.templateName,
  ]);

  return (
    <Dialog
      open
      onClose={onClose}
      maxWidth={false}
      fullWidth={false}
      PaperProps={{ sx: logDlgLayout.paperSx }}
    >
      <DialogTitle>
        Logs — {workflowName}
        {podName ? (
          <Typography
            component="div"
            variant="body2"
            color="text.secondary"
            sx={{ mt: 0.5, fontWeight: 400 }}
          >
            {stageLabel ? `${stageLabel} · ` : ''}
            <Box component="span" sx={{ fontFamily: 'monospace', fontSize: 13 }}>
              {podName}
            </Box>
          </Typography>
        ) : archivedArtifact ? (
          <Typography
            component="div"
            variant="body2"
            color="text.secondary"
            sx={{ mt: 0.5, fontWeight: 400 }}
          >
            {stageLabel ? `${stageLabel} · ` : ''}
            archived ({archivedArtifact.artifactName})
          </Typography>
        ) : null}
      </DialogTitle>
      <DialogContent
        sx={{ flex: 1, display: 'flex', flexDirection: 'column', minHeight: 0, overflow: 'hidden' }}
      >
        {terminal && !fromArchive && (
          <Alert severity="info" sx={{ mb: 1 }}>
            Finished workflows often have no live cluster logs (pods removed). Prefer{' '}
            <strong>Archived log links</strong> (GCS / Download in the DAG nodes table) on the
            workflow details panel when available.
          </Alert>
        )}
        {fromArchive && (
          <Alert severity="info" sx={{ mb: 1 }}>
            Loaded from Argo archived main container log in GCS (step pod may have been removed
            after the step finished).
          </Alert>
        )}
        {err && <Alert severity="error">{err}</Alert>}
        {emptyHint && !err && (
          <Alert severity="warning" sx={{ mb: 1 }}>
            No log lines were returned from the cluster stream.
            {hasArchivedLogLinks(archivedLogs)
              ? ' Open the previous dialog and use GCS or Download in the DAG nodes table.'
              : ' If logging was configured to archive, check the workflow in Argo or GCS.'}
          </Alert>
        )}
        <Typography variant="caption" color="text.secondary" display="block" sx={{ mb: 0.5 }}>
          Buffer up to {maxLines.toLocaleString()} lines (configure under Administration →
          Settings). When full, lines drop from the busiest step first so short stages (e.g. checks)
          are kept longer than a very chatty build.
        </Typography>
        <Paper
          variant="outlined"
          sx={{
            p: 1,
            flex: 1,
            minHeight: 120,
            overflow: 'auto',
            fontFamily: 'monospace',
            fontSize: 12,
            whiteSpace: 'pre-wrap',
          }}
        >
          {lines.length > 0 ? lines.join('\n') : emptyHint || err ? '' : 'Loading…'}
        </Paper>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>Close</Button>
      </DialogActions>
      {logDlgLayout.ResizeHandle}
    </Dialog>
  );
}
