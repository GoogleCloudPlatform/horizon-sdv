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

# AI Review utility (AI Review utility)

Jenkins job that runs Antigravity AI review against user-provided artifacts. Supply a command to fetch artifacts (for example from GCS). Skills come from `workloads/common/agentic-ai/antigravity/skills/`.

## Parameters

- **GEMINI_ARTIFACTS_COMMAND** (required) – Command to populate the workspace with content to analyse (e.g. `gcloud storage cp -r gs://bucket/path/ .`). The job also unpacks `cuttlefish*.zip` under `test-results/cvd` and other result zips under `test-results/cts`.
- **AI_EXECUTION_TIMEOUT_MINUTES** – Maximum duration in minutes. Choices are `60`, `45`, `30`, `20`, `10`, `90`, and `120` (first choice `60`). When unset, the runner uses 60 minutes.

Job environment also carries **GEMINI_MODEL**, **GEMINI_PREVIEW_FEATURES**, and **GEMINI_LOCATION_GLOBAL** from seed.

## Artifacts

- `gemini-assist/*` – Analysis output (`agy_analysis_and_proposed_fix.md`).
- `traces/*.json` – Antigravity session trace.
- `gemini-client-error.zip` – Error report if the review fails hard.

## Offline analysis

Use this utility against archived artifacts from any pipeline — Build, CVD Launcher, CTS Execution — to analyse passes or failures without re-running the original job.

- **Pick your artifacts.** Set `GEMINI_ARTIFACTS_COMMAND` to fetch the archived workspace or `test-results/` of the run you want to investigate (success or failure). Examples:
  - `gcloud storage cp -r gs://${ANDROID_BUILD_BUCKET_ROOT_NAME}/Android/Tests/CVD_Launcher/<BUILD_NUMBER>/test-results/ .`
  - `gcloud storage cp -r gs://${ANDROID_BUILD_BUCKET_ROOT_NAME}/Android/Tests/CTS_Execution/<BUILD_NUMBER>/test-results/ .`

## See also

- Scripts: `workloads/common/agentic-ai/ai-review/` (`run_ai_review.sh`, `ai_review_environment.sh`, `ai_review_storage.sh`).
- Antigravity: `workloads/common/agentic-ai/antigravity/README.md`.
- Docs: [`docs/workloads/common/agentic-ai/ai-review.md`](../common/agentic-ai/ai-review.md).
