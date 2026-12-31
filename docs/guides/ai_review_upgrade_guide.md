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

# Upgrade Guide: Pipeline AI Review (Antigravity-only)

This guide explains operator actions when upgrading an existing Horizon SDV environment to the first release that decommissions Gemini CLI from pipeline AI Review (TAA-2541). Use it together with that release’s numbered upgrade guide, if there is one.

A release includes this change if pipeline charts expose `enableAiReview` (not `enableGeminiAiAssistant`) and the shared scripts live under `workloads/common/agentic-ai/ai-review/`.

## Table of Contents

- [Overview](#overview)
- [Section #1 - Re-seed Jenkins jobs](#section-1---re-seed-jenkins-jobs)
- [Section #2 - Update portal and webhook submit payloads](#section-2---update-portal-and-webhook-submit-payloads)
- [Section #3 - Rebuild CI images that installed gemini-cli](#section-3---rebuild-ci-images-that-installed-gemini-cli)
- [Section #4 - Verification](#section-4---verification)
- [Related documentation](#related-documentation)

---

## Overview

Pipeline AI Review always runs Antigravity. The Gemini CLI dual-runtime option, CLI-only prompts, and `@google/gemini-cli` installs on Android / OpenBSW / utilities CI builder images are removed. Cloud Workstations images are unchanged (separate ticket).

| Change | Action required |
| --- | --- |
| Jenkins parameters renamed: `ENABLE_GEMINI_AI_ASSISTANT` → `ENABLE_AI_REVIEW`, `GEMINI_ANALYSE_ON_SUCCESS` → `AI_REVIEW_ANALYSE_ON_SUCCESS`, `GEMINI_AI_EXECUTION_TIMEOUT_MINUTES` → `AI_EXECUTION_TIMEOUT_MINUTES`. Removed: `AI_REVIEW_RUNTIME`, `GEMINI_COMMAND_LINE`, `GEMINI_CLI_VERSION`, prompt/skills file parameters used only by the CLI path. | [Section #1](#section-1---re-seed-jenkins-jobs) |
| Portal / webhook parameters renamed: `enableGeminiAiAssistant` → `enableAiReview`, `geminiAnalyseOnSuccess` → `aiReviewAnalyseOnSuccess`, `geminiAiExecutionTimeoutMinutes` → `aiExecutionTimeoutMinutes`. Removed: `aiReviewRuntime`, `geminiCommandLine`, CLI version / prompt params. | [Section #2](#section-2---update-portal-and-webhook-submit-payloads) |
| Shared package path: `workloads/common/agentic-ai/gemini/` → `ai-review/`. | No action if jobs use the monorepo checkout at the new commit. |
| CI images no longer install `@google/gemini-cli`; Antigravity packages remain when AI review is enabled. | [Section #3](#section-3---rebuild-ci-images-that-installed-gemini-cli) |

Old parameter names are **not** accepted. A submit that still sends `enableGeminiAiAssistant` (or omits the new name while relying on a stale default) can silently skip AI review.

---

## Section #1 - Re-seed Jenkins jobs

After the platform deploys the new job DSLs:

1. Re-run Job DSL / seed for Android AAOS / ABFS builders, CTS Execution, CVD Launcher, OpenBSW BSW Builder, and Utilities AI Review.
2. Confirm each job shows **`ENABLE_AI_REVIEW`** (and for CTS/CVD, **`AI_REVIEW_ANALYSE_ON_SUCCESS`**) instead of the old Gemini names.
3. Update any freestyle or scripted callers that export the old environment variable names.

---

## Section #2 - Update portal and webhook submit payloads

Update saved Portal forms, Horizon API / CLI scripts, and Argo Events webhook bodies:

| Old | New |
| --- | --- |
| `enableGeminiAiAssistant` | `enableAiReview` (`"true"` / `"false"`) |
| `geminiAnalyseOnSuccess` | `aiReviewAnalyseOnSuccess` (`"true"` / `"false"`) |
| `geminiAiExecutionTimeoutMinutes` | `aiExecutionTimeoutMinutes` |
| `aiReviewRuntime`, `geminiCommandLine`, `geminiCliVersion`, CLI prompt params | Remove |

`enableAiReview` and `aiReviewAnalyseOnSuccess` are enum-constrained in the WorkflowTemplates.

---

## Section #3 - Rebuild CI images that installed gemini-cli

Rebuild and push Android / OpenBSW / utilities builder images that previously installed `@google/gemini-cli`. Images built with **`ENABLE_AI_REVIEW=true`** must include Antigravity (`google-antigravity`) and must not require the CLI package for AI Review.

Cloud Workstations images that still install Gemini CLI for IDE use are out of scope for this cutover.

---

## Section #4 - Verification

- Submit an AAOS (or ABFS) build with **`enableAiReview=true`**, force a failure, and confirm the **`ai-review`** step runs Antigravity and uploads `gemini-assist/` / `traces/`.
- Submit CTS or CVD with the new success-path flag only if you intend success-path review; confirm old `geminiAnalyseOnSuccess` bodies no longer enable it.
- OpenBSW smoke test: AI review step has no `AI_REVIEW_RUNTIME` / `GEMINI_COMMAND_LINE` env.

---

## Related documentation

- [AI Review](../workloads/common/agentic-ai/ai-review.md)
- [AAOS Builder](../workloads/android/builds/aaos_builder.md)
- [Workload usage](../workloads/guides/workload_usage.md)
