/*
 * Copyright 2026 Google LLC
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *         http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

/**
 * Horizon Antigravity Plugin Manager UI Sidecar (Direct In-Panel Install Edition).
 *
 * Zero third-party npm dependencies; runs on Node.js built-ins + Antigravity's
 * built-in `sidecar_sdk`.
 *
 * Capabilities:
 *   1. Multi-source catalog discovery: `GoogleCloudPlatform/horizon-sdv` plus any
 *      additional public/private GitHub repos, internal Git URLs, or local dirs
 *      in `${PLUGIN_DATA}/sources.json` or `HORIZON_EXTRA_SOURCES`.
 *   2. Live installed status via Antigravity's `GetAllPlugins` loopback RPC
 *      (with sibling-directory fallback).
 *   3. Workspace-aware recommendations from open workspace root markers.
 *   4. Environment readiness checks + in-panel installation for `horizon` CLI
 *      and Google Cloud CLI (`gcloud`), without ever reading or printing tokens.
 *   5. Direct atomic install/update/uninstall of catalog-verified plugins and
 *      prerequisite CLIs after explicit confirmation in the approval dialog.
 */

import { execFile } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  accessSync,
  chmodSync,
  constants as fsConstants,
  copyFileSync,
  existsSync,
  lstatSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  renameSync,
  rmSync,
  statSync,
  writeFileSync,
} from 'node:fs';
import { request as httpRequest } from 'node:http';
import { homedir, tmpdir } from 'node:os';
import { basename, delimiter, dirname, join, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import { Response, SidecarApp } from 'sidecar_sdk';

const __dirname = dirname(fileURLToPath(import.meta.url));
const PLUGIN_ROOT = resolve(__dirname, '../..');

const SELF_PLUGIN_ID = 'antigravity-horizon-sidebar';
const OFFICIAL_SOURCE_ID = 'horizon-official';
const DEFAULT_REPO = (process.env.HORIZON_PLUGINS_REPO || 'GoogleCloudPlatform/horizon-sdv').trim();
const DEFAULT_REF = (process.env.HORIZON_PLUGINS_REF || 'main').trim();
const PLUGINS_SUBDIR = 'agent-plugins';

const CACHE_TTL_MS = 10 * 60 * 1000;
const FETCH_TIMEOUT_MS = 12000;
const GIT_TIMEOUT_MS = 25000;
const LS_TIMEOUT_MS = 15000;
const AGY_TIMEOUT_MS = 60000;
const ENV_CHECK_TIMEOUT_MS = 4000;
const TOOL_INSTALL_TIMEOUT_MS = 5 * 60 * 1000;
const DOWNLOAD_CONCURRENCY = 6;
const MAX_COPY_DEPTH = 16;
const USER_AGENT = 'antigravity-horizon-sidebar/0.3.6';

const SAFE_DIR_RE = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/;
const SAFE_REPO_RE = /^[a-zA-Z0-9_.-]+\/[a-zA-Z0-9_.-]+$/;
const SAFE_REF_RE = /^[a-zA-Z0-9][a-zA-Z0-9._/-]{0,127}$/;
const SCP_GIT_RE = /^[a-zA-Z0-9._-]+@[a-zA-Z0-9._-]+:[^\s]+$/;

const INDEX_HTML = readFileSync(join(__dirname, 'index.html'), 'utf-8');
const STYLES_CSS = readFileSync(join(__dirname, 'styles.css'), 'utf-8');
const LOGO_PNG = readFileSync(join(PLUGIN_ROOT, 'assets', 'logo.png'));

const FALLBACK_SEED = [
  {
    slug: 'aaos-platform',
    name: 'AAOS_Platform_Tools',
    displayName: 'AAOS Platform Tools',
    description:
      'Plugin for Android Platform Development (AOSP, AAOS). Provides skills for resolving build errors (Soong/Blueprint) and automated CTS/VTS test analysis.',
    version: '',
    skills: ['aaos-build-debugger', 'aaos-cts-debugger'],
    agents: [],
    hasRules: true,
    hasMcp: false,
    hasHooks: false,
    suggestedPrompts: [],
  },
  {
    slug: 'automotive-software',
    name: 'automotive-software',
    displayName: 'Automotive Software & Verifiable C++-to-Rust Engineering Suite',
    description:
      'Verifiable C/C++-to-Rust migration, Google FOSS Rust Style hardening, performance parity optimization, and ISO 26262 / ASPICE 4.0 traceability.',
    version: '1.2.0',
    skills: [
      'cpp-asio-to-rust-migration',
      'cpp-to-rust-api-mirror-and-testkit',
      'cpp-to-rust-port-review',
      'iso26262-e2e-black-channel',
      'iso26262-ffi-isolation',
      'iso26262-mcdc-and-coverage',
      'iso26262-seooc-and-sw-fmea',
      'rust-automotive',
      'rust-systems-hardening-audit',
      'systems-perf-parity-and-optimization',
      'traceability-audit',
      'verifiable-cpp-to-rust-port-harness',
    ],
    agents: ['rust-hardening-reviewer'],
    hasRules: false,
    hasMcp: false,
    hasHooks: false,
    suggestedPrompts: [],
  },
  {
    slug: 'horizon-sdv',
    name: 'horizon-sdv',
    displayName: 'Horizon SDV Tools',
    description:
      'Plugin for Horizon SDV platform workflows: operate the Horizon CLI, discover catalog templates, trigger and monitor Argo workflows, and inspect artifacts.',
    version: '',
    skills: ['horizon-cli'],
    agents: [],
    hasRules: true,
    hasMcp: false,
    hasHooks: false,
    suggestedPrompts: [],
  },
  {
    slug: 'openbsw-platform',
    name: 'OpenBSW_Platform_Tools',
    displayName: 'OpenBSW Platform Tools',
    description:
      'Plugin for Eclipse OpenBSW Development. Provides skills for resolving CMake/GCC build errors and POSIX pyTest pipeline failures.',
    version: '',
    skills: ['openbsw-build-debugger'],
    agents: [],
    hasRules: true,
    hasMcp: false,
    hasHooks: false,
    suggestedPrompts: [],
  },
  {
    slug: 'perfetto-profiler',
    name: 'Perfetto_Profiler_Tools',
    displayName: 'Perfetto Profiler Tools',
    description:
      'Plugin for Android App and AAOS Platform Perfetto trace analysis: GCS trace staging, verified trace_processor querying, and root-cause triage.',
    version: '',
    skills: ['perfetto-trace-analyzer'],
    agents: [],
    hasRules: true,
    hasMcp: false,
    hasHooks: false,
    suggestedPrompts: [],
  },
];

function resolveDataDir() {
  const candidates = [
    process.env.ANTIGRAVITY_EXECUTABLE_DATA_DIR,
    process.env.PLUGIN_DATA,
    join(tmpdir(), 'antigravity-horizon-sidebar'),
  ];
  for (const dir of candidates) {
    if (dir && dir.trim()) {
      mkdirSync(dir, { recursive: true });
      return dir;
    }
  }
  return tmpdir();
}

function resolvePluginsInstallRoot() {
  const envOverride = (process.env.HORIZON_PLUGINS_INSTALL_DIR || '').trim();
  if (envOverride) return resolve(envOverride);
  const parentDir = resolve(PLUGIN_ROOT, '..');
  if (basename(parentDir) === 'plugins') return parentDir;
  return join(homedir(), '.gemini', 'config', 'plugins');
}

const DATA_DIR = resolveDataDir();
const SOURCES_FILE = join(DATA_DIR, 'sources.json');
const SETTINGS_FILE = join(DATA_DIR, 'settings.json');
const RELEASE_CACHE_FILE = join(DATA_DIR, 'release-cache.json');
const INSTALLED_META_FILE = join(DATA_DIR, 'installed-meta.json');
const GIT_MIRRORS_DIR = join(DATA_DIR, 'git-mirrors');
const PLUGINS_INSTALL_ROOT = resolvePluginsInstallRoot();
const HAS_CUSTOM_INSTALL_DIR = Boolean((process.env.HORIZON_PLUGINS_INSTALL_DIR || '').trim());

const USER_BIN_DIR = resolve((process.env.HORIZON_CLI_BIN_DIR || '').trim() || join(homedir(), '.local', 'bin'));
const GCLOUD_INSTALL_PARENT = resolve((process.env.HORIZON_GCLOUD_INSTALL_DIR || '').trim() || homedir());
const GCLOUD_SDK_DIR = join(GCLOUD_INSTALL_PARENT, 'google-cloud-sdk');
const GCLOUD_INSTALLER_URL = (process.env.HORIZON_GCLOUD_INSTALLER_URL || 'https://sdk.cloud.google.com').trim();

const OFFICIAL_SOURCE = {
  id: OFFICIAL_SOURCE_ID,
  label: 'Horizon SDV',
  type: 'github',
  repo: DEFAULT_REPO,
  ref: DEFAULT_REF,
  subdir: PLUGINS_SUBDIR,
  builtin: true,
  managed: false,
};

// ---------------------------------------------------------------------------
// Shared Low-Level Helpers (Deduplicated File, Path & Process Utilities)
// ---------------------------------------------------------------------------

function readJsonSafe(filePath) {
  try {
    return JSON.parse(readFileSync(filePath, 'utf-8'));
  } catch {
    return null;
  }
}

function writeJsonAtomic(filePath, payload) {
  mkdirSync(dirname(filePath), { recursive: true });
  const tmpFile = `${filePath}.tmp`;
  writeFileSync(tmpFile, JSON.stringify(payload, null, 2) + '\n', 'utf-8');
  renameSync(tmpFile, filePath);
}

function execFileSafe(file, args, { timeoutMs = ENV_CHECK_TIMEOUT_MS, env = process.env, cwd = undefined, maxBuffer = 4 * 1024 * 1024 } = {}) {
  return new Promise((resolvePromise) => {
    execFile(file, args, { encoding: 'utf-8', timeout: timeoutMs, env, cwd, maxBuffer }, (err, stdout, stderr) => {
      if (err) {
        resolvePromise({
          ok: false,
          notFound: err.code === 'ENOENT',
          code: err.code || 'ERR',
          stdout: (stdout || '').trim(),
          stderr: (stderr || err.message || '').trim(),
        });
        return;
      }
      resolvePromise({
        ok: true,
        notFound: false,
        code: 0,
        stdout: (stdout || '').trim(),
        stderr: (stderr || '').trim(),
      });
    });
  });
}

function isExecutableFile(filePath) {
  try {
    const st = statSync(filePath);
    if (!st.isFile()) return false;
    if (process.platform === 'win32') return true;
    accessSync(filePath, fsConstants.X_OK);
    return true;
  } catch {
    return false;
  }
}

function resolveBinaryPath(name, extraDirs = []) {
  const candidates = process.platform === 'win32' ? [`${name}.exe`, `${name}.cmd`, name] : [name];
  const pathDirs = (process.env.PATH || '').split(delimiter).filter(Boolean);
  for (const dir of pathDirs) {
    for (const file of candidates) {
      const full = join(dir, file);
      if (isExecutableFile(full)) {
        return { found: true, path: full, inPath: true };
      }
    }
  }
  for (const dir of extraDirs) {
    if (!dir) continue;
    for (const file of candidates) {
      const full = join(dir, file);
      if (isExecutableFile(full)) {
        return { found: true, path: full, inPath: false };
      }
    }
  }
  return { found: false, path: null, inPath: false };
}

function isPathInside(childPath, parentDir) {
  const rParent = resolve(parentDir);
  const rChild = resolve(childPath);
  return rChild === rParent || rChild.startsWith(rParent + sep);
}

function validateRelativeTreePath(relPath) {
  if (!relPath || relPath.includes('\0') || relPath.includes('\\')) return false;
  const parts = relPath.split('/');
  for (const part of parts) {
    if (!part || part === '.' || part === '..' || part === '.git') return false;
  }
  return true;
}

function resolveSafeChildDir(rootDir, dirName, { allowSelfId = false } = {}) {
  if (
    typeof dirName !== 'string' ||
    !SAFE_DIR_RE.test(dirName) ||
    (!allowSelfId && dirName === SELF_PLUGIN_ID)
  ) {
    throw new Error(`Refusing unsafe directory name: "${dirName}"`);
  }
  const resolvedRoot = resolve(rootDir);
  const candidate = resolve(resolvedRoot, dirName);
  if (!candidate.startsWith(resolvedRoot + sep)) {
    throw new Error(`Refusing path outside target directory: "${dirName}"`);
  }
  return candidate;
}

function listSubdirsSafe(dirPath) {
  if (!existsSync(dirPath)) return [];
  try {
    return readdirSync(dirPath, { withFileTypes: true })
      .filter((d) => (d.isDirectory() || d.isSymbolicLink()) && !d.name.startsWith('.'))
      .map((d) => d.name)
      .sort();
  } catch {
    return [];
  }
}

function uriToLocalPath(raw) {
  if (typeof raw !== 'string' || !raw.trim()) return null;
  let dirPath = raw.trim();
  if (dirPath.startsWith('file://')) {
    try {
      dirPath = fileURLToPath(dirPath);
    } catch {
      return null;
    }
  }
  if (dirPath.includes('/google/src/')) return null;
  return dirPath;
}

function shortenHome(fullPath) {
  const home = homedir();
  if (fullPath === home) return '~';
  if (fullPath.startsWith(home + sep)) return `~${fullPath.slice(home.length)}`;
  return fullPath;
}

// ---------------------------------------------------------------------------
// Catalog Source Parsing, Persistence & Discovery
// ---------------------------------------------------------------------------

function normalizePrompts(raw) {
  if (!Array.isArray(raw)) return [];
  return raw
    .filter((p) => typeof p === 'string' && p.trim().length > 0)
    .map((p) => p.trim())
    .slice(0, 3);
}

function normalizeSubdir(raw, fallback) {
  if (raw === undefined || raw === null) return fallback;
  const trimmed = String(raw).trim().replace(/^\/+|\/+$/g, '');
  if (!trimmed || trimmed === '.') return '';
  if (!validateRelativeTreePath(trimmed)) {
    throw new Error(`Invalid plugins subfolder "${raw}".`);
  }
  return trimmed;
}

function normalizeRef(raw, fallback) {
  if (raw === undefined || raw === null || String(raw).trim() === '') return fallback;
  const trimmed = String(raw).trim();
  if (!SAFE_REF_RE.test(trimmed) || trimmed.includes('..') || trimmed.startsWith('-')) {
    throw new Error(`Invalid branch or ref "${raw}".`);
  }
  return trimmed;
}

function slugifySourceId(raw) {
  const cleaned = String(raw || 'source')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40);
  return cleaned || 'custom-source';
}

