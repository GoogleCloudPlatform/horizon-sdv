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

locals {
  # Effective Docker build context per image (default: folder under images/).
  docker_context = {
    for name, img in var.images : name => coalesce(try(img.context_path, null), "${path.module}/images/${img.directory}/${name}")
  }

  horizon_cli_root = abspath("${path.module}/../../../tools/horizon")
  horizon_cli_files = toset([
    for f in fileset(local.horizon_cli_root, "**") : f
    if !endswith(f, "_test.go") && (
      endswith(f, ".go") || endswith(f, ".mod") || endswith(f, ".sum") || endswith(f, ".json")
    )
  ])
  portal_image_key = "horizon-dev-portal"

  # Docs bundled into the portal image. local_file / terraform_data write doc-src/ at apply,
  # so those paths must stay out of docker_context_files (fileset must match between plan and apply).
  horizon_repo_root       = abspath("${path.module}/../../..")
  horizon_docs_root       = abspath("${path.module}/../../../docs")
  horizon_doc_files       = fileset(local.horizon_docs_root, "**/*.md")
  horizon_doc_image_files = fileset(local.horizon_docs_root, "**/*.{png,jpg,jpeg,gif,svg,webp}")
  horizon_docs_sha = sha1(join("", concat(
    [filesha1("${local.horizon_repo_root}/release-notes.md")],
    [for f in sort(tolist(local.horizon_doc_files)) : filesha1("${local.horizon_docs_root}/${f}")],
    [for f in sort(tolist(local.horizon_doc_image_files)) : filesha1("${local.horizon_docs_root}/${f}")],
  )))

  # Shared Go auth library. Each image below replaces it in go.mod with ../../shared/horizonauth,
  # so it is copied into the image's build context as shared/horizonauth/.
  horizonauth_root = abspath("${path.module}/images/shared/horizonauth")
  horizonauth_files = sort([
    for f in fileset(local.horizonauth_root, "**") : f
    if !endswith(f, "_test.go") && (endswith(f, ".go") || endswith(f, ".mod") || endswith(f, ".sum"))
  ])
  horizonauth_image_keys = toset(["horizon-api-app", "module-manager-app"])

  # The portal's cli/ is written during apply by local_file.horizon_cli_docker_src, so it must never be listed:
  # Terraform fails when fileset() returns a different result at apply than at plan.
  # Add any new top-level portal source directory here, or changes to it will not trigger a rebuild.
  # scripts/ holds bundle-docs.mjs, which `npm run build` runs inside the image build.
  portal_context_patterns = ["*", "proxy/**", "public/**", "scripts/**", "src/**"]

  # When context_path is set, skip hashing paths that match local npm/build artifacts (like .dockerignore).
  docker_context_files = {
    for name, img in var.images : name => sort([
      for f in setunion([
        for p in(name == local.portal_image_key ? local.portal_context_patterns : ["**"]) : fileset(local.docker_context[name], p)
      ]...) : f
      # shared/ is written during apply by local_file.horizonauth_docker_src; hashed via horizonauth_files instead.
      if !(contains(local.horizonauth_image_keys, name) && startswith(f, "shared/")) && (try(img.context_path, null) == null ? true : !(
        startswith(f, "node_modules/") || startswith(f, "dist/") || startswith(f, ".git/") || startswith(f, "cli/") || startswith(f, "doc-src/") || startswith(f, "public/bundled-docs/") || startswith(f, "public/docs-images/")
      ))
    ])
  }
}

resource "local_file" "horizonauth_docker_src" {
  for_each = {
    for pair in setproduct(setintersection(local.horizonauth_image_keys, keys(var.images)), local.horizonauth_files) :
    "${pair[0]}/${pair[1]}" => { image = pair[0], file = pair[1] }
  }

  content  = file("${local.horizonauth_root}/${each.value.file}")
  filename = "${local.docker_context[each.value.image]}/shared/horizonauth/${each.value.file}"
}

# Copy Horizon CLI sources into the portal Docker context (legacy builder cannot use additional_contexts).
resource "local_file" "horizon_cli_docker_src" {
  for_each = contains(keys(var.images), local.portal_image_key) ? {
    for f in local.horizon_cli_files : f => f
  } : {}

  content  = file("${local.horizon_cli_root}/${each.value}")
  filename = "${local.docker_context[local.portal_image_key]}/cli/${each.value}"
}

# Copy the repo docs into the portal Docker context. The legacy builder cannot see
# files outside the context, and .dockerignore drops *.md unless they live under doc-src/.
resource "local_file" "horizon_portal_doc" {
  for_each = contains(keys(var.images), local.portal_image_key) ? {
    for f in local.horizon_doc_files : f => f
  } : {}

  content  = file("${local.horizon_docs_root}/${each.value}")
  filename = "${local.docker_context[local.portal_image_key]}/doc-src/docs/${each.value}"
}

resource "local_file" "horizon_portal_release_notes" {
  count = contains(keys(var.images), local.portal_image_key) ? 1 : 0

  content  = file("${local.horizon_repo_root}/release-notes.md")
  filename = "${local.docker_context[local.portal_image_key]}/doc-src/release-notes.md"
}

