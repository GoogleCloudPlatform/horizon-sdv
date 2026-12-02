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
import { describe, expect, it } from 'vitest';
import { meBody, portalAccess } from '../test/portalAccessFixture';
import {
  abortDecision,
  applicationAllowed,
  applicationBadge,
  applicationGrantId,
  capabilityById,
  CAP,
  gatedTooltip,
  groupedCapabilities,
  groupTitle,
  hasGrant,
  parsePortalAccess,
  requiredRoleLabel,
  roleAtLeast,
  roleLabel,
  submitDecision,
} from './portalAccess';

const SUBJECT = 'c7eae7a2-0420-4942-9a83-492a87401631';

describe('roleLabel', () => {
  it('capitalizes a role and tolerates an empty one', () => {
    expect(roleLabel('developer')).toBe('Developer');
    expect(roleLabel(' admin ')).toBe('Admin');
    expect(roleLabel('qa-lead')).toBe('Qa-lead');
    expect(roleLabel('')).toBe('');
  });

  it('titles the capability groups', () => {
    expect(groupTitle('platform')).toBe('PLATFORM');
    expect(groupTitle('workflows')).toBe('WORKFLOWS');
    expect(groupTitle('extras')).toBe('EXTRAS');
  });
});

describe('parsePortalAccess', () => {
  it('reads a GET /v1/me body', () => {
    const access = parsePortalAccess(
      meBody('developer', { subject: SUBJECT, name: 'qa-developer' })
    );
    expect(access).toMatchObject({
      name: 'qa-developer',
      subject: SUBJECT,
      role: 'developer',
      roleLabel: 'Developer',
      roles: ['viewer', 'developer', 'admin'],
      roleChecks: true,
    });
    expect(access?.capabilities).toHaveLength(9);
    expect(access?.capabilities[0]).toEqual({
      id: 'platform.view',
      group: 'platform',
      label: 'View modules, catalog, workflows, logs, artifacts',
      requiredRole: 'viewer',
      allowed: true,
    });
  });

  it('treats every caller as admin when role checks are off, whatever the token says', () => {
    const access = parsePortalAccess({
      subject: SUBJECT,
      role: 'viewer',
      roles: ['viewer', 'developer', 'admin'],
      roleChecks: false,
      capabilities: [{ id: 'platform.view', requiredRole: 'viewer', allowed: true }],
    });
    expect(access).toMatchObject({
      role: 'admin',
      roleLabel: 'Admin',
      roles: ['viewer', 'developer', 'admin'],
      roleChecks: false,
    });
  });

  it('keeps the token role when role checks are on', () => {
    const access = parsePortalAccess({
      subject: SUBJECT,
      role: 'viewer',
      roles: ['viewer', 'developer', 'admin'],
      roleChecks: true,
      capabilities: [{ id: 'platform.view', requiredRole: 'viewer', allowed: true }],
    });
    expect(access).toMatchObject({ role: 'viewer', roleLabel: 'Viewer' });
  });

  it('falls back to the subject for the name and to the id for group and label', () => {
    const access = parsePortalAccess({
      subject: SUBJECT,
      role: 'viewer',
      roles: ['viewer'],
      roleChecks: false,
      capabilities: [{ id: 'platform.view', requiredRole: 'viewer', allowed: true }],
    });
    expect(access?.name).toBe(SUBJECT);
    expect(access?.capabilities[0]).toMatchObject({
      group: 'platform',
      label: 'platform.view',
    });
  });

  it('rejects anything that is not the contract', () => {
    const valid = meBody('admin');
    expect(parsePortalAccess(null)).toBeNull();
    expect(parsePortalAccess('admin')).toBeNull();
    expect(parsePortalAccess({})).toBeNull();
    expect(parsePortalAccess({ role: 'nope' })).toBeNull();
    expect(parsePortalAccess({ ...valid, role: '' })).toBeNull();
    expect(parsePortalAccess({ ...valid, roleChecks: 'yes' })).toBeNull();
    expect(parsePortalAccess({ ...valid, roles: [] })).toBeNull();
    expect(parsePortalAccess({ ...valid, roles: ['viewer', 3] })).toBeNull();
    expect(parsePortalAccess({ ...valid, capabilities: 'all' })).toBeNull();
    expect(parsePortalAccess({ ...valid, capabilities: [null] })).toBeNull();
    expect(
      parsePortalAccess({ ...valid, capabilities: [{ id: 'x', requiredRole: 'admin' }] })
    ).toBeNull();
    expect(
      parsePortalAccess({
        ...valid,
        capabilities: [{ id: '', requiredRole: 'admin', allowed: true }],
      })
    ).toBeNull();
  });

  it('accepts a role order with more roles around the three the matrix names', () => {
    const access = parsePortalAccess({
      ...meBody('developer'),
      role: 'qa',
      roles: ['viewer', 'qa', 'developer', 'admin'],
    });
    expect(access?.roleLabel).toBe('Qa');
    expect(roleAtLeast(access!.roles, 'qa', 'viewer')).toBe(true);
    expect(roleAtLeast(access!.roles, 'qa', 'developer')).toBe(false);
  });
});

