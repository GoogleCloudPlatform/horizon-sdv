#!/bin/bash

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

# TAA-2415 experiment only (deleted before the PR).
#
# Read-only idle measurement on a running workstation. Keep one browser tab
# streaming the desktop and leave it idle while this runs. Samples /proc every
# INTERVAL seconds for DURATION seconds and prints the average and peak vCPU
# and RSS of the X server, the window manager/compositor, Selkies, IDE
# processes and the whole desktop (all processes of the desktop user except
# SSH sessions and this script; IDE processes only with --include-ide), plus
# load average, boot timestamps, GPU and NVENC use and a Selkies journal
# summary. Uses only bash, awk, grep, sed and ps (no rg on the workstation).
#
# Usage:
#   measure-idle.sh [--duration SECONDS] [--interval SECONDS] [--include-ide]
#                   [--user NAME] [--selkies-unit UNIT]
#
#   --duration      sampling window (default: 300)
#   --interval      seconds between samples (default: 5)
#   --include-ide   count java/node/studio processes in the desktop total
#   --user          desktop user (default: user)
#   --selkies-unit  systemd unit of Selkies (default: horizon-selkies)
#
# Run remotely without copying (stdin is piped to bash):
#   gcloud workstations ssh WS --project=P --region=R --cluster=C --config=CFG \
#     --command='bash -s -- --duration 300' < measure-idle.sh

set -euo pipefail

DURATION=300
INTERVAL=5
INCLUDE_IDE=false
TARGET_USER=user
SELKIES_UNIT=horizon-selkies

while [[ $# -gt 0 ]]; do
  case "${1}" in
    --duration) DURATION="${2:?}"; shift 2 ;;
    --interval) INTERVAL="${2:?}"; shift 2 ;;
    --include-ide) INCLUDE_IDE=true; shift ;;
    --user) TARGET_USER="${2:?}"; shift 2 ;;
    --selkies-unit) SELKIES_UNIT="${2:?}"; shift 2 ;;
    -h|--help) sed -n '/^# Usage:/,/^set -euo/p' "${BASH_SOURCE[0]}" | sed '$d; s/^# \{0,1\}//'; exit 0 ;;
    *) echo "unknown option: ${1}" >&2; exit 1 ;;
  esac
done
[[ "${DURATION}" =~ ^[1-9][0-9]*$ && "${INTERVAL}" =~ ^[1-9][0-9]*$ ]] \
  || { echo "--duration and --interval must be positive integers" >&2; exit 1; }

readonly NVIDIA_SMI=/var/lib/nvidia/bin/nvidia-smi
readonly NVIDIA_LIB=/var/lib/nvidia/lib64
readonly GROUPS_LIST="xserver wm selkies ide desktop"

CLK_TCK="$(getconf CLK_TCK)"
PAGE_KB=$(( $(getconf PAGESIZE) / 1024 ))
TARGET_UID="$(id -u "${TARGET_USER}")"
SELF_PID=$$
TMP_DIR="$(mktemp -d /tmp/measure-idle.XXXXXX)"
trap 'rm -rf "${TMP_DIR}"' EXIT

uptime_ticks() {
  awk -v hz="${CLK_TCK}" '{ printf "%d\n", $1 * hz }' /proc/uptime
}