function sourceLocationString(source) {
  if (source.type === 'github') return source.repo;
  if (source.type === 'git') return source.url;
  return source.path || '';
}

function sourceIdentityKey(source) {
  return [
    source.type,
    sourceLocationString(source).toLowerCase(),
    (source.ref || '').toLowerCase(),
    (source.subdir || '').toLowerCase(),
  ].join('|');
}

/**
 * Parses and validates a catalog source descriptor:
 *   - GitHub shorthand: `owner/repo`
 *   - GitHub URLs: `https://github.com/owner/repo[.git][/tree/<ref>[/<subdir>]]`
 *   - Generic Git URLs: `https://git.corp/...`, `ssh://...`, `git@host:org/repo.git`, or local `*.git`
 *   - Local paths: `/path/to/plugins`, `~/oem-plugins`
 */
export function parseSourceSpec(input) {
  const spec = typeof input === 'string' ? { location: input } : input || {};
  const rawLoc = String(spec.location || spec.url || spec.repo || spec.path || '').trim();
  if (!rawLoc) throw new Error('Repository, Git URL, or local path is required.');
  if (/[\s\0]/.test(rawLoc) || rawLoc.startsWith('-') || rawLoc.toLowerCase().startsWith('ext::')) {
    throw new Error('Invalid source location.');
  }

  const rawLabel = typeof spec.label === 'string' ? spec.label.trim().slice(0, 60) : '';
  const hasExplicitRef = typeof spec.ref === 'string' && spec.ref.trim().length > 0;
  const hasExplicitSubdir = typeof spec.subdir === 'string' && spec.subdir.trim().length > 0;

  if (rawLoc.startsWith('/') || rawLoc.startsWith('~/')) {
    const resolvedPath = resolve(rawLoc.startsWith('~/') ? join(homedir(), rawLoc.slice(2)) : rawLoc);
    if (resolvedPath.endsWith('.git')) {
      const baseName = basename(resolvedPath, '.git') || 'git-repo';
      const label = rawLabel || baseName;
      return {
        id: slugifySourceId(`git-${label}`),
        label,
        type: 'git',
        url: resolvedPath,
        ref: normalizeRef(spec.ref, ''),
        subdir: hasExplicitSubdir ? normalizeSubdir(spec.subdir, PLUGINS_SUBDIR) : PLUGINS_SUBDIR,
        builtin: false,
        managed: false,
      };
    }
    const label = rawLabel || basename(resolvedPath) || 'Local Plugins';
    return {
      id: slugifySourceId(`local-${label}`),
      label,
      type: 'local',
      path: resolvedPath,
      ref: '',
      subdir: hasExplicitSubdir ? normalizeSubdir(spec.subdir, '') : '',
      builtin: false,
      managed: false,
    };
  }

  if (SAFE_REPO_RE.test(rawLoc)) {
    const repo = rawLoc.replace(/\.git$/i, '');
    return {
      id: slugifySourceId(repo),
      label: rawLabel || repo,
      type: 'github',
      repo,
      ref: normalizeRef(spec.ref, 'main'),
      subdir: hasExplicitSubdir ? normalizeSubdir(spec.subdir, PLUGINS_SUBDIR) : PLUGINS_SUBDIR,
      builtin: false,
      managed: false,
    };
  }

  if (/^https?:\/\//i.test(rawLoc)) {
    let parsed;
    try {
      parsed = new URL(rawLoc);
    } catch {
      throw new Error('Malformed URL.');
    }
    if (parsed.username || parsed.password) {
      throw new Error(
        'Do not embed tokens or passwords in URLs; use SSH keys, git credential helper, or GITHUB_TOKEN.'
      );
    }

    if (parsed.hostname.toLowerCase() === 'github.com') {
      const segments = parsed.pathname.split('/').filter(Boolean);
      if (segments.length < 2) {
        throw new Error('GitHub URL must include owner and repository (https://github.com/owner/repo).');
      }
      const repo = `${segments[0]}/${segments[1].replace(/\.git$/i, '')}`;
      if (!SAFE_REPO_RE.test(repo)) throw new Error(`Invalid GitHub repository "${repo}".`);

      let urlRef = '';
      let urlSubdir = null;
      if (segments[2] === 'tree' && segments.length >= 4) {
        if (segments.length >= 5 && decodeURIComponent(segments[segments.length - 1]) === PLUGINS_SUBDIR) {
          urlRef = segments.slice(3, -1).map(decodeURIComponent).join('/');
          urlSubdir = PLUGINS_SUBDIR;
        } else {
          urlRef = decodeURIComponent(segments[3]);
          if (segments.length >= 5) {
            urlSubdir = segments.slice(4).map(decodeURIComponent).join('/');
          }
        }
      }

      return {
        id: slugifySourceId(repo),
        label: rawLabel || repo,
        type: 'github',
        repo,
        ref: normalizeRef(hasExplicitRef ? spec.ref : urlRef, 'main'),
        subdir: normalizeSubdir(
          hasExplicitSubdir ? spec.subdir : urlSubdir !== null ? urlSubdir : PLUGINS_SUBDIR,
          PLUGINS_SUBDIR
        ),
        builtin: false,
        managed: false,
      };
    }

    const pathTail = parsed.pathname.replace(/\.git$/i, '').replace(/^\/+|\/+$/g, '');
    return {
      id: slugifySourceId(`${parsed.hostname}-${pathTail}`),
      label: rawLabel || (pathTail ? `${parsed.hostname}/${pathTail}` : parsed.hostname).slice(0, 60),
      type: 'git',
      url: rawLoc,
      ref: normalizeRef(spec.ref, ''),
      subdir: hasExplicitSubdir ? normalizeSubdir(spec.subdir, PLUGINS_SUBDIR) : PLUGINS_SUBDIR,
      builtin: false,
      managed: false,
    };
  }

  if (/^ssh:\/\//i.test(rawLoc) || SCP_GIT_RE.test(rawLoc)) {
    const tail = rawLoc
      .replace(/^ssh:\/\/[^/]+\//i, '')
      .replace(/^[^:]+:/, '')
      .replace(/\.git$/i, '');
    return {
      id: slugifySourceId(tail || 'git-source'),
      label: rawLabel || tail.slice(0, 60) || 'Private Git',
      type: 'git',
      url: rawLoc,
      ref: normalizeRef(spec.ref, ''),
      subdir: hasExplicitSubdir ? normalizeSubdir(spec.subdir, PLUGINS_SUBDIR) : PLUGINS_SUBDIR,
      builtin: false,
      managed: false,
    };
  }

  throw new Error(
    'Unrecognized source. Use owner/repo, https://github.com/..., https://git.corp/..., git@host:org/repo.git, or /local/path.'
  );
}

function loadEnvSeedSources() {
  const raw = (process.env.HORIZON_EXTRA_SOURCES || '').trim();
  if (!raw) return [];
  let items = [];
  if (raw.startsWith('[')) {
    try {
      const parsed = JSON.parse(raw);
      if (Array.isArray(parsed)) items = parsed;
    } catch {
      console.error('[horizon-plugins] Failed to parse HORIZON_EXTRA_SOURCES JSON');
      return [];
    }
  } else {
    items = raw.split(',').map((s) => s.trim()).filter(Boolean);
  }
  const out = [];
  for (const item of items) {
    try {
      out.push({ ...parseSourceSpec(item), managed: true });
    } catch (err) {
      console.error(`[horizon-plugins] Skipping invalid HORIZON_EXTRA_SOURCES entry: ${err.message}`);
    }
  }
  return out;
}

function readUserSources() {
  const raw = readJsonSafe(SOURCES_FILE);
  if (!Array.isArray(raw)) return [];
  const valid = [];
  for (const entry of raw) {
    if (!entry || typeof entry !== 'object') continue;
    try {
      const normalized = parseSourceSpec({
        location: entry.repo || entry.url || entry.path,
        label: entry.label,
        ref: entry.ref,
        subdir: entry.subdir === '' ? '.' : entry.subdir,
      });
      valid.push({
        ...normalized,
        id:
          typeof entry.id === 'string' && SAFE_DIR_RE.test(entry.id) && entry.id !== OFFICIAL_SOURCE_ID
            ? entry.id
            : normalized.id,
        builtin: false,
        managed: false,
      });
    } catch {
      // Skip malformed legacy entries.
    }
  }
  return valid;
}

function allocateSourceId(baseId, usedIds) {
  let id = baseId;
  let n = 2;
  while (usedIds.has(id) || id === SELF_PLUGIN_ID) {
    id = `${baseId.slice(0, 36)}-${n++}`;
  }
  return id;
}

function parseReleaseTuple(tag) {
  const m = String(tag || '').match(/^(?:HORIZON_RELEASE_|v)(\d+)\.(\d+)(?:\.(\d+))?$/i);
  if (!m) return null;
  return {
    isHorizonPrefix: /^HORIZON_RELEASE_/i.test(tag),
    nums: [Number(m[1]), Number(m[2]), Number(m[3] || 0)],
  };
}

/**
 * Selects the highest semantic-version release tag from a GitHub tag list.
 * Prefers `HORIZON_RELEASE_X.Y(.Z)` tags, falling back to `vX.Y(.Z)`.
 */
export function pickLatestReleaseTag(tagNames) {
  const candidates = [];
  for (const raw of Array.isArray(tagNames) ? tagNames : []) {
    if (typeof raw !== 'string') continue;
    const parsed = parseReleaseTuple(raw.trim());
    if (parsed) candidates.push({ tag: raw.trim(), ...parsed });
  }
  if (candidates.length === 0) return null;
  candidates.sort((a, b) => {
    if (a.isHorizonPrefix !== b.isHorizonPrefix) return a.isHorizonPrefix ? -1 : 1;
    for (let i = 0; i < 3; i++) {
      if (a.nums[i] !== b.nums[i]) return b.nums[i] - a.nums[i];
    }
    return b.tag.localeCompare(a.tag);
  });
  return candidates[0].tag;
}

function readSettings() {
  const saved = readJsonSafe(SETTINGS_FILE);
  const channel = saved?.officialChannel === 'release' ? 'release' : 'main';
  return { officialChannel: channel };
}

function setOfficialChannel(channel) {
  const clean = String(channel || '').trim().toLowerCase();
  if (clean !== 'main' && clean !== 'release') {
    throw new Error(`Invalid channel "${channel}". Expected "main" or "release".`);
  }
  const next = { ...readSettings(), officialChannel: clean };
  writeJsonAtomic(SETTINGS_FILE, next);
  return next;
}

function readInstalledMeta() {
  const raw = readJsonSafe(INSTALLED_META_FILE);
  return raw && typeof raw === 'object' && !Array.isArray(raw) ? raw : {};
}

function recordInstalledMeta(slug, { sourceId, ref }) {
  try {
    const meta = readInstalledMeta();
    meta[slug] = { sourceId, ref: ref || '', installedAt: new Date().toISOString() };
    writeJsonAtomic(INSTALLED_META_FILE, meta);
  } catch {
    // Non-fatal metadata write failure.
  }
}

function clearInstalledMeta(slug) {
  try {
    const meta = readInstalledMeta();
    if (Object.prototype.hasOwnProperty.call(meta, slug)) {
      delete meta[slug];
      writeJsonAtomic(INSTALLED_META_FILE, meta);
    }
  } catch {
    // Non-fatal metadata cleanup failure.
  }
}

async function resolveLatestReleaseRef(repo, { refresh = false } = {}) {
  const envPinned = (process.env.HORIZON_PLUGINS_RELEASE_REF || '').trim();
  if (envPinned) return envPinned;

  const cached = readJsonSafe(RELEASE_CACHE_FILE);
  if (
    !refresh &&
    cached &&
    cached.repo === repo &&
    typeof cached.tag === 'string' &&
    cached.tag &&
    Date.now() - Number(cached.fetchedAtMs || 0) < CACHE_TTL_MS
  ) {
    return cached.tag;
  }

  let resolvedTag = null;
  try {
    const relRes = await fetch(`https://api.github.com/repos/${repo}/releases/latest`, {
      headers: githubHeaders({ Accept: 'application/vnd.github+json' }),
      signal: AbortSignal.timeout(FETCH_TIMEOUT_MS),
    });
    if (relRes.ok) {
      const rel = await relRes.json();
      if (typeof rel?.tag_name === 'string' && rel.tag_name.trim()) {
        resolvedTag = rel.tag_name.trim();
      }
    }
  } catch {
    // Fall through to tags lookup.
  }

  if (!resolvedTag) {
    try {
      const tagsRes = await fetch(`https://api.github.com/repos/${repo}/tags?per_page=30`, {
        headers: githubHeaders({ Accept: 'application/vnd.github+json' }),
        signal: AbortSignal.timeout(FETCH_TIMEOUT_MS),
      });
      if (tagsRes.ok) {
        const tags = await tagsRes.json();
        resolvedTag = pickLatestReleaseTag(Array.isArray(tags) ? tags.map((t) => t?.name) : []);
      }
    } catch {
      // Fall back to stale cache below if available.
    }
  }

  if (resolvedTag) {
    try {
      writeJsonAtomic(RELEASE_CACHE_FILE, { repo, tag: resolvedTag, fetchedAtMs: Date.now() });
    } catch {
      // Non-fatal cache write error.
    }
    return resolvedTag;
  }

  return cached && cached.repo === repo && typeof cached.tag === 'string' && cached.tag ? cached.tag : null;
}

async function resolveOfficialChannelState({ refresh = false } = {}) {
  const { officialChannel } = readSettings();
  const latestReleaseRef = await resolveLatestReleaseRef(DEFAULT_REPO, { refresh });
  const usingRelease = officialChannel === 'release' && Boolean(latestReleaseRef);
  const activeRef = usingRelease ? latestReleaseRef : DEFAULT_REF;
  const warning =
    officialChannel === 'release' && !latestReleaseRef
      ? `Could not resolve latest release tag for ${DEFAULT_REPO}; falling back to ${DEFAULT_REF}.`
      : null;
  return {
    channel: officialChannel,
    mainRef: DEFAULT_REF,
    latestReleaseRef,
    activeRef,
    warning,
    officialSource: { ...OFFICIAL_SOURCE, ref: activeRef },
  };
}

function getAllSources(officialSource = OFFICIAL_SOURCE) {
  const all = [officialSource];
  const seenIds = new Set([officialSource.id]);
  const seenKeys = new Set([sourceIdentityKey(officialSource)]);
  for (const src of [...loadEnvSeedSources(), ...readUserSources()]) {
    const key = sourceIdentityKey(src);
    if (seenKeys.has(key)) continue;
    const id = allocateSourceId(src.id, seenIds);
    seenIds.add(id);
    seenKeys.add(key);
    all.push({ ...src, id });
  }
  return all;
}

function addCustomSource(spec) {
  const parsed = parseSourceSpec(spec);
  const existing = getAllSources();
  const key = sourceIdentityKey(parsed);
  if (existing.some((s) => sourceIdentityKey(s) === key)) {
    throw new Error(`Source "${parsed.label}" is already configured.`);
  }
  const id = allocateSourceId(parsed.id, new Set(existing.map((s) => s.id)));
  const saved = { ...parsed, id, builtin: false, managed: false };
  const userSources = readUserSources();
  userSources.push(saved);
  writeJsonAtomic(SOURCES_FILE, userSources);
  return saved;
}

function removeCustomSource(sourceId) {
  const id = String(sourceId || '').trim();
  if (!id || id === OFFICIAL_SOURCE_ID) {
    throw new Error('Cannot remove the built-in Horizon SDV catalog source.');
  }
  const userSources = readUserSources();
  const idx = userSources.findIndex((s) => s.id === id);
  if (idx === -1) {
    throw new Error(`Custom source "${id}" not found (managed or built-in sources cannot be removed).`);
  }
  userSources.splice(idx, 1);
  writeJsonAtomic(SOURCES_FILE, userSources);

  try {
    for (const file of readdirSync(DATA_DIR)) {
      if (file.startsWith(`cache-${id}`)) rmSync(join(DATA_DIR, file), { force: true });
    }
    rmSync(join(DATA_DIR, `mirror-${id}.json`), { force: true });
    if (existsSync(GIT_MIRRORS_DIR)) {
      rmSync(resolveSafeChildDir(GIT_MIRRORS_DIR, id, { allowSelfId: true }), {
        recursive: true,
        force: true,
      });
    }
  } catch {
    // Non-fatal cleanup error.
  }
  return id;
}

function buildPluginRecord(entry, source, { localPluginPath = null } = {}) {
  const relDir = source.subdir ? `${source.subdir}/${entry.slug}` : entry.slug;
  let githubUrl = null;
  let installCommand = '';

  if (source.type === 'github') {
    githubUrl = `https://github.com/${source.repo}/tree/${encodeURIComponent(source.ref || 'main')}/${relDir}`;
    installCommand = `agy plugin install ${githubUrl}`;
  } else if (source.type === 'git') {
    const branchFlag = source.ref ? ` --branch ${source.ref}` : '';
    const subPath = source.subdir ? `/${source.subdir}/${entry.slug}` : `/${entry.slug}`;
    installCommand = `git clone --depth 1${branchFlag} ${source.url} /tmp/${source.id} && agy plugin install /tmp/${source.id}${subPath}`;
  } else {
    installCommand = `agy plugin install ${localPluginPath || join(source.path, relDir)}`;
  }

  return {
    pluginKey: `${source.id}:${entry.slug}`,
    slug: entry.slug,
    name: entry.name || entry.slug,
    displayName: entry.displayName || entry.name || entry.slug,
    description: entry.description || '',
    version: entry.version || '',
    skills: Array.isArray(entry.skills) ? [...entry.skills].sort() : [],
    agents: Array.isArray(entry.agents) ? [...entry.agents].sort() : [],
    hasRules: Boolean(entry.hasRules),
    hasMcp: Boolean(entry.hasMcp),
    hasHooks: Boolean(entry.hasHooks),
    suggestedPrompts: normalizePrompts(entry.suggestedPrompts),
    sourceId: source.id,
    sourceLabel: source.label,
    sourceType: source.type,
    sourceRef: source.ref || '',
    sourceLocation: sourceLocationString(source),
    githubUrl,
    installCommand,
  };
}

function githubHeaders(extra = {}) {
  const headers = { 'User-Agent': USER_AGENT, ...extra };
  const token = (process.env.GITHUB_TOKEN || process.env.GH_TOKEN || '').trim();
  if (token) headers.Authorization = `Bearer ${token}`;
  return headers;
}

export function parseGitHubTree(treeItems, subdir = PLUGINS_SUBDIR, selfId = SELF_PLUGIN_ID) {
  const prefix = subdir ? `${subdir}/` : '';
  const bySlug = new Map();
  const ensure = (slug) => {
    if (!bySlug.has(slug)) {
      bySlug.set(slug, {
        slug,
        hasManifest: false,
        skills: new Set(),
        agents: new Set(),
        hasRules: false,
        hasMcp: false,
        hasHooks: false,
      });
    }
    return bySlug.get(slug);
  };

  for (const item of Array.isArray(treeItems) ? treeItems : []) {
    if (!item || item.type !== 'blob' || typeof item.path !== 'string') continue;
    if (prefix && !item.path.startsWith(prefix)) continue;
    const rel = prefix ? item.path.slice(prefix.length) : item.path;
    const parts = rel.split('/');
    if (parts.length < 2) continue;
    const slug = parts[0];
    if (!slug || slug === selfId || slug.startsWith('.')) continue;

    const info = ensure(slug);
    const sub = parts.slice(1);
    if (sub.length === 1 && sub[0] === 'plugin.json') info.hasManifest = true;
    else if (sub.length === 3 && sub[0] === 'skills' && sub[2] === 'SKILL.md') info.skills.add(sub[1]);
    else if (sub.length === 2 && sub[0] === 'agents' && sub[1].endsWith('.md')) info.agents.add(sub[1].slice(0, -3));
    else if (sub.length === 3 && sub[0] === 'agents' && sub[2] === 'agent.md') info.agents.add(sub[1]);
    else if (sub.length === 2 && sub[0] === 'rules' && (sub[1] === 'AGENTS.md' || sub[1] === 'GEMINI.md')) info.hasRules = true;
    else if (sub.length === 1 && sub[0] === 'mcp_config.json') info.hasMcp = true;
    else if (sub.length === 1 && sub[0] === 'hooks.json') info.hasHooks = true;
  }

  return Array.from(bySlug.values())
    .filter((entry) => entry.hasManifest)
    .sort((a, b) => a.slug.localeCompare(b.slug));
}

async function fetchGitHubTree(repo, ref) {
  const treeUrl = `https://api.github.com/repos/${repo}/git/trees/${encodeURIComponent(ref)}?recursive=1`;
  const treeRes = await fetch(treeUrl, {
    headers: githubHeaders({ Accept: 'application/vnd.github+json' }),
    signal: AbortSignal.timeout(FETCH_TIMEOUT_MS),
  });
  if (!treeRes.ok) {
    const err = new Error(`GitHub API returned HTTP ${treeRes.status}`);
    err.httpStatus = treeRes.status;
    throw err;
  }
  const treePayload = await treeRes.json();
  return Array.isArray(treePayload?.tree) ? treePayload.tree : [];
}

async function fetchCatalogFromGitHub(source) {
  const ref = source.ref || 'main';
  const tree = await fetchGitHubTree(source.repo, ref);
  const discovered = parseGitHubTree(tree, source.subdir);

  return Promise.all(
    discovered.map(async (entry) => {
      const relPath = source.subdir
        ? `${source.subdir}/${entry.slug}/plugin.json`
        : `${entry.slug}/plugin.json`;
      const manifestUrl = `https://raw.githubusercontent.com/${source.repo}/${encodeURIComponent(ref)}/${relPath}`;
      let manifest = {};
      try {
        const res = await fetch(manifestUrl, {
          headers: githubHeaders(),
          signal: AbortSignal.timeout(FETCH_TIMEOUT_MS),
        });
        if (res.ok) manifest = await res.json();
      } catch {
        // Keep structural metadata even if a single manifest fetch fails.
      }
      return buildPluginRecord(
        {
          slug: entry.slug,
          name: typeof manifest.name === 'string' && manifest.name.trim() ? manifest.name.trim() : entry.slug,
          displayName:
            typeof manifest.displayName === 'string' && manifest.displayName.trim()
              ? manifest.displayName.trim()
              : undefined,
          description: typeof manifest.description === 'string' ? manifest.description.trim() : '',
          version: typeof manifest.version === 'string' ? manifest.version.trim() : '',
          skills: Array.from(entry.skills),
          agents: Array.from(entry.agents),
          hasRules: entry.hasRules,
          hasMcp: entry.hasMcp,
          hasHooks: entry.hasHooks,
          suggestedPrompts: manifest.suggestedPrompts,
        },
        source
      );
    })
  );
}

function discoverPluginsInDirectory(scanDir, source) {
  if (!existsSync(scanDir)) return [];
  const results = [];
  for (const slug of listSubdirsSafe(scanDir)) {
    if (slug === SELF_PLUGIN_ID) continue;
    const dir = join(scanDir, slug);
    const manifest = readJsonSafe(join(dir, 'plugin.json'));
    if (!manifest) continue;
    const skills = listSubdirsSafe(join(dir, 'skills')).filter((s) =>
      existsSync(join(dir, 'skills', s, 'SKILL.md'))
    );
    const agentsDir = join(dir, 'agents');
    const agentSet = new Set();
    if (existsSync(agentsDir)) {
      try {
        for (const entry of readdirSync(agentsDir, { withFileTypes: true })) {
          if (entry.isFile() && entry.name.endsWith('.md')) agentSet.add(entry.name.slice(0, -3));
          else if (entry.isDirectory() && existsSync(join(agentsDir, entry.name, 'agent.md'))) agentSet.add(entry.name);
        }
      } catch {
        // Ignore unreadable agents folder.
      }
    }
    results.push(
      buildPluginRecord(
        {
          slug,
          name: typeof manifest.name === 'string' && manifest.name.trim() ? manifest.name.trim() : slug,
          displayName:
            typeof manifest.displayName === 'string' && manifest.displayName.trim()
              ? manifest.displayName.trim()
              : undefined,
          description: typeof manifest.description === 'string' ? manifest.description.trim() : '',
          version: typeof manifest.version === 'string' ? manifest.version.trim() : '',
          skills,
          agents: Array.from(agentSet).sort(),
          hasRules: existsSync(join(dir, 'rules', 'AGENTS.md')) || existsSync(join(dir, 'rules', 'GEMINI.md')),
          hasMcp: existsSync(join(dir, 'mcp_config.json')),
          hasHooks: existsSync(join(dir, 'hooks.json')),
          suggestedPrompts: manifest.suggestedPrompts,
        },
        source,
        { localPluginPath: dir }
      )
    );
  }
  return results;
}

function resolveLocalScanDir(rootDir, subdir) {
  if (subdir) return join(rootDir, subdir);
  const hasDirect = listSubdirsSafe(rootDir).some(
    (d) => d !== SELF_PLUGIN_ID && existsSync(join(rootDir, d, 'plugin.json'))
  );
  if (hasDirect) return rootDir;
  const nested = join(rootDir, PLUGINS_SUBDIR);
  return existsSync(nested) ? nested : rootDir;
}

function formatGitError(res) {
  if (res.notFound) return 'git CLI is not installed or not on PATH.';
  const msg = res.stderr || 'git command failed';
  if (/authentication|permission denied|could not read username|access rights/i.test(msg)) {
    return 'Git authentication failed — configure SSH keys or a git credential helper.';
  }
  return msg.split('\n').filter(Boolean).slice(-2).join(' ');
}

function runGit(args, timeoutMs = GIT_TIMEOUT_MS) {
  return execFileSafe('git', args, {
    timeoutMs,
    env: { ...process.env, GIT_TERMINAL_PROMPT: '0' },
  });
}

async function syncGitMirror(source, { refresh = false } = {}) {
  mkdirSync(GIT_MIRRORS_DIR, { recursive: true });
  const mirrorDir = resolveSafeChildDir(GIT_MIRRORS_DIR, source.id, { allowSelfId: true });
  const gitUrl = source.type === 'github' ? `https://github.com/${source.repo}.git` : source.url;
  const stampFile = join(DATA_DIR, `mirror-${source.id}.json`);
  const stamp = readJsonSafe(stampFile);
  const hasMirror = existsSync(join(mirrorDir, '.git'));
  const sameConfig = stamp && stamp.gitUrl === gitUrl && (stamp.ref || '') === (source.ref || '');

  if (hasMirror && sameConfig && !refresh && Date.now() - Number(stamp.fetchedAtMs || 0) < CACHE_TTL_MS) {
    return { mirrorDir, fetchedAt: stamp.fetchedAt, fromCache: true };
  }

  if (hasMirror && sameConfig) {
    const fetchArgs = source.ref
      ? ['-C', mirrorDir, 'fetch', '--depth', '1', 'origin', '--', source.ref]
      : ['-C', mirrorDir, 'fetch', '--depth', '1', 'origin'];
    const fetched = await runGit(fetchArgs);
    if (fetched.ok) {
      const reset = await runGit(['-C', mirrorDir, 'reset', '--hard', 'FETCH_HEAD']);
      if (reset.ok) {
        const now = new Date();
        writeJsonAtomic(stampFile, { gitUrl, ref: source.ref || '', fetchedAt: now.toISOString(), fetchedAtMs: now.getTime() });
        return { mirrorDir, fetchedAt: now.toISOString(), fromCache: false };
      }
    }
    if (!refresh && hasMirror) {
      return {
        mirrorDir,
        fetchedAt: stamp?.fetchedAt || null,
        fromCache: true,
        warning: `Git refresh failed (${fetched.stderr.split('\n')[0] || 'network/auth error'}); using cached mirror.`,
      };
    }
    throw new Error(formatGitError(fetched));
  }

  rmSync(mirrorDir, { recursive: true, force: true });
  const cloneArgs = ['clone', '--depth', '1', '--single-branch'];
  if (source.ref) cloneArgs.push('--branch', source.ref);
  cloneArgs.push('--', gitUrl, mirrorDir);
  const cloned = await runGit(cloneArgs);
  if (!cloned.ok) {
    rmSync(mirrorDir, { recursive: true, force: true });
    throw new Error(formatGitError(cloned));
  }

  const now = new Date();
  writeJsonAtomic(stampFile, { gitUrl, ref: source.ref || '', fetchedAt: now.toISOString(), fetchedAtMs: now.getTime() });
  return { mirrorDir, fetchedAt: now.toISOString(), fromCache: false };
}

function makeSourceResult(baseSummary, { status, origin, plugins = [], fetchedAt = null, warning = null }) {
  return {
    sourceSummary: { ...baseSummary, status, pluginCount: plugins.length, fetchedAt, warning },
    sourceOrigin: origin,
    fetchedAt,
    warning,
    plugins,
  };
}

async function loadSourceCatalog(source, { refresh = false } = {}) {
  const refKey = slugifySourceId(source.ref || 'default');
  const cacheFile = join(DATA_DIR, `cache-${source.id}-${refKey}.json`);
  const baseSummary = {
    id: source.id,
    label: source.label,
    type: source.type,
    location: sourceLocationString(source),
    ref: source.ref || '',
    subdir: source.subdir || '',
    builtin: Boolean(source.builtin),
    managed: Boolean(source.managed),
  };

  if (source.type === 'local') {
    if (!existsSync(source.path)) {
      return makeSourceResult(baseSummary, {
        status: 'error',
        origin: 'local',
        warning: `Local source "${source.label}" not found at ${source.path}.`,
      });
    }
    const plugins = discoverPluginsInDirectory(resolveLocalScanDir(source.path, source.subdir), source);
    return makeSourceResult(baseSummary, { status: 'ok', origin: 'local', plugins, fetchedAt: new Date().toISOString() });
  }

  if (source.type === 'git') {
    try {
      const synced = await syncGitMirror(source, { refresh });
      const scanDir = source.subdir ? join(synced.mirrorDir, source.subdir) : synced.mirrorDir;
      const plugins = discoverPluginsInDirectory(scanDir, source);
      return makeSourceResult(baseSummary, {
        status: synced.warning ? 'warn' : 'ok',
        origin: synced.fromCache ? 'cache' : 'git',
        plugins,
        fetchedAt: synced.fetchedAt,
        warning: synced.warning || null,
      });
    } catch (err) {
      return makeSourceResult(baseSummary, {
        status: 'error',
        origin: 'git-error',
        warning: `${source.label}: ${err instanceof Error ? err.message : String(err)}`,
      });
    }
  }

  // GitHub source (public or private)
  const cached = readJsonSafe(cacheFile);
  const cacheMatches =
    cached &&
    cached.repo === source.repo &&
    cached.ref === source.ref &&
    cached.subdir === source.subdir &&
    Array.isArray(cached.plugins) &&
    cached.plugins.every((p) => Array.isArray(p.suggestedPrompts) && p.sourceId === source.id);

  if (!refresh && cacheMatches && Date.now() - Number(cached.fetchedAtMs || 0) < CACHE_TTL_MS) {
    return makeSourceResult(baseSummary, { status: 'ok', origin: 'cache', plugins: cached.plugins, fetchedAt: cached.fetchedAt });
  }

  try {
    const plugins = await fetchCatalogFromGitHub(source);
    const now = new Date();
    try {
      writeJsonAtomic(cacheFile, {
        repo: source.repo,
        ref: source.ref,
        subdir: source.subdir,
        fetchedAt: now.toISOString(),
        fetchedAtMs: now.getTime(),
        plugins,
      });
    } catch {
      // Non-fatal if cache cannot be written.
    }
    return makeSourceResult(baseSummary, { status: 'ok', origin: 'github', plugins, fetchedAt: now.toISOString() });
  } catch (err) {
    const reason = err instanceof Error ? err.message : String(err);
    const httpStatus = err && typeof err === 'object' ? err.httpStatus : 0;

    if (!source.builtin && (httpStatus === 401 || httpStatus === 403 || httpStatus === 404)) {
      try {
        const synced = await syncGitMirror(source, { refresh });
        const scanDir = source.subdir ? join(synced.mirrorDir, source.subdir) : synced.mirrorDir;
        const plugins = discoverPluginsInDirectory(scanDir, source);
        return makeSourceResult(baseSummary, { status: 'ok', origin: 'git', plugins, fetchedAt: synced.fetchedAt });
      } catch (gitErr) {
        return makeSourceResult(baseSummary, {
          status: 'error',
          origin: 'github-error',
          warning: `${source.label}: GitHub API (${reason}) and private git fallback failed (${gitErr instanceof Error ? gitErr.message : String(gitErr)}).`,
        });
      }
    }

    console.error(`[horizon-plugins] GitHub catalog fetch failed for ${source.repo}: ${reason}`);
    if (cacheMatches) {
      return makeSourceResult(baseSummary, {
        status: 'warn',
        origin: 'cache-stale',
        plugins: cached.plugins,
        fetchedAt: cached.fetchedAt,
        warning: `${source.label}: GitHub unreachable (${reason}); showing cached catalog.`,
      });
    }

    if (source.builtin) {
      const parentDir = resolve(PLUGIN_ROOT, '..');
      const localCatalogDir =
        basename(parentDir) === PLUGINS_SUBDIR
          ? parentDir
          : existsSync(join(parentDir, PLUGINS_SUBDIR))
            ? join(parentDir, PLUGINS_SUBDIR)
            : null;
      const localPlugins = localCatalogDir ? discoverPluginsInDirectory(localCatalogDir, source) : [];
      if (localPlugins.length > 0) {
        return makeSourceResult(baseSummary, {
          status: 'warn',
          origin: 'local',
          plugins: localPlugins,
          warning: `GitHub unreachable (${reason}); showing sibling local checkout.`,
        });
      }
      return makeSourceResult(baseSummary, {
        status: 'warn',
        origin: 'offline-seed',
        plugins: FALLBACK_SEED.map((p) => buildPluginRecord(p, source)),
        warning: `GitHub unreachable (${reason}); showing built-in Horizon plugin list.`,
      });
    }

    return makeSourceResult(baseSummary, {
      status: 'error',
      origin: 'github-error',
      warning: `${source.label}: ${reason}`,
    });
  }
}

async function loadAllCatalogs({ refresh = false, refreshSourceId = null } = {}) {
  const channelState = await resolveOfficialChannelState({ refresh });
  const sources = getAllSources(channelState.officialSource);
  const perSource = await Promise.all(
    sources.map((src) =>
      loadSourceCatalog(src, {
        refresh: Boolean(refresh) || (refreshSourceId !== null && src.id === refreshSourceId),
      })
    )
  );
  const official = perSource[0];
  const warnings = [channelState.warning, ...perSource.map((r) => r.warning)].filter(Boolean);
  return {
    repo: channelState.officialSource.repo,
    ref: channelState.activeRef,
    channel: channelState.channel,
    mainRef: channelState.mainRef,
    latestReleaseRef: channelState.latestReleaseRef,
    activeRef: channelState.activeRef,
    source: official?.sourceOrigin || 'github',
    fetchedAt: official?.fetchedAt || null,
    warning: warnings.join(' ') || null,
    sources: perSource.map((r) => r.sourceSummary),
    sourceDefs: sources,
    plugins: perSource.flatMap((r) => r.plugins),
  };
}

// ---------------------------------------------------------------------------
// Workspace-Aware Recommendations
// ---------------------------------------------------------------------------

export function detectWorkspaceRecommendations(workspaceUris = []) {
  const reasons = new Map();
  const add = (slug, reason) => {
    if (!reasons.has(slug)) reasons.set(slug, reason);
  };

  for (const raw of Array.isArray(workspaceUris) ? workspaceUris : []) {
    const dirPath = uriToLocalPath(raw);
    if (!dirPath || !existsSync(dirPath)) continue;

    let topEntries = [];
    try {
      topEntries = readdirSync(dirPath);
    } catch {
      continue;
    }
    const entrySet = new Set(topEntries);

    const hasAndroid =
      entrySet.has('Android.bp') ||
      entrySet.has('Android.mk') ||
      existsSync(join(dirPath, 'build', 'soong')) ||
      existsSync(join(dirPath, 'build', 'envsetup.sh')) ||
      existsSync(join(dirPath, 'packages', 'services', 'Car'));
    if (hasAndroid) {
      add('aaos-platform', 'Android/AAOS workspace markers detected');
      add('perfetto-profiler', 'Recommended for AAOS trace profiling');
    }

    if (topEntries.some((f) => f.endsWith('.pftrace') || f.endsWith('.perfetto-trace'))) {
      add('perfetto-profiler', 'Perfetto trace file detected in workspace');
    }

    let isOpenBsw =
      existsSync(join(dirPath, 'libs', 'bsw')) ||
      (entrySet.has('CMakeLists.txt') && existsSync(join(dirPath, 'platforms', 'posix')));
    if (!isOpenBsw && entrySet.has('CMakeLists.txt')) {
      try {
        if (/openbsw|bsw_/i.test(readFileSync(join(dirPath, 'CMakeLists.txt'), 'utf-8').slice(0, 4096))) {
          isOpenBsw = true;
        }
      } catch {
        // Ignore unreadable CMakeLists.txt
      }
    }
    if (isOpenBsw) add('openbsw-platform', 'OpenBSW CMake workspace detected');

    const hasRust = entrySet.has('Cargo.toml');
    const hasCpp = entrySet.has('CMakeLists.txt') || topEntries.some((f) => /\.(?:cpp|cc|cxx|hpp|h)$/i.test(f));
    if (hasRust && hasCpp) add('automotive-software', 'Cargo.toml + C++ workspace detected');
    else if (hasRust) add('automotive-software', 'Cargo.toml Rust workspace detected');

    if (
      (existsSync(join(dirPath, 'gitops', 'modules')) && entrySet.has('terraform')) ||
      entrySet.has('.horizon') ||
      entrySet.has('horizon.yaml')
    ) {
      add('horizon-sdv', 'Horizon SDV workspace detected');
    }
  }

  return Object.fromEntries(reasons);
}

// ---------------------------------------------------------------------------
// Antigravity Installed Plugin Inspection
// ---------------------------------------------------------------------------

function postLoopbackJson(lsAddr, pathName, csrf, bodyObj, timeoutMs) {
  return new Promise((resolvePromise, rejectPromise) => {
    const parsed = new URL(lsAddr.includes('://') ? lsAddr : `http://${lsAddr}`);
    const payload = Buffer.from(JSON.stringify(bodyObj), 'utf-8');

    const req = httpRequest(
      {
        hostname: parsed.hostname,
        port: parsed.port ? Number(parsed.port) : 80,
        path: pathName,
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'Content-Length': String(payload.length),
          'x-codeium-csrf-token': csrf,
        },
        timeout: timeoutMs,
      },
      (res) => {
        const chunks = [];
        res.on('data', (chunk) => chunks.push(chunk));
        res.on('end', () => {
          const text = Buffer.concat(chunks).toString('utf-8');
          if ((res.statusCode || 500) < 200 || (res.statusCode || 500) >= 300) {
            rejectPromise(new Error(`HTTP ${res.statusCode}: ${text.slice(0, 160)}`));
            return;
          }
          try {
            resolvePromise(text ? JSON.parse(text) : {});
          } catch (err) {
            rejectPromise(err);
          }
        });
      }
    );
    req.on('timeout', () => req.destroy(new Error(`Timed out after ${timeoutMs}ms`)));
    req.on('error', rejectPromise);
    req.end(payload);
  });
}

