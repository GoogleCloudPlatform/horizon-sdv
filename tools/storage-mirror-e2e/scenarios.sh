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

# Scenarios of the Storage Mirror kind harness; sourced by run.sh (needs lib.sh helpers, a port-forward to the
# controller API on 18443, ${WORK_DIR}/ca.crt and ${WORK_DIR}/token).

API_HOST="storage-mirror-module.horizon.svc.cluster.local"
API="https://${API_HOST}:18443/api/v1"
GITEA="https://gitea.e2e.svc.cluster.local:3000/e2e"
ROOT="/mnt/mirror-filestore-pvc/horizon-mirrors"

# api METHOD PATH [BODY] prints the body; HTTP status in ${WORK_DIR}/last-status.
api() {
  local method=$1 path=$2 body=${3:-}
  local args=(-sS --cacert "${WORK_DIR}/ca.crt" -H "Authorization: Bearer $(cat "${WORK_DIR}/token")"
    -H "X-Horizon-User: e2e-user" -H "Content-Type: application/json"
    --resolve "${API_HOST}:18443:127.0.0.1" -X "${method}" -o "${WORK_DIR}/last-body" -w '%{http_code}')
  [[ -n "${body}" ]] && args+=(-d "${body}")
  if ! curl "${args[@]}" "${API}${path}" >"${WORK_DIR}/last-status"; then
    echo '{}' >"${WORK_DIR}/last-body"
    echo 000 >"${WORK_DIR}/last-status"
  fi
  cat "${WORK_DIR}/last-body"
}
status_code() { cat "${WORK_DIR}/last-status"; }
api_up() {
  curl -fsS -o /dev/null --cacert "${WORK_DIR}/ca.crt" -H "Authorization: Bearer $(cat "${WORK_DIR}/token")" \
    --resolve "${API_HOST}:18443:127.0.0.1" "${API}/config"
}
# parallel_sync NAME sends two sync requests at the same time; prints "<http codes> <request ids>" and succeeds when both
# were accepted with the same request id.
parallel_sync() {
  local i pids=() codes ids
  for i in 1 2; do
    curl -sS --cacert "${WORK_DIR}/ca.crt" -H "Authorization: Bearer $(cat "${WORK_DIR}/token")" -H "X-Horizon-User: e2e-user-${i}" \
      --resolve "${API_HOST}:18443:127.0.0.1" -X POST -o "${WORK_DIR}/parallel-${i}.json" -w '%{http_code}\n' \
      "${API}/mirrors/$1/sync" >"${WORK_DIR}/parallel-${i}.code" &
    pids+=($!)
  done
  wait "${pids[@]}"
  codes="$(cat "${WORK_DIR}"/parallel-[12].code | sort -u | tr '\n' ' ')"
  ids="$(jq -r '.requestId // "none"' "${WORK_DIR}"/parallel-[12].json | sort -u | tr '\n' ' ')"
  echo "${codes}${ids}"
  [[ "${codes}" == "202 " && "${ids}" =~ ^[0-9a-f]{24}\ $ ]]
}
phase() { api GET "/mirrors/$1/status" | jq -r '.phase // empty'; }
phase_is() { [[ "$(phase "$1")" == "$2" ]]; }

# wait_phase NAME PHASE [TIMEOUT]: polls the status API, logging progress lines.
wait_phase() {
  local name=$1 want=$2 timeout=${3:-900} start
  start=$(date +%s)
  while (( $(date +%s) - start < timeout )); do
    local st
    st="$(api GET "/mirrors/${name}/status")"
    echo "${st}" >>"${WORK_DIR}/status-${name}.jsonl"
    local p
    p="$(jq -r '.phase // empty' <<<"${st}")"
    printf '  %s %s %s\n' "${name}" "${p}" "$(jq -c '.currentRun.progress // {} | {phase,state,projectsDone,projectsTotal,objectsReceived,refsUpdated,overallPercent}' <<<"${st}")" >&2
    if [[ "${p}" == "${want}" && "$(jq -r '.currentRun // empty | .workflowName' <<<"${st}")" == "" && "$(jq -r '.pendingRequestId // empty' <<<"${st}")" == "" ]]; then
      return 0
    fi
    sleep "${STATUS_POLL:-2}"
  done
  return 1
}

# seen_progress NAME FILTER: true when any recorded status line matches the jq filter.
seen_progress() { [[ -f "${WORK_DIR}/status-$1.jsonl" ]] && jq -e -s "map(select($2)) | length > 0" "${WORK_DIR}/status-$1.jsonl" >/dev/null; }

# onvol CMD runs CMD in a throwaway pod with the read-only mirror claim (any service account may mount it).
onvol() {
  local name="onvol-${RANDOM}${RANDOM}"
  local overrides
  overrides="$(jq -n --arg n "${name}" --arg cmd "$1" '{spec: {
    volumes: [{name: "m", persistentVolumeClaim: {claimName: "storage-mirror-ro", readOnly: true}}],
    containers: [{name: $n, image: "storage-mirror-sync:e2e", imagePullPolicy: "IfNotPresent",
      command: ["bash", "-c", $cmd], volumeMounts: [{name: "m", mountPath: "/mnt/mirror-filestore-pvc", readOnly: true}]}]}}')"
  k -n workflows run "${name}" --rm -i --quiet --restart=Never --image=storage-mirror-sync:e2e --overrides="${overrides}" 2>/dev/null
}

catalog_status_is() { onvol "grep -A12 '$1:' ${ROOT}/metadata.yaml" | grep -q "status: $2"; }
workflows_json() { k -n workflows get workflows -l horizon-sdv.io/module=storage-mirror -o json; }
running_count() { workflows_json | jq '[.items[] | select(.status.phase == "Running")] | length'; }

# post_event BODY posts straight to the Argo Events webhook (bypasses the controller), from the horizon-api namespace,
# which the platform webhook ingress policy admits.
post_event() {
  k -n horizon-api run "post-${RANDOM}${RANDOM}" --rm -i --quiet --restart=Never --image=curlimages/curl:8.11.1 -- \
    curl -fsS --max-time 30 -X POST -H 'Content-Type: application/json' -d "$1" \
    http://webhook-eventsource-svc.argo-events.svc.cluster.local:12000/events/workflow >/dev/null 2>&1
}

want() { [[ -z "${ONLY_SCENARIOS}" || " ${ONLY_SCENARIOS} " == *" $1 "* ]]; }

sc_cel() {
  local out
  out="$(k apply --dry-run=server -f - 2>&1 <<'EOF' || true
apiVersion: storagemirror.horizon-sdv.io/v1alpha1
kind: StorageMirrorConfig
metadata: {name: other, namespace: horizon}
spec: {volume: {capacityGb: 1024, zone: "e2e-zone", network: "e2e-network"}}
EOF
)"
  check "CEL: StorageMirrorConfig must be named default" grep -q "must be named default" <<<"${out}"
  out="$(k patch storagemirrorconfig default -n horizon --type merge -p '{"spec":{"scheduleAll":{"enabled":true,"cron":"H 2 * * *"}}}' --dry-run=server 2>&1 || true)"
  check "CEL: scheduleAll refuses a Jenkins hashed cron" grep -qF "Jenkins hashed cron (H) is not supported; use explicit minutes and hours (UTC)" <<<"${out}"
  out="$(k patch storagemirrorconfig default -n horizon --type merge -p '{"spec":{"volume":{"capacityGb":768}}}' --dry-run=server 2>&1 || true)"
  check "CEL: capacity cannot shrink / below minimum" grep -qiE "decreased|should be greater than or equal to 1024" <<<"${out}"
  out="$(k apply --dry-run=server -f - 2>&1 <<'EOF' || true
apiVersion: storagemirror.horizon-sdv.io/v1alpha1
kind: StorageMirror
metadata: {name: bad, namespace: horizon}
spec: {kind: Repo, git: {url: "https://x/y.git"}}
EOF
)"
  check "CEL: spec.git on a Repo mirror is rejected" grep -q "must match spec.kind" <<<"${out}"
}