describe('roleAtLeast', () => {
  const roles = ['viewer', 'developer', 'admin'];

  it('compares ranks in the role order', () => {
    expect(roleAtLeast(roles, 'admin', 'developer')).toBe(true);
    expect(roleAtLeast(roles, 'developer', 'developer')).toBe(true);
    expect(roleAtLeast(roles, 'viewer', 'developer')).toBe(false);
  });

  it('refuses a role outside the order, on either side', () => {
    expect(roleAtLeast(roles, 'admin', 'auditor')).toBe(false);
    expect(roleAtLeast(roles, 'auditor', 'viewer')).toBe(false);
  });
});

describe('grants', () => {
  const ids = Object.values(CAP);

  it('follows the decision Horizon API made for the caller', () => {
    const expectGrant = (role: string, granted: string[]) => {
      const access = portalAccess(role);
      for (const id of ids) {
        expect(hasGrant(access, id), `${role} ${id}`).toBe(granted.includes(id));
      }
    };
    expectGrant('viewer', [CAP.view]);
    expectGrant('developer', [CAP.view, CAP.openArgoWorkflows, CAP.submit, CAP.abortOwn]);
    expectGrant('admin', ids);
  });

  it('does not recompute a decision from the role', () => {
    const body = meBody('viewer');
    (body.capabilities as { id: string; allowed: boolean }[]).find(
      (capability) => capability.id === CAP.delete
    )!.allowed = true;
    expect(hasGrant(parsePortalAccess(body), CAP.delete)).toBe(true);
  });

  it('allows everything while role checks are off', () => {
    const access = portalAccess('viewer', { roleChecks: false });
    for (const id of ids) {
      expect(hasGrant(access, id), id).toBe(true);
    }
  });

  it('denies every capability while access is loading or the capability is unknown', () => {
    expect(hasGrant(null, CAP.view)).toBe(false);
    expect(hasGrant(portalAccess('admin'), 'platform.unknown')).toBe(false);
    expect(capabilityById(null, CAP.view)).toBeUndefined();
  });

  it('names the role a denied control requires', () => {
    const developer = portalAccess('developer');
    expect(requiredRoleLabel(developer, CAP.submit)).toBe('Developer');
    expect(requiredRoleLabel(developer, CAP.delete)).toBe('Admin');
    expect(requiredRoleLabel(developer, 'missing')).toBe('Admin');
  });

  it('builds the denial tooltip from the reason of Horizon API', () => {
    const developer = portalAccess('developer');
    const viewer = portalAccess('viewer');
    expect(gatedTooltip(developer, CAP.view)).toBe('');
    expect(gatedTooltip(developer, CAP.delete)).toBe(
      'Admin only. Deleting removes the workflow record and its logs for everyone, including workflows you started. You are signed in as Developer. Ask a Horizon administrator for the Admin role.'
    );
    expect(gatedTooltip(viewer, CAP.submit)).toBe(
      'Developer only. Submitting a workflow uses shared build and test capacity. You are signed in as Viewer. Ask a Horizon administrator for the Developer role.'
    );
    expect(gatedTooltip(viewer, 'platform.unknown')).toBe('This action is not available to you.');
  });

  it('falls back to a generic reason when Horizon API gives none', () => {
    const body = meBody('viewer');
    (body.capabilities as { id: string; reason?: string }[]).find(
      (capability) => capability.id === CAP.submit
    )!.reason = undefined;
    expect(gatedTooltip(parsePortalAccess(body)!, CAP.submit)).toContain(
      'This action is not included in your role.'
    );
  });

  it('groups capabilities in the order Horizon API lists them', () => {
    const groups = groupedCapabilities(portalAccess('admin'));
    expect(groups.map((g) => [g.group, g.title, g.capabilities.length])).toEqual([
      ['platform', 'PLATFORM', 5],
      ['workflows', 'WORKFLOWS', 4],
    ]);
    expect(groups[1].capabilities.map((c) => c.id)).toEqual([
      CAP.submit,
      CAP.abortOwn,
      CAP.abortOthers,
      CAP.delete,
    ]);
  });
});

