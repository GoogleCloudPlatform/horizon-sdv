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

# Pipeline AI review

Shared entrypoint and helpers for headless AI review from Jenkins and Argo.

| Script | Purpose |
|--------|---------|
| `run_ai_review.sh` | Orchestrator: hooks, Antigravity analysis, artifact move / post commands |
| `ai_review_environment.sh` | Shared env vars and `move_ai_review_artifacts` (source only) |
| `ai_review_storage.sh` | Upload review artifacts via `workloads/common/storage` |

Analysis is implemented by Antigravity today:

```text
workloads/common/agentic-ai/antigravity/run_agy_ai_review.sh
```

See [Antigravity AI review](../antigravity/README.md) and
[docs](../../../../docs/workloads/common/agentic-ai/ai-review.md).