# local_file corrupts binary images. Copy the image directory with the shell instead.
resource "terraform_data" "horizon_portal_doc_images" {
  count = contains(keys(var.images), local.portal_image_key) ? 1 : 0

  triggers_replace = {
    images_sha = sha1(join("", [
      for f in sort(tolist(local.horizon_doc_image_files)) :
      filesha1("${local.horizon_docs_root}/${f}")
    ]))

    # doc-src/ is not in the repository. On a clean checkout against remote state the image hash above is
    # unchanged, so without this the staging would be skipped and the image built without its images.
    # plantimestamp() differs on every plan, so any missing staged image forces a re-copy; once all are
    # present the value is the constant "staged" (one extra re-copy follows, then the plan is stable).
    staged = alltrue([
      for f in local.horizon_doc_image_files :
      fileexists("${local.docker_context[local.portal_image_key]}/doc-src/docs/${f}")
    ]) ? "staged" : plantimestamp()
  }

  # Images sit next to the Markdown that references them (docs/images, docs/architecture/images, ...),
  # so they are staged into the same doc-src/docs tree, keeping their path relative to docs/.
  provisioner "local-exec" {
    interpreter = ["bash", "-c"]
    command     = <<-EOT
      set -euo pipefail
      src='${replace(local.horizon_docs_root, "\\", "/")}'
      dest='${replace(abspath(local.docker_context[local.portal_image_key]), "\\", "/")}/doc-src/docs'
      mkdir -p "$dest"
      find "$dest" -type f \( -name '*.png' -o -name '*.jpg' -o -name '*.jpeg' -o -name '*.gif' -o -name '*.svg' -o -name '*.webp' \) -delete
      cd "$src"
      find . -type f \( -name '*.png' -o -name '*.jpg' -o -name '*.jpeg' -o -name '*.gif' -o -name '*.svg' -o -name '*.webp' \) | while IFS= read -r f; do
        mkdir -p "$dest/$(dirname "$f")"
        cp -a "$f" "$dest/$f"
      done
      expected=$(find . -type f \( -name '*.png' -o -name '*.jpg' -o -name '*.jpeg' -o -name '*.gif' -o -name '*.svg' -o -name '*.webp' \) | wc -l)
      staged=$(find "$dest" -type f \( -name '*.png' -o -name '*.jpg' -o -name '*.jpeg' -o -name '*.gif' -o -name '*.svg' -o -name '*.webp' \) | wc -l)
      if [ "$staged" -ne "$expected" ] || [ "$expected" -eq 0 ]; then
        echo "Staged $staged of $expected docs images into $dest" >&2
        exit 1
      fi
    EOT
  }
}

resource "docker_image" "sdv-container-images" {
  for_each = var.images

  depends_on = [
    local_file.horizon_cli_docker_src,
    local_file.horizonauth_docker_src,
    local_file.horizon_portal_doc,
    local_file.horizon_portal_release_notes,
    terraform_data.horizon_portal_doc_images,
  ]

  name = "${var.gcp_region}-docker.pkg.dev/${var.gcp_project_id}/${var.gcp_registry_id}/${each.key}:${each.value.version}"
  build {
    no_cache    = var.container_image_no_cache
    pull_parent = var.container_image_pull_parent

    context    = local.docker_context[each.key]
    tag        = ["${var.gcp_region}-docker.pkg.dev/${var.gcp_project_id}/${var.gcp_registry_id}/${each.key}:${each.value.version}"]
    build_args = each.value.build_args

    # Default "Dockerfile" in context; override with absolute path when context is external.
    dockerfile = coalesce(try(each.value.dockerfile_path, null), "Dockerfile")
    platform   = try(each.value.platform, null)
  }

  triggers = {
    dir_sha1 = sha1(join("", concat(
      [for f in local.docker_context_files[each.key] : filesha1("${local.docker_context[each.key]}/${f}")],
      contains(local.horizonauth_image_keys, each.key) ? [for f in local.horizonauth_files : filesha1("${local.horizonauth_root}/${f}")] : [],
    )))

    build_args_sha = sha1(jsonencode(each.value.build_args))

    dockerfile_sha = try(each.value.dockerfile_path, null) != null ? filesha1(each.value.dockerfile_path) : ""

    platform_sha = try(each.value.platform, null) != null ? each.value.platform : ""

    horizon_cli_sha = each.key == local.portal_image_key ? sha1(join("", [
      for f in sort(tolist(local.horizon_cli_files)) :
      filesha1("${local.horizon_cli_root}/${f}")
    ])) : ""

    horizon_docs_sha = each.key == local.portal_image_key ? local.horizon_docs_sha : ""
  }
}

# Push container images to Google Artifact Registry
resource "docker_registry_image" "sdv-container-images" {
  for_each = docker_image.sdv-container-images

  name          = each.value.name
  keep_remotely = true

  # Push container image to Google Artifact Registry when changes are detected.
  triggers = {
    image_id = each.value.id
  }
}
