#!/usr/bin/env python3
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

"""Smoke checks for vm-manager-module.

Runs helm lint and helm template on the parent chart and its operator and config
charts. Checks the resources of the main environment, the hardening and the
permissions of the controller, that the overview matches the vm-manager
ModuleCatalog entry, and that a sub-environment renders no resources. Needs helm
and PyYAML, but no cluster.
"""

import subprocess
import sys
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[4]
CHART = ROOT / "gitops/modules/vm-manager-module"
MODULE_MANAGER = ROOT / "gitops/apps/module-manager"
LINT_VALUES = (
    ROOT
    / ".agents/plugins/horizon-dev/skills/horizon-create-module/scripts/lint-values.yaml"
)
MODULE = "vm-manager"
IMAGE = "example/vm-manager-module-app:0.1.0"
# Every resource of the main environment as (kind, namespace, name).
MAIN_RESOURCES = {
    ("Namespace", None, "vm-manager"),
    ("NetworkPolicy", "vm-manager", "default-deny-all"),
    ("NetworkPolicy", "vm-manager", "allow-dns"),
    ("Namespace", None, "vm-manager-overview"),
    ("NetworkPolicy", "vm-manager-overview", "default-deny-all"),
    ("NetworkPolicy", "vm-manager-overview", "allow-overview-from-module-manager"),
    ("ConfigMap", "vm-manager-overview", "mod-vm-manager-overview-html"),
    ("Deployment", "vm-manager-overview", "mod-vm-manager-overview"),
    ("Service", "vm-manager-overview", "mod-vm-manager-overview"),
    ("Application", "argocd", "mod-vm-manager-operator"),
    ("Application", "argocd", "mod-vm-manager-config"),
}
OPERATOR_RESOURCES = {
    ("CustomResourceDefinition", None, "vmmanagerconfigs.vmmanager.horizon-sdv.io"),
    ("ServiceAccount", "vm-manager", "vm-manager-controller"),
    ("ServiceAccount", "vm-manager", "vm-manager-builder"),
    ("ServiceAccount", "vm-manager", "vm-manager-exec"),
    ("Role", "vm-manager", "vm-manager-controller"),
    ("RoleBinding", "vm-manager", "vm-manager-controller"),
    ("Deployment", "vm-manager", "vm-manager-module"),
    ("NetworkPolicy", "vm-manager", "allow-vm-manager-module-egress"),
    ("NetworkPolicy", "vm-manager", "allow-vm-manager-module-ingress"),
}
CONFIG_RESOURCES = {("VMManagerConfig", "vm-manager", "default")}


def fail(message):
    print("FAIL:", message, file=sys.stderr)
    sys.exit(1)


def run(cmd):
    result = subprocess.run(cmd, cwd=ROOT, text=True, capture_output=True)
    if result.returncode != 0:
        fail("$ " + " ".join(cmd) + "\n" + result.stdout + result.stderr)
    return result.stdout


def docs(text):
    return [doc for doc in yaml.safe_load_all(text) if doc]


def render(*overrides, chart=CHART):
    cmd = ["helm", "template", "mod-vm-manager", str(chart), "-f", str(LINT_VALUES)]
    image = f"config.modules.{MODULE}.containerImage={IMAGE}"
    for override in (f"moduleName={MODULE}", image, *overrides):
        cmd += ["--set", override]
    return docs(run(cmd))


def resource_ids(rendered):
    return {
        (doc["kind"], doc["metadata"].get("namespace"), doc["metadata"]["name"])
        for doc in rendered
    }


def lint():
    image = f"config.modules.{MODULE}.containerImage={IMAGE}"
    for chart in (CHART, CHART / "operator", CHART / "config"):
        run(["helm", "lint", str(chart), "-f", str(LINT_VALUES), "--set", image])
    print("helm lint: ok")