sc_volume() {
  TIMEOUT=600 POLL=5 wait_for bash -c "${KUBECTL} --kubeconfig ${KCFG} --context ${KCTX} -n horizon get storagemirrorconfig default -o json | jq -e '.status.conditions[] | select(.type==\"VolumeInitialized\" and .status==\"True\")'"
  check "volume-init reported the catalog (VolumeInitialized=True)" test $? -eq 0
  check "metadata.yaml created on the NFS volume" eval "onvol 'cat ${ROOT}/metadata.yaml' | grep -q horizon-mirrors"
  check "Jenkins claim sdv-mirror-filestore-pvc is Bound" bash -c "[ \"\$(${KUBECTL} --kubeconfig ${KCFG} --context ${KCTX} -n jenkins get pvc sdv-mirror-filestore-pvc -o jsonpath='{.status.phase}')\" = Bound ]"
  check "Jenkins PV is read-only" bash -c "[ \"\$(${KUBECTL} --kubeconfig ${KCFG} --context ${KCTX} get pv storage-mirror-jenkins -o jsonpath='{.spec.nfs.readOnly}')\" = true ]"
}

sc_vap() {
  local out
  out="$(k -n workflows apply --dry-run=server -f - 2>&1 <<'EOF' || true
apiVersion: v1
kind: Pod
metadata: {name: rw-intruder, namespace: workflows}
spec:
  containers: [{name: c, image: busybox:stable, volumeMounts: [{name: m, mountPath: /m}]}]
  volumes: [{name: m, persistentVolumeClaim: {claimName: storage-mirror-rw}}]
EOF
)"
  check "admission: only storage-mirror-sync may mount storage-mirror-rw" grep -q "only the storage-mirror-sync service account" <<<"${out}"
  out="$(k -n workflows apply --dry-run=server -f - 2>&1 <<'EOF' || true
apiVersion: v1
kind: Pod
metadata: {name: secret-intruder, namespace: workflows}
spec:
  serviceAccountName: storage-mirror-sync
  containers: [{name: c, image: busybox:stable, volumeMounts: [{name: s, mountPath: /s}]}]
  volumes: [{name: s, secret: {secretName: storage-mirror-module-api-token}}]
EOF
)"
  check "admission: storage-mirror-sync may not mount other Secrets" grep -q "may mount only Secrets named storage-mirror-git-" <<<"${out}"
  out="$(k -n workflows apply --dry-run=server -f - 2>&1 <<'EOF' || true
apiVersion: v1
kind: Pod
metadata: {name: secret-allowed, namespace: workflows}
spec:
  serviceAccountName: storage-mirror-sync
  containers: [{name: c, image: busybox:stable, volumeMounts: [{name: g, mountPath: /g}, {name: t, mountPath: /t}]}]
  volumes: [{name: g, secret: {secretName: storage-mirror-git-e2e}}, {name: t, secret: {secretName: storage-mirror-module-api-tls}}]
EOF
)"
  check "admission: storage-mirror-sync may mount storage-mirror-git-* and the API CA Secret" grep -q "secret-allowed created (server dry run)" <<<"${out}"
}

sc_flock() {
  local name="flock-${RANDOM}" out
  out="$(k -n workflows run "${name}" --rm -i --quiet --restart=Never --image=storage-mirror-sync:e2e --overrides="$(jq -n --arg n "${name}" '{spec: {
    serviceAccountName: "storage-mirror-sync", securityContext: {runAsUser: 1000, runAsGroup: 1000},
    volumes: [{name: "m", persistentVolumeClaim: {claimName: "storage-mirror-rw"}}],
    containers: [{name: $n, image: "storage-mirror-sync:e2e", imagePullPolicy: "IfNotPresent", command: ["bash", "-c",
      "L=/mnt/mirror-filestore-pvc/horizon-mirrors/.storage-mirror/catalog.lock; flock -x $L sleep 15 & sleep 3; if flock -n -x $L true; then echo NOT-LOCKED; else echo LOCKED; fi; wait"],
      volumeMounts: [{name: "m", mountPath: "/mnt/mirror-filestore-pvc"}]}]}}')" 2>&1 || true)"
  check "flock on the NFS share blocks a second locker" grep -q "^LOCKED" <<<"${out}"
}

sc_create_repo() {
  local res req
  res="$(api POST /mirrors '{"name":"aosp-e2e","kind":"repo","repo":{"syncJobs":2}}')"
  check "create repo mirror: HTTP 201" test "$(status_code)" = 201
  req="$(jq -r .requestId <<<"${res}")"
  wait_phase aosp-e2e Ready 1200
  check "repo mirror reaches Ready" test $? -eq 0
  check "fetch progress reported project counts" seen_progress aosp-e2e '.currentRun.progress.phase == "fetch" and .currentRun.progress.projectsTotal >= 3'
  check "progress state running seen with Initializing" seen_progress aosp-e2e '.phase == "Initializing" and .currentRun.progress.state == "running"'
  check "Workflow carries labelsFrom request-id and mirror labels" eval "workflows_json | jq -e --arg r '${req}' '[.items[] | select(.metadata.labels[\"storagemirror.horizon-sdv.io/request-id\"] == \$r and .metadata.labels[\"storagemirror.horizon-sdv.io/mirror\"] == \"aosp-e2e\")] | length == 1'"
  local cat
  cat="$(onvol "cat ${ROOT}/metadata.yaml")"
  check "catalog entry in Jenkins format (type repo, status ready, created_by)" bash -c "grep -q 'aosp-e2e:' <<<'${cat}' && grep -q 'type: repo' <<<'${cat}' && grep -q 'status: ready' <<<'${cat}' && grep -q 'created_by: e2e-user' <<<'${cat}'"
  check "repo mirror tree (.repo and project repositories)" eval "onvol 'test -d ${ROOT}/aosp-e2e/.repo && ls -d ${ROOT}/aosp-e2e/p1.git ${ROOT}/aosp-e2e/p2.git'"
  check "prune-refs removed refs/changes/*" eval "[ -z \"\$(onvol 'git -C ${ROOT}/aosp-e2e/p1.git for-each-ref refs/changes')\" ]"
}

sc_create_git_lfs() {
  api POST /mirrors "{\"name\":\"lfs-e2e\",\"kind\":\"git\",\"git\":{\"url\":\"${GITEA}/lfsrepo.git\"},\"lfs\":\"auto\"}" >/dev/null
  check "create git mirror: HTTP 201" test "$(status_code)" = 201
  wait_phase lfs-e2e Ready 900
  check "git mirror reaches Ready" test $? -eq 0
  check "git-lfs auto detected" bash -c "[ \"\$(curl -sS --cacert ${WORK_DIR}/ca.crt -H 'Authorization: Bearer $(cat "${WORK_DIR}/token")' --resolve ${API_HOST}:18443:127.0.0.1 ${API}/mirrors/lfs-e2e | jq -r .status.lfsDetected)\" = true ]"
  check "LFS objects fetched into the mirror" eval "[ \"\$(onvol 'find ${ROOT}/lfs-e2e/lfs/objects -type f | wc -l')\" -ge 1 ]"
  check "git mirror is a bare repository with refs" eval "onvol 'git -C ${ROOT}/lfs-e2e rev-parse refs/heads/main'"
}

sc_create_git_credentials() {
  # Private upstream: the credentials Secret is mounted next to the API CA (both under /etc/storage-mirror).
  k -n workflows create secret generic storage-mirror-git-e2e --from-literal=username=e2e \
    --from-literal=password="${GITEA_PASSWORD}" --dry-run=client -o yaml | k apply -f - >/dev/null
  api POST /mirrors "{\"name\":\"private-e2e\",\"kind\":\"git\",\"git\":{\"url\":\"${GITEA}/private-repo.git\",\"credentialsSecretName\":\"storage-mirror-git-e2e\"}}" >/dev/null
  check "create git mirror with credentials: HTTP 201" test "$(status_code)" = 201
  wait_phase private-e2e Ready 600
  check "private git mirror reaches Ready (credentials Secret mounted)" test $? -eq 0
  check "private mirror has the upstream ref" eval "onvol 'git -C ${ROOT}/private-e2e rev-parse refs/heads/main'"
  check "credentials do not appear in metadata.yaml" eval "! onvol 'grep -q \"${GITEA_PASSWORD}\" ${ROOT}/metadata.yaml'"
}

sc_sync_progress() {
  seed update
  rm -f "${WORK_DIR}/status-aosp-e2e.jsonl"
  local req
  parallel_sync aosp-e2e
  check "two parallel sync requests: HTTP 202 with one request id" test $? -eq 0
  req="$(jq -r .requestId "${WORK_DIR}/parallel-1.json")"
  wait_phase aosp-e2e Ready 900
  check "sync finishes Ready" test $? -eq 0
  check "Syncing phase with fetch progress observed" seen_progress aosp-e2e '.phase == "Syncing" and .currentRun.progress.phase != null'
  check "lastRun is a successful storage-mirror-sync" bash -c "[ \"\$(curl -sS --cacert ${WORK_DIR}/ca.crt -H 'Authorization: Bearer $(cat "${WORK_DIR}/token")' --resolve ${API_HOST}:18443:127.0.0.1 ${API}/mirrors/aosp-e2e/status | jq -r '.lastRun.template + \"/\" + .lastRun.phase')\" = storage-mirror-sync/Succeeded ]"
  check "one Workflow for the two parallel requests" eval "workflows_json | jq -e --arg r '${req}' '[.items[] | select(.metadata.labels[\"storagemirror.horizon-sdv.io/request-id\"] == \$r)] | length == 1'"
}