function scanInstalledPluginsDir(pluginsRoot = PLUGINS_INSTALL_ROOT) {
  const index = new Map();
  if (!existsSync(pluginsRoot)) return index;
  for (const dir of listSubdirsSafe(pluginsRoot)) {
    const pluginDir = join(pluginsRoot, dir);
    const manifest = readJsonSafe(join(pluginDir, 'plugin.json'));
    if (!manifest) continue;
    const name = typeof manifest.name === 'string' && manifest.name.trim() ? manifest.name.trim() : dir;
    const info = {
      name,
      dir,
      disabled: Boolean(manifest.disabled),
      isGlobal: true,
      suggestedPrompts: normalizePrompts(manifest.suggestedPrompts),
    };
    index.set(name.toLowerCase(), info);
    index.set(dir.toLowerCase(), info);
  }
  return index;
}

async function fetchInstalledPlugins(workspaceUris = []) {
  if (HAS_CUSTOM_INSTALL_DIR) {
    return { available: true, source: 'plugins-dir', error: null, index: scanInstalledPluginsDir(PLUGINS_INSTALL_ROOT) };
  }

  const lsAddr = (process.env.ANTIGRAVITY_LS_ADDRESS || '').trim();
  const csrf = (process.env.ANTIGRAVITY_CSRF_TOKEN || '').trim();
  let lsError = null;

  if (lsAddr && csrf) {
    try {
      const fastWorkspaceUris = Array.isArray(workspaceUris)
        ? workspaceUris.filter((u) => typeof u === 'string' && !u.includes('/google/src/'))
        : [];
      const payload = await postLoopbackJson(
        lsAddr,
        '/exa.language_server_pb.LanguageServerService/GetAllPlugins',
        csrf,
        fastWorkspaceUris.length > 0 ? { workspaceUris: fastWorkspaceUris } : {},
        LS_TIMEOUT_MS
      );
      const index = new Map();
      for (const p of Array.isArray(payload?.plugins) ? payload.plugins : []) {
        const pathStr = typeof p.path === 'string' ? p.path.replace(/[\\/]+$/, '') : '';
        const dir = pathStr ? pathStr.split(/[\\/]/).pop() : '';
        const installedManifest =
          pathStr && !pathStr.includes('/google/src/')
            ? readJsonSafe(join(pathStr, 'plugin.json'))
            : null;
        const info = {
          name: typeof p.name === 'string' ? p.name : dir,
          dir: dir || p.name || '',
          disabled: Boolean(p.disabled),
          isGlobal: Boolean(p.isGlobal),
          suggestedPrompts: normalizePrompts(installedManifest?.suggestedPrompts),
        };
        if (info.name) index.set(info.name.toLowerCase(), info);
        if (info.dir) index.set(info.dir.toLowerCase(), info);
      }
      return { available: true, source: 'ls', error: null, index };
    } catch (err) {
      lsError = err instanceof Error ? err.message : String(err);
      console.error(`[horizon-plugins] GetAllPlugins RPC failed: ${lsError}`);
    }
  }

  const localIndex = scanInstalledPluginsDir(PLUGINS_INSTALL_ROOT);
  if (localIndex.size > 0 || existsSync(PLUGINS_INSTALL_ROOT)) {
    return { available: true, source: 'plugins-dir', error: null, index: localIndex };
  }

  return {
    available: false,
    source: 'unavailable',
    error: lsError ? `Could not check installed plugins (${lsError}).` : null,
    index: new Map(),
  };
}

