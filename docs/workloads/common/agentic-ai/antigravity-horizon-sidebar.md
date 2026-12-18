<!-- Copyright 2026 Google LLC

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

        http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License. -->

# Horizon Extension for Antigravity (`antigravity-horizon-sidebar`)

The **Horizon** extension (`antigravity-horizon-sidebar`) adds a lightweight sidebar and side panel to **Google Antigravity** for browsing, installing, updating, and uninstalling Horizon SDV agent plugins (`agent-plugins/`), managing the `horizon` and `gcloud` CLIs, and connecting private OEM plugin catalogs — all from one place.

## Install in Antigravity

### Option 1 — Open in Antigravity (Desktop Deep Link)

Click the button below from any rendered docs site, Developer Portal, or local Markdown viewer to launch Google Antigravity Desktop with the installation prompt pre-filled:

<a href="antigravity://open?prompt=Install%20the%20Horizon%20sidebar%20extension%20for%20Antigravity%20from%20https%3A%2F%2Fgithub.com%2FGoogleCloudPlatform%2Fhorizon-sdv%2Ftree%2Fmain%2Fantigravity-horizon-sidebar%20via%20agy%20plugin%20install%20or%20into%20~%2F.gemini%2Fconfig%2Fplugins%2Fantigravity-horizon-sidebar.">
  <picture>
    <source
      media="(prefers-color-scheme: dark)"
      srcset="https://antigravity.google/assets/image/buttons/open_dark_32.svg"
    />
    <source
      media="(prefers-color-scheme: light)"
      srcset="https://antigravity.google/assets/image/buttons/open_light_32.svg"
    />
    <img
      height="32"
      alt="Open in Antigravity"
      src="https://antigravity.google/assets/image/buttons/open_dark_32.svg"
    />
  </picture>
</a>

> [!NOTE]
> GitHub's web Markdown renderer strips custom `antigravity://` URL schemes from clickable links. If you are viewing this page directly on `github.com`, use **Option 2 (Antigravity Web)**, copy the raw desktop deep link below into your browser address bar, or run **Option 3 (CLI)**.

**Raw Desktop Deep Link (`antigravity://`):**

```text
antigravity://open?prompt=Install%20the%20Horizon%20sidebar%20extension%20for%20Antigravity%20from%20https%3A%2F%2Fgithub.com%2FGoogleCloudPlatform%2Fhorizon-sdv%2Ftree%2Fmain%2Fantigravity-horizon-sidebar%20via%20agy%20plugin%20install%20or%20into%20~%2F.gemini%2Fconfig%2Fplugins%2Fantigravity-horizon-sidebar.
```

### Option 2 — Open in Antigravity Web (Clickable on GitHub)

Works directly from `github.com` and opens the pre-filled install prompt in Antigravity Web:

<a href="https://antigravity.google.com/remote?q=Install%20the%20Horizon%20sidebar%20extension%20for%20Antigravity%20from%20https%3A%2F%2Fgithub.com%2FGoogleCloudPlatform%2Fhorizon-sdv%2Ftree%2Fmain%2Fantigravity-horizon-sidebar%20via%20agy%20plugin%20install%20or%20into%20~%2F.gemini%2Fconfig%2Fplugins%2Fantigravity-horizon-sidebar." target="_blank" rel="noopener noreferrer">
  <picture>
    <source
      media="(prefers-color-scheme: dark)"
      srcset="https://antigravity.google/assets/image/buttons/open_dark_32.svg"
    />
    <source
      media="(prefers-color-scheme: light)"
      srcset="https://antigravity.google/assets/image/buttons/open_light_32.svg"
    />
    <img
      height="32"
      alt="Open in Antigravity"
      src="https://antigravity.google/assets/image/buttons/open_dark_32.svg"
    />
  </picture>
</a>

### Option 3 — Antigravity CLI (`agy`) or Local Copy

```bash
agy plugin install https://github.com/GoogleCloudPlatform/horizon-sdv/tree/main/antigravity-horizon-sidebar
```

Or from a local `horizon-sdv` checkout:

```bash
agy plugin install ./antigravity-horizon-sidebar
```

Once installed, enable **Horizon Antigravity Plugin Manager** under **Plugins** in Antigravity. It appears as **Horizon** in both the left navigation **Extensions** sidebar and the conversation toolbar.

---

## Features

