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

# Description:
#   Shared AI review orchestrator for Argo Workflows, Jenkins, and any shell
#   where the monorepo root is known. Callers set GEMINI_* / CLOUD_* and related
#   env (see ai_review_environment.sh). Analysis always runs via Antigravity
#   (workloads/common/agentic-ai/antigravity/run_agy_ai_review.sh). The harness
#   is pluggable later by swapping that backend without renaming this entrypoint.
#
# Flow (high level):
#   1. Resolve REPO_ROOT (PIPELINE_REPO_ROOT → REPO_ROOT → WORKSPACE → /workspace).
#   1b. Set GEMINI_LOCATION_GLOBAL / GEMINI_PREVIEW_FEATURES, then source
#       ai_review_environment.sh (colours, move_ai_review_artifacts, shared env).
#   2. Optional GEMINI_ARTIFACTS_COMMAND (e.g. unzip logs into analysis dir).
#   3. Optional review-pre hook (GEMINI_HOOK_DIR + GEMINI_HOOK_PROFILE).
#   4. Run Antigravity AI review (timeout AI_EXECUTION_TIMEOUT_MINUTES).
#   5. Optional review-post hook.
#   6. Optional move_ai_review_artifacts (skip if GEMINI_SKIP_MOVE_ARTIFACTS=1).
#   7. Optional GEMINI_POST_REVIEW_COMMAND; fail if gemini-client-error.zip exists.
#
# Optional env (caller):
#   GEMINI_HOOK_PROFILE (default generic)
#   GEMINI_HOOK_DIR — relative to REPO_ROOT; hooks:
#       ${REPO_ROOT}/${GEMINI_HOOK_DIR}/review-pre-${GEMINI_HOOK_PROFILE}.sh
#       ${REPO_ROOT}/${GEMINI_HOOK_DIR}/review-post-${GEMINI_HOOK_PROFILE}.sh
#   GEMINI_ANALYSIS_PATH — working directory for analysis (default /workspace)
#   GEMINI_ARTIFACTS_COMMAND — eval once after REPO_ROOT is set
#   GEMINI_POST_REVIEW_COMMAND — eval after move
#   GEMINI_SKIP_MOVE_ARTIFACTS=1 — skip move_ai_review_artifacts (e.g. CVD/CTS)

set +e

# Log banners: basename only (script may be renamed or invoked via a symlink path).
_SELF_BASH_NAME="$(basename "${BASH_SOURCE[0]}")"

# ---------------------------------------------------------------------------
# Repo root, policy defaults, ai_review_environment.sh
# ---------------------------------------------------------------------------

REPO_ROOT="${PIPELINE_REPO_ROOT:-${REPO_ROOT:-${WORKSPACE:-/workspace}}}"
export REPO_ROOT

# Defaults for this entrypoint (must be set before sourcing ai_review_environment.sh).
GEMINI_LOCATION_GLOBAL="${GEMINI_LOCATION_GLOBAL:-true}"
GEMINI_PREVIEW_FEATURES="${GEMINI_PREVIEW_FEATURES:-true}"
export GEMINI_LOCATION_GLOBAL GEMINI_PREVIEW_FEATURES

_AI_REVIEW_SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC1091
source "${_AI_REVIEW_SCRIPT_DIR}/ai_review_environment.sh"

echo -e "${GREEN}=== AI review (${_SELF_BASH_NAME}) ===${NC}"
echo -e "${GREEN}REPO_ROOT${NC}=${REPO_ROOT}"

# ---------------------------------------------------------------------------
# Optional staging (GEMINI_ARTIFACTS_COMMAND) before hooks
# ---------------------------------------------------------------------------

if [[ -n "${GEMINI_ARTIFACTS_COMMAND:-}" ]]; then
  echo -e "${GREEN}Running GEMINI_ARTIFACTS_COMMAND${NC}"
  eval "${GEMINI_ARTIFACTS_COMMAND}"
fi

GEMINI_ANALYSIS_PATH="${GEMINI_ANALYSIS_PATH:-/workspace}"
export GEMINI_ANALYSIS_PATH
echo -e "${GREEN}GEMINI_ANALYSIS_PATH${NC}=${GEMINI_ANALYSIS_PATH}"

GEMINI_HOOK_PROFILE="${GEMINI_HOOK_PROFILE:-generic}"
export GEMINI_HOOK_PROFILE

HOOK_REL="${GEMINI_HOOK_DIR:-}"
if [[ -n "${HOOK_REL}" ]]; then
  HOOK_DIR="${REPO_ROOT}/${HOOK_REL#/}"
else
  HOOK_DIR=""
fi

# ---------------------------------------------------------------------------
# Optional pre-hook (review-pre-${GEMINI_HOOK_PROFILE}.sh)
# ---------------------------------------------------------------------------

