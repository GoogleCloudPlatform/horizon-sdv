<!-- Copyright (c) 2026 Accenture, All Rights Reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

        http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License. -->

# Upgrade Guide: Role-Based Access Control (RBAC)

This guide explains how to upgrade an existing Horizon SDV environment to the first release that includes role-based access control (RBAC) for the Developer Portal, Horizon API, Horizon CLI and Module Manager: what to prepare before the upgrade, and what changes for users once you upgrade. Use it together with the upgrade guide for that release, if there is one.

A release includes RBAC if `terraform/env/variables.tf` defines `sdv_enable_role_checks`. If the release your environment runs already defines it, this guide does not apply.

## Table of Contents

- [Overview](#overview)
- [Section #1 - Before the upgrade: prepare for role checks](#section-1---before-the-upgrade-prepare-for-role-checks)
- [Section #2 - Changes that apply on upgrade](#section-2---changes-that-apply-on-upgrade)
  - [Section #2a - Sign in again](#section-2a---sign-in-again)
  - [Section #2b - Argo CD and Grafana are for administrators only](#section-2b---argo-cd-and-grafana-are-for-administrators-only)
  - [Section #2c - Submitter comes from the token](#section-2c---submitter-comes-from-the-token)
  - [Section #2d - Destructive options are separate templates](#section-2d---destructive-options-are-separate-templates)
  - [Section #2e - Module Manager and the workflow webhook are closed to other callers](#section-2e---module-manager-and-the-workflow-webhook-are-closed-to-other-callers)
- [Section #3 - Align terraform.tfvars](#section-3---align-terraformtfvars)
- [Section #4 - Upgrade and check role checks](#section-4---upgrade-and-check-role-checks)
- [Related documentation](#related-documentation)

---

## Overview

RBAC adds three roles, viewer, developer and admin, driven by the Keycloak groups `viewers`, `developers` and `administrators`. The roles, groups and client roles are described in [Deployment Guide - Section #3k](../deployment_guide.md#section-3k---developer-portal-and-horizon-api-access-via-keycloak-groups).

**Role checks are on after the upgrade.** The new Terraform variable `sdv_enable_role_checks` defaults to `true`, so from the first deployment of a release with RBAC every user gets the access of their role. Prepare users and pipelines first, as in [Section #1](#section-1---before-the-upgrade-prepare-for-role-checks). Setting the variable to `false` keeps role checks off for a transition period; that option is deprecated and is removed in the next major Horizon release.

The changes in [Section #2](#section-2---changes-that-apply-on-upgrade) close security gaps and apply whether role checks are on or off.

| Change | Action required |
| --- | --- |
| Role checks are on: users in no group lose write access, and Admin-only templates return `403` for `horizon-api-ci`. | [Section #1](#section-1---before-the-upgrade-prepare-for-role-checks), before the upgrade. |
| Horizon API, Module Manager and the Developer Portal proxy accept only tokens with `horizon-api` in the `aud` claim. | [Section #2a](#section-2a---sign-in-again). Every user signs in again once. |
| Argo CD and Grafana accept only `administrators`. | [Section #2b](#section-2b---argo-cd-and-grafana-are-for-administrators-only). Add users who still need them to `administrators`. |
| Horizon API sets the submitter from the token and ignores `submittedBy` and `X-Horizon-Submitted-By` from the client. | [Section #2c](#section-2c---submitter-comes-from-the-token). Integrations that submit on behalf of a user need `impersonate`. |
| Deleting a shared instance template or builder image, refreshing SSH keys on a Cuttlefish instance template, and changing ABFS Spanner backup schedules, are separate templates. | [Section #2d](#section-2d---destructive-options-are-separate-templates). Update pipelines that pass `delete=true` or `updateSshAuthorizedKeys`. |
| Module Manager accepts calls only from the Developer Portal, and the workflow webhook only from Horizon API and Argo Events, even with `sdv_enable_network_policies = false`. | [Section #2e](#section-2e---module-manager-and-the-workflow-webhook-are-closed-to-other-callers). Move other in-cluster callers to the portal proxy or Horizon API. |
| New `terraform.tfvars` keys `sdv_enable_role_checks` (default `true`) and the optional default users per role. | [Section #3](#section-3---align-terraformtfvars). |

---

## Section #1 - Before the upgrade: prepare for role checks

Once a release with RBAC is deployed, users get the access of their role. Prepare the following first. The Keycloak groups already exist before RBAC, so do this before you run the deployment script.

**Users in no group lose write access.** A signed-in user in neither `developers` nor `administrators` is a viewer: they can no longer submit, abort or delete workflows, or change modules and portal settings. Add every user who submits or aborts workflows to `developers`, and every user who manages modules or portal settings to `administrators`, as in [Deployment Guide - Section #3k](../deployment_guide.md#section-3k---developer-portal-and-horizon-api-access-via-keycloak-groups).

**Admin-only templates return `403` for `horizon-api-ci`.** The service account has the `developer` client role. The following templates require `admin`, so a pipeline that submits them with `horizon-api-ci` is refused unless the service account is granted `admin` ([Deployment Guide - Service Accounts](../deployment_guide.md#service-accounts)). The client role exists only after the upgrade, so grant it right after the deployment, and grant it only where a pipeline genuinely needs it.

| Module | Admin-only templates |
| --- | --- |
| `workloads-android` | `cf-instance-template-x86-delete`, `cf-instance-template-arm64-delete`, `aaos-builder-runtime-image-delete`, `abfs-builder-runtime-image-delete`, `cf-instance-template-x86-update-ssh-keys`, `cf-instance-template-arm64-update-ssh-keys` |
| `remotive-topology` | `remotive-instance-template-delete`, `remotive-builder-image` |
| `abfs-data` | `abfs-license-import`, `abfs-license-clear`, `abfs-spanner-backup-schedule-manage` |
| `openbsw` | `openbsw-builder-image`, `openbsw-delete-mtkc-testbench` |
| `cloud-workstations` | `cws-create-config`, `cws-update-config`, `cws-delete-config`, `cws-admin-create-workstation`, `cws-admin-delete-workstation`, `cws-admin-get-workstation`, `cws-admin-list-workstations`, `cws-admin-add-workstation-users`, `cws-admin-remove-workstation-users` |

Every other exposed template requires `developer`. The catalog is the source of truth: `requiredRole` in `horizon catalog get --output json`, and the Admin badge on the template card in the Developer Portal.

**Workflows from before the upgrade can only be aborted by an admin.** They have no owner taken from a token, so a developer cannot abort them as their own.

If users or pipelines cannot be ready in time, set `sdv_enable_role_checks = false` for the upgrade, see [Section #3](#section-3---align-terraformtfvars), and turn role checks on once they are.

---

## Section #2 - Changes that apply on upgrade

### Section #2a - Sign in again

Horizon API, Module Manager and the Developer Portal proxy now reject tokens that were not issued for Horizon API: the token's `aud` claim must contain `horizon-api`. Tokens issued before the upgrade do not have it, so they get `401` until they are replaced.

- **Developer Portal:** sign out and sign in again once.
- **Horizon CLI:** run `horizon auth login --device` again. CI that signs in with client credentials (`KEYCLOAK_CLIENT_SECRET`) needs no action: it gets a token with the new audience once its cached token expires.
- **Swagger UI (Tools > Horizon API):** automatically uses your signed-in Developer Portal session token once you sign in again.

### Section #2b - Argo CD and Grafana are for administrators only

Argo CD no longer gives every signed-in user read-only access, and no longer maps the `viewers` group. Grafana maps only `administrators` and refuses everyone else. Users in `viewers` or in no group lose access to both.

Add every user who still needs Argo CD or Grafana to `administrators`, as in [Deployment Guide - Section #3f](../deployment_guide.md#section-3f---argo-cd-access-via-keycloak-groups). On the Developer Portal landing page, Argo Workflows has moved from the Admin applications to the Developer applications. It opens for `developers` and `administrators`, but `developers` now have read-only access there: they can view workflows, templates and logs, and no longer submit, resubmit, stop or delete runs from the Argo Workflows UI. They do that from the Developer Portal, the Horizon CLI or Horizon API, where the role checks apply.

### Section #2c - Submitter comes from the token

Horizon API sets the `submittedBy` parameter to the caller's `preferred_username` and records the token subject as the workflow owner. A `submittedBy` parameter or `X-Horizon-Submitted-By` header sent by the client is ignored. The Cloud Workstations user templates and the private MTK Connect benches are therefore scoped to the signed-in user.

An integration that submits on behalf of a named user, for example a pipeline that attributes a run to the person who triggered it, needs a service account with the `horizon-api` client role `impersonate`. No account has it by default. See [Deployment Guide - Service Accounts](../deployment_guide.md#service-accounts) to grant it.

### Section #2d - Destructive options are separate templates

A role applies to a whole workflow template, so destructive options moved into their own templates:

| Before | After |
| --- | --- |
| `cf-instance-template-x86` or `cf-instance-template-arm64` with `delete=true` | `cf-instance-template-x86-delete` or `cf-instance-template-arm64-delete` |
| `cf-instance-template-x86` or `cf-instance-template-arm64` with `updateSshAuthorizedKeys=true` | `cf-instance-template-x86-update-ssh-keys` or `cf-instance-template-arm64-update-ssh-keys` |
| `remotive-instance-template` with `delete=true` | `remotive-instance-template-delete` |
| `abfs-spanner-backup-schedule` with `backupScheduleAction` `CREATE`, `UPDATE` or `DELETE` | `abfs-spanner-backup-schedule-manage`. `abfs-spanner-backup-schedule` only lists schedules. |

The create templates no longer accept `delete`, and the Cuttlefish create templates no longer accept `updateSshAuthorizedKeys`. Horizon API rejects a submit with either parameter with `400`. Update Horizon CLI scripts and other integrations that submit these templates. Jenkins jobs still use `DELETE=true`.

### Section #2e - Module Manager and the workflow webhook are closed to other callers

Two NetworkPolicies are now applied whether `sdv_enable_network_policies` is `true` or `false`, because neither service would otherwise be protected by the role checks:

- **Module Manager** (`allow-module-manager-ingress` in the `module-manager` namespace, `<env>-module-manager` on a sub-environment): port `8082` accepts only the environment's own Developer Portal pods. Kubelet health probes on port `8081` still reach it from the node subnets.
- **Workflow webhook** (`allow-webhook-ingress` in the `argo-events` namespace): the webhook EventSource on port `12000` accepts only pods in the `argo-events` and `horizon-api` namespaces. Before, this policy was applied only with network policies on.

Module Manager also requires a token on every endpoint, including `/openapi.json`.

If a script, job or tool inside the cluster calls Module Manager or posts to the webhook directly, it stops working after the upgrade. Change it to go through the Developer Portal proxy (`/api/mm/`) or Horizon API (the `horizon` CLI, or `POST /v1/modules/{module}/workflowTemplates/{template}/submit`) with a token, so the role checks apply to it.

---

## Section #3 - Align terraform.tfvars

RBAC adds the following optional keys to `terraform/env/terraform.tfvars`. Leave them out to keep the defaults.

```hcl
# Role checks, on by default. Setting false is deprecated and removed in the next major release.
sdv_enable_role_checks = true

# One default user per role, off by default.
sdv_keycloak_create_default_users       = false
sdv_keycloak_default_admin_username     = "horizon-default-admin"
sdv_keycloak_default_admin_password     = "<temporary password>"
sdv_keycloak_default_developer_username = "horizon-default-developer"
sdv_keycloak_default_developer_password = "<temporary password>"
sdv_keycloak_default_viewer_username    = "horizon-default-viewer"
sdv_keycloak_default_viewer_password    = "<temporary password>"
```

With `sdv_keycloak_create_default_users = true`, the deployment creates the three users in the `horizon` realm of the main environment and every sub-environment, each in its group and with a temporary password. Existing users are not touched. See [Deployment Guide - Default Users](../deployment_guide.md#default-users).

---

## Section #4 - Upgrade and check role checks

1. Run the deployment script, see [Deployment Guide - Section #2d](../deployment_guide.md#section-2d---run-the-deployment-script). The role checks setting applies to the main environment and every sub-environment.
2. Grant `admin` to the service accounts that need it, see [Section #1](#section-1---before-the-upgrade-prepare-for-role-checks).
3. Check the result as a developer and as an admin, after signing in again:

   ```bash
   horizon auth status
   ```

   The output contains `Role checks: enabled`, your role, and which capabilities are allowed. In the Developer Portal, the role chip next to your username opens **Your access** with the same information.

If you deployed with `sdv_enable_role_checks = false`, set it to `true` once users and pipelines are ready, and run the deployment script again.

---

## Related documentation

- [Deployment Guide - Section #3k - Developer Portal and Horizon API Access via Keycloak Groups](../deployment_guide.md#section-3k---developer-portal-and-horizon-api-access-via-keycloak-groups)
- [Horizon Portal - Roles and access](../architecture/02_horizon-portal.md#roles-and-access)
- [Interfaces](../architecture/06_interfaces.md): minimum role per endpoint, the `403` body and `GET /v1/me`
- [How to create a new module - Who may submit an exposed template](../architecture/05_creating-modules.md#2-who-may-submit-an-exposed-template)
- [Horizon SDV guides](README.md): the release-to-release upgrade guides
