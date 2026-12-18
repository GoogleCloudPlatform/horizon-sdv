<!-- Copyright 2026 Google LLC

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

        https://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License. -->

# Horizon SDV Agent Plugins

This directory contains the central, domain-specific AI plugins for the Horizon SDV project (e.g., AAOS, OpenBSW). These plugins equip the Antigravity AI agent with the necessary rules, skills, and tools to autonomously debug pipelines, analyze test results, and propose code fixes.

## 🚀 Installation (For Developers & IDE Users)

> [!TIP]
> Prefer a graphical sidebar? Install the **[Horizon Extension for Antigravity](../docs/workloads/common/agentic-ai/antigravity-horizon-sidebar.md)** (`antigravity-horizon-sidebar`) to browse, install, switch between Release and `main`, and manage Horizon plugins directly inside Antigravity.

If you are working on a local Cloud Workstation or directly in your IDE, the easiest way to load a plugin is via the official Antigravity CLI.

Use the `agy plugin install` command and point it to the GitHub repository URL of the specific plugin.

**Syntax:**
```bash
agy plugin install https://github.com/<org>/<repo>/tree/<branch>/agent-plugins/<plugin-name>
```

**Example:**
```bash
agy plugin install https://github.com/googlecloudplatform/horizon-sdv/tree/main/agent-plugins/aaos-platform
```

This will automatically clone and register the plugin, apply its global guardrails (`rules/AGENTS.md`), load all its skills, and start any bundled FastMCP Python tools in the background.

---

## 💻 Python SDK Usage (For CI/CD & Headless Execution)

If you are running these skills programmatically in a CI/CD pipeline (e.g., Argo Workflows) using the Antigravity Python SDK, you do not need to use the CLI installation.

Instead, you can inject the specific skills directly into your `LocalAgentConfig` by pointing to the plugin's `skills` folder:

```python
from antigravity import LocalAgentConfig, Agent

# Load the skills directly from the specific plugin folder
config = LocalAgentConfig(
    skills_paths=["/path/to/horizon-sdv/agent-plugins/<plugin-name>/skills"]
)

agent = Agent(config=config)

# Trigger the agent autonomously
response = agent.run("Analyze the latest pipeline failure.")
```
