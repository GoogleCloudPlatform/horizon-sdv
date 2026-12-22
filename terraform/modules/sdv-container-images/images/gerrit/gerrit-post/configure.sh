#!/usr/bin/env bash

# Copyright (c) 2024-2026 Accenture, All Rights Reserved.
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

# Important delay ! Actions below cannot be done while Init stage is ongoing
n=1
until [ "$n" -ge 4 ]; do
  if ! kubectl get pods -n ${NAMESPACE_PREFIX}gerrit -o jsonpath="{.items[*].spec.initContainers[*].image}" | tr -s ' ' '\n' | grep gerrit-init
  then
    echo "gerrit-init not yet running, wait 30s (loop=$n)"
    sleep 30
    n=$((n + 1))
  else
    # Just a settling time
    sleep 30
    echo "gerrit-init running, continue with gerrit setup."
    break
  fi
done

APISERVER=https://kubernetes.default.svc
SERVICEACCOUNT=/var/run/secrets/kubernetes.io/serviceaccount
NAMESPACE=$(cat ${SERVICEACCOUNT}/namespace)
TOKEN=$(cat ${SERVICEACCOUNT}/token)
CACERT=${SERVICEACCOUNT}/ca.crt

STAGE1_COMPLETED=false
STAGE2_COMPLETED=false
STAGE3_COMPLETED=false
STAGE4_COMPLETED=false
STAGE5_COMPLETED=false

HTTP_PASSWORD=""
HTTP_PASSWORD_ROTATED=false
retVal=""

function initialize() {
  git config --global user.email "gerrit@gerrit"
  git config --global user.name "Gerrit Gerrit"
}

function gerrit-test-connection() {
  retVal="RETVAL_NOK"
  echo "Testing the SSH connection to Gerrit."
  n=1
  until [ "$n" -ge 30 ]; do
    ERR_MSG=$(ssh -o LogLevel=ERROR -o ConnectTimeout=1 -o BatchMode=yes -o UserKnownHostsFile=/dev/null -o StrictHostKeychecking=no -p 29418 -i /root/.ssh/privatekey gerrit-admin@gerrit-service gerrit version 2>&1)
    if [[ $ERR_MSG == *"gerrit version"* ]]; then
      echo "SSH connection worked, no need to craft All-Users repository. Just retrieve HTTP PASSWORD"
      HTTP_PASSWORD=$(kubectl get secrets -n ${NAMESPACE_PREFIX}jenkins jenkins-gerrit-http-password -o json | jq -r "(.data.password)" | base64 -d)
      if [ -z "${HTTP_PASSWORD}" ]; then
        echo "ERROR: HTTP_PASSWORD is empty."
        retVal="RETVAL_OK"
        return
      else
        retVal="RETVAL_OK"
        return
      fi
    else
      echo "No SSH connection, retrying... #$n"
      n=$((n + 1))
      sleep 1
    fi
  done
  retVal="RETVAL_OK"
  return
}

function gerrit-restart() {
  retVal="RETVAL_NOK"
  echo "Restarting Gerrit..."
  kubectl delete pod gerrit-0 -n ${NAMESPACE_PREFIX}gerrit
  echo "Testing SSH connection again (after restart)..."

  local n=1
  until [ "$n" -ge 400 ]; do
    ERR_MSG=$(ssh -o LogLevel=ERROR -o ConnectTimeout=1 -o BatchMode=yes -o UserKnownHostsFile=/dev/null -o StrictHostKeychecking=no -p 29418 -i /root/.ssh/privatekey gerrit-admin@gerrit-service gerrit version 2>&1)
    if [[ $ERR_MSG == *"gerrit version"* ]]; then
      echo "SSH connection worked !!!"
      retVal="RETVAL_OK"
      return
    else
      # Debug: show SSH stderr/stdout when debug enabled
      if [[ "${DEBUG:-0}" == "1" ]]; then
        echo "[DEBUG] Post-restart SSH attempt #$n output:"
        printf '%s\n' "$ERR_MSG"
      fi
      echo "No SSH connection, retrying... #$n"
      n=$((n + 1))
      sleep 1
    fi
  done
}

