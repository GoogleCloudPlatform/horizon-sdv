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
#   Common environment variables for pipeline AI review (Antigravity by default).
#   Source this file from run_ai_review.sh and ai_review_storage.sh; do not execute.
#
# Mandatory (set by Jenkins/Argo):
#   GOOGLE_CLOUD_PROJECT    Google Cloud project identifier
#   GOOGLE_CLOUD_LOCATION   Region (or global)
#   GEMINI_ARTIFACT_ROOT_NAME  Storage URL for artifacts (used by storage jobs)
#
# Optional:
#   GEMINI_ARTIFACT_WRITE_ROOT  Writable dir for review outputs / gemini-assist/
#                          (default: WORKSPACE if writable; else WORKSPACE/test-results;
#                          else /tmp/ai-review-<hostname>). Override when pipeline-repo mount is RO (Argo).
#   ANALYSIS_WORKING_DIRECTORY  When set, used as GEMINI_ARTIFACT_WRITE_ROOT if root unset.
#   GOOGLE_GENAI_USE_VERTEXAI  Use Vertex AI (default: True)
#   GEMINI_MODEL           Model name for Antigravity (e.g. gemini-3.8-flash).
#   GEMINI_ARTIFACT_PATH   Dir for analysis output (default: gemini-assist).
#   GEMINI_ARTIFACT_FILES_WILDCARD  Fallback glob (default: gemini*.md).
#   GEMINI_ADDITIONAL_ARTIFACTS  Extra paths to archive (e.g. test-results).
#   GEMINI_PREVIEW_FEATURES  Preview features flag (default: false).
#   GEMINI_LOCATION_GLOBAL  If true, GOOGLE_CLOUD_LOCATION=global.

GEMINI_ARTIFACT_STORAGE_SOLUTION=${GEMINI_ARTIFACT_STORAGE_SOLUTION:-GCS_BUCKET}
GEMINI_ARTIFACT_PATH=${GEMINI_ARTIFACT_PATH:-gemini-assist}
GEMINI_ARTIFACT_FILES_WILDCARD=${GEMINI_ARTIFACT_FILES_WILDCARD:-"gemini*.md"}
GEMINI_ADDITIONAL_ARTIFACTS=${GEMINI_ADDITIONAL_ARTIFACTS:-}
GEMINI_PREVIEW_FEATURES=${GEMINI_PREVIEW_FEATURES:-false}
GEMINI_LOCATION_GLOBAL=${GEMINI_LOCATION_GLOBAL:-false}
GEMINI_MODEL=${GEMINI_MODEL:-}
export GEMINI_MODEL

# Workspace and artifact storage paths
if [ -z "${WORKSPACE:-}" ]; then
    WORKSPACE="${HOME}"
fi

# Directory for mutable AI review outputs (gemini-assist/, traces/).
# Argo mounts pipeline-repo at WORKSPACE read-only; Jenkins workspace is usually writable.
if [ -z "${GEMINI_ARTIFACT_WRITE_ROOT:-}" ]; then
    if [ -n "${ANALYSIS_WORKING_DIRECTORY:-}" ]; then
        GEMINI_ARTIFACT_WRITE_ROOT="${ANALYSIS_WORKING_DIRECTORY}"
    elif [ -n "${WORKSPACE:-}" ] && [ -w "${WORKSPACE}" ]; then
        GEMINI_ARTIFACT_WRITE_ROOT="${WORKSPACE}"
    elif [ -n "${WORKSPACE:-}" ]; then
        mkdir -p "${WORKSPACE}/test-results" 2>/dev/null || true
        if [ -d "${WORKSPACE}/test-results" ] && [ -w "${WORKSPACE}/test-results" ]; then
            GEMINI_ARTIFACT_WRITE_ROOT="${WORKSPACE}/test-results"
        fi
    fi
    if [ -z "${GEMINI_ARTIFACT_WRITE_ROOT:-}" ]; then
        GEMINI_ARTIFACT_WRITE_ROOT="${TMPDIR:-/tmp}/ai-review-${HOSTNAME:-run}"
    fi
fi
export GEMINI_ARTIFACT_WRITE_ROOT
mkdir -p "${GEMINI_ARTIFACT_WRITE_ROOT}" 2>/dev/null || true

