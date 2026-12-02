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
 * What the portal knows about the signed-in user, from Horizon API `GET /v1/me`
 * (portal path /api/horizon/v1/me). Horizon API owns the permission matrix: it returns the
 * caller's role, the role order, and every capability with the decision it makes for the
 * caller. The UI renders that answer and keeps no matrix of its own, so a button is enabled
 * only when the endpoint behind it would accept the call.
 */

/** Role names are the ones in `roles`. The permission matrix names viewer, developer and admin. */
export type PortalRole = string;

/** One row of the permission matrix, as returned by `GET /v1/me`. */
export interface AccessCapability {
  id: string;
  group: string;
  label: string;
  requiredRole: PortalRole;
  /** The decision an endpoint that needs this capability makes for the caller. */
  allowed: boolean;
  /** Why the role is needed. Used in tooltips for a caller who is below it. */
  reason?: string;
}

export interface PortalAccess {
  /** Username, or the token subject when the token has none. */
  name: string;
  /** Token subject. A workflow whose `owner` equals it is the caller's own. */
  subject: string;
  role: PortalRole;
  roleLabel: string;
  /** Role order, lowest first. */
  roles: PortalRole[];
  /** False while Horizon API does not enforce roles: every capability is then allowed. */
  roleChecks: boolean;
  capabilities: AccessCapability[];
}

/** The part of a catalog template that carries its own required role. */
export interface TemplateRole {
  requiredRole?: string;
  requiredRoleReason?: string;
}

/** Capability ids from the Horizon API permission matrix. */
export const CAP = {
  view: 'platform.view',
  modules: 'platform.modules',
  settings: 'platform.settings',
  adminApplications: 'platform.adminApplications',
  openArgoWorkflows: 'platform.openArgoWorkflows',
  submit: 'workflows.submit',
  abortOwn: 'workflows.abortOwn',
  abortOthers: 'workflows.abortOthers',
  delete: 'workflows.delete',
} as const;

const GROUP_TITLE: Record<string, string> = {
  platform: 'PLATFORM',
  workflows: 'WORKFLOWS',
};

/** `developer` becomes `Developer`. Unknown roles are shown the same way. */
export function roleLabel(role: string): string {
  const name = role.trim();
  return name ? name.charAt(0).toUpperCase() + name.slice(1) : name;
}

export function groupTitle(group: string): string {
  return GROUP_TITLE[group] ?? group.toUpperCase();
}

function asString(value: unknown): string {
  return typeof value === 'string' ? value.trim() : '';
}

function parseCapability(value: unknown): AccessCapability | null {
  if (!value || typeof value !== 'object') {
    return null;
  }
  const raw = value as Record<string, unknown>;
  const id = asString(raw.id);
  const requiredRole = asString(raw.requiredRole);
  if (!id || !requiredRole || typeof raw.allowed !== 'boolean') {
    return null;
  }
  const reason = asString(raw.reason);
  return {
    id,
    group: asString(raw.group) || id.split('.')[0],
    label: asString(raw.label) || id,
    requiredRole,
    allowed: raw.allowed,
    ...(reason ? { reason } : {}),
  };
}

/**
 * Validates a `GET /v1/me` body. Anything that is not the contract returns null, so the UI
 * stays closed instead of guessing grants from the token.
 */
export function parsePortalAccess(body: unknown): PortalAccess | null {
  if (!body || typeof body !== 'object') {
    return null;
  }
  const raw = body as Record<string, unknown>;
  const role = asString(raw.role);
  const subject = asString(raw.subject);
  if (
    !role ||
    typeof raw.roleChecks !== 'boolean' ||
    !Array.isArray(raw.roles) ||
    !Array.isArray(raw.capabilities)
  ) {
    return null;
  }
  const roles = raw.roles.map(asString).filter((r) => r !== '');
  if (roles.length === 0 || roles.length !== raw.roles.length) {
    return null;
  }
  const capabilities: AccessCapability[] = [];
  for (const item of raw.capabilities) {
    const capability = parseCapability(item);
    if (!capability) {
      return null;
    }
    capabilities.push(capability);
  }
  // With role checks off (Horizon API roleChecks: false, set in gitops/values.yaml) every caller
  // is treated as the highest role, admin, whatever the token says. The roles list is ordered
  // lowest first, so the highest role is the last entry.
  const effectiveRole = raw.roleChecks ? role : roles[roles.length - 1];
  return {
    name: asString(raw.name) || subject,
    subject,
    role: effectiveRole,
    roleLabel: roleLabel(effectiveRole),
    roles,
    roleChecks: raw.roleChecks,
    capabilities,
  };
}

export function capabilityById(
  access: PortalAccess | null,
  id: string
): AccessCapability | undefined {
  return access?.capabilities.find((capability) => capability.id === id);
}

/** Capabilities of one group, in the order Horizon API lists them. */
export function groupedCapabilities(
  access: PortalAccess
): { group: string; title: string; capabilities: AccessCapability[] }[] {
  const groups: { group: string; title: string; capabilities: AccessCapability[] }[] = [];
  for (const capability of access.capabilities) {
    let entry = groups.find((g) => g.group === capability.group);
    if (!entry) {
      entry = { group: capability.group, title: groupTitle(capability.group), capabilities: [] };
      groups.push(entry);
    }
    entry.capabilities.push(capability);
  }
  return groups;
}

/** Whether `role` is at or above `needed` in the role order. A role outside the order never is. */
export function roleAtLeast(roles: PortalRole[], role: PortalRole, needed: PortalRole): boolean {
  const have = roles.indexOf(role);
  const want = roles.indexOf(needed);
  return have >= 0 && want >= 0 && have >= want;
}