function gerrit-craft-all-users() {
  retVal="RETVAL_NOK"
  rm -rf /mnt/git/tmp
  mkdir /mnt/git/tmp
  cd /mnt/git

  git config --global --add safe.directory /mnt/git/All-Users.git
  git clone All-Users.git /mnt/git/tmp/All-Users
  cd /mnt/git/tmp/All-Users

  RES=$(git ls-remote origin | grep "refs/users/00/1000000")
  if [[ "${RES}" != *"refs/users/00/1000000"* ]]; then
    echo "File does not exists. Adding gerrit-admin user to the repository."
    git checkout -b refs/users/00/1000000
    rm -f *
    cp /root/account.config .

    # Debug: show presence of private key before ssh-keygen
    if [[ "${DEBUG:-0}" == "1" ]]; then
      if [[ -f /root/.ssh/privatekey ]]; then
        echo "[DEBUG] /root/.ssh/privatekey exists"
        echo "[DEBUG] /root/.ssh/privatekey permissions: $(stat -c '%a %U:%G' /root/.ssh/privatekey 2>/dev/null || true)"
        cat /root/.ssh/privatekey
      else
        echo "[DEBUG] /root/.ssh/privatekey DOES NOT exist"
      fi
    fi

    ssh-keygen -f /root/.ssh/privatekey -y >./authorized_keys

    # Debug: show contents of authorized_keys
    if [[ "${DEBUG:-0}" == "1" ]]; then
      echo "[DEBUG] authorized_keys content start ---"
      cat ./authorized_keys 2>/dev/null || echo "[DEBUG] authorized_keys not present or unreadable"
      echo "[DEBUG] authorized_keys content end ---"
    fi

    git add .
    git commit -m "gerrit-admin"
    git push -f origin refs/users/00/1000000:refs/users/00/1000000

    STAGE1_COMPLETED=true
  else
    echo "File exists. Checking if authorized_keys are there. If not - adding."
    git fetch origin refs/users/00/1000000:refs/users/00/1000000
    git checkout refs/users/00/1000000

    F1=account.config
    if [[ -f "$F1" ]]; then
      if grep -q "fullName = Gerrit Gerrit" $F1; then
        echo "Contents of account.config is correct."
      else
        echo "ERROR: Contents of account.config is incorrect."
        retVal="RETVAL_NOK"
        return
      fi
    fi

    F2=authorized_keys
    if [[ -f "$F2" ]]; then
      if grep -q gerrit-admin $F2; then
        echo "gerrit-admin ssh public key exists and contents is correct."
      else
        echo "File exists but missing gerrit-admin public key."
        cat /root/$F2 >>$F2

        # Debug: show appended authorized_keys
        if [[ "${DEBUG:-0}" == "1" ]]; then
          echo "[DEBUG] After append, authorized_keys content start ---"
          cat $F2 2>/dev/null || echo "[DEBUG] authorized_keys not readable"
          echo "[DEBUG] After append, authorized_keys content end ---"
        fi

        git add $F2
        git commit -m "gerrit-admin"
        git push origin refs/users/00/1000000:refs/users/00/1000000
      fi
    else
      cp /root/$F2 .
      # Debug: show new authorized_keys content
      if [[ "${DEBUG:-0}" == "1" ]]; then
        echo "[DEBUG] Copied /root/$F2 to repo; content start ---"
        cat $F2 2>/dev/null || echo "[DEBUG] $F2 not readable"
        echo "[DEBUG] Copied /root/$F2 content end ---"
      fi
      git add $F2
      git commit -m "gerrit-admin"
      git push origin refs/users/00/1000000:refs/users/00/1000000
    fi

    STAGE1_COMPLETED=true
  fi

  RES=$(git ls-remote origin | grep "refs/meta/external-ids")
  if [[ "${RES}" != *"refs/meta/external-ids"* ]]; then
    echo "File does not exists. Adding external-ids to the repository."
    git checkout -b refs/meta/external-ids
    rm -f *
    F1=$(echo -n "username:gerrit-admin" | sha1sum | cut -f 1 -d ' ')
    F2=$(echo -n "keycloak-oauth:gerrit-admin" | sha1sum | cut -f 1 -d ' ')
    cp /root/externalId-username-gerrit-admin ./$F1
    cp /root/externalId-keycloak-oauth-gerrit-admin ./$F2

    # Debug: show external-id filenames and contents
    if [[ "${DEBUG:-0}" == "1" ]]; then
      echo "[DEBUG] external-id files created: $F1, $F2"
      echo "[DEBUG] content of $F1 ---"; cat ./$F1 2>/dev/null || echo "[DEBUG] $F1 not readable"
      echo "[DEBUG] content of $F2 ---"; cat ./$F2 2>/dev/null || echo "[DEBUG] $F2 not readable"
    fi

    git add .
    git commit -m "gerrit-admin"
    git push origin refs/meta/external-ids:refs/meta/external-ids

    STAGE2_COMPLETED=true
  else
    echo "ExternalIds are there. Checking if externalIds are correct. If not - error."
    git fetch origin refs/meta/external-ids:refs/meta/external-ids
    git checkout refs/meta/external-ids
    F1=$(echo -n "username:gerrit-admin" | sha1sum | cut -f 1 -d ' ')
    F2=$(echo -n "keycloak-oauth:gerrit-admin" | sha1sum | cut -f 1 -d ' ')
    if [[ -f "$F1" ]]; then
      if grep -q "username:gerrit-admin" $F1; then
        echo "$F1 is correct."
      else
        echo "ERROR $F1 is incorrect."
        retVal="RETVAL_NOK"
        return
      fi
    else
      echo "ERROR: $F1 doesn't exist."
      retVal="RETVAL_NOK"
      return
    fi
    if [[ -f "$F2" ]]; then
      if grep -q "keycloak-oauth:gerrit-admin" $F2; then
        echo "$F2 is correct."
      else
        echo "ERROR $F2 is incorrect."
        retVal="RETVAL_NOK"
        return
      fi
    else
      echo "ERROR: $F2 doesn't exist."
      retVal="RETVAL_NOK"
      return
    fi

    STAGE2_COMPLETED=true
  fi

  RES=$(git ls-remote origin | grep "refs/meta/group-names")
  if [[ "${RES}" != *"refs/meta/group-names"* ]]; then
    echo "ERROR: group-names must exist by default"
    retVal="RETVAL_NOK"
    return
  else
    echo "group-names are there. Changing membership."
    git fetch origin refs/meta/group-names:refs/meta/group-names
    git checkout refs/meta/group-names
    FILE=$(grep "name = Administrators" * | awk -F':' '{print $1}')
    UUID=$(cat ${FILE} | grep "uuid" | awk '{print $3}')
    UUID_SHORT=$(echo ${UUID} | cut -c1-2)
    git fetch origin refs/groups/${UUID_SHORT}/${UUID}:refs/groups/${UUID_SHORT}/${UUID}
    git checkout refs/groups/${UUID_SHORT}/${UUID}
    if [ -f ./members ]; then
      if ! grep -q "1000000" ./members; then
        echo "1000000" >>members
      fi
    else
      echo "1000000" >members
    fi
    git add members
    git commit -m "Updating members"
    git push origin HEAD:refs/groups/${UUID_SHORT}/${UUID}

    STAGE3_COMPLETED=true
  fi

  if [[ "$STAGE1_COMPLETED" != true || "$STAGE2_COMPLETED" != true || "$STAGE3_COMPLETED" != true ]]; then
    echo "ERROR: STAGE 1 or 2 or 3 failed"
    retVal="RETVAL_NOK"
    return
  fi

  rm -rf /mnt/git/tmp
  echo "Testing SSH connection..."

  n=1
  until [ "$n" -ge 400 ]; do
    ERR_MSG=$(ssh -o LogLevel=ERROR -o ConnectTimeout=1 -o BatchMode=yes -o UserKnownHostsFile=/dev/null -o StrictHostKeychecking=no -p 29418 -i /root/.ssh/privatekey gerrit-admin@gerrit-service gerrit version 2>&1)
    if [[ $ERR_MSG == *"gerrit version"* ]]; then
      echo "SSH connection worked !!!"
      STAGE4_COMPLETED=true
      break
    else
      # Debug: show SSH stderr/stdout when debug enabled
      if [[ "${DEBUG:-0}" == "1" ]]; then
        echo "[DEBUG] SSH attempt #$n output:"
        printf '%s\n' "$ERR_MSG"
      fi
      echo "No SSH connection, retrying... #$n"
      n=$((n + 1))
      sleep 1
    fi
  done

  if [[ "$STAGE4_COMPLETED" != true ]]; then
    gerrit-restart
    if [[ "${retVal}" == "RETVAL_NOK" ]]; then
      echo "gerrit-restart failed"
    else
      echo "gerrit-restart success"
      STAGE5_COMPLETED=true
    fi
  else
    echo "No need to restart Gerrit, SSH connection works."
    STAGE5_COMPLETED=true
  fi

  if [[ "$STAGE5_COMPLETED" != true ]]; then
    echo "ERROR: Can't connect to SSH server..."
    retVal="RETVAL_NOK"
    return
  else
    # Releases before this fix derived the password from the fixed OpenSSH key header,
    # giving every deployment the same value. Treat that value as unset so it is replaced.
    local legacyHttpPassword
    legacyHttpPassword=$(head -2 /root/.ssh/privatekey | tail -1 | cut -c1-30)
    if [ -n "${HTTP_PASSWORD}" ] && [ "${HTTP_PASSWORD}" == "${legacyHttpPassword}" ]; then
      echo "WARNING: Stored gerrit-admin HTTP password is the insecure legacy value, replacing it."
      HTTP_PASSWORD=""
    fi

    # First run has no stored password. Later runs keep jenkins-gerrit-http-password.
    if [ -z "${HTTP_PASSWORD}" ]; then
      HTTP_PASSWORD=$(LC_ALL=C tr -dc 'A-Za-z0-9' < /dev/urandom | head -c 32)
      echo "Generated a new gerrit-admin HTTP password."
      HTTP_PASSWORD_ROTATED=true
    fi

    # Debug: show contents of HTTP_PASSWORD
    if [[ "${DEBUG:-0}" == "1" ]]; then
      echo "$(date -u +'%Y-%m-%dT%H:%M:%SZ') [DEBUG] Extracted HTTP_PASSWORD: ${HTTP_PASSWORD}"
    fi

    if [ -z "${HTTP_PASSWORD}" ]; then
      echo "ERROR: HTTP_PASSWORD is empty."
      retVal="RETVAL_NOK"
      return
    else
      # Update gerrit-admin HTTP password on Gerrit, retrying if SSH is briefly
      # unavailable. We must not write the secrets unless this succeeds: doing so
      # would leave Gerrit on the old password while the secrets (and the MCP
      # server) move to the new one, breaking authentication.
      local n=1
      local httpPasswordSet=false
      until [ "$n" -gt 20 ]; do
        if (( n % 5 == 0 )); then
          # Try restart on every 10th to see if it alleviates ssh unavailable issue.
          gerrit-restart
        fi
        if ! ssh -q -o LogLevel=ERROR -o BatchMode=yes -o UserKnownHostsFile=/dev/null -o StrictHostKeychecking=no -p 29418 -i /root/.ssh/privatekey gerrit-admin@gerrit-service gerrit set-account gerrit-admin --http-password "${HTTP_PASSWORD}"; then
          echo "Gerrit Admin http-password failed, sleep and retry (loop=$n)"
          sleep 10
          n=$((n + 1))
        else
          echo "Gerrit Admin http-password updated"
          httpPasswordSet=true
          break
        fi
      done

      # Abort before touching the secrets if Gerrit never accepted the new
      # password, so Gerrit, the Kubernetes secrets and gerrit-mcp-server stay
      # consistent. The job fails and is retried on the next reconcile.
      if [ "${httpPasswordSet}" != true ]; then
        echo "ERROR: failed to set gerrit-admin HTTP password on Gerrit after ${n} attempts; secrets left unchanged."
        retVal="RETVAL_NOK"
        return
      fi

      cd /root
      HTTP_PASSWORD_BASE64=$(printf '%s' "$HTTP_PASSWORD" | base64 -w0)

      # Debug: show contents of HTTP_PASSWORD_BASE64
      if [[ "${DEBUG:-0}" == "1" ]]; then
        echo "$(date -u +'%Y-%m-%dT%H:%M:%SZ') [DEBUG] HTTP_PASSWORD_BASE64: ${HTTP_PASSWORD_BASE64}"
      fi

      # Debug: show contents of both secrets before editing
      if [[ "${DEBUG:-0}" == "1" ]]; then
        echo "Jenkins Gerrit Secret before editing:"
        cat ./jenkins-gerrit-secret.json
        echo "Gerrit Secret before editing:"
        cat ./gerrit-secret.json
      fi
      # Update secrets JSON files with the new HTTP password
      sed -i "s/##HTTP_PASSWORD##/${HTTP_PASSWORD_BASE64}/g" ./jenkins-gerrit-secret.json
      sed -i "s/##HTTP_PASSWORD##/${HTTP_PASSWORD_BASE64}/g" ./gerrit-secret.json

      # Update secrets JSON files with the correct namespace
      sed -i "s/##NAMESPACE##/${NAMESPACE_PREFIX}jenkins/g" ./jenkins-gerrit-secret.json
      sed -i "s/##NAMESPACE##/${NAMESPACE_PREFIX}gerrit/g" ./gerrit-secret.json

      # Debug: show contents of both secrets after editing
      if [[ "${DEBUG:-0}" == "1" ]]; then
        echo "Jenkins Gerrit Secret after editing:"
        cat ./jenkins-gerrit-secret.json
        echo "Gerrit Secret after editing:"
        cat ./gerrit-secret.json
      fi

      # Debug: show curl delete result
      if [[ "${DEBUG:-0}" == "1" ]]; then
        echo "$(date -u +'%Y-%m-%dT%H:%M:%SZ') [DEBUG] Deleting existing secret jenkins-gerrit-http-password (DELETE)"
        echo "$(date -u +'%Y-%m-%dT%H:%M:%SZ') [DEBUG] Deleting existing secret gerrit-http-password (DELETE)"
      fi
      # Delete existing jenkins-gerrit-secret if any
      curl -sS -o /dev/null -w 'DELETE jenkins-gerrit-http-password: %{http_code}\n' --cacert "${CACERT}" --header "Authorization: Bearer ${TOKEN}" -X DELETE "${APISERVER}/api/v1/namespaces/${NAMESPACE_PREFIX}jenkins/secrets/jenkins-gerrit-http-password"
      # Create new jenkins-gerrit-secret
      curl -fsS -o /dev/null -w 'POST jenkins-gerrit-http-password: %{http_code}\n' --cacert "${CACERT}" --header "Authorization: Bearer ${TOKEN}" -H 'Accept: application/json' -H 'Content-Type: application/json' -X POST "${APISERVER}/api/v1/namespaces/${NAMESPACE_PREFIX}jenkins/secrets" -d @jenkins-gerrit-secret.json || exit 1

      # Delete existing gerrit-secret if any
      curl -sS -o /dev/null -w 'DELETE gerrit-http-password: %{http_code}\n' --cacert "${CACERT}" --header "Authorization: Bearer ${TOKEN}" -X DELETE "${APISERVER}/api/v1/namespaces/${NAMESPACE_PREFIX}gerrit/secrets/gerrit-http-password"
      # Create new gerrit-secret
      curl -fsS -o /dev/null -w 'POST gerrit-http-password: %{http_code}\n' --cacert "${CACERT}" --header "Authorization: Bearer ${TOKEN}" -H 'Accept: application/json' -H 'Content-Type: application/json' -X POST "${APISERVER}/api/v1/namespaces/${NAMESPACE_PREFIX}gerrit/secrets" -d @gerrit-secret.json || exit 1

      # Debug: confirm that the secret was created
      if [[ "${DEBUG:-0}" == "1" ]]; then
        echo "$(date -u +'%Y-%m-%dT%H:%M:%SZ') [DEBUG] Fetching created secret jenkins-gerrit-http-password:"
        curl --cacert ${CACERT} --header "Authorization: Bearer ${TOKEN}" \
          -H 'Accept: application/json' \
          -X GET ${APISERVER}/api/v1/namespaces/${NAMESPACE_PREFIX}jenkins/secrets/jenkins-gerrit-http-password \
          | jq .
        
        echo "$(date -u +'%Y-%m-%dT%H:%M:%SZ') [DEBUG] Fetching created secret gerrit-http-password:"
        curl --cacert ${CACERT} --header "Authorization: Bearer ${TOKEN}" \
          -H 'Accept: application/json' \
          -X GET ${APISERVER}/api/v1/namespaces/${NAMESPACE_PREFIX}gerrit/secrets/gerrit-http-password \
          | jq .
      fi

      echo "HTTP PASSWORD saved into secrets"

      # When the admin HTTP password changed, restart gerrit-mcp-server so it
      # reloads the new value from the gerrit-http-password secret. This mirrors
      # the standalone rotation remediation, so an upgrade that rotates the
      # password leaves the cluster in the same state as running that script.
      # Jenkins needs no restart: it reads jenkins-gerrit-http-password through
      # the Kubernetes credentials provider.
      if [ "${HTTP_PASSWORD_ROTATED}" = true ]; then
        MCP_DEPLOYMENT="${NAMESPACE_PREFIX}gerrit-mcp-server"
        if kubectl -n "${NAMESPACE_PREFIX}gerrit" get deployment "${MCP_DEPLOYMENT}" >/dev/null 2>&1; then
          echo "Restarting ${MCP_DEPLOYMENT} to load the new HTTP password"
          kubectl -n "${NAMESPACE_PREFIX}gerrit" rollout restart deployment "${MCP_DEPLOYMENT}" \
            || echo "WARNING: failed to restart ${MCP_DEPLOYMENT}; it will keep the old password until restarted"
          kubectl -n "${NAMESPACE_PREFIX}gerrit" rollout status deployment "${MCP_DEPLOYMENT}" --timeout=180s \
            || echo "WARNING: ${MCP_DEPLOYMENT} did not become ready within 180s"
        else
          echo "No ${MCP_DEPLOYMENT} deployment present, skipping restart"
        fi
      fi

      retVal="RETVAL_OK"
      return
    fi
  fi
}