# One sample: reads the previous per-process state, classifies every process
# and prints the tick deltas and RSS per group. Process keys are pid:starttime
# so a reused pid is not mistaken for the old process.
sample() {
  local first="${1}" prev_uptime="${2}"
  : > "${TMP_DIR}/state.new"
  awk -v first="${first}" -v prev_up="${prev_uptime}" -v page_kb="${PAGE_KB}" \
      -v target_uid="${TARGET_UID}" -v self="${SELF_PID}" -v include_ide="${INCLUDE_IDE}" \
      -v state_out="${TMP_DIR}/state.new" '
    # The state file can be empty, so match inputs by name, not by FNR.
    FILENAME == ARGV[1] { prev[$1] = $2; acc[$1] = $3; next }
    FILENAME == ARGV[2] { pid = $1; uid[pid] = $2; $1 = ""; $2 = ""; args[pid] = $0; next }
    FILENAME == ARGV[3] {
      line = $0
      open_p = index(line, "(")
      close_p = 0; rest = line
      while ((i = index(rest, ")")) > 0) { close_p += i; rest = substr(rest, i + 1) }
      pid = substr(line, 1, open_p - 2) + 0
      comm[pid] = substr(line, open_p + 1, close_p - open_p - 1)
      split(substr(line, close_p + 2), f, " ")
      # f[k-2] is field k of proc(5) stat.
      ppid[pid] = f[2]; ticks[pid] = f[12] + f[13]; start[pid] = f[20]; rss[pid] = f[22] * page_kb
      order[++n] = pid
    }
    function has_ancestor(p, kind,    hops) {
      for (hops = 0; p > 1 && hops < 64; hops++) {
        if (kind == "excluded" && (comm[p] == "sshd" || p == self)) return 1
        if (kind == "ide" && comm[p] ~ /^(java|node|studio|studio\.sh|fsnotifier|code-oss)$/) return 1
        p = ppid[p]
      }
      return 0
    }
    END {
      for (k = 1; k <= n; k++) {
        pid = order[k]
        if (!(pid in uid) || has_ancestor(pid, "excluded")) continue
        key = pid ":" start[pid]
        if (first == "1") d = 0
        else if (key in prev) d = ticks[pid] - prev[key]
        else if (start[pid] > prev_up) d = ticks[pid]
        else d = 0
        if (d < 0) d = 0
        g = ""
        if (comm[pid] ~ /^(Xtigervnc|Xvnc|Xorg)$/) g = "xserver"
        else if (comm[pid] ~ /^(openbox|kwin_x11|kwin|xfwm4|gnome-shell|mutter)$/) g = "wm"
        else if (args[pid] ~ /selkies/) g = "selkies"
        is_ide = has_ancestor(pid, "ide")
        if (is_ide && g == "") g = "ide"
        if (g != "") { dt[g] += d; mem[g] += rss[pid]; if (g == "wm") wm_name[comm[pid]] = 1 }
        if (uid[pid] == target_uid && (include_ide == "true" || !is_ide)) {
          dt["desktop"] += d; mem["desktop"] += rss[pid]
        }
        printf "%s %d %d %s\n", key, ticks[pid], acc[key] + d, comm[pid] > state_out
      }
      names = ""
      for (w in wm_name) names = names (names == "" ? "" : ",") w
      printf "%d %d %d %d %d %d %d %d %d %d %s\n", \
        dt["xserver"], dt["wm"], dt["selkies"], dt["ide"], dt["desktop"], \
        mem["xserver"], mem["wm"], mem["selkies"], mem["ide"], mem["desktop"], \
        (names == "" ? "-" : names)
    }' "${TMP_DIR}/state" <(ps -eo pid=,uid=,args=) <(cat /proc/[0-9]*/stat 2>/dev/null)
  mv "${TMP_DIR}/state.new" "${TMP_DIR}/state"
}

gpu_sample() {
  LD_LIBRARY_PATH="${NVIDIA_LIB}" "${NVIDIA_SMI}" dmon -s u -c 1 2>/dev/null | awk '
    /^#/ && !hdr { for (i = 2; i <= NF; i++) col[$i] = i - 1; hdr = 1; next }
    /^#/ { next }
    NF > 1 { printf "%s %s\n", $col["sm"], $col["enc"]; exit }'
}

section() {
  printf '\n== %s ==\n' "$1"
}