export function mergeInstalledStatus(catalogPlugins, installedInfo, recommendations = {}, installedMeta = {}) {
  const index = installedInfo?.index instanceof Map ? installedInfo.index : new Map();
  return catalogPlugins.map((plugin) => {
    const match =
      index.get(String(plugin.name || '').toLowerCase()) ||
      index.get(String(plugin.slug || '').toLowerCase()) ||
      null;
    const installState = !match ? 'not_installed' : match.disabled ? 'disabled' : 'enabled';
    const uninstallTarget = match?.dir || plugin.name || plugin.slug;
    const recommendReason = recommendations[plugin.slug] || null;
    const meta = installedMeta[plugin.slug] || null;
    const installedRef = match && meta && typeof meta.ref === 'string' && meta.ref ? meta.ref : null;
    const channelMismatch = Boolean(
      match && installedRef && plugin.sourceRef && installedRef !== plugin.sourceRef
    );
    const suggestedPrompts =
      match && Array.isArray(match.suggestedPrompts) && match.suggestedPrompts.length > 0
        ? match.suggestedPrompts
        : Array.isArray(plugin.suggestedPrompts)
          ? plugin.suggestedPrompts
          : [];
    return {
      ...plugin,
      suggestedPrompts,
      installState,
      installedDir: match?.dir || null,
      installedRef,
      channelMismatch,
      uninstallCommand: `agy plugin uninstall ${uninstallTarget}`,
      recommended: Boolean(recommendReason),
      recommendReason,
    };
  });
}

