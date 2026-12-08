// Copyright (c) 2026 Accenture, All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//         http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Connects the devices of this build to MTK Connect through the MTK Connect module.
//
// start() works on the custom resources directly. It does not call the Horizon API and does not run
// mtk_connect.sh.
//   1. A short-lived pod (the Jenkins service account, the Android builder image) reads the soft-feature
//      ConfigMap, applies an MTKConnectTestbench and one MTKConnectDevice per device in the Jenkins
//      namespace, and waits for the phase AwaitingAgent. It fails when the phase becomes Failed or the
//      wait times out, and the message says which of the two happened.
//      The devices have the profile Adb (a Cuttlefish instance on 127.0.0.1:6520 and up) unless
//      profile: 'HostOnly' is passed, which is what mtk_connect.sh did with MTK_CONNECT_HOST_ONLY=true:
//      a terminal and the file system of the host, and no adb. At most maxDevices() devices are
//      registered; a run with more instances shows the first ones and goes on.
//   2. The same pod reads the testbench's own agent Secret (<testbench>-agent) and copies the credential
//      into a stash.
//   3. The node that runs the build unstashes it and installs the MTK Connect host agent the way
//      mtk_connect.sh does (get-agent). The agent is given the testbench's registration name and token
//      and runs as its own systemd service. The agent itself is not changed. The credential is deleted
//      from the workspace when that step ends.
//      With containerOnly: true (a build that runs in a pod, which has no systemd) the agent is started
//      the way mtk_connect.sh does with MTK_CONNECT_CONTAINER_ONLY: download-agent.js fetches the agent
//      archive, it is unpacked to /usr/src/app, and `node index.js` runs in the background.
//   4. A second short-lived pod waits for the phase Ready, which the controller sets when MTK Connect
//      reports the agent online.
// The testbench has spec.maxLifetime (12h), so a build that is killed before stop() leaves nothing behind
// for longer than that.
//
// stop() stops the agent (the service, or the process in container mode) and deletes the testbench and its devices. deleteTestbench() only deletes them,
// and needs no node, so it can run in post { always }. Both are safe to call when start() did not run.
//
// The Jenkins service account has a Role in the Jenkins namespace for exactly these resources, the soft-feature
// ConfigMap and get on Secrets. It does not use jenkins-mtk-connect-apikey.

def call(Map args = [:]) {
  start(args)
}

// Longest time a testbench may outlive its build when the build dies before stop() runs.
def maxLifetime() {
  return '12h'
}

// Most devices one testbench gets. It is the default of testbenchPolicy.maxDevices in the mtk-connect
// module: the admission policy refuses a device with a higher index.
def maxDevices() {
  return 8
}

def testbenchName() {
  def raw = "${env.JOB_NAME}-${env.BUILD_NUMBER}".toLowerCase()
  raw = raw.replaceAll('[^a-z0-9-]', '-')
  raw = raw.replaceAll('-+', '-').replaceAll('^-', '').replaceAll('-$', '')
  if (!raw) {
    raw = 'job'
  }
  if (raw.length() > 40) {
    raw = raw.substring(raw.length() - 40).replaceAll('^-', '')
  }
  return "j-${raw}"
}

// The pod that talks to the cluster.
def clusterPodYaml() {
  return """
    apiVersion: v1
    kind: Pod
    metadata:
      annotations:
        cluster-autoscaler.kubernetes.io/safe-to-evict: "false"
    spec:
      serviceAccountName: ${env.JENKINS_SERVICE_ACCOUNT}
      nodeSelector:
        workloadLabel: android
      tolerations:
        - key: workloadType
          operator: Equal
          value: android
          effect: NoSchedule
      containers:
        - name: builder
          image: ${env.CLOUD_REGION}-docker.pkg.dev/${env.CLOUD_PROJECT}/${env.ANDROID_BUILD_DOCKER_ARTIFACT_PATH_NAME}:latest
          imagePullPolicy: Always
          command: ["sleep"]
          args: ["1h"]
          resources:
            requests:
              cpu: 250m
              memory: 512Mi
            limits:
              memory: 1Gi
  """.stripIndent()
}