cd "${REPO_ROOT}" || true
mkdir -p "${GEMINI_ANALYSIS_PATH}" 2>/dev/null || true
PRE_HOOK=""
if [[ -n "${HOOK_DIR}" ]]; then
  PRE_HOOK="${HOOK_DIR}/review-pre-${GEMINI_HOOK_PROFILE}.sh"
fi
if [[ -n "${PRE_HOOK}" && -f "${PRE_HOOK}" ]]; then
  echo -e "${GREEN}Pre-hook${NC}: ${PRE_HOOK}"
  bash "${PRE_HOOK}" || true
fi

cd "${GEMINI_ANALYSIS_PATH}" || true

# ---------------------------------------------------------------------------
# Vertex / project (CLOUD_* → GOOGLE_*) and Antigravity analysis
# ---------------------------------------------------------------------------

if [[ "${GEMINI_LOCATION_GLOBAL}" == "true" ]]; then
  export GOOGLE_CLOUD_LOCATION="global"
else
  export GOOGLE_CLOUD_LOCATION="${CLOUD_REGION}"
fi
export GOOGLE_CLOUD_PROJECT="${CLOUD_PROJECT}"
export GEMINI_MODEL="${GEMINI_MODEL:-}"

AI_EXECUTION_TIMEOUT_MINUTES="${AI_EXECUTION_TIMEOUT_MINUTES:-60}"
export AI_EXECUTION_TIMEOUT_MINUTES

echo -e "${GREEN}Analyse runtime${NC}=agy (timeout ${AI_EXECUTION_TIMEOUT_MINUTES}m)…"

timeout --kill-after=1m "${AI_EXECUTION_TIMEOUT_MINUTES}m" \
  bash "${REPO_ROOT}/workloads/common/agentic-ai/antigravity/run_agy_ai_review.sh"
AI_REVIEW_EXIT_CODE="$?"
if [[ "${AI_REVIEW_EXIT_CODE}" -eq 0 ]]; then
  echo -e "${GREEN}AGY AI review finished OK (exit 0)${NC}"
else
  echo -e "${ORANGE}AGY AI review exit code ${AI_REVIEW_EXIT_CODE}${NC}"
fi

# ---------------------------------------------------------------------------
# Optional post-hook (review-post-${GEMINI_HOOK_PROFILE}.sh)
# ---------------------------------------------------------------------------

POST_HOOK=""
if [[ -n "${HOOK_DIR}" ]]; then
  POST_HOOK="${HOOK_DIR}/review-post-${GEMINI_HOOK_PROFILE}.sh"
fi
if [[ -n "${POST_HOOK}" && -f "${POST_HOOK}" ]]; then
  echo -e "${GREEN}Post-hook${NC}: ${POST_HOOK}"
  # CVD/CTS post-hook uploads artifacts. A failed upload fails the review.
  if ! bash "${POST_HOOK}"; then
    echo -e "${RED}ERROR: post-hook failed: ${POST_HOOK}${NC}" >&2
    if [[ "${AI_REVIEW_EXIT_CODE}" -eq 0 ]]; then
      AI_REVIEW_EXIT_CODE=1
    fi
  fi
fi

# ---------------------------------------------------------------------------
# Move artifacts, post-review command, client-error check, exit
# ---------------------------------------------------------------------------

cd "${REPO_ROOT}" || true
if [[ "${GEMINI_SKIP_MOVE_ARTIFACTS:-}" != "1" ]]; then
  echo -e "${GREEN}Moving AI review artifacts${NC} → ${REPO_ROOT}"
  move_ai_review_artifacts "${GEMINI_ANALYSIS_PATH%/}" "${REPO_ROOT}" || true
else
  echo -e "${ORANGE}GEMINI_SKIP_MOVE_ARTIFACTS=1 — skipping move_ai_review_artifacts${NC}"
fi

if [[ -n "${GEMINI_POST_REVIEW_COMMAND:-}" ]]; then
  echo -e "${GREEN}Running GEMINI_POST_REVIEW_COMMAND${NC}"
  eval "${GEMINI_POST_REVIEW_COMMAND}"
fi

_wr_err="${GEMINI_ARTIFACT_WRITE_ROOT:-${GEMINI_ANALYSIS_PATH%/}}"
if [[ -f "${GEMINI_ANALYSIS_PATH%/}/gemini-client-error.zip" ]] \
  || [[ -f "${REPO_ROOT}/gemini-client-error.zip" ]] \
  || [[ -n "${_wr_err}" && -f "${_wr_err}/gemini-client-error.zip" ]]; then
  echo -e "${RED}ERROR: gemini-client-error.zip present — marking run failed${NC}"
  AI_REVIEW_EXIT_CODE=1
fi

set -e
echo -e "${GREEN}=== AI review finished (${_SELF_BASH_NAME}, exit ${AI_REVIEW_EXIT_CODE}) ===${NC}"
exit "${AI_REVIEW_EXIT_CODE}"