// ---------------------------------------------------------------------------
// Environment Readiness Checks & Direct CLI Tool Installers (Horizon + gcloud)
// ---------------------------------------------------------------------------

function mapPlatformToGoTarget() {
  const osMap = { linux: 'linux', darwin: 'darwin', win32: 'windows' };
  const archMap = { x64: 'amd64', arm64: 'arm64' };
  const goos = osMap[process.platform];
  const goarch = archMap[process.arch];
  if (!goos || !goarch) return null;
  return { goos, goarch, filename: goos === 'windows' ? 'horizon.exe' : 'horizon' };
}

function findLocalHorizonCliSource(workspaceUris = []) {
  const candidates = [
    ...((Array.isArray(workspaceUris) ? workspaceUris : [])
      .map(uriToLocalPath)
      .filter(Boolean)
      .map((dir) => join(dir, 'tools', 'horizon'))),
    resolve(PLUGIN_ROOT, '..', 'tools', 'horizon'),
    resolve(PLUGIN_ROOT, '../..', 'tools', 'horizon'),
  ];
  for (const dir of candidates) {
    if (existsSync(join(dir, 'go.mod')) && existsSync(join(dir, 'main.go'))) {
      return dir;
    }
  }
  return null;
}

async function installHorizonFromPortalIfConfigured(destFile, tmpFile) {
  const domain = (process.env.HORIZON_DOMAIN || '').trim();
  const token = (process.env.HORIZON_ACCESS_TOKEN || '').trim();
  const target = mapPlatformToGoTarget();
  if (!domain || !token || !target) return null;

  const baseUrl = `https://${domain.replace(/^https?:\/\//i, '').replace(/\/+$/, '')}`;
  const headers = { Authorization: `Bearer ${token}`, 'User-Agent': USER_AGENT };
  const manRes = await fetch(`${baseUrl}/api/cli/v1/manifest`, {
    headers,
    signal: AbortSignal.timeout(FETCH_TIMEOUT_MS),
  });
  if (!manRes.ok) return null;
  const manifest = await manRes.json();
  const artifact = Array.isArray(manifest?.artifacts)
    ? manifest.artifacts.find((a) => a.os === target.goos && a.arch === target.goarch)
    : null;
  if (!artifact || typeof artifact.downloadPath !== 'string') return null;

  const binRes = await fetch(`${baseUrl}${artifact.downloadPath}`, {
    headers,
    signal: AbortSignal.timeout(AGY_TIMEOUT_MS),
  });
  if (!binRes.ok) return null;
  const buf = Buffer.from(await binRes.arrayBuffer());
  if (typeof artifact.sha256 === 'string' && artifact.sha256.trim()) {
    const actual = createHash('sha256').update(buf).digest('hex');
    if (actual.toLowerCase() !== artifact.sha256.trim().toLowerCase()) {
      throw new Error('SHA-256 checksum mismatch downloading Horizon CLI from Developer Portal.');
    }
  }
  writeFileSync(tmpFile, buf);
  if (process.platform !== 'win32') chmodSync(tmpFile, 0o755);
  if (process.platform === 'darwin') {
    await execFileSafe('xattr', ['-d', 'com.apple.quarantine', tmpFile], { timeoutMs: 3000 });
  }
  renameSync(tmpFile, destFile);
  return { method: 'portal-binary', source: `${baseUrl}${artifact.downloadPath}` };
}