def inClusterPod(Closure body) {
  podTemplate(yaml: clusterPodYaml()) {
    node(POD_LABEL) {
      container('builder') {
        body()
      }
    }
  }
}

def asBoolean(Object value, boolean fallback) {
  if (value == null || value.toString().trim() == '') {
    return fallback
  }
  return value.toString().trim().toLowerCase() == 'true'
}

// True when the MTK Connect module is on. Module Manager keeps the soft-feature ConfigMap current,
// so a toggle takes effect without waiting for an Argo CD sync. Missing or unreadable means off.
// Must run inside inClusterPod (the builder container).
def moduleEnabledInPod() {
  return sh(returnStatus: true, script: '''
    set -eu
    ns="$(cat /var/run/secrets/kubernetes.io/serviceaccount/namespace)"
    features="$(kubectl get configmap horizon-sdv-soft-features-workloads-android -n "$ns" -o jsonpath='{.data.features\\.env}' 2>/dev/null || true)"
    printf '%s\\n' "$features" | grep -qx 'SOFT_FEATURE_ENABLED_MTK_CONNECT=true'
  ''') == 0
}

// Same check in its own short-lived pod, for a caller that must decide before start(), such as CTS,
// which skips MTK Connect when the module is off (the Argo CTS workflow does the same). Needs no node.
def moduleEnabled() {
  def enabled = false
  inClusterPod {
    enabled = moduleEnabledInPod()
  }
  return enabled
}

