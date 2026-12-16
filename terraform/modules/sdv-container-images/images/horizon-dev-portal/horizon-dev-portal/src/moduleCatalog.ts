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
import { createContext, useContext, useEffect, useState } from 'react';
import { READY_MODULES_REFRESH_EVENT } from './constants';
import { deploymentStatus, isReady } from './moduleStatus';
import type { ModuleResponse, StatusResponse } from './types';
import { apiMm } from './utils/api';

/** Per-module status can be slow (large Argo apps); do not block other modules or hang the tick forever. */
const moduleStatusFetchTimeoutMs = 25_000;

export type LandingApplication = {
  id: string;
  title: string;
  description: string;
  url: string;
  icon?: string;
  /** developer cards stay on the landing page; admin cards go under Admin applications. */
  landing: 'developer' | 'admin';
};

export type ModuleCatalog = {
  /** Sidebar: READY modules, and modules still tearing down so the entry does not vanish mid-uninstall. */
  navNames: string[];
  /** Landing cards: READY modules only. Hidden as soon as disable starts. */
  landingApps: LandingApplication[];
};

const emptyCatalog: ModuleCatalog = { navNames: [], landingApps: [] };

/** Card links come from cluster annotations. Only a path or an http(s) URL is rendered. */
function portalHref(url: string | undefined): string | null {
  const trimmed = (url ?? '').trim();
  if (trimmed.startsWith('/') && !trimmed.startsWith('//') && !trimmed.includes('\\')) {
    return trimmed;
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === 'https:' || parsed.protocol === 'http:') {
      return trimmed;
    }
  } catch {
    return null;
  }
  return null;
}

/** Provided by ModuleCatalogProvider (its own file, so this one exports no component). */
export const ModuleCatalogContext = createContext<ModuleCatalog>(emptyCatalog);

export function useModuleCatalog(): ModuleCatalog {
  return useContext(ModuleCatalogContext);
}

async function fetchOne(
  m: ModuleResponse
): Promise<{ nav: string | null; apps: LandingApplication[] } | null> {
  const ctrl = new AbortController();
  const tid = window.setTimeout(() => ctrl.abort(), moduleStatusFetchTimeoutMs);
  try {
    const sr = await apiMm(`/modules/${encodeURIComponent(m.name)}/status`, {
      signal: ctrl.signal,
    });
    if (!sr.ok) {
      return null;
    }
    const st = (await sr.json()) as StatusResponse;
    const label = deploymentStatus(m.enabled, st);
    const ready = isReady(m.enabled, st);
    const apps: LandingApplication[] = [];
    if (ready) {
      for (const a of m.applications ?? []) {
        const href = portalHref(a.url);
        if (!href) {
          continue;
        }
        apps.push({
          id: `${m.name}:${a.id}`,
          title: a.title?.trim() || a.id,
          description: a.description ?? '',
          url: href,
          icon: a.icon,
          landing: a.landing === 'admin' ? 'admin' : 'developer',
        });
      }
      apps.sort((x, y) => x.title.localeCompare(y.title));
    }
    return {
      nav: ready || label === 'UNINSTALL IN PROGRESS' ? m.name : null,
      apps,
    };
  } catch {
    return null;
  } finally {
    window.clearTimeout(tid);
  }
}

export async function fetchCatalog(): Promise<ModuleCatalog> {
  const r = await apiMm('/modules');
  if (!r.ok) {
    return emptyCatalog;
  }
  const list = (await r.json()) as ModuleResponse[];
  const parts = await Promise.all(list.map((m) => fetchOne(m)));
  const navNames = parts
    .map((p) => p?.nav)
    .filter((x): x is string => x != null)
    .sort((a, b) => a.localeCompare(b));
  const landingApps = parts.flatMap((p) => p?.apps ?? []);
  landingApps.sort((a, b) => a.title.localeCompare(b.title));
  return { navNames, landingApps };
}

/** Polls Module Manager every 4s and when Administration → Modules changes. */
export function useModuleCatalogState(): ModuleCatalog {
  const [catalog, setCatalog] = useState<ModuleCatalog>(emptyCatalog);
  useEffect(() => {
    let cancelled = false;
    async function tick() {
      const next = await fetchCatalog();
      if (!cancelled) {
        setCatalog(next);
      }
    }
    void tick();
    const id = window.setInterval(() => void tick(), 4000);
    const onVis = () => {
      if (document.visibilityState === 'visible') {
        void tick();
      }
    };
    const onModulesAdminChanged = () => void tick();
    document.addEventListener('visibilitychange', onVis);
    window.addEventListener(READY_MODULES_REFRESH_EVENT, onModulesAdminChanged);
    return () => {
      cancelled = true;
      window.clearInterval(id);
      document.removeEventListener('visibilitychange', onVis);
      window.removeEventListener(READY_MODULES_REFRESH_EVENT, onModulesAdminChanged);
    };
  }, []);
  return catalog;
}
