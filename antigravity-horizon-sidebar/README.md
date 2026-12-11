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

# Horizon Antigravity Plugin Manager (`antigravity-horizon-sidebar`)

Lightweight zero-dependency Antigravity sidebar and side panel (displayed as **Horizon** in Antigravity) for managing Horizon SDV agent plugins (`agent-plugins/`), switching between **Release** and **`main`**, installing the `horizon` and `gcloud` CLIs, and connecting private OEM plugin catalogs.

See the full documentation page for deep-link details, capabilities, and environment overrides: [`docs/workloads/common/agentic-ai/antigravity-horizon-sidebar.md`](../docs/workloads/common/agentic-ai/antigravity-horizon-sidebar.md).

## Quick Install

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

```bash
agy plugin install https://github.com/GoogleCloudPlatform/horizon-sdv/tree/main/antigravity-horizon-sidebar
```

For local development, run `agy plugin install ./antigravity-horizon-sidebar` or copy this folder to `~/.gemini/config/plugins/antigravity-horizon-sidebar/` and enable **Horizon Antigravity Plugin Manager** under **Plugins** in Antigravity.