async function installHorizonCli(workspaceUris = []) {
  mkdirSync(USER_BIN_DIR, { recursive: true });
  const binName = process.platform === 'win32' ? 'horizon.exe' : 'horizon';
  const destFile = join(USER_BIN_DIR, binName);
  const stamp = `${Date.now()}-${Math.random().toString(16).slice(2, 8)}`;
  const tmpBin = join(USER_BIN_DIR, `.${binName}.tmp.${stamp}`);
  const tempCloneDir = join(DATA_DIR, `tmp-horizon-src-${stamp}`);

  try {
    // 1. Official Developer Portal binary if domain + token are already in env
    const portalResult = await installHorizonFromPortalIfConfigured(destFile, tmpBin);
    if (portalResult) {
      const ver = await execFileSafe(destFile, ['version', '--no-banner'], { timeoutMs: ENV_CHECK_TIMEOUT_MS });
      return {
        tool: 'horizon',
        installedPath: destFile,
        method: portalResult.method,
        version: ver.stdout.split('\n')[0] || 'installed',
        inPath: isPathInside(destFile, USER_BIN_DIR) && (process.env.PATH || '').split(delimiter).includes(USER_BIN_DIR),
      };
    }

    // 2. Canonical upstream Go build from tools/horizon (local checkout or sparse GitHub clone)
    const goBin = resolveBinaryPath('go', ['/usr/local/go/bin', '/usr/lib/google-golang/bin', '/opt/homebrew/bin']);
    if (!goBin.found) {
      throw new Error(
        'Go toolchain not found on PATH. Download the prebuilt Horizon CLI binary from your Horizon Developer Portal (Tools -> Horizon CLI) or install Go 1.27+ from https://go.dev/dl/.'
      );
    }

    let srcDir = findLocalHorizonCliSource(workspaceUris);
    const channelState = await resolveOfficialChannelState({ refresh: false });
    const targetRef = channelState.activeRef || DEFAULT_REF;
    let sourceLabel = srcDir || `https://github.com/${DEFAULT_REPO}.git (${targetRef}: tools/horizon)`;
    if (!srcDir) {
      const repoUrl = `https://github.com/${DEFAULT_REPO}.git`;
      const cloneArgs = ['clone', '--depth', '1', '--filter=blob:none', '--sparse', '--branch', targetRef, '--', repoUrl, tempCloneDir];
      let cloned = await runGit(cloneArgs, AGY_TIMEOUT_MS);
      if (cloned.ok) {
        cloned = await runGit(['-C', tempCloneDir, 'sparse-checkout', 'set', 'tools/horizon'], AGY_TIMEOUT_MS);
      } else {
        rmSync(tempCloneDir, { recursive: true, force: true });
        cloned = await runGit(['clone', '--depth', '1', '--single-branch', '--branch', targetRef, '--', repoUrl, tempCloneDir], AGY_TIMEOUT_MS);
      }
      if (!cloned.ok) {
        throw new Error(`Could not fetch official tools/horizon source: ${formatGitError(cloned)}`);
      }
      srcDir = join(tempCloneDir, 'tools', 'horizon');
    }

    const built = await execFileSafe(
      goBin.path,
      ['build', '-trimpath', '-o', tmpBin, '.'],
      {
        cwd: srcDir,
        timeoutMs: TOOL_INSTALL_TIMEOUT_MS,
        env: { ...process.env, GOTOOLCHAIN: process.env.GOTOOLCHAIN || 'auto' },
      }
    );
    if (!built.ok) {
      throw new Error(`go build failed for tools/horizon: ${(built.stderr || built.stdout).split('\n').slice(-4).join(' ')}`);
    }

    if (process.platform !== 'win32') chmodSync(tmpBin, 0o755);
    const verify = await execFileSafe(tmpBin, ['version', '--no-banner'], { timeoutMs: ENV_CHECK_TIMEOUT_MS });
    if (!verify.ok) {
      throw new Error(`Built binary failed verification: ${verify.stderr || 'non-zero exit'}`);
    }
    renameSync(tmpBin, destFile);
    return {
      tool: 'horizon',
      installedPath: destFile,
      method: 'go-build',
      source: sourceLabel,
      version: verify.stdout.split('\n')[0] || 'installed',
      inPath: (process.env.PATH || '').split(delimiter).includes(USER_BIN_DIR),
    };
  } finally {
    rmSync(tmpBin, { force: true });
    rmSync(tempCloneDir, { recursive: true, force: true });
  }
}

async function installGcloudCli() {
  if (process.platform === 'win32') {
    throw new Error('Automated gcloud install is supported on Linux/macOS/WSL. On Windows run: winget install Google.CloudSDK');
  }
  if (!/^https:\/\//i.test(GCLOUD_INSTALLER_URL) && !/^http:\/\/127\.0\.0\.1:\d+\//i.test(GCLOUD_INSTALLER_URL)) {
    throw new Error('Refusing non-HTTPS Google Cloud CLI installer URL.');
  }

  const expectedBin = join(GCLOUD_SDK_DIR, 'bin', 'gcloud');
  if (isExecutableFile(expectedBin)) {
    const upd = await execFileSafe(expectedBin, ['components', 'update', '--quiet'], {
      timeoutMs: TOOL_INSTALL_TIMEOUT_MS,
      env: { ...process.env, CLOUDSDK_CORE_DISABLE_PROMPTS: '1' },
    });
    if (!upd.ok) {
      throw new Error(`gcloud components update failed: ${(upd.stderr || upd.stdout).split('\n').slice(-3).join(' ')}`);
    }
    const ver = await execFileSafe(expectedBin, ['--version'], { timeoutMs: ENV_CHECK_TIMEOUT_MS });
    return {
      tool: 'gcloud',
      installedPath: expectedBin,
      method: 'gcloud-update',
      version: ver.stdout.split('\n')[0] || 'updated',
      inPath: (process.env.PATH || '').split(delimiter).includes(dirname(expectedBin)),
    };
  }

  if (existsSync(GCLOUD_SDK_DIR)) {
    throw new Error(
      `Directory ${shortenHome(GCLOUD_SDK_DIR)} already exists without bin/gcloud. Remove it first before reinstalling.`
    );
  }

  mkdirSync(GCLOUD_INSTALL_PARENT, { recursive: true });
  const stamp = `${Date.now()}-${Math.random().toString(16).slice(2, 8)}`;
  const scriptPath = join(DATA_DIR, `gcloud-install-${stamp}.sh`);

  try {
    const res = await fetch(GCLOUD_INSTALLER_URL, {
      headers: { 'User-Agent': USER_AGENT },
      signal: AbortSignal.timeout(FETCH_TIMEOUT_MS),
    });
    if (!res.ok) {
      throw new Error(`Could not download official Google Cloud CLI installer (HTTP ${res.status}).`);
    }
    const scriptText = await res.text();
    if (!scriptText.trim()) throw new Error('Downloaded Google Cloud CLI installer script was empty.');
    writeFileSync(scriptPath, scriptText, { mode: 0o700 });

    const run = await execFileSafe(
      'bash',
      [scriptPath, '--disable-prompts', `--install-dir=${GCLOUD_INSTALL_PARENT}`],
      {
        timeoutMs: TOOL_INSTALL_TIMEOUT_MS,
        maxBuffer: 10 * 1024 * 1024,
        env: { ...process.env, CLOUDSDK_CORE_DISABLE_PROMPTS: '1' },
      }
    );
    if (!run.ok) {
      throw new Error(`Google Cloud CLI installer failed: ${(run.stderr || run.stdout).split('\n').slice(-4).join(' ')}`);
    }
    if (!isExecutableFile(expectedBin)) {
      throw new Error(`Installer completed, but ${shortenHome(expectedBin)} was not found.`);
    }

    const ver = await execFileSafe(expectedBin, ['--version'], { timeoutMs: ENV_CHECK_TIMEOUT_MS });
    return {
      tool: 'gcloud',
      installedPath: expectedBin,
      method: 'official-sdk-script',
      version: ver.stdout.split('\n')[0] || 'installed',
      inPath: (process.env.PATH || '').split(delimiter).includes(dirname(expectedBin)),
    };
  } finally {
    rmSync(scriptPath, { force: true });
  }
}