# Colours for logging (define before first use so sourced under set -u is safe).
GREEN='\033[1;32m'
# shellcheck disable=SC2034
ORANGE='\033[1;33m'
# shellcheck disable=SC2034
RED='\033[1;31m'
NC='\033[0m'

export GOOGLE_GENAI_USE_VERTEXAI=${GOOGLE_GENAI_USE_VERTEXAI:-True}
export GOOGLE_CLOUD_PROJECT=${GOOGLE_CLOUD_PROJECT:-}
export GOOGLE_CLOUD_LOCATION=${GOOGLE_CLOUD_LOCATION:-}

# Store BUILD_NUMBER and JOB_NAME for path in storage.
# shellcheck disable=SC2034
BUILD_NUMBER=${BUILD_NUMBER:-00}
JOB_NAME=${JOB_NAME:-aaos}

# Declare artifact array (absolute paths so ai_review_storage.sh works after cd to read-only WORKSPACE).
declare -a GEMINI_ARTIFACT_LIST=()
GEMINI_ARTIFACT_LIST+=(
  "${GEMINI_ARTIFACT_WRITE_ROOT}/${GEMINI_ARTIFACT_PATH}/"
  "${GEMINI_ARTIFACT_WRITE_ROOT}/traces/"
)

# Store additional artifacts.
if [ -n "${GEMINI_ADDITIONAL_ARTIFACTS}" ]; then
    GEMINI_ARTIFACT_LIST+=(
        "${GEMINI_ADDITIONAL_ARTIFACTS}"
    )
fi

# Move artifacts back into workspace. Only required when working outside workspaces.
function move_ai_review_artifacts() {
    local src_dir="$1"
    local target_dir="$2"

    if [[ -z "$src_dir" || -z "$target_dir" ]]; then
        echo -e "${RED}ERROR: Usage: move_ai_review_artifacts <src_dir> <target_dir>${NC}"
        return 1
    fi

    # Move Antigravity traces.
    if [[ -d "${src_dir}/traces" && "${src_dir%/}" != "${target_dir%/}" ]]; then
        mkdir -p "${target_dir}/traces"
        mv "${src_dir}/traces"/* "${target_dir}/traces/" >/dev/null 2>&1 || true
        rmdir "${src_dir}/traces" >/dev/null 2>&1 || true
    fi

    echo -e "${GREEN}Transferring artifacts from ${src_dir} to ${target_dir}${NC}"
    mv "${src_dir}"/"${GEMINI_ARTIFACT_PATH}" "${target_dir}/" >/dev/null 2>&1 || true
}

# Backward-compatible alias for callers not yet updated.
function move_gemini_artifacts() {
    move_ai_review_artifacts "$@"
}

# Show variables that are applicable to each script.
VARIABLES="Environment:
"

case "$0" in
    *environment.sh)
        VARIABLES+="
        GOOGLE_CLOUD_PROJECT=${GOOGLE_CLOUD_PROJECT}
        GOOGLE_CLOUD_LOCATION=${GOOGLE_CLOUD_LOCATION}
        GEMINI_MODEL=${GEMINI_MODEL}
        "
        ;;
    *storage.sh)
        VARIABLES+="
        GEMINI_ARTIFACT_ROOT_NAME=${GEMINI_ARTIFACT_ROOT_NAME}
        GEMINI_ARTIFACT_STORAGE_SOLUTION=${GEMINI_ARTIFACT_STORAGE_SOLUTION}

        GEMINI_ARTIFACT_PATH=${GEMINI_ARTIFACT_PATH}
        GEMINI_ARTIFACT_FILES_WILDCARD=${GEMINI_ARTIFACT_FILES_WILDCARD}
        GEMINI_ADDITIONAL_ARTIFACTS=${GEMINI_ADDITIONAL_ARTIFACTS}

        BUILD_NUMBER=${BUILD_NUMBER}
        JOB_NAME=${JOB_NAME}
        "
        ;;
    *)
        ;;
esac

VARIABLES+="
        WORKSPACE=${WORKSPACE}
        hostname=$(hostname)

        Kernel Revision: $(uname -r)
"

echo "${VARIABLES}"