section "Host"
echo "Date (UTC):       $(date -u +%Y-%m-%dT%H:%M:%SZ)"
machine_type="$(curl -fsS -m 3 -H 'Metadata-Flavor: Google' \
  http://metadata.google.internal/computeMetadata/v1/instance/machine-type 2>/dev/null || true)"
machine_type="${machine_type##*/}"
echo "Machine type:     ${machine_type:-unknown (metadata server not reachable)}"
echo "vCPU / memory:    $(nproc) vCPU, $(awk '/^MemTotal:/ { printf "%.1f GiB", $2 / 1048576 }' /proc/meminfo)"
echo "/dev/kvm:         $([[ -e /dev/kvm ]] && echo "present ($(stat -c '%U:%G %a' /dev/kvm))" || echo absent)"
echo "/dev/nvidia0:     $([[ -e /dev/nvidia0 ]] && echo present || echo absent)"
up_s="$(awk '{ printf "%d", $1 }' /proc/uptime)"
echo "Uptime:           ${up_s} s (VM boot $(date -u -d "@$(( $(date +%s) - up_s ))" +%Y-%m-%dT%H:%M:%SZ))"
echo "Load average:     $(cut -d' ' -f1-3 /proc/loadavg) (start of window)"
for unit in horizon-xserver horizon-session "${SELKIES_UNIT}" nginx; do
  mono="$(systemctl show -p ActiveEnterTimestampMonotonic --value "${unit}" 2>/dev/null || true)"
  if [[ "${mono}" =~ ^[0-9]+$ && "${mono}" -gt 0 ]]; then
    awk -v u="${unit}" -v m="${mono}" 'BEGIN { printf "Active since boot: %-18s %.1f s\n", u, m / 1000000 }'
  else
    printf 'Active since boot: %-18s n/a\n' "${unit}"
  fi
done

has_gpu=false
if [[ -e /dev/nvidia0 && -x "${NVIDIA_SMI}" ]]; then
  has_gpu=true
fi

section "Sampling ${DURATION}s every ${INTERVAL}s (keep the browser tab open and idle)"
start_epoch="$(date +%s)"
: > "${TMP_DIR}/state"
: > "${TMP_DIR}/samples"
: > "${TMP_DIR}/gpu"
up0="$(uptime_ticks)"
sample 1 "${up0}" > /dev/null
prev_up="${up0}"
elapsed=0
while (( elapsed < DURATION )); do
  sleep "${INTERVAL}"
  elapsed=$(( elapsed + INTERVAL ))
  now_up="$(uptime_ticks)"
  printf '%d ' "$(( now_up - prev_up ))" >> "${TMP_DIR}/samples"
  sample 0 "${prev_up}" >> "${TMP_DIR}/samples"
  prev_up="${now_up}"
  if [[ "${has_gpu}" == "true" ]]; then
    gpu_sample >> "${TMP_DIR}/gpu" || true
  fi
done
load_end="$(cut -d' ' -f1-3 /proc/loadavg)"

section "CPU (vCPU = cores busy on average; 1.0 is one full vCPU)"
awk -v hz="${CLK_TCK}" -v groups="${GROUPS_LIST}" '
  {
    span += $1
    for (g = 1; g <= 5; g++) {
      t[g] += $(g + 1); m[g] += $(g + 6)
      v = ($1 > 0) ? $(g + 1) / $1 : 0
      if (v > peak[g]) peak[g] = v
    }
    s = ($1 > 0) ? ($2 + $3 + $4) / $1 : 0
    if (s > peak_sum) peak_sum = s
    sum_t += $2 + $3 + $4
    wm = $12
    n++
  }
  END {
    if (n == 0 || span == 0) { print "no samples"; exit 1 }
    split(groups, name, " ")
    printf "%-22s %10s %10s %12s\n", "group", "avg vCPU", "peak vCPU", "avg RSS MiB"
    for (g = 1; g <= 5; g++)
      printf "%-22s %10.3f %10.3f %12.1f\n", name[g], t[g] / span, peak[g], m[g] / n / 1024
    printf "%-22s %10.3f %10.3f %12.1f\n", "X + WM + Selkies", sum_t / span, peak_sum, (m[1] + m[2] + m[3]) / n / 1024
    printf "Window manager seen: %s; samples: %d; measured span: %.1f s\n", wm, n, span / hz
  }' "${TMP_DIR}/samples"