async function checkHorizonCli() {
  const bin = resolveBinaryPath('horizon', [USER_BIN_DIR, join(homedir(), 'go', 'bin')]);
  const targetShort = shortenHome(join(USER_BIN_DIR, process.platform === 'win32' ? 'horizon.exe' : 'horizon'));
  const installMeta = {
    id: 'horizon',
    displayName: 'Horizon CLI',
    actionLabel: bin.found ? 'Update' : 'Install',
    sourceLabel: `${DEFAULT_REPO} (tools/horizon) or Horizon Developer Portal`,
    targetPath: targetShort,
    note: 'Builds the official tools/horizon Go binary (or downloads the cluster binary when HORIZON_DOMAIN + token are set) into your user bin directory — no sudo required.',
  };

  if (!bin.found) {
    return {
      status: 'missing',
      summary: 'Not installed',
      detail: 'Install Horizon CLI directly here or download from Horizon Developer Portal (Tools -> Horizon CLI).',
      binaryPath: null,
      inPath: false,
      copyCommand: null,
      copyLabel: null,
      installable: true,
      installMeta,
    };
  }

  const canUpdate = isPathInside(bin.path, USER_BIN_DIR);
  const pathNote = bin.inPath ? '' : ` · Not on shell PATH (${shortenHome(dirname(bin.path))})`;
  const pathExportCmd = !bin.inPath ? `export PATH="${dirname(bin.path)}:$PATH"` : null;

  const whoami = await execFileSafe(bin.path, ['auth', 'whoami', '--no-banner']);
  const domainRes = await execFileSafe(bin.path, ['config', 'get', 'domain', '--merged', '--no-banner']);
  const detectedDomain =
    (domainRes.ok && domainRes.stdout && !domainRes.stdout.includes(' ') ? domainRes.stdout.split('\n')[0].trim() : '') ||
    (process.env.HORIZON_DOMAIN || '').trim();
  const loginCmd = `horizon auth login --device --write-config --domain ${detectedDomain || '<HORIZON_DOMAIN>'}`;

  const output = `${whoami.stdout}\n${whoami.stderr}`;
  const userMatch = output.match(/preferred_username:\s*([^\r\n]+)/);
  const expMatch = output.match(/exp:\s*([^\r\n]+)/);
  const apiOk = /Horizon API catalog:\s*OK/i.test(output);
  const expired = /\bexpired\b/i.test(output);

  if (whoami.ok && apiOk && !expired) {
    const parts = [detectedDomain, userMatch ? userMatch[1].trim() : '', expMatch ? `exp ${expMatch[1].trim()}` : ''].filter(Boolean);
    return {
      status: 'ok',
      summary: detectedDomain || (userMatch ? userMatch[1].trim() : 'Authenticated'),
      detail: `${parts.join(' · ') || 'Authenticated'}${pathNote}`,
      binaryPath: bin.path,
      inPath: bin.inPath,
      copyCommand: pathExportCmd,
      copyLabel: pathExportCmd ? 'Copy PATH cmd' : null,
      installable: canUpdate,
      installMeta: canUpdate ? installMeta : null,
    };
  }

  const detail =
    (expired
      ? 'Token expired — re-authenticate in terminal.'
      : /no token/i.test(output)
        ? 'Not signed in — run login command in terminal.'
        : detectedDomain
          ? `Session needs login (${detectedDomain}).`
          : 'Not authenticated or domain unset.') + pathNote;

  return {
    status: 'warn',
    summary: expired ? 'Token expired' : 'Login needed',
    detail,
    binaryPath: bin.path,
    inPath: bin.inPath,
    copyCommand: loginCmd,
    copyLabel: 'Copy login cmd',
    installable: canUpdate,
    installMeta: canUpdate ? installMeta : null,
  };
}

async function checkGcloudCli() {
  const sdkBinDir = join(GCLOUD_SDK_DIR, 'bin');
  const bin = resolveBinaryPath('gcloud', [
    sdkBinDir,
    '/usr/lib/google-cloud-sdk/bin',
    '/opt/homebrew/share/google-cloud-sdk/bin',
  ]);
  const installMeta = {
    id: 'gcloud',
    displayName: 'Google Cloud CLI (gcloud)',
    actionLabel: bin.found ? 'Update' : 'Install',
    sourceLabel: GCLOUD_INSTALLER_URL,
    targetPath: shortenHome(GCLOUD_SDK_DIR),
    note: bin.found
      ? 'Runs `gcloud components update --quiet` on your user Google Cloud SDK installation.'
      : 'Runs the official Google Cloud SDK non-interactive installer into your home directory (includes gcloud, gsutil, bq, and SDK libraries — no sudo required).',
  };

  if (!bin.found) {
    return {
      status: 'missing',
      summary: 'Not installed',
      detail: 'Install Google Cloud CLI & SDK libraries directly here or via https://sdk.cloud.google.com.',
      binaryPath: null,
      inPath: false,
      copyCommand: 'curl -sSL https://sdk.cloud.google.com | CLOUDSDK_CORE_DISABLE_PROMPTS=1 bash',
      copyLabel: 'Copy install cmd',
      installable: process.platform !== 'win32',
      installMeta: process.platform !== 'win32' ? installMeta : null,
    };
  }

  const canUpdate = isPathInside(bin.path, GCLOUD_SDK_DIR);
  const pathNote = bin.inPath ? '' : ` · Not on shell PATH (${shortenHome(dirname(bin.path))})`;
  const pathExportCmd = !bin.inPath ? `export PATH="${dirname(bin.path)}:$PATH"` : null;

  const res = await execFileSafe(bin.path, ['config', 'get-value', 'project']);
  const project = res.stdout
    .split('\n')
    .map((l) => l.trim())
    .find((l) => l && !l.startsWith('(') && !l.toLowerCase().includes('unset'));

  if (res.ok && project) {
    return {
      status: 'ok',
      summary: project,
      detail: `Active GCP project: ${project}${pathNote}`,
      binaryPath: bin.path,
      inPath: bin.inPath,
      copyCommand: pathExportCmd,
      copyLabel: pathExportCmd ? 'Copy PATH cmd' : null,
      installable: canUpdate,
      installMeta: canUpdate ? installMeta : null,
    };
  }

  return {
    status: 'warn',
    summary: 'No project set',
    detail: `Set a default Google Cloud project in terminal.${pathNote}`,
    binaryPath: bin.path,
    inPath: bin.inPath,
    copyCommand: 'gcloud config set project <PROJECT_ID>',
    copyLabel: 'Copy set-project cmd',
    installable: canUpdate,
    installMeta: canUpdate ? installMeta : null,
  };
}

const CLI_INSTALLERS = {
  horizon: installHorizonCli,
  gcloud: installGcloudCli,
};

async function checkEnvironmentReadiness() {
  const [horizon, gcloud] = await Promise.all([checkHorizonCli(), checkGcloudCli()]);
  return { checkedAt: new Date().toISOString(), horizon, gcloud };
}

async function installCliTool(toolId, workspaceUris = []) {
  const cleanId = String(toolId || '').trim().toLowerCase();
  const installer = CLI_INSTALLERS[cleanId];
  if (!installer) {
    throw new Error(`Unsupported CLI tool "${toolId}". Allowed: horizon, gcloud.`);
  }
  const result = await installer(workspaceUris);
  const env = await checkEnvironmentReadiness();
  return { ...env, installResult: result };
}

// ---------------------------------------------------------------------------
// Direct Plugin Install & Uninstall (Deduplicated Atomic Staging Pipeline)
// ---------------------------------------------------------------------------

async function runWithConcurrency(items, limit, worker) {
  const results = new Array(items.length);
  let nextIdx = 0;
  async function runner() {
    while (nextIdx < items.length) {
      const idx = nextIdx++;
      results[idx] = await worker(items[idx], idx);
    }
  }
  await Promise.all(Array.from({ length: Math.min(limit, items.length) }, () => runner()));
  return results;
}

function copyDirNoSymlinks(srcDir, destDir, depth = 0) {
  if (depth > MAX_COPY_DEPTH) throw new Error('Plugin directory exceeds maximum nesting depth.');
  let count = 0;
  mkdirSync(destDir, { recursive: true });
  for (const entry of readdirSync(srcDir)) {
    if (entry === '.git') continue;
    const srcPath = join(srcDir, entry);
    const dstPath = join(destDir, entry);
    const st = lstatSync(srcPath);
    if (st.isSymbolicLink()) throw new Error(`Refusing symlink inside plugin package: "${entry}"`);
    if (st.isDirectory()) count += copyDirNoSymlinks(srcPath, dstPath, depth + 1);
    else if (st.isFile()) {
      copyFileSync(srcPath, dstPath);
      if ((st.mode & 0o111) !== 0) chmodSync(dstPath, 0o755);
      count += 1;
    }
  }
  return count;
}

async function withStagedPluginSwap(slug, pluginsRoot, populateFn) {
  const destDir = resolveSafeChildDir(pluginsRoot, slug);
  mkdirSync(pluginsRoot, { recursive: true });
  const stamp = `${Date.now()}-${Math.random().toString(16).slice(2, 8)}`;
  const stagingDir = join(pluginsRoot, `.staging-${slug}-${stamp}`);
  const backupDir = join(pluginsRoot, `.backup-${slug}-${stamp}`);
  mkdirSync(stagingDir, { recursive: true });

  try {
    const filesCount = await populateFn(stagingDir);
    const manifestPath = join(stagingDir, 'plugin.json');
    if (!existsSync(manifestPath) || !readJsonSafe(manifestPath)) {
      throw new Error(`Plugin "${slug}" is missing a valid plugin.json`);
    }

    const hadExisting = existsSync(destDir);
    if (hadExisting) {
      if (lstatSync(destDir).isSymbolicLink()) {
        throw new Error(`Refusing to overwrite symlinked plugin directory "${destDir}"`);
      }
      renameSync(destDir, backupDir);
    }

    try {
      renameSync(stagingDir, destDir);
    } catch (swapErr) {
      if (hadExisting && existsSync(backupDir) && !existsSync(destDir)) {
        renameSync(backupDir, destDir);
      }
      throw swapErr;
    }
    if (existsSync(backupDir)) rmSync(backupDir, { recursive: true, force: true });
    return { targetDir: destDir, filesCount };
  } catch (err) {
    rmSync(stagingDir, { recursive: true, force: true });
    throw err;
  }
}

async function installPluginFromGitHubTree(plugin, source, treeItems, pluginsRoot) {
  const ref = source.ref || 'main';
  const prefix = source.subdir ? `${source.subdir}/${plugin.slug}/` : `${plugin.slug}/`;
  const files = treeItems.filter(
    (item) => item && item.type === 'blob' && typeof item.path === 'string' && item.path.startsWith(prefix)
  );
  if (files.length === 0) throw new Error(`No files found on GitHub under ${prefix}`);

  const swapped = await withStagedPluginSwap(plugin.slug, pluginsRoot, async (stagingDir) => {
    await runWithConcurrency(files, DOWNLOAD_CONCURRENCY, async (item) => {
      const relPath = item.path.slice(prefix.length);
      if (!validateRelativeTreePath(relPath)) throw new Error(`Unsafe relative path in repository tree: "${relPath}"`);
      const targetFile = resolve(stagingDir, relPath);
      if (!targetFile.startsWith(resolve(stagingDir) + sep)) throw new Error(`Path escape blocked for "${relPath}"`);
      const encodedPath = item.path.split('/').map(encodeURIComponent).join('/');
      const rawUrl = `https://raw.githubusercontent.com/${source.repo}/${encodeURIComponent(ref)}/${encodedPath}`;
      const res = await fetch(rawUrl, { headers: githubHeaders(), signal: AbortSignal.timeout(FETCH_TIMEOUT_MS) });
      if (!res.ok) throw new Error(`Failed downloading ${relPath} (HTTP ${res.status})`);
      mkdirSync(dirname(targetFile), { recursive: true });
      writeFileSync(targetFile, Buffer.from(await res.arrayBuffer()));
      if (item.mode === '100755') chmodSync(targetFile, 0o755);
    });
    return files.length;
  });

  return { slug: plugin.slug, sourceId: source.id, method: 'github-direct', ...swapped };
}

