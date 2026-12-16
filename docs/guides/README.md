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

# Horizon SDV guides

<a id="upgrade-guides"></a>

## Upgrade guides

Use these when moving between documented releases on an existing environment (not greenfield installs).

| From | To | Guide |
|------|-----|--------|
| 3.0.0 | 3.1.0 | [upgrade_guide_3_0_0_to_3_1_0.md](upgrade_guide_3_0_0_to_3_1_0.md) |
| 3.1.0 | 4.0.0 | [upgrade_guide_3_1_0_to_4_0_0.md](upgrade_guide_3_1_0_to_4_0_0.md) |
| 4.0.0 | 4.1.0 | [upgrade_guide_4_0_0_to_4_1_0.md](upgrade_guide_4_0_0_to_4_1_0.md) |
| 4.1.0 | 4.2.0 | [upgrade_guide_4_1_0_to_4_2_0.md](upgrade_guide_4_1_0_to_4_2_0.md) |
| 4.2.0 | 4.3.0 | [upgrade_guide_4_2_0_to_4_3_0.md](upgrade_guide_4_2_0_to_4_3_0.md) |
| 4.3.0 | 5.0.0 | [upgrade_guide_4_3_0_to_5_0_0.md](upgrade_guide_4_3_0_to_5_0_0.md) |
| 5.0.0 | 5.0.1 | [upgrade_guide_5_0_0_to_5_0_1.md](upgrade_guide_5_0_0_to_5_0_1.md) |
| 5.0.0 | 5.1.0 | [upgrade_guide_5_0_0_to_5_1_0.md](upgrade_guide_5_0_0_to_5_1_0.md) |
| existing | provider pins | [upgrade_guide_terraform_provider_pins.md](upgrade_guide_terraform_provider_pins.md) |

<a id="feature-upgrade-guides"></a>

### Feature upgrade guides

Use these when you upgrade to the first release that includes the feature, together with that release's upgrade guide.

| Feature | Guide |
|---------|-------|
| Role-based access control (RBAC): roles, role checks and default users per role | [rbac_upgrade_guide.md](rbac_upgrade_guide.md) |
| Pipeline AI Review: Antigravity-only; rename enable/timeout parameters; remove Gemini CLI dual-runtime | [ai_review_upgrade_guide.md](ai_review_upgrade_guide.md) |

<a id="component-migrations"></a>

## Component migrations

Use these when a platform component moves version inside a release and the data has to be kept.

| Component | From | To | Guide |
|-----------|------|----|-------|
| Gerrit | 3.11.1 | 3.14.2 | [gerrit_3_11_1_to_3_14_2_migration.md](gerrit_3_11_1_to_3_14_2_migration.md) |

<a id="maintenance-guides"></a>

## Maintenance & security guides

Use these for ongoing maintenance on an existing environment, independent of release-to-release moves.

| Topic | Guide |
|-------|-------|
| Remediating scanner-flagged OS packages in container images (version-bump and code-change paths, plus how to test) | [container_image_security_upgrade_guide.md](container_image_security_upgrade_guide.md) |

Greenfield deployment: [deployment_guide.md](../deployment_guide.md).