- **Live Catalog & Release / `main` Toggle**: Discovers all plugins under `GoogleCloudPlatform/horizon-sdv/agent-plugins` directly from GitHub with per-ref caching and automatic offline fallback. Switch between the latest `HORIZON_RELEASE_*` tag (for example `HORIZON_RELEASE_5.0.0`) and `main` with a single toggle; already-installed plugins from the other channel are flagged with a 1-click **Switch to Release / Switch to main** action.
- **In-Panel Approval Dialog & Direct Install**: Installing, updating, or uninstalling plugins opens a confirmation dialog showing the exact source and target directory (`~/.gemini/config/plugins/<slug>`). On approval, the extension installs via `agy plugin install` or atomically downloads/copies files directly — no chat turn required.
- **Quick-Launch Skills & Starter Prompts**: Expanding any installed plugin card lists its skills and exposes 1-click starter prompt chips (`suggestedPrompts` from `plugin.json`) that dispatch into the active chat or start a new conversation.
- **Workspace-Aware Recommendations**: Inspects open workspace root markers (`Android.bp`, `*.pftrace`, OpenBSW `CMakeLists.txt`, `Cargo.toml` / C++, Horizon SDV configs) and floats matching plugins to the top with a **Recommended** badge.
- **Environment Readiness & CLI Installers (`Env` Strip)**: Checks `horizon auth whoami` and the active `gcloud` project, provides 1-click copyable login / project / `PATH` commands, and lets you install or update the **Horizon CLI** (`~/.local/bin/horizon`) and **Google Cloud CLI / SDK** (`~/google-cloud-sdk`) directly through the same approval dialog without `sudo`.
- **Additional / Private Catalog Sources (`Sources` Strip)**: Add private GitHub forks/repos, internal Git URLs (`https://git.corp/...`, `git@host:org/repo.git`), or local plugin directories alongside the official Horizon catalog without forking the sidebar. Private repositories transparently reuse local SSH keys, your `git` credential helper, or `GITHUB_TOKEN`/`GH_TOKEN`.

---

## Optional Environment Overrides

| Variable | Purpose | Default |
|---|---|---|
| `HORIZON_PLUGINS_REPO` | GitHub `owner/repo` for the official catalog | `GoogleCloudPlatform/horizon-sdv` |
| `HORIZON_PLUGINS_REF` | Branch ref for the `main` channel | `main` |
| `HORIZON_PLUGINS_RELEASE_REF` | Pin a specific tag for the `Release` channel | Auto-resolved latest `HORIZON_RELEASE_*` tag |
| `HORIZON_PLUGINS_INSTALL_DIR` | Target directory for plugin installs | `~/.gemini/config/plugins` |
| `HORIZON_EXTRA_SOURCES` | Comma-separated list or JSON array of enterprise/OEM catalog sources | *(none)* |
| `HORIZON_CLI_BIN_DIR` | Target user directory for installing the `horizon` binary | `~/.local/bin` |
| `HORIZON_GCLOUD_INSTALL_DIR` | Parent directory for installing `google-cloud-sdk` | `~` |
| `GITHUB_TOKEN` / `GH_TOKEN` | Optional in-memory bearer token for private `github.com` API fetches | *(none; falls back to `git` SSH / credential helper)* |

---

## Security & Privacy Notes

- **Explicit confirmation**: Every plugin or CLI mutation requires clicking **Allow & Install / Update / Uninstall** inside the in-panel dialog.
- **Sandbox setting**: Because direct installation writes to `~/.gemini/config/plugins/`, `~/.local/bin/`, and `~/google-cloud-sdk/`, `sidecar.json` sets `"sandbox": { "disable_sandbox": true }`, which triggers Antigravity's one-time permission review when first enabling the extension.
- **Credential hygiene**: The sidecar never reads `~/.config/horizon/token.json`, never persists tokens, rejects embedded credentials in Git URLs, and blocks path traversal and symlinks in downloaded plugin packages.

## References

- Extension source: [`antigravity-horizon-sidebar/`](../../../../antigravity-horizon-sidebar/)
- Agent plugins catalog & CLI setup: [`agent-plugins/SETUP.md`](../../../../agent-plugins/SETUP.md)
- Horizon CLI documentation: [`docs/architecture/03_horizon-cli.md`](../../../architecture/03_horizon-cli.md)
- Antigravity workstation images: [`docs/workloads/common/agentic-ai/antigravity.md`](./antigravity.md)
- Official Antigravity button assets: [antigravity.google/press](https://antigravity.google/press/)