sc_batch_semaphore() {
  local max=0 n start batch
  batch="$(api POST /syncs '{"all":true}' | jq -r '.batchId // empty')"
  check "batch sync: HTTP 202 with a batch id" test "$(status_code)/${#batch}" = 202/24
  start=$(date +%s)
  while (( $(date +%s) - start < 900 )); do
    n="$(running_count)"
    (( n > max )) && max=$n
    if [[ "$(phase aosp-e2e)" == Ready && "$(phase lfs-e2e)" == Ready ]] && \
       [[ "$(workflows_json | jq '[.items[] | select(.status.phase == "Running" or .status.phase == "Pending" or .status.phase == null)] | length')" == 0 ]]; then
      break
    fi
    sleep 2
  done
  check "semaphore: at most 1 mirror workflow Running at a time (max seen ${max})" test "${max}" -le 1
  check "batch: both mirrors Ready afterwards" bash -c "[ \"\$(curl -sS --cacert ${WORK_DIR}/ca.crt -H 'Authorization: Bearer $(cat "${WORK_DIR}/token")' --resolve ${API_HOST}:18443:127.0.0.1 ${API}/mirrors | jq '[.items[] | select(.managed and .status.phase == \"Ready\")] | length')\" -ge 2 ]"
  check "batch: ends as succeeded; its Workflows carry the batch label" test "$(batch_state "${batch}" | cut -d' ' -f1)/$(workflows_json | jq --arg b "${batch}" '[.items[] | select(.metadata.labels["storagemirror.horizon-sdv.io/batch-id"] == $b)] | length > 0')" = succeeded/true
}

sc_mutex() {
  # Two sync events for the same mirror straight to Argo Events: the per-directory mutex must serialise them.
  local body
  body="$(jq -nc '{workflowTemplateName: "storage-mirror-sync", workflowTemplateNamespace: "workflows", horizonModule: "storage-mirror",
    horizonSubmittedFrom: "api", horizonSubmittedBy: "e2e-mutex", mirror: "lfs-e2e", directory: "lfs-e2e", requestId: ("mutex" + (now|tostring|gsub("\\.";"")))}')"
  post_event "${body}"
  post_event "$(jq -c '.requestId += "b"' <<<"${body}")"
  local both=0 start
  start=$(date +%s)
  while (( $(date +%s) - start < 600 )); do
    n="$(workflows_json | jq '[.items[] | select(.metadata.labels["storagemirror.horizon-sdv.io/mirror"] == "lfs-e2e" and .status.phase == "Running")] | length')"
    (( n > 1 )) && both=1
    [[ "$(workflows_json | jq '[.items[] | select((.metadata.labels["storagemirror.horizon-sdv.io/request-id"] // "") | startswith("mutex")) | select(.status.phase == "Succeeded")] | length')" -ge 2 ]] && break
    sleep 2
  done
  check "mutex: two runs of one mirror never Running together" test "${both}" = 0
  wait_phase lfs-e2e Ready 300
  check "webhook-posted runs keep the mirror Ready" test $? -eq 0
}

# hold_catalog_lock NAME holds the metadata.yaml flock from pod NAME (writer identity) until the pod is deleted, so a
# run started meanwhile blocks at its first catalog update; this keeps the cancel scenario independent of how fast the
# seed syncs.
hold_catalog_lock() {
  k -n workflows run "$1" --rm -i --quiet --restart=Never --image=storage-mirror-sync:e2e --overrides="$(jq -n --arg n "$1" '{spec: {
    serviceAccountName: "storage-mirror-sync", securityContext: {runAsUser: 1000, runAsGroup: 1000},
    volumes: [{name: "m", persistentVolumeClaim: {claimName: "storage-mirror-rw"}}],
    containers: [{name: $n, image: "storage-mirror-sync:e2e", imagePullPolicy: "IfNotPresent", command: ["bash", "-c",
      "flock -x /mnt/mirror-filestore-pvc/horizon-mirrors/.storage-mirror/catalog.lock sleep 600"],
      volumeMounts: [{name: "m", mountPath: "/mnt/mirror-filestore-pvc"}]}]}}')" </dev/null >/dev/null 2>&1
}

# Argo can report "running" while the pod is still initializing. Only an agent
# report has updatedAt and confirms the cancellation handler is in place.
sync_agent_running() {
  api GET /mirrors/aosp-e2e/status | jq -e --arg req "$1" '
    .phase == "Syncing" and .currentRun.requestId == $req and
    .currentRun.progress.state == "running" and .currentRun.progress.updatedAt != null'
}

cancel_locked_sync() {
  local req
  TIMEOUT=60 POLL=1 wait_for k -n workflows wait --for=condition=Ready "pod/$1" --timeout=5s ||
    { fail "cancel: catalog lock pod not ready"; return 1; }
  req="$(api POST /mirrors/aosp-e2e/sync | jq -r '.requestId // empty')"
  [[ "$(status_code)" == 202 && -n "${req}" ]] ||
    { fail "cancel: sync request not accepted"; return 1; }
  TIMEOUT=120 POLL=1 wait_for sync_agent_running "${req}" ||
    { fail "cancel: no agent progress for request ${req}"; return 1; }
  api POST /mirrors/aosp-e2e/sync/cancel >/dev/null
  [[ "$(status_code)" == 202 ]] || { fail "cancel: expected HTTP 202, got $(status_code)"; return 1; }
  pass "cancel: HTTP 202"
}

sc_cancel() {
  local holder="catalog-lock-${RANDOM}"
  hold_catalog_lock "${holder}" &
  local holder_pid=$! rc=0
  cancel_locked_sync "${holder}" || rc=$?
  # Always release the lock, even if a prerequisite failed.
  k -n workflows delete pod "${holder}" --grace-period=0 --force --wait=false >/dev/null 2>&1
  wait "${holder_pid}" 2>/dev/null || true
  [[ "${rc}" == 0 ]] || return 1
  wait_phase aosp-e2e Error 600
  check "cancelled run leaves phase Error" test $? -eq 0
  TIMEOUT=90 POLL=3 wait_for catalog_status_is aosp-e2e error
  check "catalog status error after cancel" test $? -eq 0
  api POST /mirrors/aosp-e2e/sync >/dev/null
  wait_phase aosp-e2e Ready 900
  check "next sync after cancel recovers to Ready" test $? -eq 0
}

sc_restart() {
  api POST /mirrors/aosp-e2e/sync >/dev/null
  TIMEOUT=300 POLL=2 wait_for phase_is aosp-e2e Syncing
  local old secrets_before
  secrets_before="$(k -n horizon get secret storage-mirror-module-api-token storage-mirror-module-api-tls -o json | jq -c '[.items[].data]')"
  old="$(k -n horizon get pods -l app.kubernetes.io/name=storage-mirror-module -o jsonpath='{.items[0].metadata.name}')"
  k -n horizon delete pod "${old}" --wait=true --timeout=120s
  k -n horizon wait --for=condition=Ready pod -l app.kubernetes.io/name=storage-mirror-module --timeout=300s
  # run.sh's port-forward loop reconnects to the new pod.
  TIMEOUT=60 POLL=2 wait_for api_up
  wait_phase aosp-e2e Ready 900
  check "controller restart mid-sync: mirror still reaches Ready" test $? -eq 0
  check "restart reuses the API token and TLS Secrets" test "$(k -n horizon get secret storage-mirror-module-api-token storage-mirror-module-api-tls -o json | jq -c '[.items[].data]')" = "${secrets_before}"
  check "history keeps the run across the restart" bash -c "[ \"\$(curl -sS --cacert ${WORK_DIR}/ca.crt -H 'Authorization: Bearer $(cat "${WORK_DIR}/token")' --resolve ${API_HOST}:18443:127.0.0.1 ${API}/mirrors/aosp-e2e/runs | jq '[.items[] | select(.phase == \"Succeeded\")] | length')\" -ge 2 ]"
}