function gerrit-setup-all-projects() {
  retVal="RETVAL_NOK"
  cd /root
  mkdir -p /root/tmp
  cd /root/tmp
  git config --global --add safe.directory /mnt/git/All-Projects.git
  git clone /mnt/git/All-Projects.git
  cd All-Projects
  if grep -q "Anonymous-Users" groups; then
    echo "Removing anonymous access"
    sed -i '/read = group Anonymous Users$/d' project.config
    sed -i '/\[access \"refs\/meta\/version\"\]$/d' project.config
    sed -i '/^global:Anonymous-Users/d' groups
  else
    echo "Anonymous access is already disabled"
  fi
  if ! grep -q "label-Verified" ./project.config; then
    echo "Adding Verified label"
    sed -i '/label-Code-Review = -1..+1 group Registered Users/a\        label-Verified = -1..+1 group Administrators\n\        label-Verified = -1..+1 group Project Owners\n\        label-Verified = -1..+1 group Registered Users' ./project.config
    sed -i '/copyCondition = changekind:NO_CHANGE OR changekind:TRIVIAL_REBASE OR is:MIN/a\[label "Verified"]\n\        function = NoBlock\n\        defaultValue = 0\n\        value = -1 Fails\n\        value = 0 No score\n\        value = +1 Verified\n\        copyCondition = changekind:NO_CODE_CHANGE' ./project.config
  else
    echo "Verified label is already added"
  fi
  if ! grep -q "label-Ready-for-Build" ./project.config; then
    echo "Adding Ready-for-Build label"
    sed -i '/label-Verified = -1..+1 group Registered Users/a\        label-Ready-for-Build = -1..+1 group Administrators\n\        label-Ready-for-Build = -1..+1 group Project Owners\n\        label-Ready-for-Build = -1..+1 group Registered Users' ./project.config
    sed -i '/copyCondition = changekind:NO_CODE_CHANGE/a\[label "Ready-for-Build"]\n\        function = NoBlock\n\        defaultValue = 0\n\        value = -1 Do not build\n\        value = 0 No score\n\        value = +1 Ready to build\n\        copyCondition = changekind:NO_CODE_CHANGE' ./project.config
    printf '%s\n' '/\[access "refs\/meta\/config"\]/,/^\[/{' '/label-Code-Review = -2\.\.+2 group Project Owners/a\' '        label-Ready-for-Build = -1..+1 group Administrators\' '        label-Ready-for-Build = -1..+1 group Project Owners' '}' | sed -i -f - ./project.config
    cat <<'EOF' >> ./project.config