def check_main_environment():
    rendered = render("config.isSubEnvironment=false")
    if resource_ids(rendered) != MAIN_RESOURCES:
        fail(
            "main environment resources differ from MAIN_RESOURCES: "
            f"{sorted(resource_ids(rendered) ^ MAIN_RESOURCES, key=str)}"
        )

    for ns in ("vm-manager", "vm-manager-overview"):
        deny = next(
            doc
            for doc in rendered
            if doc["kind"] == "NetworkPolicy"
            and doc["metadata"].get("namespace") == ns
            and doc["metadata"]["name"] == "default-deny-all"
        )
        if deny["spec"] != {"podSelector": {}, "policyTypes": ["Ingress", "Egress"]}:
            fail(f"default-deny-all in {ns} must block all ingress and egress, got {deny['spec']}")

    for app in (doc for doc in rendered if doc["kind"] == "Application"):
        labels = app["metadata"]["labels"]
        if labels.get("horizon-sdv.io/module") != MODULE or labels.get("horizon-sdv.io/app-role") != "child":
            fail(f"{app['metadata']['name']} is not labelled as a child of {MODULE}: {labels}")

    deploy = next(doc for doc in rendered if doc["kind"] == "Deployment")
    pod_spec = deploy["spec"]["template"]["spec"]
    if pod_spec.get("automountServiceAccountToken") is not False:
        fail("overview pod must set automountServiceAccountToken: false")
    if pod_spec.get("securityContext", {}).get("runAsNonRoot") is not True:
        fail("overview pod must set securityContext.runAsNonRoot: true")
    nginx = pod_spec["containers"][0]
    sec = nginx.get("securityContext", {})
    if sec.get("allowPrivilegeEscalation") is not False or sec.get("readOnlyRootFilesystem") is not True:
        fail(f"overview nginx container must harden securityContext, got {sec}")
    if sec.get("capabilities", {}).get("drop") != ["ALL"]:
        fail(f"overview nginx container must drop ALL capabilities, got {sec}")

    # null removes the key: a missing isSubEnvironment means the main environment.
    if resource_ids(render("config.isSubEnvironment=null")) != MAIN_RESOURCES:
        fail("without config.isSubEnvironment the chart must render the main environment")
    print("main environment render: ok")


def render_child(name):
    """Renders a child chart with the values its Application passes."""
    app = next(
        doc for doc in render()
        if doc["kind"] == "Application" and doc["metadata"]["name"] == f"mod-{MODULE}-{name}"
    )
    source = app["spec"]["source"]
    values = source["helm"]["values"]
    result = subprocess.run(
        ["helm", "template", app["metadata"]["name"], str(ROOT / source["path"]), "-f", "-"],
        cwd=ROOT, text=True, capture_output=True, input=values,
    )
    if result.returncode != 0:
        fail(f"{name} chart does not render: {result.stderr}")
    return docs(result.stdout)