sc_delete_retain_import() {
  api DELETE /mirrors/lfs-e2e >/dev/null
  check "delete (retain): HTTP 202" test "$(status_code)" = 202
  TIMEOUT=120 wait_for bash -c "! ${KUBECTL} --kubeconfig ${KCFG} --context ${KCTX} -n horizon get storagemirror lfs-e2e"
  check "retain delete removes the CR" test $? -eq 0
  check "retain delete keeps the data" eval "onvol 'test -d ${ROOT}/lfs-e2e/objects'"
  check "retained mirror listed as unmanaged" bash -c "[ \"\$(curl -sS --cacert ${WORK_DIR}/ca.crt -H 'Authorization: Bearer $(cat "${WORK_DIR}/token")' --resolve ${API_HOST}:18443:127.0.0.1 ${API}/mirrors | jq -r '.items[] | select(.name==\"lfs-e2e\") | .managed')\" = false ]"
  api POST /import '{"mirrors":["lfs-e2e"]}' >/dev/null
  check "import brings it back under management" bash -c "${KUBECTL} --kubeconfig ${KCFG} --context ${KCTX} -n horizon get storagemirror lfs-e2e"
}

sc_delete_purge() {
  api DELETE "/mirrors/aosp-e2e?purge=true" >/dev/null
  check "purge without confirm is refused (HTTP 400)" test "$(status_code)" = 400
  api DELETE "/mirrors/aosp-e2e?purge=true&confirm=aosp-e2e" >/dev/null
  check "purge: HTTP 202" test "$(status_code)" = 202
  TIMEOUT=600 POLL=5 wait_for bash -c "! ${KUBECTL} --kubeconfig ${KCFG} --context ${KCTX} -n horizon get storagemirror aosp-e2e"
  check "purge: CR released after the delete run" test $? -eq 0
  check "purge: directory removed" eval "onvol 'test ! -e ${ROOT}/aosp-e2e'"
  check "purge: catalog entry removed" eval "! onvol 'cat ${ROOT}/metadata.yaml' | grep -q 'aosp-e2e:'"
}

run_scenarios() {
  # Scenarios record failures and carry on.
  set +e +o pipefail
  want cel && sc_cel
  want volume && sc_volume
  want vap && sc_vap
  want flock && sc_flock
  want create-repo && sc_create_repo
  want create-git-lfs && sc_create_git_lfs
  want create-git-credentials && sc_create_git_credentials
  want sync && sc_sync_progress
  want batch && sc_batch_semaphore
  want mutex && sc_mutex
  want cancel && sc_cancel
  want restart && sc_restart
  want retain && sc_delete_retain_import
  want purge && sc_delete_purge
  skip "Argo CD Delete=false on CRDs (no Argo CD in the harness; remains open)"
  skip "Horizon CLI end to end (needs Horizon API + Keycloak; CLI rendering is unit-tested)"
}

# --- --apiserver-only: real kube-apiserver, controller running locally, Argo replaced by simulated Workflows ---

EVENTS="${WORK_DIR}/events.jsonl"

# sim_workflow NAME TEMPLATE MIRROR REQUEST_ID PHASE: create or update a Workflow as Argo would.
sim_workflow() {
  local name=$1 tmpl=$2 mirror=$3 rid=$4 ph=$5 now patch
  now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  if ! k -n workflows get workflow "${name}" >/dev/null 2>&1; then
    k create -f - >/dev/null <<WF
apiVersion: argoproj.io/v1alpha1
kind: Workflow
metadata:
  name: ${name}
  namespace: workflows
  labels:
    horizon-sdv.io/module: storage-mirror
    storagemirror.horizon-sdv.io/mirror: "${mirror}"
    storagemirror.horizon-sdv.io/request-id: "${rid}"
    workflows.argoproj.io/workflow-template: ${tmpl}
spec:
  workflowTemplateRef: {name: ${tmpl}}
WF
  fi
  patch="$(jq -nc --arg p "${ph}" --arg t "${now}" 'if ($p == "Succeeded" or $p == "Failed") then {status: {phase: $p, finishedAt: $t}} else {status: {phase: $p, startedAt: $t}} end')"
  k -n workflows patch workflow "${name}" --type merge -p "${patch}" >/dev/null
}

agent_progress() {
  local run=$1 mirror=$2 json=$3 tok
  tok="$(k -n workflows get secret storage-mirror-module-api-token -o jsonpath='{.data.storage-mirror-agent}' | base64 -d)"
  curl -sS -o /dev/null -w '%{http_code}' --cacert "${WORK_DIR}/ca.crt" -H "Authorization: Bearer ${tok}" \
    --resolve "${API_HOST}:18443:127.0.0.1" -X PUT -d "$(jq -nc --arg m "${mirror}" --argjson p "${json}" '{mirror: $m, progress: $p}')" \
    "https://${API_HOST}:18443/internal/v1/runs/${run}/progress"
}

# agent_catalog ENTRY...: report a catalog of repo mirrors with these directories, as mirror-agent does.
agent_catalog() {
  local tok
  tok="$(k -n workflows get secret storage-mirror-module-api-token -o jsonpath='{.data.storage-mirror-agent}' | base64 -d)"
  curl -sS -o /dev/null -w '%{http_code}' --cacert "${WORK_DIR}/ca.crt" -H "Authorization: Bearer ${tok}" \
    --resolve "${API_HOST}:18443:127.0.0.1" -X POST \
    -d "$(jq -nc '{metadataYaml: ({"horizon-mirrors": ($ARGS.positional | map({(.): {name: ., type: "repo", manifest_url: "https://example.com/manifest", status: "ready"}}) | add)} | tojson), usage: {}}' --args "$@")" \
    "https://${API_HOST}:18443/internal/v1/catalog"
}

events_with() { [[ -f "${EVENTS}" ]] && grep -c -- "$1" "${EVENTS}" || echo 0; }
event_for() { grep -- "\"requestId\":\"$1\"" "${EVENTS}" | tail -1; }
has_event_for() { [[ -n "$(event_for "$1")" ]]; }
cr_json() { k -n horizon get storagemirror "$1" -o json; }
cr_absent() { ! k -n horizon get storagemirror "$1" >/dev/null 2>&1; }
volume_ready() { [[ "$(k -n horizon get smc default -o jsonpath='{.status.volume.phase}')" == Ready ]]; }

sc_sim_volume() {
  TIMEOUT=60 wait_for volume_ready
  check "sim: test volume Ready" test $? -eq 0
  check "sim: three static PVs on the test NFS server" test "$(k get pv -l horizon-sdv.io/module=storage-mirror -o json | jq '[.items[] | select(.spec.nfs.server != null)] | length')" = 3
  check "sim: RO and Jenkins PVs are read-only" test "$(k get pv storage-mirror-workflows-ro storage-mirror-jenkins -o json | jq '[.items[] | select(.spec.nfs.readOnly)] | length')" = 2
  check "sim: claims created in workflows and jenkins" k -n workflows get pvc storage-mirror-rw storage-mirror-ro
  check "sim: Jenkins claim created" k -n jenkins get pvc sdv-mirror-filestore-pvc
  check "sim: controller created the API Secrets; copies carry one caller token each" test \
    "$(k -n workflows get secret storage-mirror-module-api-token -o json | jq -c '.data | keys')/$(k -n horizon-api get secret storage-mirror-module-api-token -o json | jq -c '.data | keys')" = '["storage-mirror-agent"]/["horizon-api"]'
  TIMEOUT=60 POLL=1 wait_for test "$(events_with storage-mirror-volume-init)" -ge 1
  sleep 5
  check "sim: volume-init dispatched once" test "$(events_with storage-mirror-volume-init)" = 1
}

