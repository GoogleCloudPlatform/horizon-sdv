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

"""Fail when an exposed WorkflowTemplate looks destructive and has no required role.

Renders each Helm chart that contains a WorkflowTemplate or ClusterWorkflowTemplate,
then checks the rendered manifests. A template is exposed when its
horizon-sdv.io/expose label is "true". It looks destructive when its name or a
submit parameter contains delete, clear, destroy, purge, wipe, reset, or ACTION.

An explicit horizon-sdv.io/required-role silences the failure. developer still
reports a parameter match as a candidate to split into its own template.
Templates that are not exposed are ignored.
"""

from __future__ import annotations

import argparse
import subprocess
import sys
from dataclasses import dataclass, field
from pathlib import Path

import yaml

WORDS = ("delete", "clear", "destroy", "purge", "wipe", "reset", "action")
KINDS = {"WorkflowTemplate", "ClusterWorkflowTemplate"}
EXPOSE = "horizon-sdv.io/expose"
ROLE = "horizon-sdv.io/required-role"

# Values the parent Application injects. They let helm template render charts
# whose defaults are empty; they are not real environment config.
HELM_SETS = [
    "spec.cloudProject=local",
    "spec.cloudRegion=europe-west1",
    "spec.cloudZone=europe-west1-d",
    "spec.pipelineRepoUrl=https://example.invalid/horizon.git",
    "spec.pipelineRepoRevision=main",
    "cloudSdkImage=gcr.io/google.com/cloudsdktool/cloud-sdk:slim",
    "config.projectID=local",
    "config.region=europe-west1",
    "config.zone=europe-west1-d",
    "config.cloudWorkstations.clusterId=lint",
    "pipelineRepoUrl=https://example.invalid/horizon.git",
    "pipelineRepoRevision=main",
    "pipelineRepo.url=https://example.invalid/horizon.git",
    "pipelineRepo.revision=main",
    "scm.authMethod=none",
    "git.authMethod=none",
    "config.alpine.image=alpine",
    "config.alpine.tag=3.24",
]


@dataclass
class Template:
    name: str
    exposed: bool
    role: str
    parameters: list[str] = field(default_factory=list)
    source: str = ""


def matches(text: str) -> bool:
    lowered = text.lower()
    return any(word in lowered for word in WORDS)


def exposed(value) -> bool:
    return str(value).strip().lower() == "true"


def from_manifest(doc: dict, source: str) -> Template | None:
    if not isinstance(doc, dict) or doc.get("kind") not in KINDS:
        return None
    meta = doc.get("metadata") or {}
    if not isinstance(meta, dict):
        return None
    labels = meta.get("labels") or {}
    annotations = meta.get("annotations") or {}
    if not isinstance(labels, dict):
        labels = {}
    if not isinstance(annotations, dict):
        annotations = {}
    spec = doc.get("spec") or {}
    arguments = spec.get("arguments") if isinstance(spec, dict) else None
    parameters = []
    raw = (arguments or {}).get("parameters") if isinstance(arguments, dict) else None
    if isinstance(raw, list):
        for item in raw:
            if isinstance(item, dict) and item.get("name"):
                parameters.append(str(item["name"]))
    role = annotations.get(ROLE, "")
    return Template(
        name=str(meta.get("name") or ""),
        exposed=exposed(labels.get(EXPOSE)),
        role=str(role).strip(),
        parameters=parameters,
        source=source,
    )


def parse_manifests(text: str, source: str) -> list[Template]:
    found = []
    for doc in yaml.safe_load_all(text):
        item = from_manifest(doc, source) if isinstance(doc, dict) else None
        if item is not None:
            found.append(item)
    return found


def evaluate(templates: list[Template]) -> tuple[list[str], list[str]]:
    failures = []
    candidates = []
    for item in templates:
        if not item.exposed:
            continue
        name_hit = matches(item.name)
        param_hits = [name for name in item.parameters if matches(name)]
        if not name_hit and not param_hits:
            continue
        where = item.source or item.name
        if not item.role:
            what = []
            if name_hit:
                what.append(f"name {item.name}")
            what.extend(f"parameter {name}" for name in param_hits)
            failures.append(
                f"{where}: exposed template {item.name} has no {ROLE} and matches "
                + ", ".join(what)
            )
            continue
        if item.role.lower() == "developer" and param_hits:
            joined = ", ".join(param_hits)
            candidates.append(
                f"{where}: {item.name} is developer and parameter {joined} "
                "is a candidate to split into its own template"
            )
    return failures, candidates