def start(Map args = [:]) {
  def name = args.name ?: testbenchName()
  def pub = asBoolean(args.publicAccess != null ? args.publicAccess : env.MTK_CONNECT_PUBLIC, false)
  def port = (args.tunnelPort != null ? args.tunnelPort : (env.MTK_CONNECT_TUNNEL_PORT ?: '8555')).toString().trim()
  def devices = (args.deviceCount != null ? args.deviceCount : (env.NUM_INSTANCES ?: env.NUM_HOST_INSTANCES ?: '1')).toString().trim()
  def user = (env.BUILD_USER_ID ?: '').trim()
  def containerOnly = asBoolean(args.containerOnly, false)
  def profile = (args.profile ?: 'Adb').toString().trim()

  if (!(port ==~ /^[0-9]{4,5}$/) || (port as Integer) < 1024 || (port as Integer) > 65535) {
    error("MTK Connect tunnel port must be a number from 1024 to 65535, got '${port}'")
  }
  if (!(devices ==~ /^[1-9][0-9]{0,3}$/)) {
    error("MTK Connect device count must be a number from 1 to 9999, got '${devices}'")
  }
  if ((devices as Integer) > maxDevices()) {
    // mtk_connect.sh had no limit. The run goes on, and MTK Connect shows as many devices as the module allows.
    echo "WARNING: MTK Connect shows the first ${maxDevices()} of ${devices} devices (testbenchPolicy.maxDevices of the mtk-connect module)"
    devices = maxDevices().toString()
  }
  if (!(profile in ['Adb', 'HostOnly'])) {
    error("MTK Connect device profile must be Adb or HostOnly, got '${profile}'")
  }
  if (!(user ==~ /^[A-Za-z0-9@._+-]*$/)) {
    error('BUILD_USER_ID has characters MTK Connect does not accept')
  }
  if (!pub && !user) {
    error('BUILD_USER_ID is required when MTK Connect access is not public')
  }

  def stashName = "mtk-agent-${name}"

  inClusterPod {
    // First MTK Connect step: the module must be on.
    if (!moduleEnabledInPod()) {
      // Nothing was created, so no testbench name is recorded and stop() and post { always } have
      // nothing to delete. With the module off the Jenkins service account cannot reach the resources.
      error('MTK Connect module is not enabled (SOFT_FEATURE_ENABLED_MTK_CONNECT is not true)')
    }

    // Recorded before anything is created, so stop() and post { always } clean up a half-created testbench.
    env.MTK_CONNECT_TESTBENCH_NAME = name
    withEnv([
      "MTK_NAME=${name}",
      "MTK_PUBLIC=${pub}",
      "MTK_USER=${user}",
      "MTK_PORT=${port}",
      "MTK_COUNT=${devices}",
      "MTK_PROFILE=${profile}",
      "MTK_LIFETIME=${maxLifetime()}",
    ]) {
      sh '''
        set -eu
        umask 077
        API=mtkconnect.horizon-sdv.io
        ns="$(cat /var/run/secrets/kubernetes.io/serviceaccount/namespace)"
        owner="$(kubectl auth whoami -o jsonpath='{.status.userInfo.username}')"
        if [ -z "${owner}" ]; then
          echo "could not determine authenticated Kubernetes identity" >&2
          exit 1
        fi

        {
          echo "apiVersion: ${API}/v1alpha1"
          echo "kind: MTKConnectTestbench"
          echo "metadata:"
          echo "  name: ${MTK_NAME}"
          echo "  namespace: ${ns}"
          echo "  annotations:"
          echo "    mtkconnect.horizon-sdv.io/owner: \"${owner}\""
          echo "    mtkconnect.horizon-sdv.io/submittedBy: ${MTK_USER}"
          echo "  labels:"
          echo "    horizon-sdv.io/submitted-from: custom"
          echo "spec:"
          echo "  displayName: ${MTK_NAME}"
          echo "  maxLifetime: ${MTK_LIFETIME}"
          echo "  access:"
          echo "    public: ${MTK_PUBLIC}"
          if [ "${MTK_PUBLIC}" != "true" ]; then
            echo "    users:"
            printf '      - "%s"\\n' "${MTK_USER}"
          fi
        } | kubectl apply -f -

        i=1
        while [ "$i" -le "${MTK_COUNT}" ]; do
          {
            echo "apiVersion: ${API}/v1alpha1"
            echo "kind: MTKConnectDevice"
            echo "metadata:"
            echo "  name: ${MTK_NAME}-${i}"
            echo "  namespace: ${ns}"
            echo "  labels:"
            echo "    ${API}/testbench: ${MTK_NAME}"
            echo "spec:"
            echo "  testbenchRef: ${MTK_NAME}"
            echo "  index: ${i}"
            echo "  profile: ${MTK_PROFILE}"
            if [ "${MTK_PROFILE}" = "Adb" ]; then
              echo "  adb:"
              echo "    host: 127.0.0.1"
              echo "    port: $((6519 + i))"
              echo "    tunnelCallerPort: ${MTK_PORT}"
            fi
          } | kubectl apply -f -
          i=$((i + 1))
        done

        phase=""
        attempt=0
        while [ "$attempt" -lt 90 ]; do
          phase="$(kubectl get mtkconnecttestbenches.${API} "${MTK_NAME}" -n "$ns" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
          case "$phase" in
            AwaitingAgent|Ready) break ;;
            Failed) echo "MTK Connect testbench ${MTK_NAME} FAILED: the phase became Failed" >&2; exit 1 ;;
          esac
          attempt=$((attempt + 1))
          sleep 10
        done
        case "$phase" in
          AwaitingAgent|Ready) ;;
          *) echo "MTK Connect testbench ${MTK_NAME} TIMED OUT: no AwaitingAgent after 15 minutes (last phase: ${phase:-none})" >&2; exit 1 ;;
        esac

        # Only this testbench's own agent Secret is read, never the admin key.
        ref="$(kubectl get mtkconnecttestbenches.${API} "${MTK_NAME}" -n "$ns" -o jsonpath='{.status.agentCredentialSecret}')"
        secns="${ref%%/*}"
        secname="${ref#*/}"
        if [ "$secns" != "$ns" ] || [ "$secname" != "${MTK_NAME}-agent" ]; then
          echo "unexpected agent Secret reference '${ref}'" >&2
          exit 1
        fi
        url="$(kubectl get mtkconnecttestbenches.${API} "${MTK_NAME}" -n "$ns" -o jsonpath='{.status.url}')"
        case "$url" in
          /*) url="https://${HORIZON_DOMAIN}${url}" ;;
        esac
        echo "MTK Connect testbench ${MTK_NAME} is ready for its agent: ${url}"

        rm -rf mtk-agent
        mkdir -p mtk-agent/cred
        for key in username password registration token; do
          kubectl get secret "$secname" -n "$ns" -o "jsonpath={.data.${key}}" | base64 -d > "mtk-agent/cred/${key}"
          test -s "mtk-agent/cred/${key}"
        done
      '''
    }
    stash name: stashName, includes: 'mtk-agent/**', useDefaultExcludes: false
  }

  unstash stashName
  // stop() reads this to know how the agent was started.
  env.MTK_CONNECT_AGENT_MODE = containerOnly ? 'container' : 'host'
  if (containerOnly) {
    startAgentInContainer()
  } else {
    startAgentOnHost()
  }

  // The controller sets the phase Ready when MTK Connect reports this testbench's agent online.
  def online = false
  inClusterPod {
    withEnv(["MTK_NAME=${name}"]) {
      online = sh(returnStatus: true, script: '''
        set -u
        API=mtkconnect.horizon-sdv.io
        ns="$(cat /var/run/secrets/kubernetes.io/serviceaccount/namespace)"
        phase=""
        attempt=0
        while [ "$attempt" -lt 30 ]; do
          phase="$(kubectl get mtkconnecttestbenches.${API} "${MTK_NAME}" -n "$ns" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
          case "$phase" in
            Ready) echo "MTK Connect testbench ${MTK_NAME} is Ready: its agent is online"; exit 0 ;;
            Failed) break ;;
          esac
          attempt=$((attempt + 1))
          sleep 10
        done
        echo "MTK Connect testbench ${MTK_NAME} did not become Ready (last phase: ${phase:-none}). Conditions:" >&2
        kubectl get mtkconnecttestbenches.${API} "${MTK_NAME}" -n "$ns" -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.reason} {.message}{"\\n"}{end}' >&2 || true
        exit 1
      ''') == 0
    }
  }
  if (!online) {
    agentDiagnostics(env.MTK_CONNECT_AGENT_MODE)
    error("The MTK Connect agent on this node did not come online for testbench ${name}")
  }
}