sc_sim_lifecycle() {
  local res rid ev st
  res="$(api POST /mirrors '{"name":"aosp","kind":"repo"}')"
  check "sim: create HTTP 201" test "$(status_code)" = 201
  rid="$(jq -r .requestId <<<"${res}")"
  TIMEOUT=30 POLL=1 wait_for has_event_for "${rid}"
  ev="$(event_for "${rid}")"
  check "sim: create event carries template, mirror, defaults and submitter" jq -e '.workflowTemplateName == "storage-mirror-create" and .mirror == "aosp" and .directory == "aosp" and .kind == "repo" and (.manifestUrl | length > 0) and .horizonSubmittedBy == "e2e-user" and .submittedBy == "e2e-user"' <<<"${ev}"
  check "sim: data finalizer added" jq -e '.metadata.finalizers | index("storagemirror.horizon-sdv.io/data") != null' <<<"$(cr_json aosp)"
  res="$(api POST /mirrors/aosp/sync)"
  check "sim: sync while a request is pending is folded into it" test "$(status_code)/$(events_with '"mirror":"aosp"')" = "202/1"
  check "sim: the folded sync returns the pending request id" test "$(jq -r .requestId <<<"${res}")" = "${rid}"

  sim_workflow storage-mirror-create-sim1 storage-mirror-create aosp "${rid}" Running
  check "sim: agent progress accepted (204)" test "$(agent_progress storage-mirror-create-sim1 aosp '{"phase":"fetch","state":"running","projectsDone":2,"projectsTotal":3,"overallPercent":54}')" = 204
  check "sim: progress for another mirror rejected (403)" test "$(agent_progress storage-mirror-create-sim1 other '{}')" = 403
  sleep 3
  st="$(api GET /mirrors/aosp/status)"
  check "sim: status Initializing with live progress 2/3 54%" jq -e '.phase == "Initializing" and .catalogStatus == "syncing" and .currentRun.progress.projectsDone == 2 and .currentRun.progress.projectsTotal == 3 and .currentRun.progress.overallPercent == 54 and (.pendingRequestId // "") == ""' <<<"${st}"
  sim_workflow storage-mirror-create-sim1 storage-mirror-create aosp "${rid}" Succeeded
  TIMEOUT=30 POLL=1 wait_for phase_is aosp Ready
  check "sim: Succeeded run makes the mirror Ready with history" jq -e '.status.lastSuccessfulSyncTime != null and (.status.history | length) == 1 and .status.catalogStatus == "ready"' <<<"$(cr_json aosp)"

  res="$(api POST /mirrors/aosp/sync)"
  rid="$(jq -r .requestId <<<"${res}")"
  TIMEOUT=30 POLL=1 wait_for has_event_for "${rid}"
  check "sim: sync event dispatched" jq -e '.workflowTemplateName == "storage-mirror-sync"' <<<"$(event_for "${rid}")"
  sim_workflow storage-mirror-sync-sim2 storage-mirror-sync aosp "${rid}" Running
  TIMEOUT=30 POLL=1 wait_for phase_is aosp Syncing
  check "sim: phase Syncing while the sync runs" test $? -eq 0
  sim_workflow storage-mirror-sync-sim2 storage-mirror-sync aosp "${rid}" Failed
  TIMEOUT=30 POLL=1 wait_for phase_is aosp Error
  check "sim: failed sync gives phase Error" test $? -eq 0

  # A create Workflow for a mirror without a CR (posted straight to the webhook) is not adopted.
  k create -f - >/dev/null <<'WF'
apiVersion: argoproj.io/v1alpha1
kind: Workflow
metadata:
  name: storage-mirror-create-direct
  namespace: workflows
  labels: {horizon-sdv.io/module: storage-mirror, storagemirror.horizon-sdv.io/mirror: direct, workflows.argoproj.io/workflow-template: storage-mirror-create}
spec:
  workflowTemplateRef: {name: storage-mirror-create}
  arguments:
    parameters:
      - {name: mirror, value: direct}
      - {name: kind, value: git}
      - {name: gitUrl, value: "https://example.com/direct.git"}
WF
  sleep 5
  check "sim: a create Workflow without a StorageMirror is not adopted" cr_absent direct
  api POST /mirrors '{"name":"keep","kind":"git","git":{"url":"https://example.com/keep.git"}}' >/dev/null
  check "sim: second mirror created (HTTP 201)" test "$(status_code)" = 201

  api DELETE "/mirrors/aosp?purge=true&confirm=aosp" >/dev/null
  check "sim: purge HTTP 202" test "$(status_code)" = 202
  TIMEOUT=30 POLL=1 wait_for test "$(events_with storage-mirror-delete)" -ge 1
  ev="$(grep storage-mirror-delete "${EVENTS}" | tail -1)"
  rid="$(jq -r .requestId <<<"${ev}")"
  check "sim: delete event has confirm = directory" jq -e '.confirm == "aosp" and .directory == "aosp"' <<<"${ev}"
  check "sim: CR kept until the delete run succeeds" k -n horizon get storagemirror aosp
  sim_workflow storage-mirror-delete-sim3 storage-mirror-delete aosp "${rid}" Succeeded
  TIMEOUT=30 POLL=1 wait_for cr_absent aosp
  check "sim: CR released after the delete run" test $? -eq 0
  api DELETE /mirrors/keep >/dev/null
  TIMEOUT=30 POLL=1 wait_for cr_absent keep
  check "sim: Retain delete releases the CR without a delete run" test "$?/$(events_with storage-mirror-delete)" = "0/1"
}

pending_id() { api GET "/mirrors/$1/status" | jq -r '.pendingRequestId // empty'; }
not_pending() { [[ -z "$(pending_id "$1")" ]]; }
dispatch_failed() { api GET "/mirrors/$1/status" | jq -e '.conditions[] | select(.type == "Dispatched" and .reason == "DispatchFailed")' >/dev/null; }
handled() { jq -e '.status.lastHandledSyncRequest == .metadata.annotations["storagemirror.horizon-sdv.io/sync-requested-at"]' <<<"$(cr_json "$1")" >/dev/null; }

# Request tracking against a real API server: parallel requests, and an events webhook that is down.
sc_sim_requests() {
  local rid
  rid="$(api POST /mirrors '{"name":"track","kind":"git","git":{"url":"https://example.com/track.git"}}' | jq -r .requestId)"
  check "sim: status shows the create request id right after the 201" test "$(pending_id track)" = "${rid}"
  TIMEOUT=30 POLL=1 wait_for has_event_for "${rid}"
  sim_workflow storage-mirror-create-track storage-mirror-create track "${rid}" Succeeded
  TIMEOUT=30 POLL=1 wait_for phase_is track Ready

  parallel_sync track
  check "sim: two parallel syncs get HTTP 202 and one request id" test $? -eq 0
  rid="$(jq -r .requestId "${WORK_DIR}/parallel-1.json")"
  check "sim: status shows the sync request id right after the 202" test "$(pending_id track)" = "${rid}"
  TIMEOUT=30 POLL=1 wait_for has_event_for "${rid}"
  sleep 3
  check "sim: two parallel syncs dispatch one event" test "$(grep storage-mirror-sync "${EVENTS}" | grep -c '"mirror":"track"')" = 1
  sim_workflow storage-mirror-sync-track1 storage-mirror-sync track "${rid}" Succeeded
  TIMEOUT=30 POLL=1 wait_for not_pending track

  touch "${EVENTS}.down"
  rid="$(api POST /mirrors/track/sync | jq -r .requestId)"
  TIMEOUT=30 POLL=1 wait_for dispatch_failed track
  check "sim: failed dispatch keeps the request pending and not handled" bash -c "[ '$?' = 0 ] && [ '$(pending_id track)' = '${rid}' ] && [ '$(handled track && echo handled)' = '' ]"
  rm -f "${EVENTS}.down"
  TIMEOUT=60 POLL=1 wait_for has_event_for "${rid}"
  check "sim: the same request id is sent again when the webhook is back" test $? -eq 0
  TIMEOUT=10 POLL=1 wait_for handled track
  check "sim: the request is handled after the successful dispatch, once" test "$?/$(events_with "\"requestId\":\"${rid}\"")" = "0/1"
  sim_workflow storage-mirror-sync-track2 storage-mirror-sync track "${rid}" Succeeded
  TIMEOUT=30 POLL=1 wait_for not_pending track
  api DELETE /mirrors/track >/dev/null
  TIMEOUT=30 POLL=1 wait_for cr_absent track

  touch "${EVENTS}.down"
  api POST /mirrors '{"name":"replaced","kind":"git","git":{"url":"https://example.com/replaced.git"}}' >/dev/null
  TIMEOUT=30 POLL=1 wait_for dispatch_failed replaced
  sim_workflow storage-mirror-create-replaced storage-mirror-create replaced e2e-other-request Succeeded
  TIMEOUT=30 POLL=1 wait_for phase_is replaced Ready
  check "sim: a create request that failed to dispatch is closed when another run creates the mirror" not_pending replaced
  rm -f "${EVENTS}.down"
  rid="$(api POST /mirrors/replaced/sync | jq -r .requestId)"
  TIMEOUT=30 POLL=1 wait_for has_event_for "${rid}"
  check "sim: the next sync of that mirror is dispatched" test $? -eq 0
  sim_workflow storage-mirror-sync-replaced storage-mirror-sync replaced "${rid}" Succeeded
  TIMEOUT=30 POLL=1 wait_for not_pending replaced
  api DELETE /mirrors/replaced >/dev/null
  TIMEOUT=30 POLL=1 wait_for cr_absent replaced
}

