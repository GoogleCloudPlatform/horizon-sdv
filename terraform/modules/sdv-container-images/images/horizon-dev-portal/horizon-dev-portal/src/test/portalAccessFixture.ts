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
import { parsePortalAccess, roleAtLeast } from '../utils/portalAccess';
import type { PortalAccess, PortalRole } from '../utils/portalAccess';

const ROLE_ORDER = ['viewer', 'developer', 'admin'];

/** The permission matrix of Horizon API, in the order GET /v1/me returns it. */
const MATRIX: { id: string; label: string; requiredRole: string; reason?: string }[] = [
  {
    id: 'platform.view',
    label: 'View modules, catalog, workflows, logs, artifacts',
    requiredRole: 'viewer',
  },
  {
    id: 'platform.modules',
    label: 'Module enable, disable, pin to ref, edit ref, reset to platform branch',
    requiredRole: 'admin',
    reason:
      'Enabling a module creates cloud resources that everyone shares, and disabling it deletes them.',
  },
  {
    id: 'mirrors.admin',
    label: 'Create, change, sync, cancel, delete and import mirrors; manage the mirror volume',
    requiredRole: 'admin',
    reason: 'Mirror changes use the shared mirror volume and can delete mirror data for everyone.',
  },
  {
    id: 'platform.settings',
    label: 'Portal settings (workflow visibility)',
    requiredRole: 'admin',
    reason: 'Portal settings change what every signed-in user sees.',
  },
  {
    id: 'platform.adminApplications',
    label: 'Open Admin applications (Keycloak, Argo CD, Headlamp, Grafana)',
    requiredRole: 'admin',
    reason: 'Admin applications manage the whole platform.',
  },
  {
    id: 'platform.openArgoWorkflows',
    label: 'Open Argo Workflows',
    requiredRole: 'developer',
    reason: 'Argo Workflows gives direct control over every workflow on the platform.',
  },
  {
    id: 'workflows.submit',
    label: 'Submit a developer-level workflow template',
    requiredRole: 'developer',
    reason: 'Submitting a workflow uses shared build and test capacity.',
  },
  {
    id: 'workflows.abortOwn',
    label: 'Abort own running workflow',
    requiredRole: 'developer',
    reason: 'Aborting a workflow stops a run.',
  },
  {
    id: 'workflows.abortOthers',
    label: "Abort another user's or an ownerless workflow",
    requiredRole: 'admin',
    reason: "Aborting someone else's workflow stops their run.",
  },
  {
    id: 'workflows.delete',
    label: 'Delete workflow record (history, logs)',
    requiredRole: 'admin',
    reason:
      'Deleting removes the workflow record and its logs for everyone, including workflows you started.',
  },
];

/** A GET /v1/me body for a caller with `role`, as Horizon API answers it. */
export function meBody(
  role: PortalRole,
  options: { subject?: string; name?: string; roleChecks?: boolean } = {}
): Record<string, unknown> {
  const subject = options.subject ?? 'ada@example.com';
  const roleChecks = options.roleChecks ?? true;
  return {
    name: options.name ?? subject,
    subject,
    role,
    roles: ROLE_ORDER,
    roleChecks,
    capabilities: MATRIX.map((capability) => ({
      id: capability.id,
      group: capability.id.split('.')[0],
      label: capability.label,
      requiredRole: capability.requiredRole,
      allowed: !roleChecks || roleAtLeast(ROLE_ORDER, role, capability.requiredRole),
      ...(capability.reason ? { reason: capability.reason } : {}),
    })),
  };
}

export function portalAccess(
  role: PortalRole,
  options: string | { subject?: string; name?: string; roleChecks?: boolean } = {}
): PortalAccess {
  const body = meBody(role, typeof options === 'string' ? { subject: options } : options);
  const access = parsePortalAccess(body);
  if (!access) {
    throw new Error('fixture is not a GET /v1/me body');
  }
  return access;
}