// Installs the host agent with get-agent and runs it as the systemd service mtk-connect-agent.
def startAgentOnHost() {
  sh '''
    set +x
    set -eu
    umask 077
    authfile=""
    installer=""
    trap 'rm -f "$authfile" "$installer"; rm -rf mtk-agent/cred' EXIT
    svc=mtk-connect-agent.service
    cfg=/opt/mtk-connect-agent/config
    agent_js=/opt/mtk-connect-agent/src/index.js
    reg="$(tr -d '\\r\\n' < mtk-agent/cred/registration)"

    # The install mtk_connect.sh does: get-agent, with this testbench's own key as AUTH. It puts the
    # agent under /opt/mtk-connect-agent and starts it as the systemd service mtk-connect-agent.
    if [ ! -f "$agent_js" ]; then
      echo "Installing the MTK Connect host agent"
      # Keep AUTH out of /proc/*/cmdline: write it to a 0600 file and read it inside the root shell.
      authfile="$(mktemp)"
      installer="$(mktemp)"
      printf '%s:%s' "$(tr -d '\\r\\n' < mtk-agent/cred/username)" "$(tr -d '\\r\\n' < mtk-agent/cred/password)" | base64 -w 0 >"$authfile"
      chmod 0600 "$authfile"
      curl -fsSL "https://${HORIZON_DOMAIN}/mtk-connect/get-agent?platform=linux" -o "$installer"
      sudo -n env PATH="$PATH" bash -c 'AUTH="$(cat "$1")" bash "$2"' _ "$authfile" "$installer"
      rm -f "$authfile" "$installer"
      authfile=""
      installer=""
    fi
    if [ ! -f "$agent_js" ]; then
      echo "get-agent finished but ${agent_js} was not found. Files under /opt/mtk-connect-agent:" >&2
      sudo -n find /opt/mtk-connect-agent -path '*/node_modules' -prune -o -type f -print 2>/dev/null | head -n 40 >&2 || true
      exit 1
    fi

    # mtk_connect.sh let the agent register under a name of its own and then created the testbench for
    # that name. Here the controller has already created the registration, so the agent is given that
    # name and token before it registers. The agent waits a few seconds after it starts before it
    # registers, so it is stopped first. registration.name is the file the agent keeps its name in.
    # registration.token is the expected file for its token; that name is not confirmed, and the
    # note below is printed when the agent source does not mention it.
    # The agent must be able to open the two files, so they belong to the user the service runs as.
    # The installer has just started the service, so that is the owner of its main process. The
    # unit's User= is used when the service is not running.
    owner=""
    pid="$(sudo -n systemctl show -p MainPID --value "$svc" 2>/dev/null || true)"
    if [ -n "$pid" ] && [ "$pid" != "0" ]; then
      owner="$(ps -o uid= -o gid= -p "$pid" 2>/dev/null | awk '{ print $1 ":" $2 }' || true)"
    fi
    if [ -z "$owner" ]; then
      unit_user="$(sudo -n systemctl show -p User --value "$svc" 2>/dev/null || true)"
      owner="${unit_user:-root}:"
    fi
    echo "MTK Connect agent service runs as ${owner} (uid:gid, or the unit's User)"
    sudo -n systemctl stop "$svc"
    if ! sudo -n test -d "$cfg"; then
      sudo -n mkdir -p "$cfg"
      sudo -n chown "$owner" "$cfg"
    fi
    stale="$(sudo -n find "$cfg" -maxdepth 1 -type f \\( -name 'registration.*' -o -name '*.key' \\) -printf '%f ' 2>/dev/null || true)"
    if [ -n "$stale" ]; then
      echo "Removing the registration the agent made for itself before it was stopped: ${stale}"
      sudo -n find "$cfg" -maxdepth 1 -type f \\( -name 'registration.*' -o -name '*.key' \\) -delete
    fi
    printf '%s' "$reg" | sudo -n tee "$cfg/registration.name" >/dev/null
    tr -d '\\r\\n' < mtk-agent/cred/token | sudo -n tee "$cfg/registration.token" >/dev/null
    sudo -n test -s "$cfg/registration.name"
    sudo -n test -s "$cfg/registration.token"
    sudo -n chmod 600 "$cfg/registration.name" "$cfg/registration.token"
    sudo -n chown "$owner" "$cfg/registration.name" "$cfg/registration.token"
    if ! sudo -n grep -qF registration.token "$agent_js"; then
      echo "Note: ${agent_js} does not mention registration.token, so the agent may keep its token elsewhere" >&2
    fi
    sudo -n systemctl start "$svc"
    echo "MTK Connect agent service started with registration ${reg}"
  '''
}