# stored_options MIRROR: the option annotations of the pending request as for/gc/timeout.
stored_options() { jq -r '.metadata.annotations as $a | ["for", "gc", "timeout"] | map($a["storagemirror.horizon-sdv.io/sync-" + {for: "options-for", gc: "gc", timeout: "timeout"}[.]] // "") | join("/")' <<<"$(cr_json "$1")"; }
no_options() { [[ "$(stored_options "$1")" == "//" ]]; }
event_options() { jq -r '.gc + "/" + .syncTimeout' <<<"$(event_for "$1")"; }

# Options of one run (gc, timeout). The module values set gc Auto and a git timeout of 30m.
sc_sim_options() {
  local rid res
  rid="$(api POST /mirrors '{"name":"opts","kind":"git","git":{"url":"https://example.com/opts.git"},"syncTimeout":"2h","gc":"Aggressive","firstRunSyncTimeout":"5h"}' | jq -r .requestId)"
  TIMEOUT=30 POLL=1 wait_for has_event_for "${rid}"
  check "sim: create options go to the first run, syncTimeout stays in the mirror" test "$(event_options "${rid}")/$(cr_json opts | jq -r .spec.syncTimeout)" = "Aggressive/5h0m0s/2h"
  sim_workflow storage-mirror-create-opts storage-mirror-create opts "${rid}" Succeeded
  TIMEOUT=30 POLL=1 wait_for phase_is opts Ready
  TIMEOUT=10 POLL=1 wait_for no_options opts
  check "sim: create options are removed when the run exists" test $? -eq 0

  api POST /mirrors/opts/sync '{"gc":"Sometimes"}' >/dev/null
  check "sim: sync with an unknown gc gets HTTP 422 and records nothing" test "$(status_code)/$(pending_id opts)" = "422/"
  api POST /syncs '{"mirrors":["opts"],"syncTimeout":"0h"}' >/dev/null
  check "sim: batch sync with a zero timeout gets HTTP 422 and records nothing" test "$(status_code)/$(pending_id opts)" = "422/"

  touch "${EVENTS}.down"
  rid="$(api POST /mirrors/opts/sync '{"gc":"None","syncTimeout":"90m"}' | jq -r .requestId)"
  TIMEOUT=30 POLL=1 wait_for dispatch_failed opts
  check "sim: options are stored with their request while the webhook is down" test "$(stored_options opts)" = "${rid}/None/1h30m0s"
  res="$(api POST /mirrors/opts/sync '{"gc":"Auto","syncTimeout":"90m"}')"
  check "sim: a joining sync is told which options were not applied" test "$(jq -r '.requestId + ": " + .detail' <<<"${res}")" = "${rid}: a run was already requested; not applied: gc"
  rm -f "${EVENTS}.down"
  TIMEOUT=60 POLL=1 wait_for has_event_for "${rid}"
  check "sim: the retry sends the options; gc None wins over the module's Auto" test "$(event_options "${rid}")" = "None/1h30m0s"
  sim_workflow storage-mirror-sync-opts1 storage-mirror-sync opts "${rid}" Running
  TIMEOUT=30 POLL=1 wait_for phase_is opts Syncing
  TIMEOUT=10 POLL=1 wait_for no_options opts
  check "sim: sync options are removed when the run exists" test $? -eq 0
  res="$(api POST /mirrors/opts/sync '{"syncTimeout":"1h"}')"
  check "sim: a sync during the run is told that its timeout was not applied" test "$(jq -r .detail <<<"${res}")" = "a run is already active; not applied: syncTimeout"
  sim_workflow storage-mirror-sync-opts1 storage-mirror-sync opts "${rid}" Succeeded
  TIMEOUT=30 POLL=1 wait_for phase_is opts Ready

  rid="$(api POST /mirrors/opts/sync | jq -r .requestId)"
  TIMEOUT=30 POLL=1 wait_for has_event_for "${rid}"
  check "sim: the next sync uses the module gc and the mirror timeout again" test "$(event_options "${rid}")" = "Auto/2h"
  sim_workflow storage-mirror-sync-opts2 storage-mirror-sync opts "${rid}" Succeeded
  TIMEOUT=30 POLL=1 wait_for not_pending opts
  api DELETE /mirrors/opts >/dev/null
  TIMEOUT=30 POLL=1 wait_for cr_absent opts
}

# batch_state ID prints "state total/running/succeeded/failed/missing".
batch_state() { api GET "/syncs/$1" | jq -r '.aggregate | "\(.state) \(.total)/\(.running)/\(.succeeded)/\(.failed)/\(.missing)"'; }
batch_is() { [[ "$(batch_state "$1")" == "$2" ]]; }
# last_batch NAME prints the newest batch of a mirror.
last_batch() { cr_json "$1" | jq -r '.status.batches[0].batchId // empty'; }
new_batch() { local b; b="$(last_batch "$1")"; [[ -n "${b}" && "${b}" != "$2" ]]; }

sc_sim_batch() {
  local n rid batch id1 id2 res
  for n in batch1 batch2; do
    rid="$(api POST /mirrors "{\"name\":\"${n}\",\"kind\":\"git\",\"git\":{\"url\":\"https://example.com/${n}.git\"}}" | jq -r .requestId)"
    TIMEOUT=30 POLL=1 wait_for has_event_for "${rid}"
    sim_workflow "storage-mirror-create-${n}" storage-mirror-create "${n}" "${rid}" Succeeded
    TIMEOUT=30 POLL=1 wait_for phase_is "${n}" Ready
  done
  api POST /syncs '{"all":true,"kinds":["repo"]}' >/dev/null
  check "sim: batch sync of a kind without mirrors gets HTTP 422" test "$(status_code)" = 422

  res="$(api POST /syncs '{"mirrors":["batch1","batch2","unknown"]}')"
  batch="$(jq -r .batchId <<<"${res}")"
  id1="$(jq -r '.results[] | select(.mirror == "batch1") | .requestId' <<<"${res}")"
  id2="$(jq -r '.results[] | select(.mirror == "batch2") | .requestId' <<<"${res}")"
  check "sim: a batch is readable at once; the unknown mirror counts as failed" test "$(batch_state "${batch}")" = "running 3/2/0/1/1"
  TIMEOUT=30 POLL=1 wait_for has_event_for "${id1}"
  TIMEOUT=30 POLL=1 wait_for has_event_for "${id2}"
  check "sim: the events carry the batch id" test "$(event_for "${id1}" | jq -r .batchId)/$(event_for "${id2}" | jq -r .batchId)" = "${batch}/${batch}"
  sim_workflow storage-mirror-sync-batch1a storage-mirror-sync batch1 "${id1}" Failed
  sim_workflow storage-mirror-sync-batch2a storage-mirror-sync batch2 "${id2}" Running
  TIMEOUT=30 POLL=1 wait_for batch_is "${batch}" "running 3/1/0/2/1"
  check "sim: a failed mirror does not end the batch" test $? -eq 0
  sim_workflow storage-mirror-sync-batch2a storage-mirror-sync batch2 "${id2}" Succeeded
  TIMEOUT=30 POLL=1 wait_for batch_is "${batch}" "failed 3/0/1/2/1"
  check "sim: the batch ends as failed with the result of every mirror" jq -e '[.mirrors[] | [.name, .result, .runId]] == [["batch1","failed","storage-mirror-sync-batch1a"],["batch2","succeeded","storage-mirror-sync-batch2a"]]' <<<"$(api GET "/syncs/${batch}")"
  api GET /syncs/0123456789abcdef01234567 >/dev/null
  check "sim: an unknown batch gets HTTP 404" test "$(status_code)" = 404

  # The scheduler looks once a minute.
  k patch storagemirrorconfig default -n horizon --type merge -p '{"spec":{"scheduleAll":{"enabled":true,"cron":"* * * * *","kinds":["git"],"gc":"None","syncTimeout":"3h"}}}' >/dev/null
  TIMEOUT=150 POLL=2 wait_for new_batch batch1 "${batch}"
  check "sim: scheduleAll starts a batch" test $? -eq 0
  k patch storagemirrorconfig default -n horizon --type merge -p '{"spec":{"scheduleAll":{"enabled":false}}}' >/dev/null
  batch="$(last_batch batch1)"
  for n in batch1 batch2; do
    rid="$(cr_json "${n}" | jq -r --arg b "${batch}" '.status.batches[] | select(.batchId == $b) | .requestId')"
    TIMEOUT=30 POLL=1 wait_for has_event_for "${rid}"
    [[ "${n}" == batch1 ]] && check "sim: the scheduled runs get the options of scheduleAll" test "$(event_options "${rid}")/$(event_for "${rid}" | jq -r .horizonSubmittedBy)" = "None/3h0m0s/storage-mirror-scheduler"
    sim_workflow "storage-mirror-sync-${n}b" storage-mirror-sync "${n}" "${rid}" Succeeded
  done
  TIMEOUT=30 POLL=1 wait_for batch_is "${batch}" "succeeded 2/0/2/0/0"
  check "sim: the scheduled batch ends as succeeded" test $? -eq 0
  for n in batch1 batch2; do
    TIMEOUT=30 POLL=1 wait_for not_pending "${n}"
    api DELETE "/mirrors/${n}" >/dev/null
    TIMEOUT=30 POLL=1 wait_for cr_absent "${n}"
  done
}