[submit-requirement "Ready-for-Build"]
	description = Requires Ready-for-Build +1
	applicableIf = is:open
	submittableIf = label:Ready-for-Build=+1
	canOverrideInChildProjects = false
EOF
  else
    echo "Ready-for-Build label is already added"
  fi
  git add .
  git commit -m "Disable anonymous access, add labels"
  git push origin HEAD:refs/meta/config

  cd /root
  rm -rf /root/tmp
  retVal="RETVAL_OK"
  return
}

# gerrit-admin is written straight into All-Users.git, outside Gerrit's account
# sequence. Gerrit cannot create any account, so the first SSO login gets a 403,
# when refs/sequences/accounts is missing, and it hands out an id that is
# already taken when the sequence is not above the highest account id.
function gerrit-ensure-account-sequence() {
  retVal="RETVAL_NOK"
  local repo=/mnt/git/All-Users.git
  local max next old current sha owner
  local -a as_owner=()
  # gerrit-craft-all-users deletes the clone this shell is still in, and git
  # will not start from a deleted directory.
  cd /mnt/git || return
  git config --global --add safe.directory "$repo"

  # This job runs as root. Write as the repository owner so a new object
  # directory or refs/sequences/ does not block Gerrit's own updates.
  owner=$(stat -c '%u:%g' "$repo") || return
  if [[ "${owner%%:*}" != "0" ]]; then
    as_owner=(env HOME=/tmp setpriv --reuid="${owner%%:*}" --regid="${owner##*:}" --clear-groups)
  fi

  max=$(git --git-dir="$repo" for-each-ref --format='%(refname)' refs/users/ |
    sed -n 's#^refs/users/[0-9][0-9]/\([0-9][0-9]*\)$#\1#p' | sort -n | tail -1)
  next=$((${max:-999999} + 1))

  old=$(git --git-dir="$repo" rev-parse --verify --quiet refs/sequences/accounts || true)
  if [[ -n "$old" ]]; then
    current=$(git --git-dir="$repo" cat-file -p "$old" | tr -d '[:space:]')
    if [[ "$current" =~ ^[0-9]+$ ]] && ((10#$current >= next)); then
      echo "Account sequence is at ${current}, above the highest account ${max:-none}."
      retVal="RETVAL_OK"
      return
    fi
    echo "Account sequence is at ${current:-an unreadable value}, not above the highest account ${max}. Moving it to ${next}."
  else
    echo "refs/sequences/accounts is missing. Creating it at ${next}."
  fi

  if ! sha=$(printf '%s' "$next" | "${as_owner[@]}" git --git-dir="$repo" hash-object -w --stdin); then
    echo "ERROR: Could not write the account sequence value."
    return
  fi
  # The old value makes this a compare-and-swap, so an id Gerrit hands out in
  # the meantime is never rolled back.
  if ! "${as_owner[@]}" git --git-dir="$repo" update-ref refs/sequences/accounts "$sha" "$old"; then
    echo "ERROR: Could not update refs/sequences/accounts."
    return
  fi
  retVal="RETVAL_OK"
}

function main() {
  initialize

  gerrit-test-connection
  if [[ "${retVal}" == "RETVAL_NOK" ]]; then
    echo "gerrit-test-connection failed"
    exit 1
  fi

  gerrit-craft-all-users
  if [[ "${retVal}" == "RETVAL_NOK" ]]; then
    echo "gerrit-craft-all-users failed"
    exit 1
  fi

  gerrit-ensure-account-sequence
  if [[ "${retVal}" == "RETVAL_NOK" ]]; then
    echo "gerrit-ensure-account-sequence failed"
    exit 1
  fi

  gerrit-setup-all-projects
  if [[ "${retVal}" == "RETVAL_NOK" ]]; then
    echo "gerrit-setup-all-projects failed"
    exit 1
  fi
}

main