// Starts the agent in this container, for a build that runs in a pod (no systemd). It follows what
// mtk_connect.sh does with MTK_CONNECT_CONTAINER_ONLY=true: download-agent.js (from the repository
// checkout in the workspace) fetches the agent archive, the archive is unpacked to /usr/src/app with
// the same .env, and `node index.js` runs in the background as root. The agent keeps its registration
// in the config directory next to its source, which is /usr/src/config here, so the testbench's
// registration name and token are written there before the agent starts. The download uses this
// testbench's own key.
def startAgentInContainer() {
  sh '''
    set +x
    set -eu
    umask 077
    trap 'rm -rf mtk-agent/cred; sudo -n rm -rf mtk-agent/download' EXIT
    app=/usr/src/app
    cfg=/usr/src/config
    scripts="${WORKSPACE}/workloads/common/mtk-connect"
    reg="$(tr -d '\\r\\n' < mtk-agent/cred/registration)"

    for file in download-agent.js package.json; do
      if [ ! -f "${scripts}/${file}" ]; then
        echo "${scripts}/${file} was not found: the container agent start needs the repository checkout in the workspace" >&2
        exit 1
      fi
    done

    echo "Downloading the MTK Connect agent"
    sudo -n rm -rf mtk-agent/download
    mkdir -p mtk-agent/download
    cp "${scripts}/download-agent.js" "${scripts}/package.json" mtk-agent/download/
    # As root, like mtk_connect.sh. The key is read from the credential files inside the root shell,
    # so it is on no command line.
    sudo -n env MTK_CONNECT_DOMAIN="${HORIZON_DOMAIN}" sh -c '
      set -eu
      cd mtk-agent/download
      npm install
      MTK_CONNECT_USERNAME="$(tr -d "\\r\\n" < ../cred/username)" \\
      MTK_CONNECT_PASSWORD="$(tr -d "\\r\\n" < ../cred/password)" \\
        node download-agent.js
      tar -zxf mtk-connect-agent.node.tgz
    '
    if ! sudo -n test -f mtk-agent/download/src/index.js; then
      echo "The agent archive did not contain src/index.js. Its top level:" >&2
      sudo -n ls mtk-agent/download >&2 || true
      exit 1
    fi

    sudo -n mkdir -p "$app" "$cfg"
    sudo -n cp -a mtk-agent/download/src/. "$app"/
    printf 'agent__uri=https://%s/mtk-connect\\nagent__log__appender=file\\n' "${HORIZON_DOMAIN}" | sudo -n tee "$app/.env" >/dev/null

    sudo -n find "$cfg" -maxdepth 1 -type f \\( -name 'registration.*' -o -name '*.key' \\) -delete
    printf '%s' "$reg" | sudo -n tee "$cfg/registration.name" >/dev/null
    tr -d '\\r\\n' < mtk-agent/cred/token | sudo -n tee "$cfg/registration.token" >/dev/null
    sudo -n test -s "$cfg/registration.name"
    sudo -n test -s "$cfg/registration.token"
    sudo -n chmod 600 "$cfg/registration.name" "$cfg/registration.token"
    if ! sudo -n grep -qF registration.token "$app/index.js"; then
      echo "Note: ${app}/index.js does not mention registration.token, so the agent may keep its token elsewhere" >&2
    fi

    # The agent's output goes to agent.out and its PID to agent.pid, for stop() and for the diagnostics.
    sudo -n sh -c 'cd /usr/src/app && { nohup node index.js >agent.out 2>&1 & echo $! >agent.pid; }'
    echo "MTK Connect agent started in this container with registration ${reg}"
  '''
}