adopt_existing() { k patch storagemirrorconfig default -n horizon --type merge -p "{\"spec\":{\"adoptExisting\":$1}}" >/dev/null; }
has_finalizer() { cr_json "$1" 2>/dev/null | jq -e '.metadata.finalizers | length > 0' >/dev/null; }
# unregistered DIRECTORY: true when the directory is in status.unregisteredDirectories.
unregistered() { api GET /config | jq -e --arg d "$1" '.status.unregisteredDirectories // [] | index($d) != null' >/dev/null; }
import_status() { api POST /import "$1" >/dev/null; status_code; }

recreate_config() {
  local cfg
  cfg="$(k -n horizon get storagemirrorconfig default -o json | jq '{apiVersion, kind, spec, metadata: {name: .metadata.name, namespace: .metadata.namespace, labels: .metadata.labels}}')"
  k -n horizon delete storagemirrorconfig default >/dev/null
  k create -f - <<<"${cfg}" >/dev/null
}

sc_sim_import() {
  local res
  check "sim: catalog report accepted (204)" test "$(agent_catalog Sim_Keep sim-git-owned)" = 204
  adopt_existing true
  TIMEOUT=30 POLL=1 wait_for has_finalizer sim-keep
  TIMEOUT=30 POLL=1 wait_for has_finalizer sim-git-owned
  check "sim: adoptExisting takes the catalog entries over" test $? -eq 0
  api DELETE /mirrors/sim-keep >/dev/null
  k -n horizon delete storagemirror sim-git-owned --wait=false >/dev/null
  TIMEOUT=30 POLL=1 wait_for cr_absent sim-keep
  TIMEOUT=30 POLL=1 wait_for cr_absent sim-git-owned
  check "sim: a delete without purge lists the directory as unregistered" unregistered Sim_Keep
  check "sim: ... also a delete with kubectl" unregistered sim-git-owned
  # The report wakes the config controller; sim-marker shows that adoption ran after the deletes.
  agent_catalog Sim_Keep sim-git-owned sim-marker >/dev/null
  TIMEOUT=30 POLL=1 wait_for has_finalizer sim-marker
  check "sim: adoptExisting runs again after the deletes" test $? -eq 0
  sleep 2
  check "sim: ... and does not bring the deleted mirrors back" eval "cr_absent sim-keep && cr_absent sim-git-owned && unregistered Sim_Keep && unregistered sim-git-owned"
  recreate_config
  TIMEOUT=30 POLL=1 wait_for unregistered Sim_Keep
  agent_catalog Sim_Keep sim-git-owned sim-marker sim-again >/dev/null
  TIMEOUT=30 POLL=1 wait_for has_finalizer sim-again
  sleep 2
  check "sim: ... also when the config is deleted and created again, as by a module disable and enable" eval "! cr_absent sim-again && cr_absent sim-keep && cr_absent sim-git-owned && unregistered Sim_Keep && unregistered sim-git-owned"
  adopt_existing false
  res="$(api POST /import '{"mirrors":["Sim_Keep","sim-marker","sim-unknown"]}')"
  check "sim: import of an unregistered directory gets HTTP 200" test "$(status_code)" = 200
  check "sim: ... and lists what was imported and skipped" jq -e '.imported == ["sim-keep"] and .skipped == [{"directory":"sim-marker","name":"sim-marker","reason":"AlreadyManaged"},{"directory":"sim-unknown","reason":"NotInCatalog"}]' <<<"${res}"
  check "sim: ... and takes it off the list" eval "! cr_absent sim-keep && ! unregistered Sim_Keep && unregistered sim-git-owned"

  check "sim: import without a selection gets HTTP 400" test "$(import_status '')/$(import_status '{}')/$(import_status '{"mirrors":[]}')" = 400/400/400
  agent_catalog Sim_Keep sim_keep Sim_Dup sim-dup sim-new >/dev/null
  res="$(api POST /import '{"all":true}')"
  check "sim: import with name conflicts gets HTTP 409" test "$(status_code)" = 409
  check "sim: ... naming the directories, also of an existing mirror" jq -e '.imported == [] and .conflicts == [{"crName":"sim-dup","directories":["Sim_Dup","sim-dup"]},{"crName":"sim-keep","directories":["Sim_Keep","sim_keep"]}]' <<<"${res}"
  check "sim: ... and imports nothing" eval "cr_absent sim-new && cr_absent sim-dup"
  check "sim: import of everything together with a list gets HTTP 400" test "$(import_status '{"all":true,"mirrors":["sim-new"]}')" = 400
  check "sim: ... an empty list counts as not given" test "$(import_status '{"all":true,"mirrors":[]}')" = 409
  check "sim: import of directories without a conflict works" test "$(import_status '{"mirrors":["sim-new","Sim_Dup"]}')/$(cr_json sim-dup | jq -r .spec.directory)" = 200/Sim_Dup
  for res in sim-keep sim-marker sim-again sim-new sim-dup; do
    api DELETE "/mirrors/${res}" >/dev/null
    TIMEOUT=30 POLL=1 wait_for cr_absent "${res}"
  done
}

# condition_of PATH TYPE prints "status/reason: message" of a condition in an API answer.
condition_of() { api GET "$1" | jq -r --arg t "$2" '(.conditions // .status.conditions)[] | select(.type == $t) | "\(.status)/\(.reason): \(.message)"'; }
condition_is() { [[ "$(condition_of /volume "$1")" == "$2"* ]]; }
config_event() { k -n horizon get events.events.k8s.io -o json | jq -e --arg r "$1" --arg n "$2" 'any(.items[]; .regarding.kind == "StorageMirrorConfig" and .reason == $r and (.note | contains($n)))'; }
volume_objects() { k get pv,pvc -A -l horizon-sdv.io/module=storage-mirror -o json | jq '.items | length'; }
recreate_status() { api POST "/volume/recreate?confirm=$1" >/dev/null; status_code; }

# release KIND removes the finalizers of the module's PVs or claims: no volume controller runs here.
release() {
  local ns name
  while read -r ns name; do
    k -n "${ns}" patch "$1" "${name}" --type merge -p '{"metadata":{"finalizers":null}}' >/dev/null
  done < <(k get "$1" -A -l horizon-sdv.io/module=storage-mirror -o json | jq -r '.items[] | "\(.metadata.namespace // "default") \(.metadata.name)"')
}
# deleting KIND prints "being deleted/all" of the module's PVs or claims.
deleting() { k get "$1" -A -l horizon-sdv.io/module=storage-mirror -o json | jq -r '"\([.items[] | select(.metadata.deletionTimestamp)] | length)/\(.items | length)"'; }
destroy() { api DELETE "/volume?$1" >/dev/null; status_code; }
# refused METHOD PATH BODY WHY: the request gets HTTP 409 with WHY.
refused() { api "$1" "$2" "$3" >/dev/null; [[ "$(status_code)" == 409 ]] && grep -q "$4" "${WORK_DIR}/last-body"; }
# refused_all WHY: every request that needs the volume.
refused_all() {
  refused POST /mirrors '{"name":"late","kind":"git","git":{"url":"https://example.com/late.git"}}' "$1" &&
    refused POST /mirrors/doomed/sync '' "$1" && refused POST /syncs '{"all":true}' "$1" && refused POST /import '{"all":true}' "$1" &&
    refused DELETE "/mirrors/doomed?purge=true&confirm=doomed" '' "$1"
}