describe('applications', () => {
  it('uses the grant for the audience of the card', () => {
    const developer = portalAccess('developer');
    const viewer = portalAccess('viewer');
    const admin = portalAccess('admin');
    expect(applicationAllowed(null, 'gerrit', 'developer')).toBe(false);
    expect(applicationAllowed(developer, 'gerrit', 'developer')).toBe(true);
    expect(applicationAllowed(developer, 'keycloak', 'admin')).toBe(false);
    expect(applicationAllowed(developer, 'argo-workflows', 'developer')).toBe(true);
    expect(applicationAllowed(viewer, 'gerrit', 'developer')).toBe(true);
    expect(applicationAllowed(viewer, 'argo-workflows', 'developer')).toBe(false);
    expect(applicationAllowed(admin, 'grafana', 'admin')).toBe(true);
    expect(applicationGrantId('grafana', 'admin')).toBe(CAP.adminApplications);
    expect(applicationGrantId('argo-workflows', 'developer')).toBe(CAP.openArgoWorkflows);
    expect(applicationGrantId('gerrit', 'developer')).toBe(CAP.view);
  });

  it('badges admin cards always and a developer card only when it is locked above the lowest role', () => {
    const viewer = portalAccess('viewer');
    const developer = portalAccess('developer');
    const admin = portalAccess('admin');

    // Admin applications keep the Admin badge for every caller, and while access is unknown.
    expect(applicationBadge(viewer, 'keycloak', 'admin')).toBe('Admin');
    expect(applicationBadge(admin, 'keycloak', 'admin')).toBe('Admin');
    expect(applicationBadge(null, 'keycloak', 'admin')).toBe('Admin');

    // Argo Workflows needs Developer, so only a viewer sees the badge.
    expect(applicationBadge(viewer, 'argo-workflows', 'developer')).toBe('Developer');
    expect(applicationBadge(developer, 'argo-workflows', 'developer')).toBeNull();
    expect(applicationBadge(admin, 'argo-workflows', 'developer')).toBeNull();
    expect(applicationBadge(null, 'argo-workflows', 'developer')).toBeNull();

    // Apps that need only the lowest role never carry a badge.
    expect(applicationBadge(viewer, 'gerrit', 'developer')).toBeNull();
    expect(applicationBadge(developer, 'gerrit', 'developer')).toBeNull();
  });
});

