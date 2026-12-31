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

# Review pre-hook for geminiHookProfile=aaos (AAOS builder ai-review step).
# Expects REPO_ROOT and GEMINI_ANALYSIS_PATH in the environment.
#
# Stages ONLY this build's log/info files into GEMINI_ANALYSIS_PATH. Do not point
# the agent at the shared /aaos-cache/aaos_builds tree (it contains out_sdv-* from
# other lunch targets, and the disk is reused by later jobs).
#
# The records come from one directory only, the one aaos_environment.sh wrote them to.
# There is no fallback: a missing log must not be replaced by the log of another job.
#
# GEMINI_AAOS_LOG_TAIL_MODE: "tail" (default, last 2500 lines) or "fullcopy"
# (copy entire aaos-build.log to aaos-build.log.tail — used by ABFS).

set +e

ANALYSIS="${GEMINI_ANALYSIS_PATH%/}"
if [[ -z "${ANALYSIS}" ]]; then
  echo "GEMINI_ANALYSIS_PATH is unset; refusing to stage AAOS review inputs" >&2
  exit 1
fi

# Same choice as AAOS_BUILD_RECORDS_DIR in aaos_environment.sh.
if [[ -n "${AAOS_BUILD_RECORDS_DIR:-}" ]]; then
  RECORDS="${AAOS_BUILD_RECORDS_DIR%/}"
elif [[ -n "${JENKINS_URL:-}" || -n "${HUDSON_URL:-}" ]]; then
  RECORDS="${WORKSPACE%/}"
elif [[ "${ANALYSIS}" == */.ai-review/* ]]; then
  RECORDS="${ANALYSIS%%/.ai-review/*}"
else
  # Argo ABFS: the build writes its records to the analysis path.
  RECORDS="${ANALYSIS}"
fi

# A staging directory holds nothing but review inputs, so start with an empty one.
if [[ "${ANALYSIS}" == */.ai-review/* ]]; then
  rm -rf "${ANALYSIS}"
fi
mkdir -p "${ANALYSIS}"
echo "Analysis path: ${ANALYSIS}"
echo "Build records: ${RECORDS}"

if [[ "${RECORDS}" != "${ANALYSIS}" ]]; then
  rm -f "${ANALYSIS}"/aaos-build*.*
  for f in aaos-build-info.txt aaos-build.log; do
    if [[ -f "${RECORDS}/${f}" ]]; then
      cp -f "${RECORDS}/${f}" "${ANALYSIS}/${f}"
    fi
  done
fi

cd "${ANALYSIS}" || exit 1
rm -f aaos-build.log.tail

# aaos_environment.sh records AAOS_RUN_ID. Do not review records that name another run.
RUN_ID="${WORKFLOW_NAME:-${BUILD_TAG:-}}"
if [[ -n "${RUN_ID}" && -f aaos-build-info.txt ]]; then
  FOREIGN="$(sed -n 's/^[[:space:]]*AAOS_RUN_ID=//p' aaos-build-info.txt | grep -Fvx -- "${RUN_ID}" | sort -u)"
  if [[ -n "${FOREIGN}" ]]; then
    echo "ERROR: build records name another run (${FOREIGN}), expected ${RUN_ID}. Not reviewing them." >&2
    rm -f aaos-build*.*
    exit 1
  fi
fi

if [[ -f aaos-build.log ]]; then
  if [[ "${GEMINI_AAOS_LOG_TAIL_MODE:-tail}" == "fullcopy" ]]; then
    cp -f aaos-build.log aaos-build.log.tail
  else
    tail -n 2500 aaos-build.log > aaos-build.log.tail
  fi
else
  echo "WARNING: this run has no aaos-build.log (did it fail before the build started?)"
fi

if [[ -f aaos-build-info.txt ]]; then
  echo "Staged aaos-build-info.txt for AI review (lunch context):"
  grep -E 'AAOS_LUNCH_TARGET|AAOS_RUN_ID|AAOS_REVISION' aaos-build-info.txt | sort -u
fi
exit 0
