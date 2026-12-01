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
/**
 * Repository the guides link to for files that are not bundled, and the ref to open them at.
 * In a deployment these are scm_repo_url and scm_repo_branch (config.js `docsRepoUrl` / `docsGitRef`).
 */
export interface DocsRepo {
  /** `https` URL without a trailing "/" or ".git". */
  url: string;
  /** Branch (or tag). May contain "/", as in `feature/x`. */
  ref: string;
}

/** Fallback when the deployment publishes nothing, as under `npm run dev`: the public repository at `main`. */
export const DEFAULT_DOCS_REPO_URL = 'https://github.com/GoogleCloudPlatform/horizon-sdv';
export const DEFAULT_DOCS_GIT_REF = 'main';
export const DEFAULT_DOCS_REPO: DocsRepo = {
  url: DEFAULT_DOCS_REPO_URL,
  ref: DEFAULT_DOCS_GIT_REF,
};

/** Whitespace, control characters and "\": never valid in a repository URL or branch name, and the URL parser would "fix" them silently. */
function hasUnsafeChar(value: string): boolean {
  for (const ch of value) {
    const code = ch.charCodeAt(0);
    if (code <= 0x20 || code === 0x7f || ch === '\\') {
      return true;
    }
  }
  return false;
}

/**
 * Accept only an `https` URL without credentials, query, fragment or "." / ".." path segments.
 * The URL parser resolves dot segments and tolerates `https:///host`, so both are checked on the raw text.
 */