describe('submitDecision', () => {
  const plain = {};
  const adminOnly = {
    requiredRole: 'admin',
    requiredRoleReason: 'Deletes the shared Cuttlefish instance template for everyone.',
  };

  it('waits while access is unknown', () => {
    expect(submitDecision(null, plain)).toEqual({
      canOpen: false,
      canSubmit: false,
      badge: null,
      tooltip: 'Checking your access…',
    });
  });

  it('lets a developer submit a template that needs the developer role', () => {
    expect(submitDecision(portalAccess('developer'), plain)).toEqual({
      canOpen: true,
      canSubmit: true,
      badge: null,
      tooltip: '',
    });
    expect(submitDecision(portalAccess('developer'), { requiredRole: 'developer' }).canSubmit).toBe(
      true
    );
  });

  it('keeps a viewer out and names the role the template needs', () => {
    const decision = submitDecision(portalAccess('viewer'), plain);
    expect(decision).toMatchObject({ canOpen: false, canSubmit: false, badge: 'Developer' });
    expect(decision.tooltip).toContain('Developer only.');
    expect(submitDecision(portalAccess('viewer'), adminOnly).badge).toBe('Admin');
  });

  it('opens an admin-only template for a developer but disables Submit, with the template reason', () => {
    const decision = submitDecision(portalAccess('developer'), adminOnly);
    expect(decision.canOpen).toBe(true);
    expect(decision.canSubmit).toBe(false);
    expect(decision.badge).toBe('Admin');
    expect(decision.tooltip).toBe(
      'Admin only. Deletes the shared Cuttlefish instance template for everyone. You can open the form and read it, but Submit is disabled for Developer. You are signed in as Developer. Ask a Horizon administrator for the Admin role.'
    );
  });

  it('explains a template role that has no reason of its own', () => {
    const decision = submitDecision(portalAccess('developer'), { requiredRole: 'admin' });
    expect(decision.tooltip).toContain('This template needs the Admin role.');
  });

  it('lets an admin submit an admin-only template and still shows its role', () => {
    expect(submitDecision(portalAccess('admin'), adminOnly)).toEqual({
      canOpen: true,
      canSubmit: true,
      badge: 'Admin',
      tooltip: '',
    });
  });

  it('refuses every caller when the template needs a role outside the role order', () => {
    const decision = submitDecision(portalAccess('admin'), { requiredRole: 'auditor' });
    expect(decision.canSubmit).toBe(false);
    expect(decision.canOpen).toBe(true);
    expect(decision.badge).toBe('Auditor');
  });

  it('ignores the template role while role checks are off', () => {
    const decision = submitDecision(portalAccess('viewer', { roleChecks: false }), adminOnly);
    expect(decision.canOpen).toBe(true);
    expect(decision.canSubmit).toBe(true);
    expect(decision.badge).toBe('Admin');
    expect(decision.tooltip).toBe('');
  });
});

describe('abortDecision', () => {
  const OWN = { owner: SUBJECT, startedBy: 'qa-developer' };
  const developer = () => portalAccess('developer', { subject: SUBJECT, name: 'qa-developer' });

  it('lets a developer abort only a workflow they own', () => {
    expect(abortDecision(developer(), OWN)).toEqual({
      allowed: true,
      tooltip: 'You started this workflow, so you can abort it. Request graceful stop.',
    });
    expect(abortDecision(developer(), { owner: 'other-subject', startedBy: 'alice' })).toEqual({
      allowed: false,
      badge: 'Admin',
      tooltip:
        'You can only abort workflows you started. This one was started by alice. Admins can abort any workflow.',
    });
  });

  it('matches the owner by token subject, not by the name shown in the table', () => {
    const decision = abortDecision(developer(), {
      owner: 'other-subject',
      startedBy: 'qa-developer',
    });
    expect(decision.allowed).toBe(false);
    expect(decision.tooltip).toContain('recorded under another account');
    expect(abortDecision(developer(), { owner: 'qa-developer' }).allowed).toBe(false);
  });

  it('says so when the workflow has no recorded owner', () => {
    for (const workflow of [undefined, {}, { owner: '  ', startedBy: 'alice' }]) {
      const decision = abortDecision(developer(), workflow);
      expect(decision.allowed).toBe(false);
      expect(decision.tooltip).toContain('no recorded owner');
    }
  });

  it('lets an admin abort someone else’s workflow', () => {
    const admin = portalAccess('admin', { subject: SUBJECT });
    expect(abortDecision(admin, { owner: 'other-subject', startedBy: 'alice' })).toEqual({
      allowed: true,
      tooltip: 'You can abort this workflow. Request graceful stop.',
    });
    expect(abortDecision(admin, undefined).allowed).toBe(true);
  });

  it('denies a viewer even for their own workflow', () => {
    const viewer = portalAccess('viewer', { subject: SUBJECT });
    const decision = abortDecision(viewer, { owner: SUBJECT });
    expect(decision.allowed).toBe(false);
    expect(decision.badge).toBe('Developer');
    expect(decision.tooltip).toContain('Developer only.');
  });

  it('allows any abort while role checks are off', () => {
    const viewer = portalAccess('viewer', { subject: SUBJECT, roleChecks: false });
    expect(abortDecision(viewer, { owner: 'other-subject' }).allowed).toBe(true);
  });

  it('waits while access is unknown', () => {
    expect(abortDecision(null, OWN)).toEqual({
      allowed: false,
      tooltip: 'Checking your access…',
    });
  });
});