// What the agent logged, printed when it did not come online. Values held in the agent's config files
// (its token and key) are replaced before anything is printed. The two parts of the agent source show
// where the agent reads its token and how it checks its registration. mode is host or container.
def agentDiagnostics(String mode) {
  withEnv(["MTK_AGENT_MODE=${mode}"]) {
    sh '''
      set +x
      sudo -n env MTK_AGENT_MODE="${MTK_AGENT_MODE}" python3 - <<'PY' || echo "The agent diagnostics did not run (they need sudo and python3)" >&2
import os, re, subprocess
mode = os.environ.get("MTK_AGENT_MODE", "host")
if mode == "container":
    base = "/usr/src"
    src = base + "/app/index.js"
else:
    base = "/opt/mtk-connect-agent"
    src = base + "/src/index.js"
cfg = base + "/config"
logs = base + "/logs"
svc = "mtk-connect-agent.service"
nl = chr(10)

def read(path):
    try:
        return open(path, encoding="utf-8", errors="ignore").read()
    except OSError:
        return ""

def owner(path):
    st = os.stat(path)
    return "uid %d gid %d mode %o" % (st.st_uid, st.st_gid, st.st_mode & 0o7777)

name = read(os.path.join(cfg, "registration.name")).strip()
secrets = set()
files = []
if os.path.isdir(cfg):
    for fn in sorted(os.listdir(cfg)):
        path = os.path.join(cfg, fn)
        if not os.path.isfile(path):
            continue
        files.append("%s (%d bytes, %s)" % (fn, os.path.getsize(path), owner(path)))
        if fn != "registration.name":
            secrets.update(re.findall("[A-Za-z0-9+/=_.-]{16,}", read(path)))
    files.insert(0, ". (%s)" % owner(cfg))
secrets.discard(name)

def show(title, text):
    for secret in sorted(secrets, key=len, reverse=True):
        text = text.replace(secret, "<redacted>")
    print("---- " + title + " ----")
    print(text.rstrip() or "(empty)", flush=True)

def run(cmd):
    try:
        done = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=30)
        return done.stdout.decode("utf-8", "replace")
    except (OSError, subprocess.SubprocessError) as exc:
        return "could not run %s: %s" % (cmd[0], exc.__class__.__name__)

show("files in " + cfg, nl.join(files))
show("registration.name", name)
if mode == "container":
    show("node processes", run(["ps", "-o", "uid=", "-o", "gid=", "-o", "pid=", "-o", "args=", "-C", "node"]))
    show(base + "/app/agent.out", nl.join(read(base + "/app/agent.out").split(nl)[-80:]))
else:
    show("user of " + svc, run(["systemctl", "show", "-p", "User", "-p", "Group", "-p", "MainPID", svc]) + run(["ps", "-o", "uid=", "-o", "gid=", "-o", "pid=", "-o", "args=", "-C", "node"]))
    show("systemctl status " + svc, run(["systemctl", "status", svc, "--no-pager", "-l", "-n", "0"]))
    show("journal of " + svc, run(["journalctl", "-u", svc, "--no-pager", "-n", "60", "-o", "cat"]))
if os.path.isdir(logs):
    for fn in sorted(os.listdir(logs))[:3]:
        if fn.endswith(".log"):
            show(os.path.join(logs, fn), nl.join(read(os.path.join(logs, fn)).split(nl)[-80:]))
lines = read(src).split(nl)
for marker, before, after in (("using existing registration token", 30, 8), ("registration check with", 12, 25)):
    for at, line in enumerate(lines):
        if marker in line:
            part = [text[:240] for text in lines[max(0, at - before):at + after]]
            show("agent source near '%s' (line %d)" % (marker, at + 1), nl.join(part))
            break
    else:
        show("agent source near '%s'" % marker, "(not found)")
PY
    '''
  }
}

