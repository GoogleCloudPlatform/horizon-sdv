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

# Horizon CLI

The Horizon CLI (`horizon`) runs Horizon workflows from a terminal or a pipeline. It is a thin client for the Horizon API: every command maps to an API call, so the CLI sees the same catalog and the same runs as the [Developer Portal](02_horizon-portal.md). Use it when a script, a CI job or a person at a terminal needs to submit a workflow and collect its logs and artifacts without a browser.

The CLI only works with modules that are enabled and that expose workflow templates. To learn how modules expose templates, see [Horizon modules overview](01_overview.md) and [How to create a new module](05_creating-modules.md#expose-label-catalog-and-portal-links).

Replace placeholder values (marked with `<...>`) with your environment-specific values before running any command on this page.

## Table of Contents

- [Basic sequence of operations](#basic-sequence-of-operations)
- [Installation](#installation)
- [Quick Start](#quick-start)
- [Configuration and sign-in](#configuration-and-sign-in)
- [Command reference](#command-reference)
- [Uninstall](#uninstall)
- [Appendix: Build from source](#appendix-build-from-source)

## Basic sequence of operations

Most sessions follow the same order. Each step depends on the one before it:

1. **Install the CLI.** Download the binary from **Tools → Horizon CLI** in the Developer Portal. Check it with `horizon version`.
2. **Point it at your cluster.** Set `HORIZON_DOMAIN`, or pass `--domain` on each command.
3. **Sign in.** Run `horizon auth login --device --write-config` once. The token is cached and refreshed automatically, so you don't need to sign in again for each command.
4. **Find a template.** Run `horizon catalog get` to see which templates enabled modules expose, and which parameters each one takes. You can only submit what the catalog lists.
5. **Submit a run.** Run `horizon workflow submit` with a module, a template and a JSON object of parameters. The CLI prints the generated workflow name, which every later command needs.
6. **Follow the run.** Use `horizon workflow logs <name>` to stream its output, or `horizon workflow wait <name>` to block until it finishes.
7. **Inspect the result.** Use `horizon workflow show <name>` to see the phase, archived logs and output artifacts.
8. **Collect artifacts.** Use `horizon workflow download-artifact <name> <artifact>` to download a file or get a signed URL.
9. **Tidy up.** Use `abort` to stop a run that's still going, `delete` to remove a finished run, and `horizon auth logout` to clear your cached token.

The CLI keeps no local state about workflows. You pass the workflow name from step 5 to every later command, so any terminal or CI step can pick up a run another one started.

In a pipeline, you can combine steps 5 to 7 into one blocking command:

```bash
horizon workflow submit --module <module> --template <template> \
  --params-json '<json>' --wait --logs
```

`--wait` makes the command exit only when the run finishes, and `--logs` streams the output while it waits. The exit code reflects the outcome, so the pipeline step passes or fails with the workflow:

| Exit code | Meaning |
|---|---|
| `0` | The workflow succeeded. |
| `1` | The workflow failed or errored, or the CLI hit an error (including a usage or argument error). |
| `2` | The workflow was aborted. |

## Installation

The CLI is built as part of every Horizon deployment, and the binaries are published in the Developer Portal. Download the binary that matches your cluster from there. That way the CLI version always matches the Horizon API it talks to. If you need to build it yourself, see [Appendix: Build from source](#appendix-build-from-source).

### Download from the Developer Portal

Sign in to the Developer Portal and open **Tools → Horizon CLI**. The page offers a ready-to-run binary built for your cluster, so you don't need a Go toolchain. It shows the CLI version and build date, a **Download for** button for the platform your browser runs on, and a table of every published binary with its SHA-256 checksum. The [Horizon Portal guide](02_horizon-portal.md#horizon-cli) describes the page itself.

Published platforms:

| OS | Arch | File |
| --- | --- | --- |
| linux | amd64 | `horizon` |
| linux | arm64 | `horizon` |
| darwin (macOS) | arm64 | `horizon` |
| windows | amd64 | `horizon.exe` |

To install:

1. Download the binary for your OS and architecture.
2. Compare the file checksum with the SHA-256 on that row (use the copy button).
3. Put the binary on `PATH`, using the commands below or the ones shown on the tab.
4. Verify with `horizon version`.

Checksum:

- Linux:

  ```bash
  sha256sum horizon
  ```

- macOS:

  ```bash
  shasum -a 256 horizon
  ```

- Windows (PowerShell):

  ```powershell
  Get-FileHash .\horizon.exe -Algorithm SHA256
  ```

### Move to PATH

Linux:

```bash
chmod +x horizon && sudo mv horizon /usr/local/bin/
```

macOS (Apple Silicon / arm64). Remove the quarantine attribute so Gatekeeper does not block this unsigned binary:

```bash
chmod +x horizon
xattr -d com.apple.quarantine horizon
sudo mv horizon /usr/local/bin/
```

Without `sudo`, move the binary to a directory on your `PATH` that you own instead, such as `~/go/bin/`.

Windows: `horizon.exe` is not digitally signed, so SmartScreen may warn before the first run. Create a directory for command-line tools, move the binary there and add it to `PATH` for the current PowerShell session:

```powershell
New-Item -ItemType Directory -Force -Path C:\Tools
Move-Item .\horizon.exe C:\Tools\
$env:Path += ";C:\Tools"
```

To make the change permanent, add `C:\Tools` to your User PATH through Windows Environment Variables.

### Verify installation

```bash
horizon version
horizon --help
```

**Expected:** `horizon version` prints `horizon <version> (built <DD/MM/YYYY>)`, matching the version and build date on the Tools tab. `horizon --help` prints the Horizon banner, a `Horizon CLI <version> (built <DD/MM/YYYY>)` line, and then the usage followed by the available commands:

<blockquote><samp>Usage:<br>
&nbsp;&nbsp;horizon [command] [flag]<br>
<br>
Available Commands:<br>
&nbsp;&nbsp;api&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;Discover Horizon API paths and examples<br>
&nbsp;&nbsp;artifacts&nbsp;&nbsp;List GCS buckets and objects via Horizon API<br>
&nbsp;&nbsp;auth&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;Authentication commands<br>
&nbsp;&nbsp;catalog&nbsp;&nbsp;&nbsp;Inspect the Horizon workflow catalog<br>
&nbsp;&nbsp;config&nbsp;&nbsp;&nbsp;&nbsp;View or set configuration<br>
&nbsp;&nbsp;history&nbsp;&nbsp;&nbsp;Show recent CLI invocations<br>
&nbsp;&nbsp;version&nbsp;&nbsp;&nbsp;Show CLI version<br>
&nbsp;&nbsp;workflow&nbsp;&nbsp;Workflow/job commands</samp></blockquote>

(Cobra also lists its built-in `completion` and `help` commands. Run `horizon <command> --help`, for example `horizon workflow --help`, to see a command's subcommands and flags.)

## Quick Start

This walkthrough takes you from a freshly installed CLI to a finished run, following the [basic sequence of operations](#basic-sequence-of-operations). It uses the `sample` module's `sample-smoke-test` template, so enable the `sample` module in **Administration → Modules** first. The module is described in [How to create a new module](05_creating-modules.md#sample-modules-and-dependencies). The sections after the Quick Start explain each setting and command in detail.

The commands are shown for a Linux or macOS shell. On Windows, run `horizon.exe` with the same arguments in PowerShell, set variables with `$env:NAME = "value"`, and use a backtick instead of `\` to continue a line.

### 1. Sign in

Set your Horizon domain, then sign in with the device flow:

```bash
export HORIZON_DOMAIN="<your-horizon-domain>"
horizon auth login --device --write-config
```

The CLI prints a verification URL. Open it in a browser and sign in with your Horizon user. On success it prints:

<blockquote><samp>Logged in. Token saved to ~/.config/horizon/token.json<br>
Wrote defaults to ~/.config/horizon/config.yaml</samp></blockquote>

`--write-config` saves the domain, so later sessions don't need `HORIZON_DOMAIN`. Check that the API accepts the token:

```bash
horizon auth whoami
```

<blockquote><samp>JWT claims (unverified):<br>
&nbsp;&nbsp;sub: &lt;uuid&gt;<br>
&nbsp;&nbsp;preferred_username: &lt;your-username&gt;<br>
&nbsp;&nbsp;exp: &lt;timestamp&gt; (valid for ...)<br>
Horizon API catalog: OK (&lt;N&gt; bytes)</samp></blockquote>

### 2. Find the template

```bash
horizon catalog get
```

<blockquote><samp>Catalog (&lt;N&gt; entries)<br>
<br>
sample / sample-smoke-test<br>
&nbsp;&nbsp;parameters:<br>
&nbsp;&nbsp;- sampleEnv<br>
&nbsp;&nbsp;- sampleBuildId<br>
&nbsp;&nbsp;...</samp></blockquote>

If `sample / sample-smoke-test` is missing, check that the `sample` module is enabled and READY.

### 3. Submit a run

```bash
horizon workflow submit \
  --module sample \
  --template sample-smoke-test \
  --params-json '{"sampleEnv":"cli-test","sampleBuildId":"cli-001","sampleNote":"quick start"}'
```

The CLI checks the parameters against the catalog, submits the run and waits until the workflow appears. It then prints the generated name:

<blockquote><samp>module=sample<br>
template=sample-smoke-test<br>
workflowName=&lt;generated-workflow-name&gt;</samp></blockquote>

Keep the name for the next steps:

```bash
export WF_NAME="<generated-workflow-name>"
```

### 4. Follow the run

Stream the logs until the run finishes, and exit with its result code:

```bash
horizon workflow wait --logs "$WF_NAME"
```

Log lines have the form `[stage] [timestamp] [message]`, and the stream ends with `━━ log stream end ━━`. The command exits `0` when the run succeeds.

### 5. Inspect the result

```bash
horizon workflow show "$WF_NAME"
```

The summary under `━━ Workflow detail ━━` shows the phase, the template and `"submittedFrom": "horizon-cli"`, which marks the run as started from the CLI. The `outputArtifact:` lines that follow list the run's artifacts; `sample-smoke-test` produces `smoke-result` and `smoke-test`.

### 6. Collect an artifact

Download an artifact to a file:

```bash
horizon workflow download-artifact -o ./smoke-result.txt "$WF_NAME" smoke-result
```

Or print a time-limited signed URL that another tool or person can use:

```bash
horizon workflow download-artifact --generate-signed-url "$WF_NAME" smoke-result
```

<blockquote><samp>signed-url: https://storage.googleapis.com/...</samp></blockquote>

Flags go before the workflow and artifact names. If several steps produced an artifact with the same name, the CLI picks the last one and prints a note; see [`horizon workflow download-artifact`](#horizon-workflow-download-artifact).

### 7. Abort a run

To stop a run that's still going, submit another one and abort it while it runs:

```bash
horizon workflow abort "$WF_NAME"
horizon workflow show --output json "$WF_NAME" | grep '"phase"'
```

The phase changes to `"Aborted"` within a few seconds. If the run has already finished, `abort` does nothing and exits `0`.

### 8. Sign out

```bash
horizon auth logout
```

This deletes the cached token. Run `horizon auth login` again to sign back in.

## Configuration and sign-in

### Where settings come from

The CLI reads its settings from three places. Command-line flags win over environment variables, which win over the config file:

1. Flags on the command, such as `--domain`, `--api`, `--module` and `--template`.
2. Environment variables.
3. The config file: `~/.config/horizon/config.yaml` on Linux (`$XDG_CONFIG_HOME/horizon/config.yaml` when that variable is set), `~/Library/Application Support/horizon/config.yaml` on macOS, and `%APPDATA%\horizon\config.yaml` on Windows.

The most useful environment variables are:

| Variable | Purpose |
|---|---|
| `HORIZON_DOMAIN` | Your Horizon domain. The CLI derives the API URL (`https://<domain>/horizon-api`) and the Keycloak URL (`https://<domain>/auth`) from it. |
| `HORIZON_API_BASE_URL` | The full API URL, if it isn't at the default path. Overrides `HORIZON_DOMAIN` for the API. |
| `HORIZON_ACCESS_TOKEN` | A ready-made access token. When set, the CLI uses it as-is and doesn't refresh it. |
| `KEYCLOAK_CLIENT_SECRET` | The secret for the confidential `horizon-api-ci` client. When set, the CLI signs in non-interactively, which is what you want in CI. |
| `KEYCLOAK_CLIENT_ID`, `KEYCLOAK_REALM`, `KEYCLOAK_BASE` | Override the Keycloak client, realm (default `horizon`) or URL. |
| `MODULE`, `TEMPLATE` | Default module and template for `workflow submit`. |
| `WORKFLOW_PARAMETERS_JSON`, `WORKFLOW_PARAMETERS_JSON_FILE` | Default parameters for `workflow submit`, inline or from a file. |
| `WAIT_TERMINAL_SECS`, `LOG_STREAM_MAX_SECS`, `LOG_WAIT_POD_SECS` | How long `wait` waits (default 3600 seconds), how long a log stream may stay open (default 7200), and how long `logs` waits for pods to start (default 60). |

### Managing the config file

`horizon config` reads and writes `config.yaml`, so you don't have to set environment variables in every shell:

- `horizon config init` creates a commented template file. Add `--force` to overwrite an existing one.
- `horizon config set <key> <value>` sets one value. The keys are `domain`, `api_base_url`, `keycloak_base`, `keycloak_realm`, `module` and `template`.
- `horizon config get [key]` prints the file, or one key from it. Use `horizon config get --merged [key]` to print the values the CLI actually uses after combining the file and the environment.

`horizon auth login --write-config` also writes the domain and Keycloak settings to this file for you.

### How sign-in works

The CLI needs a Keycloak access token for the `horizon` realm. It looks for one in this order:

1. `HORIZON_ACCESS_TOKEN`, if set.
2. The token cache at `~/.config/horizon/token.json` (on Windows, `%USERPROFILE%\.config\horizon\token.json`), written by `horizon auth login`. The CLI refreshes an expired token automatically, and retries a request once if the API rejects the token.
3. `KEYCLOAK_CLIENT_SECRET`, if set. The CLI fetches a token with the client-credentials grant.

If none of these is available, the command fails with `not authenticated`.

There are two ways to sign in:

- **Device flow** (`--device`) is for people. The CLI prints a URL, and you open it in a browser and sign in with your Horizon user. It uses the public `horizon-api` client.
- **Client credentials** (`--client-credentials`, or automatically when `KEYCLOAK_CLIENT_SECRET` is set) is for CI and other automation. It uses the confidential `horizon-api-ci` client and needs no browser.

Horizon API enforces every role check; the CLI adds no role check of its own. When Horizon API refuses a call with HTTP 403, the CLI prints the reason, the required role and your current role to standard error and exits non-zero.

## Command reference

The `workflow`, `catalog`, `auth`, `artifacts`, `mirror` and `api` commands accept `--domain HOST` and `--api URL` to target a cluster other than the configured one (`config`, `history` and `version` don't take them). `horizon ci ...` is an alias for `horizon workflow ...`, kept for existing pipelines.

The following global flags work on any command: `--debug`/`-d` turns on verbose diagnostic output, `--json`/`-j` asks for JSON output where the command supports it, `--no-banner`/`-b` suppresses the ASCII logo and banner, and `--insecure`/`-i` accepts self-signed TLS certificates (development only).

Flags and positional arguments such as the workflow name, artifact name or config key can be given in any order. The CLI parses flags wherever they appear, so `horizon workflow show --output json "$WF_NAME"` and `horizon workflow show "$WF_NAME" --output json` both print JSON.

### `horizon version`

Prints the CLI version and build date. Add `--output json` for machine-readable output. A binary downloaded from the Developer Portal should match the version and date shown on the Tools page.

### `horizon auth`

| Command | What it does |
|---|---|
| `auth login` | Signs in and caches the token. Use `--device` for the browser-based device flow, or `--client-credentials` for a confidential client. `--write-config` saves the domain and Keycloak settings to `config.yaml`. `--open-browser` and `--no-browser` control whether the CLI opens the sign-in URL for you. |
| `auth refresh` | Exchanges the cached refresh token for a new access token, without signing in again. Normally you don't need this, because other commands refresh automatically. |
| `auth status` | Calls `GET /v1/me` and prints your role, whether role checks are enabled, and which capabilities are allowed or denied. Add `--output json` (or `-j`) for JSON. |
| `auth whoami` | Prints the user and expiry from the current token, then calls the catalog to prove the API accepts it. `Horizon API catalog: OK` means you're ready to go. |
| `auth logout` | Deletes the cached token file. |

### `horizon catalog get`

Lists every template you can submit, grouped by module, with each parameter's name, default value and description. Only templates from enabled modules that are marked as exposed appear. If a template you expect is missing, check in **Administration → Modules** that its module is enabled and ready.

For scripts, `horizon catalog get --output json` prints the catalog as indented JSON, and `horizon catalog get --output json --raw` prints it compact on one line. `--raw` only works together with `--output json`; on its own it fails, because the default output is text.

### `horizon workflow submit`

Starts a run of one template. It takes these options:

- **`--module` and `--template`** name the template, exactly as `catalog get` shows them.
- **`--params-json '<json>'`** passes parameters inline. `--params-file <path>` reads them from a file, and `--params-file -` reads them from standard input.

Before submitting, the CLI fetches the template's catalog entry and checks your parameters against it. Any parameter you leave out takes its catalog default. A parameter the template doesn't declare is rejected, so typos fail fast instead of producing a broken run.

The API hands the run to Argo Events, which creates the workflow. The CLI then waits until the new workflow appears and prints its generated name. With `--output json`, it prints a JSON object containing `workflowName`, which is easier to parse in a script. `-q` suppresses progress messages on standard error.

Add `--wait` to block until the run finishes and exit with its result code, and `--logs` as well to stream the output while you wait. Every run the CLI submits is tagged `submittedFrom: horizon-cli`, so you can tell CLI runs apart from portal and API runs.

### `horizon workflow wait`

Blocks until the named workflow finishes, then exits with `0`, `1` or `2` as described in [Basic sequence of operations](#basic-sequence-of-operations). Add `--logs` to stream the output while you wait. Use this when you submitted without `--wait` and want to rejoin the run later, perhaps from another CI step.

### `horizon workflow logs`

Streams the workflow's log output. Each line has the form `[stage] [timestamp] [message]`, and the stream ends with `━━ log stream end ━━`.

If the workflow is still running, the stream follows it live. If it has already finished, you get the archived logs instead. If the workflow's pods haven't started yet, the CLI waits up to 60 seconds for them before it opens the stream.

### `horizon workflow show` and `get`

`show` prints a summary of one workflow: its name, phase, template and where it was submitted from. It also lists the GCS locations of its archived logs and output artifacts, and the `outputArtifact:` lines give you the artifact names to download. `show --output json` and `get` both print the full API response instead.

### `horizon workflow list`, `running` and `history`

These commands find runs when you don't have a name:

- **`list`** shows running workflows and recent history together. In a terminal it prints a table with each workflow's name, phase and source. When its output is piped, it prints JSON instead. `--running-only` skips history.
- **`running`** prints running workflows as JSON.
- **`history`** prints finished workflows as JSON.

All three take `--limit N`, which defaults to 50. `list` and `history` also take `--phase` (for example, `--phase Failed,Error`) and `--continue <token>`, which fetches the next page. The two can't be combined in one request.

Finished workflows are kept only for a limited time, after which they no longer appear in history. By default, successful runs are kept for one day and failed runs for three days.

The lists include runs from every source (portal, API and CLI) that carry a `submittedFrom` value. The portal's **Workflows visibility** setting doesn't apply to them; to filter by source, read the `submittedFrom` field in the JSON output.

### `horizon workflow abort` and `delete`

`abort` stops a running workflow. If the workflow has already finished, it does nothing and exits successfully, so it's safe to call at the end of a CI job. If the server refuses the abort, for example because the run isn't yours and you aren't an admin, the command prints the reason and exits with an error.

`delete` removes a finished workflow from the cluster. The server waits until the workflow and its finalizers are gone, which can take several minutes.

### `horizon workflow download-artifact`

Fetches one output artifact of a run. Take the artifact name from the `outputArtifact:` lines that `show` prints. The command has three modes:

- **With no output option**, it downloads the file into the current directory under its original name, showing progress on standard error.
- **With `-o <path>`**, it writes to that path. With `--stdout`, it writes the bytes to standard output so you can pipe them.
- **With `--generate-signed-url`**, it prints a time-limited GCS URL instead of downloading, so another tool or person can fetch the file. `--duration <seconds>` asks for a different lifetime, which the server may limit.

Sometimes several steps of one workflow produce an artifact with the same name. The API then reports a conflict, and the CLI automatically picks the last matching step and prints a note saying so. To choose a different step, pass `--node-id` with one of the IDs from that note, or `--template-name` with the step's template.

### `horizon api`

Browses the Horizon API's own OpenAPI description, so you can discover operations without leaving the terminal. It reads an OpenAPI snapshot embedded in the CLI, which you can refresh from the live API.

| Command | What it does |
|---|---|
| `api list` | Lists API operations with their method, path and summary. Filter with `--tag`, `--method` (for example `--method GET`) and `--path-prefix`. |
| `api paths` | Lists every unique API path. |
| `api show <operationId \| METHOD PATH>` | Shows one operation's parameters and an example request. Accepts an operationId, or a method and path such as `api show GET /v1/workflows`. |
| `api refresh` | Fetches the latest OpenAPI document from `{api}/openapi.json` and caches it, updating the embedded snapshot with live data. |

### `horizon artifacts`

Lists the GCS buckets and objects that the Horizon API exposes, for finding artifacts outside a specific workflow run.

| Command | What it does |
|---|---|
| `artifacts buckets` | Lists the GCS buckets reachable through the Horizon API. Only buckets in the API's allowlist or matching a `GCSBucket` resource are returned. |
| `artifacts objects BUCKET` | Lists objects in `BUCKET`. Narrow the results with `--prefix`, cap them with `--limit`, and page through them with `--page-token`. |

### `horizon mirror`

Manages mirrors of the `storage-mirror` module (alias `horizon storage-mirror`). The module must be enabled; otherwise every
command fails with `404`. Runs are ordinary workflows, so `horizon workflow logs <run>` shows their logs.

| Command | What it does |
|---|---|
| `mirror list` | Lists managed mirrors and catalog-only entries of `metadata.yaml` (`--kind`, `--phase`). |
| `mirror get NAME` | Prints one mirror: spec, status and catalog entry. |
| `mirror create NAME --kind repo\|git` | Creates a mirror and starts its first sync. repo: `--manifest-url`, `--manifest-ref`, `--manifest-file`, `--sync-jobs`. git: `--url`, `--branches`, `--credentials-secret`. Both: `--lfs`, `--schedule`, `--sync-timeout`, `--watch`. For the first run only: `--gc None\|Auto\|Aggressive`, `--timeout`. |
| `mirror update NAME` | Changes mutable settings (`--manifest-ref`, `--manifest-file`, `--sync-jobs`, `--branches`, `--lfs`, `--schedule`, `--suspend`, `--resume`). |
| `mirror sync NAME... \| --all` | Requests a sync; `--watch` follows the named mirrors until done. `--kind repo\|git` limits `--all` to one kind. `--gc None\|Auto\|Aggressive` and `--timeout` (for example `6h`) override the mirror and module settings for these runs only. If a run is already pending or active, `detail` in the output names the options that were not applied. |
| `mirror batch BATCH_ID` | Shows the state of a sync of several mirrors (`batchId` in the output of `mirror sync`): running, succeeded or failed, with one line per mirror. |
| `mirror status NAME [--watch]` | Shows phase and live progress (projects or objects done, refs updated, percentage, time left); `--watch` polls until no run is active and exits non-zero if it failed. |
| `mirror runs NAME` | Lists recent runs. |
| `mirror cancel NAME` | Stops the active run. |
| `mirror delete NAME [--purge [--yes]]` | Unregisters the mirror and keeps its data; `--purge` also deletes the data after you type the name. |
| `mirror import DIR... \| --all` | Manages catalog-only mirrors: created by the Jenkins jobs, or deleted without `--purge`. Nothing is imported when two directories lead to the same mirror name. |
| `mirror volume`, `mirror config` | Show the mirror volume and the effective configuration. |
| `mirror volume recreate --confirm NAME` | Creates a new, empty volume after a destroy. `NAME` is the Filestore instance name shown by `mirror volume`. Refused while the volume is not destroyed, while the old one is still being destroyed, while runs of the old one are still being stopped, or while mirrors exist. |

### `horizon history`

Prints your recent CLI invocations from the local history file (`~/.config/horizon/history-YYYY-MM.json`). Pass an optional count `n` to limit how many are shown. Secret flags and token-like values are stored redacted as `***`, and the `history` command itself is not recorded. Use `--month YYYY-MM` to read an earlier month within the retention period. With the global `--json` flag it prints the entries as JSON.

## Uninstall

### Remove the binary

- Linux/macOS:
```bash
sudo rm "$(which horizon)"
```
- Windows:
```powershell
Remove-Item (Get-Command horizon.exe).Source
```

Expected: No errors. Verify with:

- Linux/MacOS:
```bash
which horizon
```
- Windows
```powershell
Get-Command horizon.exe
```

Expected:
- Linux/macOS:
No output, or `horizon not found`.
- Windows:
Get-Command : The term 'horizon.exe' is not recognized as the name of a cmdlet, function,
script file, or operable program.

### Remove configuration and cached tokens

- Linux:
```bash
rm -rf ~/.config/horizon/
```
- macOS:
```bash
rm -rf ~/.config/horizon/
rm -rf ~/Library/Application\ Support/horizon
```
- Windows:
```powershell
Remove-Item "$env:APPDATA\horizon" -Recurse -Force
Remove-Item "$HOME\.config\horizon" -Recurse -Force
```

This deletes both `config.yaml` and `token.json`.

### Verify removal

- Linux:
```bash
ls ~/.config/horizon/
```
- macOS:
```bash
ls ~/.config/horizon/
ls ~/Library/Application\ Support/horizon
```
- Windows:
```powershell
Test-Path "$env:APPDATA\horizon"
Test-Path "$HOME\.config\horizon"
```

**Expected:**

- Linux:
<blockquote><samp>ls: cannot access '/home/&lt;user&gt;/.config/horizon/': No such file or directory</samp></blockquote>
- macOS:
<blockquote><samp>ls: /Users/&lt;user&gt;/.config/horizon/: No such file or directory<br>
ls: /Users/&lt;user&gt;/Library/Application Support/horizon: No such file or directory</samp></blockquote>
- Windows:
<blockquote><samp>False<br>
False</samp></blockquote>

## Appendix: Build from source

You don't normally need to build the CLI. Each deployment builds it and publishes the binaries in the Developer Portal, as described in [Installation](#installation). Build from source only if you are changing the CLI itself, or need a binary for a platform the portal doesn't publish.

### Prerequisite

Go [1.27+](https://go.dev/dl/) must be installed. Verify with:

```bash
go version
```

**Expected:** Output shows `go1.27` or higher.

### Build the binary

From the repository root:

```bash
cd tools/horizon
go build -o horizon .
```

**Expected:** No errors. A `horizon` binary is created in the current directory.

Then put the binary on your `PATH` as described in [Move to PATH](#move-to-path), and check it as in [Verify installation](#verify-installation).

### Alternative: install with `go install`

The Go module lives in `tools/horizon`, so run this from that directory:

```bash
cd tools/horizon
go install .
```

This places the binary in `$GOBIN` (defaults to `~/go/bin`). Ensure that directory is on your `PATH`.