function normalizeRepoUrl(raw: string): string | null {
  const trimmed = raw.trim();
  if (
    !/^https:\/\/[^/]/i.test(trimmed) ||
    hasUnsafeChar(trimmed) ||
    /\/\.\.?(\/|$|[?#])/.test(trimmed)
  ) {
    return null;
  }
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }
  if (
    parsed.protocol !== 'https:' ||
    parsed.hostname === '' ||
    parsed.username !== '' ||
    parsed.password !== '' ||
    trimmed.includes('?') ||
    trimmed.includes('#')
  ) {
    return null;
  }
  return parsed.origin + parsed.pathname.replace(/\/+$/, '').replace(/\.git$/, '');
}

/** A branch name that is safe to put in a link: no "..", no empty or "." segment, no whitespace, control character or "\". */
function isValidGitRef(ref: string): boolean {
  if (ref === '' || ref.includes('..') || hasUnsafeChar(ref)) {
    return false;
  }
  return ref.split('/').every((segment) => segment !== '' && segment !== '.');
}

/**
 * Build the repository to link to from the values the deployment published. The proxy already refuses
 * a URL that is not `https` and a branch containing "..", so a bad value normally never arrives;
 * this check repeats it so a hand-edited config.js cannot produce a link either. If either value
 * is missing or refused, both fall back to the public repository at `main`: a custom URL with the
 * wrong branch (or the reverse) would point at files that do not exist.
 */
export function resolveDocsRepo(rawUrl: string, rawRef: string): DocsRepo {
  const url = normalizeRepoUrl(rawUrl);
  const ref = rawRef.trim();
  if (url === null || !isValidGitRef(ref)) {
    return DEFAULT_DOCS_REPO;
  }
  return { url, ref };
}

/** Encode each segment of the ref but keep its slashes: `feature/x` stays `feature/x`, not `feature%2Fx`. */
function encodeRef(ref: string): string {
  return ref.split('/').map(encodeURIComponent).join('/');
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

const blobLinkPatterns = new WeakMap<DocsRepo, RegExp>();

/**
 * Absolute links to a file in this deployment's repository (or in the public one, where the guides
 * are written) at its own ref or any single-segment ref. They open the bundled copy of that file
 * when there is one. The configured ref is matched whole because it may contain "/".
 */
function blobLinkPattern(repo: DocsRepo): RegExp {
  const cached = blobLinkPatterns.get(repo);
  if (cached) {
    return cached;
  }
  const repoUrls = new Set([repo.url, DEFAULT_DOCS_REPO_URL]);
  const bases = [...repoUrls].map((url) => escapeRegExp(url.replace(/^https:\/\//, '')));
  const refs = new Set([repo.ref, encodeRef(repo.ref)]);
  const knownRefs = [...refs].map(escapeRegExp);
  const pattern = new RegExp(
    `^https?://(?:${bases.join('|')})/blob/(?:${[...knownRefs, '[^/]+'].join('|')})/([^?#]+)`,
    'i'
  );
  blobLinkPatterns.set(repo, pattern);
  return pattern;
}

/** Image types bundle-docs.mjs copies from anywhere under docs/ (same list as the proxy's docsImageTypes). */
const IMAGE_FILE = /\.(png|jpe?g|gif|svg|webp)$/i;

/** Files without an extension that would otherwise be taken for directories when linking to GitHub. */
const EXTENSIONLESS_FILE =
  /^(Makefile|GNUmakefile|Dockerfile|Containerfile|Jenkinsfile|Vagrantfile|Gemfile|Rakefile|Procfile|Brewfile|LICENSE|LICENCE|NOTICE|COPYING|AUTHORS|CONTRIBUTORS|CHANGELOG|README|OWNERS|CODEOWNERS|VERSION)$/i;

export type ResolvedHref =
  | { kind: 'doc'; path: string; hash: string }
  | { kind: 'hash'; hash: string }
  | { kind: 'asset'; imagePath: string }
  | { kind: 'external'; url: string };

export function normalizeRepoPath(input: string): string {
  const parts: string[] = [];
  for (const part of input.split('/')) {
    if (part === '' || part === '.') {
      continue;
    }
    if (part === '..') {
      parts.pop();
      continue;
    }
    parts.push(part);
  }
  return parts.join('/');
}

function decodeSegment(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/**
 * Map a Markdown link onto a bundled document, a bundled image, an in-page
 * anchor, or an external URL. Relative links to files we did not bundle open
 * the same path in `repo` at its ref: the repository and branch this
 * deployment is synced with, so the target matches the installed version.
 */
export function resolveDocHref(
  fromRepoPath: string,
  href: string,
  bundled: ReadonlySet<string>,
  repo: DocsRepo = DEFAULT_DOCS_REPO
): ResolvedHref {
  const trimmed = href.trim();
  if (trimmed.startsWith('#')) {
    return { kind: 'hash', hash: trimmed };
  }

  const hashAt = trimmed.indexOf('#');
  const hash = hashAt >= 0 ? trimmed.slice(hashAt) : '';
  const beforeHash = hashAt >= 0 ? trimmed.slice(0, hashAt) : trimmed;
  const beforeQuery = beforeHash.split('?')[0] ?? '';

  if (beforeQuery === '') {
    return { kind: 'hash', hash: hash || '#' };
  }

  const repoLink = blobLinkPattern(repo).exec(trimmed);
  if (repoLink?.[1]) {
    const repoPath = normalizeRepoPath(decodeSegment(repoLink[1]));
    if (bundled.has(repoPath)) {
      return { kind: 'doc', path: repoPath, hash };
    }
    return { kind: 'external', url: trimmed };
  }

  if (/^[a-z][a-z0-9+.-]*:/i.test(beforeQuery) || beforeQuery.startsWith('//')) {
    return { kind: 'external', url: trimmed };
  }

  if (beforeQuery.startsWith('/docs/') && IMAGE_FILE.test(beforeQuery)) {
    return {
      kind: 'asset',
      imagePath: normalizeRepoPath(decodeSegment(beforeQuery.slice(1))),
    };
  }
  // A leading "/" is the repository root (the GitHub convention the guides use), not a portal route.
  // Opening it as-is would load the portal's landing page.
  const rooted = beforeQuery.startsWith('/');
  const baseDir =
    !rooted && fromRepoPath.includes('/')
      ? fromRepoPath.slice(0, fromRepoPath.lastIndexOf('/'))
      : '';
  const decoded = decodeSegment(rooted ? beforeQuery.slice(1) : beforeQuery);
  const joined = normalizeRepoPath(baseDir ? `${baseDir}/${decoded}` : decoded);

  if (bundled.has(joined)) {
    return { kind: 'doc', path: joined, hash };
  }

  const asReadme = `${joined.replace(/\/$/, '')}/README.md`;
  if (bundled.has(asReadme)) {
    return { kind: 'doc', path: asReadme, hash };
  }

  if (joined.startsWith('docs/') && IMAGE_FILE.test(joined)) {
    return { kind: 'asset', imagePath: joined };
  }

  const basename = joined.split('/').pop() ?? '';
  const directory =
    joined.endsWith('/') || (!basename.includes('.') && !EXTENSIONLESS_FILE.test(basename));
  const gitPath = joined
    .replace(/\/$/, '')
    .split('/')
    .map((segment) => encodeURIComponent(segment))
    .join('/');
  const gitKind = directory ? 'tree' : 'blob';
  return {
    kind: 'external',
    url: `${repo.url}/${gitKind}/${encodeRef(repo.ref)}/${gitPath}${hash}`,
  };
}