echo "Load average:     ${load_end} (end of window)"

section "Top processes in the window (vCPU)"
span_ticks="$(awk '{ s += $1 } END { print s + 0 }' "${TMP_DIR}/samples")"
awk -v span="${span_ticks}" '$3 > 0 { split($1, k, ":"); printf "%8.3f  %-8s %s\n", $3 / span, k[1], $4 }' \
  "${TMP_DIR}/state" | sort -rn | head -n 10

section "GPU"
if [[ "${has_gpu}" == "true" ]]; then
  LD_LIBRARY_PATH="${NVIDIA_LIB}" "${NVIDIA_SMI}" \
    --query-gpu=name,driver_version,memory.used,encoder.stats.sessionCount,encoder.stats.averageFps,encoder.stats.averageLatency \
    --format=csv 2>/dev/null || echo "nvidia-smi query failed"
  awk '$1 ~ /^[0-9]+$/ { sm += $1; n++ } $2 ~ /^[0-9]+$/ { enc += $2; ne++ }
    END { if (n) printf "GPU SM avg: %.1f %%\n", sm / n; else print "GPU SM avg: n/a";
          if (ne) printf "NVENC avg:  %.1f %%\n", enc / ne; else print "NVENC avg:  n/a" }' "${TMP_DIR}/gpu"
else
  echo "No GPU (/dev/nvidia0 or ${NVIDIA_SMI} missing)"
fi

section "Selkies"
selkies_pid="$(ps -eo pid=,args= | awk '/selkies/ && !/awk/ { print $1; exit }')"
if [[ -n "${selkies_pid}" ]]; then
  echo "PID ${selkies_pid}: $(tr '\0' ' ' < "/proc/${selkies_pid}/cmdline" | cut -c1-300)"
  encoder="$(tr '\0' '\n' < "/proc/${selkies_pid}/cmdline" | sed -n 's/^--encoder=//p' | head -n 1)"
  if [[ -z "${encoder}" && -r "/proc/${selkies_pid}/environ" ]]; then
    encoder="$(tr '\0' '\n' < "/proc/${selkies_pid}/environ" | sed -n 's/^SELKIES_ENCODER=//p' | head -n 1)"
  fi
  echo "Encoder:          ${encoder:-unknown (not in cmdline or environment)}"
else
  echo "Selkies process not found"
fi
journal_cmd=(journalctl -u "${SELKIES_UNIT}" --since "@${start_epoch}" --no-pager -o cat)
if ! journal="$("${journal_cmd[@]}" 2>/dev/null)" || [[ -z "${journal}" ]]; then
  journal="$(sudo -n "${journal_cmd[@]}" 2>/dev/null || true)"
fi
if [[ -n "${journal}" ]]; then
  echo "Journal lines in window: $(printf '%s\n' "${journal}" | wc -l)"
  echo "  backpressure:          $(printf '%s\n' "${journal}" | grep -ci 'backpressure' || true)"
  echo "  lost/dropped frames:   $(printf '%s\n' "${journal}" | grep -ciE 'lost|drop' || true)"
  echo "  errors/tracebacks:     $(printf '%s\n' "${journal}" | grep -ciE 'error|traceback|exception' || true)"
  echo "  last relevant lines:"
  printf '%s\n' "${journal}" | grep -iE 'backpressure|lost|drop|error|encoder' | tail -n 5 | sed 's/^/    /' || true
else
  echo "No journal access for ${SELKIES_UNIT} (needs systemd-journal group or passwordless sudo)"
fi
