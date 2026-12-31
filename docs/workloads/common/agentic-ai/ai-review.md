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

# AI review

Shared Antigravity-based AI review for Jenkins and Argo. Package root: `workloads/common/agentic-ai/ai-review/`. Skills and harness: `workloads/common/agentic-ai/antigravity/`. See [Antigravity AI review](../../../../workloads/common/agentic-ai/antigravity/README.md).

## Entrypoint

**`workloads/common/agentic-ai/ai-review/run_ai_review.sh`** — same contract for Argo (**aaos-builder** inline **`ai-review`**, **cvd-launcher**, **cts-execution**), Jenkins (AAOS, ABFS, OpenBSW, **`gemini_ai_assistant`**), and CVD/CTS (**`cvdPipeline.groovy`**).

Callers set **`PIPELINE_REPO_ROOT`** (or **`WORKSPACE`** / **`REPO_ROOT`**), **`GEMINI_*`**, **`CLOUD_*`**, optional **`GEMINI_HOOK_DIR`** / **`GEMINI_HOOK_PROFILE`**, optional **`GEMINI_ARTIFACTS_COMMAND`** / **`GEMINI_POST_REVIEW_COMMAND`**, and **`GEMINI_SKIP_MOVE_ARTIFACTS`** when outputs already live under **`WORKSPACE`**.

| Script | Purpose |
|--------|---------|
| `run_ai_review.sh` | Orchestrator: optional staging command, pre/post hooks, Antigravity analysis, artifact move / post commands |
| `ai_review_environment.sh` | Shared env vars and `move_ai_review_artifacts` (source only) |
| `ai_review_storage.sh` | Upload review artifacts via `workloads/common/storage` |

CVD/CTS Argo first run **`gemini_argo_prepare_staging.sh`** on PVC **`gemini-test-results`**, then **`ai-review`** with **`GEMINI_SKIP_MOVE_ARTIFACTS=1`**.

## Key environment variables

- **PIPELINE_REPO_ROOT** / **WORKSPACE** / **REPO_ROOT** – Monorepo root; **`PIPELINE_REPO_ROOT`** preferred in Argo, **`WORKSPACE`** in Jenkins.
- **GEMINI_ANALYSIS_PATH** – Working directory for analysis (default `/workspace`).
- **GEMINI_HOOK_DIR**, **GEMINI_HOOK_PROFILE** – Optional pre/post hooks (AAOS: profile **`aaos`**; CVD/CTS: **`cvd`** / **`cts`**).
- **GEMINI_ARTIFACTS_COMMAND** – Optional shell snippet eval’d at the start (e.g. unpack logs).
- **GEMINI_POST_REVIEW_COMMAND** – Optional snippet after move / cleanup (e.g. **`ai_review_storage.sh`**).
- **GEMINI_SKIP_MOVE_ARTIFACTS** – Set to **`1`** to skip artifact move when outputs are already under **`WORKSPACE`**.
- **AI_EXECUTION_TIMEOUT_MINUTES** – Minutes for the review (default **`60`**). Jenkins choices: **`60`**, **`45`**, **`30`**, **`20`**, **`10`**, **`90`**, **`120`**.
- **GEMINI_MODEL** – Model for Antigravity (empty: SDK default).
- **GEMINI_PREVIEW_FEATURES**, **GEMINI_LOCATION_GLOBAL** – Vertex / location flags.
- **GEMINI_ARTIFACT_PATH** – Directory for analysis output (default `gemini-assist`).
- **ENABLE_AI_REVIEW** – Job/chart switch to run AI review on failure (and optionally on success where supported).

## Outputs

- **`gemini-assist/`** – Markdown analysis and proposed fixes (assistive only; verify before applying).
- **`traces/*.json`** – Local agent traces (also Cloud Logging when project is set).
- **`gemini-client-error.zip`** – Present only when the review fails hard; pipelines archive it when present.

## Known issues

### Model pinning and preview features

Pin with **`GEMINI_MODEL`**. For preview models, set **`GEMINI_LOCATION_GLOBAL=true`** and **`GEMINI_PREVIEW_FEATURES=true`**. Recommended: `GEMINI_MODEL=gemini-3.8-flash` with both flags true.

### Model output quality

Suggestions in **`gemini-assist/`** can be incomplete or wrong for your tree. Treat them as triage starting points, not a substitute for engineer review.