// Deletes the testbench and its devices. It needs no node. Failure is reported as UNSTABLE: the
// testbench then goes when its maxLifetime passes.
def deleteTestbench() {
  def name = env.MTK_CONNECT_TESTBENCH_NAME
  if (!name) {
    return
  }
  try {
    inClusterPod {
      withEnv(["MTK_NAME=${name}"]) {
        sh '''
          set -eu
          API=mtkconnect.horizon-sdv.io
          ns="$(cat /var/run/secrets/kubernetes.io/serviceaccount/namespace)"
          kubectl delete mtkconnectdevices.${API} -n "$ns" -l "${API}/testbench=${MTK_NAME}" --ignore-not-found --wait=false
          kubectl delete mtkconnecttestbenches.${API} "${MTK_NAME}" -n "$ns" --ignore-not-found --wait=false
        '''
      }
    }
    env.MTK_CONNECT_TESTBENCH_NAME = ''
  } catch (err) {
    unstable("MTK Connect testbench ${name} was not deleted (${err.message}); it is removed when its maxLifetime (${maxLifetime()}) passes")
  }
}

// Stops the agent on this node (the service, or the process started in container mode), then deletes the testbench.
def stop() {
  def name = env.MTK_CONNECT_TESTBENCH_NAME
  if (!name) {
    return
  }
  if (env.MTK_CONNECT_AGENT_MODE == 'container') {
    sh '''
      sudo -n sh -c 'if [ -f /usr/src/app/agent.pid ]; then kill "$(cat /usr/src/app/agent.pid)"; fi' || true
    '''
  } else {
    sh 'sudo -n systemctl stop mtk-connect-agent.service || true'
  }
  deleteTestbench()
}
