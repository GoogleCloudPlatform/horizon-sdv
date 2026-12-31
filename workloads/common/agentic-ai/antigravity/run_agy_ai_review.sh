#!/usr/bin/env bash

# Copyright (c) 2026 Accenture, All Rights Reserved.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#         http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="${PIPELINE_REPO_ROOT:-${REPO_ROOT:-${WORKSPACE:-/workspace}}}"

# Shared write-root / wildcard defaults
_GEMINI_ENV="${REPO_ROOT}/workloads/common/agentic-ai/ai-review/ai_review_environment.sh"
if [[ -f "${_GEMINI_ENV}" ]]; then
  # shellcheck disable=SC1091
  source "${_GEMINI_ENV}"
fi

echo "====== AGY AI review ======"
cd "${GEMINI_ARTIFACT_WRITE_ROOT:-${GEMINI_ANALYSIS_PATH:-${REPO_ROOT}}}" || cd "${REPO_ROOT}" || true

# Clear stale failure markers from prior runs on persistent PVCs.
# Prevents stale gemini-client-error.zip / step*_output.md on persistent PVCs from
# failing or poisoning the next AGY run.
cleanup_agy_artifacts() {
  local dir="$1"
  [[ -d "${dir}" ]] || return 0
  echo "Cleaning old AI Review artifacts in ${dir}..."
  (
    cd "${dir}" || exit 0
    rm -rf "${GEMINI_ARTIFACT_PATH:-gemini-assist}" traces .gemini
    rm -f step*.*
    rm -f gemini-client-error.zip agentic-step-error.txt
    # shellcheck disable=SC2086
    rm -f ${GEMINI_OUTPUT_FILE_WILDCARD:-headless_output*.json}
    rm -f "${GEMINI_PROMPT_FILENAME:-prompt_file.txt}"
  )
  echo "Cleaned old AI Review artifacts in ${dir}."
}

cleanup_agy_artifacts "${GEMINI_ANALYSIS_PATH:-${WORKSPACE:-${REPO_ROOT}}}"
if [[ "${GEMINI_ARTIFACT_WRITE_ROOT:-}" != "${GEMINI_ANALYSIS_PATH:-}" ]]; then
  cleanup_agy_artifacts "${GEMINI_ARTIFACT_WRITE_ROOT}"
fi

_agy_dir="${SCRIPT_DIR}"
_agy_workspace="${GEMINI_ANALYSIS_PATH:-${WORKSPACE:-${REPO_ROOT}}}"
_agy_workspace="${_agy_workspace%/}"

# Shared AAOS caches often contain out_sdv-<lunch>/ trees from other jobs.
# If the analysis workspace still has those dirs, re-stage logs into an isolated
# review root so AGY cannot attribute another lunch target's Soong failure to
# this build (cross-build contamination).
_isolate_aaos_workspace_if_needed() {
  local src="${1%/}"
  local out_count
  out_count="$(find "${src}" -maxdepth 1 -type d -name 'out_sdv-*' 2>/dev/null | wc -l | tr -d ' ')"
  if [[ "${out_count}" -eq 0 ]]; then
    echo "${src}"
    return 0
  fi

  local scope
  scope="$(
    printf '%s' "${AAOS_RUN_ID:-${WORKFLOW_NAME:-${BUILD_TAG:-${BUILD_NUMBER:-${JOB_NAME:-review}}}}}" \
      | tr -c 'A-Za-z0-9._-' '_' | cut -c1-80
  )"
  [[ -n "${scope}" ]] || scope="review"
  local isolated="${src}/.ai-review/${scope}"
  echo "AAOS AI review: isolating workspace from ${out_count} out_sdv-* dir(s) → ${isolated}" >&2
  rm -rf "${isolated}"
  mkdir -p "${isolated}"
  local f
  for f in aaos-build-info.txt aaos-build.log aaos-build.log.tail bsw-build.log launcher.log; do
    if [[ -f "${src}/${f}" ]]; then
      cp -f "${src}/${f}" "${isolated}/${f}" 2>/dev/null || true
    fi
  done
  # No search for a log elsewhere in the tree: it could belong to another job.
  if [[ -f "${isolated}/aaos-build.log" && ! -f "${isolated}/aaos-build.log.tail" ]]; then
    tail -n 2500 "${isolated}/aaos-build.log" > "${isolated}/aaos-build.log.tail" 2>/dev/null || true
  fi
  echo "${isolated}"
}

_agy_workspace="$(_isolate_aaos_workspace_if_needed "${_agy_workspace}")"
_agy_workspace="${_agy_workspace%/}"
export GEMINI_ANALYSIS_PATH="${_agy_workspace}"

_agy_log="$(find "${_agy_workspace}" -maxdepth 3 -type f \
  \( -name 'aaos-build.log.tail' -o -name 'aaos-build.log' -o -name 'bsw-build.log' \
     -o -name 'launcher.log' \) -print -quit)"

# Write markdown under GEMINI_ARTIFACT_WRITE_ROOT when set (Argo storage), else cwd.
_md_root="${GEMINI_ARTIFACT_WRITE_ROOT:-.}"
mkdir -p "${_md_root}/gemini-assist" 2>/dev/null || true
_md_output="${_md_root}/gemini-assist/agy_analysis_and_proposed_fix.md"

_agy_args=(
  "${_agy_dir}/harness.py"
  "--workspace=${_agy_workspace}"
  "--mcp-config=${_agy_dir}/mcp_config.json"
  "--markdown-output=${_md_output}"
)
[[ -n "${_agy_log}" ]] && _agy_args+=("--log-file=${_agy_log}")

python3 "${_agy_args[@]}"
_exit_code="$?"

_cts_summary="${_agy_workspace}/test-results/cts_module_summary.txt"
_gemini_assist_dir="${_md_root}/${GEMINI_ARTIFACT_PATH:-gemini-assist}"
if [[ -f "${_cts_summary}" ]]; then
  mkdir -p "${_gemini_assist_dir}" 2>/dev/null || true
  cp -f "${_cts_summary}" "${_gemini_assist_dir}/cts_module_summary.txt" 2>/dev/null || true
fi

exit "${_exit_code}"