def chart_has_workflow(chart: Path) -> bool:
    templates = chart / "templates"
    if not templates.is_dir():
        return False
    for path in templates.rglob("*"):
        if path.suffix not in {".yaml", ".yml", ".tpl"} or not path.is_file():
            continue
        text = path.read_text(encoding="utf-8", errors="ignore")
        if "kind: WorkflowTemplate" in text or "kind: ClusterWorkflowTemplate" in text:
            return True
    return False


def value_files(chart: Path) -> list[list[Path]]:
    base = chart / "values.yaml"
    extras = [
        path
        for path in sorted(chart.glob("values-*.yaml"))
        if path.name != "values-local.yaml"
    ]
    renders = []
    if base.is_file():
        renders.append([base])
    elif not extras:
        renders.append([])
    for extra in extras:
        if base.is_file():
            renders.append([base, extra])
        else:
            renders.append([extra])
    return renders or [[]]


def helm_template(chart: Path, files: list[Path]) -> str:
    cmd = ["helm", "template", "required-role-lint", str(chart)]
    for path in files:
        cmd.extend(["-f", str(path)])
    for item in HELM_SETS:
        cmd.extend(["--set", item])
    result = subprocess.run(cmd, capture_output=True, text=True, check=False)
    if result.returncode != 0:
        detail = (result.stderr or result.stdout).strip()
        raise RuntimeError(f"helm template failed for {chart}:\n{detail}")
    return result.stdout


def scan_repo(root: Path) -> tuple[list[str], list[str]]:
    failures = []
    candidates = []
    for chart_file in sorted(root.rglob("Chart.yaml")):
        if ".git" in chart_file.parts:
            continue
        chart = chart_file.parent
        if not chart_has_workflow(chart):
            continue
        for files in value_files(chart):
            rendered = helm_template(chart, files)
            label = str(chart.relative_to(root))
            if files:
                label += " [" + ", ".join(path.name for path in files) + "]"
            found = parse_manifests(rendered, label)
            more_failures, more_candidates = evaluate(found)
            failures.extend(more_failures)
            candidates.extend(more_candidates)
    return failures, candidates


def self_test() -> None:
    exposed_delete = """
apiVersion: argoproj.io/v1alpha1
kind: WorkflowTemplate
metadata:
  name: wipe-cache
  labels:
    horizon-sdv.io/expose: "true"
spec:
  arguments:
    parameters:
      - name: delete
"""
    developer = exposed_delete.replace(
        "horizon-sdv.io/expose: \"true\"",
        "horizon-sdv.io/expose: \"true\"\n  annotations:\n    horizon-sdv.io/required-role: developer",
    )
    admin = """
apiVersion: argoproj.io/v1alpha1
kind: WorkflowTemplate
metadata:
  name: wipe-cache
  labels:
    horizon-sdv.io/expose: "true"
  annotations:
    horizon-sdv.io/required-role: admin
spec:
  arguments:
    parameters:
      - name: delete
"""
    hidden = """
apiVersion: argoproj.io/v1alpha1
kind: WorkflowTemplate
metadata:
  name: wipe-cache
  labels:
    horizon-sdv.io/expose: "false"
spec:
  arguments:
    parameters:
      - name: delete
"""
    cases = [
        ("unannotated", exposed_delete, 1, 0),
        ("developer", developer, 0, 1),
        ("admin", admin, 0, 0),
        ("not exposed", hidden, 0, 0),
    ]
    for title, text, want_failures, want_candidates in cases:
        failures, candidates = evaluate(parse_manifests(text, title))
        if len(failures) != want_failures or len(candidates) != want_candidates:
            raise SystemExit(
                f"self-test {title}: failures {len(failures)} candidates {len(candidates)}, "
                f"wanted {want_failures} and {want_candidates}\n"
                + "\n".join(failures + candidates)
            )
    print("self-test passed")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--self-test",
        action="store_true",
        help="run the fixture cases and do not scan the repo",
    )
    parser.add_argument(
        "--root",
        type=Path,
        default=Path(__file__).resolve().parents[2],
        help="repository root to scan",
    )
    args = parser.parse_args()
    if args.self_test:
        self_test()
        return 0
    try:
        failures, candidates = scan_repo(args.root)
    except RuntimeError as exc:
        print(exc, file=sys.stderr)
        return 1
    for line in candidates:
        print(line)
    if failures:
        for line in failures:
            print(line, file=sys.stderr)
        return 1
    print("required-role lint passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