def check_operator():
    rendered = render_child("operator")
    if resource_ids(rendered) != OPERATOR_RESOURCES:
        fail(
            "operator resources differ from OPERATOR_RESOURCES: "
            f"{sorted(resource_ids(rendered) ^ OPERATOR_RESOURCES, key=str)}"
        )

    for role in (doc for doc in rendered if doc["kind"] == "Role"):
        for rule in role["rules"]:
            if "secrets" in rule["resources"] or "*" in rule["resources"] + rule["verbs"] + rule["apiGroups"]:
                fail(f"the controller must not have access to Secrets or wildcards, got {rule}")

    pod_spec = next(doc for doc in rendered if doc["kind"] == "Deployment")["spec"]["template"]["spec"]
    if pod_spec["serviceAccountName"] != "vm-manager-controller":
        fail(f"controller runs as {pod_spec['serviceAccountName']}")
    if pod_spec["securityContext"].get("runAsNonRoot") is not True:
        fail("controller pod must set securityContext.runAsNonRoot: true")
    manager = pod_spec["containers"][0]
    if manager["image"] != IMAGE:
        fail(f"controller image is {manager['image']!r}, not config.modules.{MODULE}.containerImage")
    sec = manager["securityContext"]
    if (
        sec.get("allowPrivilegeEscalation") is not False
        or sec.get("readOnlyRootFilesystem") is not True
        or sec.get("runAsNonRoot") is not True
        or sec.get("capabilities", {}).get("drop") != ["ALL"]
    ):
        fail(f"controller container must harden securityContext, got {sec}")
    if manager["livenessProbe"]["httpGet"]["path"] != "/healthz":
        fail(f"unexpected livenessProbe path: {manager['livenessProbe']}")
    if manager["readinessProbe"]["httpGet"]["path"] != "/readyz":
        fail(f"unexpected readinessProbe path: {manager['readinessProbe']}")

    crd = next(doc for doc in rendered if doc["kind"] == "CustomResourceDefinition")
    crd_opts = set(
        crd["metadata"]["annotations"].get("argocd.argoproj.io/sync-options", "").split(",")
    )
    if not {"Prune=false", "Delete=false", "ServerSideApply=true"}.issubset(crd_opts):
        fail(f"unexpected CRD sync-options: {sorted(crd_opts)}")

    # A non-empty namespacePrefix on the main environment must fail fast because Workload Identity
    # in terraform/env/main.tf is bound to the unprefixed vm-manager namespace.
    bad = subprocess.run(
        [
            "helm", "template", "mod-vm-manager-operator", str(CHART / "operator"),
            "-f", str(LINT_VALUES),
            "--set", f"moduleName={MODULE}",
            "--set", f"config.modules.{MODULE}.containerImage={IMAGE}",
            "--set", "config.isSubEnvironment=false",
            "--set", "config.namespacePrefix=pref-",
        ],
        cwd=ROOT, text=True, capture_output=True,
    )
    if bad.returncode == 0:
        fail("operator chart must reject a non-empty config.namespacePrefix on the main environment")
    print("operator chart: ok")


def check_config():
    rendered = render_child("config")
    if resource_ids(rendered) != CONFIG_RESOURCES:
        fail(f"config chart renders {sorted(resource_ids(rendered), key=str)}")
    # The CRD can be missing when Argo CD syncs this chart, so the dry run has to be skipped.
    options = rendered[0]["metadata"]["annotations"].get("argocd.argoproj.io/sync-options")
    if options != "SkipDryRunOnMissingResource=true":
        fail(f"VMManagerConfig sync-options are {options!r}")
    print("config chart: ok")


def check_sub_environment():
    # A sub-environment also has a prefix, and its catalog entry sets a prefixed overviewNamespace.
    for chart in (CHART, CHART / "operator", CHART / "config"):
        rendered = render(
            "config.isSubEnvironment=true",
            "config.namespacePrefix=dev1-",
            "overviewNamespace=dev1-vm-manager-overview",
            chart=chart,
        )
        if rendered:
            fail(
                f"a sub-environment must render no resources from {chart.name}, got "
                f"{sorted(resource_ids(rendered), key=str)}"
            )
    print("sub-environment render: ok (no resources)")


def check_catalog():
    rendered = docs(run([
        "helm", "template", "module-manager", str(MODULE_MANAGER),
        "-s", "templates/module-catalog.yaml",
    ]))
    entries = [
        entry
        for doc in rendered
        if doc.get("kind") == "ModuleCatalog"
        for entry in doc["spec"]["modules"]
        if entry.get("name") == MODULE
    ]
    if len(entries) != 1:
        fail(f"ModuleCatalog must contain exactly one {MODULE} entry, got {len(entries)}")
    entry = entries[0]
    if entry["path"] != str(CHART.relative_to(ROOT)):
        fail(f"catalog path is {entry['path']!r}")
    if not (CHART / entry["overviewPath"]).is_file():
        fail(f"catalog overviewPath {entry['overviewPath']!r} does not exist in the chart")
    service = ("Service", entry["overviewServiceNamespace"], entry["overviewService"])
    if service not in MAIN_RESOURCES:
        fail(f"the chart does not create the catalog overview Service {service}")
    if entry.get("autoDisableWhenUnused") is not False:
        fail("vm-manager must never be disabled automatically")
    print("vm-manager catalog entry: ok")


def main():
    lint()
    check_main_environment()
    check_operator()
    check_config()
    check_sub_environment()
    check_catalog()
    print("vm-manager-module smoke: ok")


if __name__ == "__main__":
    main()