/** Whether Horizon API allows the capability for the caller. Unknown capabilities are closed. */
export function hasGrant(access: PortalAccess | null, id: string): boolean {
  return capabilityById(access, id)?.allowed === true;
}

export function requiredRoleLabel(access: PortalAccess, id: string): string {
  const capability = capabilityById(access, id);
  return roleLabel(capability?.requiredRole ?? access.roles[access.roles.length - 1]);
}

function askForRole(access: PortalAccess, role: PortalRole): string {
  return `You are signed in as ${access.roleLabel}. Ask a Horizon administrator for the ${roleLabel(role)} role.`;
}

/** Tooltip for a denied capability. Empty when Horizon API allows it. */
export function gatedTooltip(access: PortalAccess, id: string): string {
  const capability = capabilityById(access, id);
  if (!capability) {
    return 'This action is not available to you.';
  }
  if (capability.allowed) {
    return '';
  }
  const reason = capability.reason ?? 'This action is not included in your role.';
  return `${roleLabel(capability.requiredRole)} only. ${reason} ${askForRole(access, capability.requiredRole)}`;
}

/** Grant that allows opening an application card. */
export function applicationGrantId(id: string, audience: 'developer' | 'admin'): string {
  if (audience === 'admin') {
    return CAP.adminApplications;
  }
  if (id === 'argo-workflows') {
    return CAP.openArgoWorkflows;
  }
  return CAP.view;
}

export function applicationAllowed(
  access: PortalAccess | null,
  id: string,
  audience: 'developer' | 'admin'
): boolean {
  return hasGrant(access, applicationGrantId(id, audience));
}

/**
 * Role badge for an application card. Admin cards always carry the Admin badge. A developer
 * card gets one only when the caller cannot open it and the role it needs is above the lowest
 * role, so Argo Workflows shows Developer to a viewer while Gerrit and Jenkins show nothing.
 */
export function applicationBadge(
  access: PortalAccess | null,
  id: string,
  audience: 'developer' | 'admin'
): string | null {
  if (audience === 'admin') {
    return roleLabel('admin');
  }
  if (!access) {
    return null;
  }
  const capability = capabilityById(access, applicationGrantId(id, audience));
  if (!capability || capability.allowed || capability.requiredRole === access.roles[0]) {
    return null;
  }
  return roleLabel(capability.requiredRole);
}

export interface SubmitDecision {
  /** The form may be opened: the caller may submit workflows at all. */
  canOpen: boolean;
  /** Submit is enabled: the caller also meets the template's own required role. */
  canSubmit: boolean;
  /** Role label to show on the card or dialog, when the role matters for this template. */
  badge: string | null;
  tooltip: string;
}

/**
 * Submit needs the `workflows.submit` capability and, while role checks are on, the template's
 * own required role. Horizon API reads that role from the template, and a role outside the
 * role order refuses every caller.
 */
export function submitDecision(
  access: PortalAccess | null,
  template: TemplateRole
): SubmitDecision {
  if (!access) {
    return { canOpen: false, canSubmit: false, badge: null, tooltip: 'Checking your access…' };
  }
  const submit = capabilityById(access, CAP.submit);
  const canOpen = submit?.allowed === true;
  const floor = submit?.requiredRole ?? access.roles[access.roles.length - 1];
  const templateRole = asString(template.requiredRole) || floor;
  const stricter = templateRole !== floor;
  const templateAllowed =
    !access.roleChecks || roleAtLeast(access.roles, access.role, templateRole);
  const canSubmit = canOpen && templateAllowed;
  if (!canOpen) {
    return {
      canOpen,
      canSubmit,
      badge: roleLabel(stricter ? templateRole : floor),
      tooltip: gatedTooltip(access, CAP.submit),
    };
  }
  if (!templateAllowed) {
    const reason =
      asString(template.requiredRoleReason) ||
      `This template needs the ${roleLabel(templateRole)} role.`;
    return {
      canOpen,
      canSubmit,
      badge: roleLabel(templateRole),
      tooltip: `${roleLabel(templateRole)} only. ${reason} You can open the form and read it, but Submit is disabled for ${access.roleLabel}. ${askForRole(access, templateRole)}`,
    };
  }
  return { canOpen, canSubmit, badge: stricter ? roleLabel(templateRole) : null, tooltip: '' };
}

export function abortDecision(
  access: PortalAccess | null,
  workflow: { owner?: string; startedBy?: string } | undefined
): { allowed: boolean; tooltip: string; badge?: string } {
  if (!access) {
    return { allowed: false, tooltip: 'Checking your access…' };
  }
  const owner = (workflow?.owner ?? '').trim();
  const own = owner !== '' && owner === access.subject;
  if (hasGrant(access, CAP.abortOthers) || (own && hasGrant(access, CAP.abortOwn))) {
    return {
      allowed: true,
      tooltip: own
        ? 'You started this workflow, so you can abort it. Request graceful stop.'
        : 'You can abort this workflow. Request graceful stop.',
    };
  }
  if (!own) {
    // Same cases and wording as Horizon API, so the tooltip matches the 403 reason.
    const startedBy = (workflow?.startedBy ?? '').trim();
    let detail: string;
    if (!owner) {
      detail = 'This one has no recorded owner.';
    } else if (!startedBy || startedBy === access.name || startedBy === access.subject) {
      detail =
        'This one is recorded under another account, or was started before Horizon recorded owners.';
    } else {
      detail = `This one was started by ${startedBy}.`;
    }
    return {
      allowed: false,
      badge: requiredRoleLabel(access, CAP.abortOthers),
      tooltip: `You can only abort workflows you started. ${detail} Admins can abort any workflow.`,
    };
  }
  return {
    allowed: false,
    badge: requiredRoleLabel(access, CAP.abortOwn),
    tooltip: gatedTooltip(access, CAP.abortOwn),
  };
}