async function installPluginFromLocalDir(plugin, source, srcPluginDir, pluginsRoot, method) {
  if (!existsSync(srcPluginDir) || !statSync(srcPluginDir).isDirectory()) {
    throw new Error(`Plugin source directory not found for "${plugin.slug}".`);
  }
  const swapped = await withStagedPluginSwap(plugin.slug, pluginsRoot, (stagingDir) =>
    copyDirNoSymlinks(srcPluginDir, stagingDir)
  );
  return { slug: plugin.slug, sourceId: source.id, method, ...swapped };
}

function findCatalogPlugin(catalogPlugins, slug, sourceId = '') {
  const cleanSlug = String(slug || '').trim();
  const cleanSourceId = String(sourceId || '').trim();
  if (!cleanSlug) return null;
  if (cleanSourceId) {
    return catalogPlugins.find((p) => p.sourceId === cleanSourceId && p.slug === cleanSlug) || null;
  }
  return catalogPlugins.find((p) => p.slug === cleanSlug) || null;
}

async function installSelectedPlugins(requestItems, catalogResult, pluginsRoot) {
  const sourceById = new Map(catalogResult.sourceDefs.map((s) => [s.id, s]));
  const targets = [];
  const seen = new Set();

  for (const item of Array.isArray(requestItems) ? requestItems : []) {
    const slug = typeof item === 'string' ? item.trim() : typeof item?.slug === 'string' ? item.slug.trim() : '';
    const sourceId = typeof item === 'object' && typeof item?.sourceId === 'string' ? item.sourceId.trim() : '';
    if (!slug) continue;
    if (slug === SELF_PLUGIN_ID) throw new Error('Cannot reinstall the plugin manager from itself.');
    const plugin = findCatalogPlugin(catalogResult.plugins, slug, sourceId);
    if (!plugin) throw new Error(`Plugin "${slug}" is not in any verified catalog source.`);
    if (seen.has(plugin.pluginKey)) continue;
    seen.add(plugin.pluginKey);
    targets.push(plugin);
  }
  if (targets.length === 0) throw new Error('No valid plugins specified for installation.');

  const githubTreeCache = new Map();
  const results = [];

  for (const plugin of targets) {
    const source = sourceById.get(plugin.sourceId);
    if (!source) throw new Error(`Catalog source "${plugin.sourceId}" is no longer configured.`);

    if (source.type === 'local') {
      const srcDir = resolveSafeChildDir(resolveLocalScanDir(source.path, source.subdir), plugin.slug);
      results.push(await installPluginFromLocalDir(plugin, source, srcDir, pluginsRoot, 'local-copy'));
      recordInstalledMeta(plugin.slug, { sourceId: source.id, ref: source.ref || 'local' });
      continue;
    }

    if (source.type === 'git') {
      const synced = await syncGitMirror(source, { refresh: false });
      const scanDir = source.subdir ? join(synced.mirrorDir, source.subdir) : synced.mirrorDir;
      results.push(await installPluginFromLocalDir(plugin, source, resolveSafeChildDir(scanDir, plugin.slug), pluginsRoot, 'git-mirror'));
      recordInstalledMeta(plugin.slug, { sourceId: source.id, ref: source.ref || 'HEAD' });
      continue;
    }

    if (!HAS_CUSTOM_INSTALL_DIR && plugin.githubUrl) {
      const cli = await execFileSafe('agy', ['plugin', 'install', plugin.githubUrl], { timeoutMs: AGY_TIMEOUT_MS });
      if (cli.ok) {
        results.push({ slug: plugin.slug, sourceId: source.id, method: 'agy-cli', targetDir: pluginsRoot });
        recordInstalledMeta(plugin.slug, { sourceId: source.id, ref: source.ref || 'main' });
        continue;
      }
    }

    try {
      const treeCacheKey = `${source.id}:${source.ref || 'main'}`;
      let tree = githubTreeCache.get(treeCacheKey);
      if (!tree) {
        tree = await fetchGitHubTree(source.repo, source.ref || 'main');
        githubTreeCache.set(treeCacheKey, tree);
      }
      results.push(await installPluginFromGitHubTree(plugin, source, tree, pluginsRoot));
      recordInstalledMeta(plugin.slug, { sourceId: source.id, ref: source.ref || 'main' });
    } catch (apiErr) {
      const httpStatus = apiErr && typeof apiErr === 'object' ? apiErr.httpStatus : 0;
      if (!source.builtin && (httpStatus === 401 || httpStatus === 403 || httpStatus === 404)) {
        const synced = await syncGitMirror(source, { refresh: false });
        const scanDir = source.subdir ? join(synced.mirrorDir, source.subdir) : synced.mirrorDir;
        results.push(await installPluginFromLocalDir(plugin, source, resolveSafeChildDir(scanDir, plugin.slug), pluginsRoot, 'git-mirror'));
        recordInstalledMeta(plugin.slug, { sourceId: source.id, ref: source.ref || 'main' });
      } else {
        throw apiErr;
      }
    }
  }
  return results;
}

async function uninstallPlugin(slug, sourceId, catalogPlugins, installedInfo, pluginsRoot) {
  const plugin = findCatalogPlugin(catalogPlugins, slug, sourceId);
  if (!plugin) throw new Error(`Plugin "${slug}" is not in any verified catalog source.`);
  if (plugin.slug === SELF_PLUGIN_ID) throw new Error('Cannot uninstall the plugin manager from itself.');

  const index = installedInfo?.index instanceof Map ? installedInfo.index : new Map();
  const match =
    index.get(String(plugin.name || '').toLowerCase()) ||
    index.get(String(plugin.slug || '').toLowerCase()) ||
    null;

  const candidateDirName = match?.dir || plugin.slug;
  const targetDir = resolveSafeChildDir(pluginsRoot, candidateDirName);

  if (!HAS_CUSTOM_INSTALL_DIR) {
    const cli = await execFileSafe('agy', ['plugin', 'uninstall', candidateDirName], { timeoutMs: AGY_TIMEOUT_MS });
    if (cli.ok) {
      clearInstalledMeta(plugin.slug);
      return { slug: plugin.slug, method: 'agy-cli', removedDir: candidateDirName };
    }
  }

  if (!existsSync(targetDir)) {
    clearInstalledMeta(plugin.slug);
    return { slug: plugin.slug, method: 'noop', removedDir: candidateDirName };
  }
  const stat = lstatSync(targetDir);
  if (stat.isSymbolicLink() || !stat.isDirectory()) {
    throw new Error(`Refusing to delete non-directory or symlinked plugin "${candidateDirName}".`);
  }
  if (!existsSync(join(targetDir, 'plugin.json'))) {
    throw new Error(`Refusing to delete "${candidateDirName}": plugin.json not found.`);
  }
  rmSync(targetDir, { recursive: true, force: true });
  clearInstalledMeta(plugin.slug);
  return { slug: plugin.slug, method: 'local-dir', removedDir: candidateDirName };
}

async function buildPluginsResponse({ refresh = false, refreshSourceId = null, workspaceUris = [] } = {}) {
  const [catalogResult, installedInfo] = await Promise.all([
    loadAllCatalogs({ refresh, refreshSourceId }),
    fetchInstalledPlugins(workspaceUris),
  ]);
  const recommendations = detectWorkspaceRecommendations(workspaceUris);
  const plugins = mergeInstalledStatus(
    catalogResult.plugins,
    installedInfo,
    recommendations,
    readInstalledMeta()
  );
  const warnings = [catalogResult.warning, installedInfo.error].filter(Boolean);
  return {
    repo: catalogResult.repo,
    ref: catalogResult.ref,
    channel: catalogResult.channel,
    mainRef: catalogResult.mainRef,
    latestReleaseRef: catalogResult.latestReleaseRef,
    activeRef: catalogResult.activeRef,
    source: catalogResult.source,
    fetchedAt: catalogResult.fetchedAt,
    warning: warnings.length > 0 ? warnings.join(' ') : null,
    installDir: PLUGINS_INSTALL_ROOT,
    installedStatusAvailable: installedInfo.available,
    installedStatusSource: installedInfo.source,
    recommendedCount: plugins.filter((p) => p.recommended).length,
    sources: catalogResult.sources,
    plugins,
  };
}

// ---------------------------------------------------------------------------
// Sidecar HTTP Server Registration
// ---------------------------------------------------------------------------

const isMain =
  process.argv[1] && resolve(process.argv[1]) === resolve(fileURLToPath(import.meta.url));

if (isMain) {
  const app = new SidecarApp();

  app.page('/', () => INDEX_HTML);
  app.api('/styles.css', () => new Response(STYLES_CSS, { contentType: 'text/css; charset=utf-8' }), 'GET');
  app.api('/logo.png', () => new Response(LOGO_PNG, { contentType: 'image/png' }), 'GET');

  app.api(
    '/api/plugins',
    async (data) =>
      buildPluginsResponse({
        refresh: Boolean(data?.refresh),
        workspaceUris: Array.isArray(data?.workspaceUris) ? data.workspaceUris : [],
      }),
    'POST'
  );

  app.api(
    '/api/channel',
    async (data) => {
      const workspaceUris = Array.isArray(data?.workspaceUris) ? data.workspaceUris : [];
      setOfficialChannel(data?.channel);
      return buildPluginsResponse({ refresh: false, workspaceUris });
    },
    'POST'
  );

  app.api('/api/env', async () => checkEnvironmentReadiness(), 'POST');

  app.api(
    '/api/env/install',
    async (data) =>
      installCliTool(data?.tool, Array.isArray(data?.workspaceUris) ? data.workspaceUris : []),
    'POST'
  );

  app.api(
    '/api/sources/add',
    async (data) => {
      const workspaceUris = Array.isArray(data?.workspaceUris) ? data.workspaceUris : [];
      const addedSource = addCustomSource({
        location: data?.location,
        label: data?.label,
        ref: data?.ref,
        subdir: data?.subdir,
      });
      const updated = await buildPluginsResponse({ refresh: false, refreshSourceId: addedSource.id, workspaceUris });
      return { ...updated, addedSource };
    },
    'POST'
  );

  app.api(
    '/api/sources/remove',
    async (data) => {
      const workspaceUris = Array.isArray(data?.workspaceUris) ? data.workspaceUris : [];
      const removedId = removeCustomSource(data?.id);
      const updated = await buildPluginsResponse({ refresh: false, workspaceUris });
      return { ...updated, removedId };
    },
    'POST'
  );

  app.api(
    '/api/plugins/install',
    async (data) => {
      const requestItems = Array.isArray(data?.targets)
        ? data.targets
        : Array.isArray(data?.slugs)
          ? data.slugs
          : [];
      const workspaceUris = Array.isArray(data?.workspaceUris) ? data.workspaceUris : [];
      const catalogResult = await loadAllCatalogs({ refresh: false });
      const results = await installSelectedPlugins(requestItems, catalogResult, PLUGINS_INSTALL_ROOT);
      const updated = await buildPluginsResponse({ refresh: false, workspaceUris });
      return { ...updated, results };
    },
    'POST'
  );

  app.api(
    '/api/plugins/uninstall',
    async (data) => {
      const slug = typeof data?.slug === 'string' ? data.slug : '';
      const sourceId = typeof data?.sourceId === 'string' ? data.sourceId : '';
      const workspaceUris = Array.isArray(data?.workspaceUris) ? data.workspaceUris : [];
      const [catalogResult, installedInfo] = await Promise.all([
        loadAllCatalogs({ refresh: false }),
        fetchInstalledPlugins(workspaceUris),
      ]);
      const result = await uninstallPlugin(slug, sourceId, catalogResult.plugins, installedInfo, PLUGINS_INSTALL_ROOT);
      const updated = await buildPluginsResponse({ refresh: false, workspaceUris });
      return { ...updated, result };
    },
    'POST'
  );

  app.run();
}