# Destroy with an active run, a controller restart and a second DELETE in the middle. The finalizers hold every step.
sc_sim_destroy() {
  local name=$1 rid sent
  # A Workflow of an earlier scenario that was never finished is an active run too.
  sim_workflow storage-mirror-create-direct storage-mirror-create direct "" Succeeded
  rid="$(api POST /mirrors '{"name":"doomed","kind":"git","git":{"url":"https://example.com/doomed.git"}}' | jq -r .requestId)"
  TIMEOUT=30 POLL=1 wait_for has_event_for "${rid}"
  sim_workflow storage-mirror-create-doomed storage-mirror-create doomed "${rid}" Running
  TIMEOUT=30 POLL=1 wait_for phase_is doomed Initializing
  check "sim: destroy without allowDestroy in the config gets HTTP 403, also with force" test "$(destroy "confirm=${name}")/$(destroy "confirm=${name}&force=true")" = 403/403
  k patch storagemirrorconfig default -n horizon --type merge -p '{"spec":{"volume":{"allowDestroy":true}}}' >/dev/null
  check "sim: destroy without the right name gets HTTP 400, also with force" test "$(destroy confirm=wrong)/$(destroy "confirm=wrong&force=true")" = 400/400
  check "sim: destroy with an active run gets HTTP 409" test "$(destroy "confirm=${name}")" = 409
  check "sim: ... and names the run" jq -e '.reason == "RunsActive" and .runs == [{"mirror":"doomed","runId":"storage-mirror-create-doomed","requestId":"'"${rid}"'"}]' "${WORK_DIR}/last-body"
  check "sim: a refused destroy changes nothing" test "$(deleting pv)/$(deleting pvc)/$(api GET /volume | jq -r .status.phase)" = 0/3/0/3/Ready
  k annotate storagemirrorconfig default -n horizon storagemirror.horizon-sdv.io/volume-destroy-in-progress=true >/dev/null
  TIMEOUT=30 POLL=1 wait_for condition_is VolumeDestroyFailed True/DestroyNotConfirmed
  check "sim: the in-progress annotation set by hand deletes nothing" test "$?/$(deleting pv)/$(deleting pvc)/$(k -n workflows get workflow storage-mirror-create-doomed -o jsonpath='{.spec.shutdown}')" = 0/0/3/0/3/
  check "sim: ... and a DELETE is checked like the first one" test "$(destroy "confirm=${name}")/$(jq -r .reason "${WORK_DIR}/last-body")" = 409/RunsActive
  sent="$(wc -l <"${EVENTS}")"

  check "sim: destroy with force accepted" test "$(destroy "confirm=${name}&force=true")" = 202
  check "sim: ... it waits for the claims" jq -e '.status == "destroying" and .step == "DeletingClaims" and (.remaining | length) == 3' "${WORK_DIR}/last-body"
  check "sim: ... the run is stopped" test "$(k -n workflows get workflow storage-mirror-create-doomed -o jsonpath='{.spec.shutdown}')" = Stop
  check "sim: ... /volume shows the step" eval "condition_is VolumeDestroying True/DeletingClaims && condition_is VolumeReady False/Destroying && api GET /volume | jq -e '.status.phase == \"Destroying\"' >/dev/null"
  check "sim: ... PVs and mirrors are kept until the claims are gone" test "$(deleting pvc)/$(deleting pv)/$(cr_json doomed | jq -r .metadata.deletionTimestamp)" = 3/3/0/3/null
  check "sim: create, sync, batch sync, import and purge get HTTP 409 during the destroy" refused_all "being destroyed"
  check "sim: recreate during the destroy gets HTTP 409" test "$(recreate_status "${name}")" = 409

  kill -TERM "${MANAGER_PID}"
  wait "${MANAGER_PID}" 2>/dev/null
  release pvc
  start_manager
  TIMEOUT=60 POLL=1 wait_for api_up
  TIMEOUT=60 POLL=1 wait_for condition_is VolumeDestroying True/DeletingVolumes
  check "sim: a new controller process goes on with the next step" test "$?/$(deleting pvc)/$(deleting pv)" = 0/0/0/3/3
  check "sim: a second DELETE resumes without force" test "$(destroy "confirm=${name}")/$(jq -r .step "${WORK_DIR}/last-body")" = 202/DeletingVolumes
  release pv
  TIMEOUT=30 POLL=1 wait_for condition_is VolumeReady False/Destroyed
  check "sim: the destroy ends by itself" test "$?/$(volume_objects)" = 0/0
  check "sim: a destroyed volume has no actual capacity and no destroy conditions" test "$(api GET /volume | jq -c '[.status.phase, .actualCapacityGb, ([.conditions[].type | select(startswith("VolumeDestroy"))] | length)]')" = '["Destroyed",null,0]'
  TIMEOUT=30 POLL=1 wait_for cr_absent doomed
  check "sim: the mirrors are released without a delete run" test "$?/$(wc -l <"${EVENTS}")" = "0/${sent}"
  check "sim: DELETE of a destroyed volume gets HTTP 200" test "$(destroy "confirm=${name}")" = 200
  check "sim: create on a destroyed volume gets HTTP 409" refused POST /mirrors '{"name":"late","kind":"git","git":{"url":"https://example.com/late.git"}}' "is destroyed"
}

sc_sim_recreate() {
  local inits name
  check "sim: the module may write Events, in its own namespace only" test \
    "$(k auth can-i create events.events.k8s.io -n horizon --as=system:serviceaccount:horizon:storage-mirror-module)/$(k auth can-i create events.events.k8s.io -n workflows --as=system:serviceaccount:horizon:storage-mirror-module)" = "yes/no"
  k patch storagemirrorconfig default -n horizon --type merge -p '{"spec":{"schedules":[{"name":"never","cron":"0 0 30 2 *"}]}}' >/dev/null
  TIMEOUT=30 POLL=1 wait_for condition_is SchedulesValid False/InvalidSchedule
  check "sim: a condition holds the public message of its reason" condition_is SchedulesValid "False/InvalidSchedule: A schedule has a cron expression or time zone that is not valid"
  check "sim: the cause is in no condition of /volume and /config" test "$({ condition_of /volume SchedulesValid; condition_of /config SchedulesValid; } | grep -vcF '0 0 30')" = 2
  TIMEOUT=30 POLL=1 wait_for config_event InvalidSchedule "never fires"
  check "sim: the cause is in an Event of the StorageMirrorConfig" test $? -eq 0
  k patch storagemirrorconfig default -n horizon --type merge -p '{"spec":{"schedules":[]}}' >/dev/null
  check "sim: /volume and /config do not show the address of the share" eval "! { api GET /volume; api GET /config; } | grep -q '\"ip\"'"
  check "sim: /volume shows the requested and the actual capacity" jq -e '.requestedCapacityGb == .capacityGb and .actualCapacityGb == .capacityGb' <<<"$(api GET /volume)"

  name="$(api GET /volume | jq -r .instance)"
  check "sim: recreate of a volume that is not destroyed gets HTTP 409" test "$(recreate_status "${name}")" = 409
  inits="$(events_with storage-mirror-volume-init)"
  sc_sim_destroy "${name}"
  check "sim: recreate without the right name gets HTTP 400" test "$(recreate_status wrong)" = 400
  check "sim: recreate while Argo still stops a run of the old volume gets HTTP 409" test "$(recreate_status "${name}")" = 409
  check "sim: ... and names it" grep -q storage-mirror-create-doomed "${WORK_DIR}/last-body"
  sim_workflow storage-mirror-create-doomed storage-mirror-create doomed "" Failed
  check "sim: recreate accepted when nothing is left" test "$(recreate_status "${name}")" = 202
  check "sim: a second recreate gets HTTP 409" test "$(recreate_status "${name}")" = 409
  TIMEOUT=60 POLL=1 wait_for volume_ready
  check "sim: the recreated volume is Ready with new claims and PVs" test $?/"$(volume_objects)" = 0/6
  TIMEOUT=60 POLL=1 wait_for eval "(( \$(events_with storage-mirror-volume-init) > ${inits} ))"
  sleep 3
  check "sim: the recreated volume has no unregistered directories" test "$(api GET /config | jq '.status.unregisteredDirectories // [] | length')" = 0
  check "sim: volume-init dispatched once more" test "$(events_with storage-mirror-volume-init)" = "$((inits + 1))"
  k patch storagemirrorconfig default -n horizon --type merge -p '{"spec":{"volume":{"allowDestroy":false}}}' >/dev/null
}

run_apiserver_scenarios() {
  set +e +o pipefail
  sc_cel
  sc_vap
  sc_sim_volume
  sc_sim_lifecycle
  sc_sim_requests
  sc_sim_options
  sc_sim_batch
  sc_sim_import
  sc_sim_recreate
  skip "NFS, git, repo, git-lfs, Argo runtime (labelsFrom, semaphores, mutexes) and flock need the kind run"
}
