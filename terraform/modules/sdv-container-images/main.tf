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
  # Each image's own folder (default: folder under images/). Its files decide when the image is rebuilt.
  image_dir = {
    for name, img in var.images : name => coalesce(try(img.context_path, null), "${path.module}/images/${img.directory}/${name}")
  }

  horizon_cli_root = abspath("${path.module}/../../../tools/horizon")
  # *_test.go is included so the cli image stage can run `go test`.
  horizon_cli_files = toset([
    for f in fileset(local.horizon_cli_root, "**") : f
    if endswith(f, ".go") || endswith(f, ".mod") || endswith(f, ".sum") || endswith(f, ".json")
  ])
  portal_image_key = "horizon-dev-portal"

  # Shared Go auth library. Each image below replaces it in go.mod with a relative path to
  # images/shared/horizonauth, so it is built with images/ as the Docker context, which holds both the
  # library and the image's own folder. Its Dockerfile therefore copies paths relative to images/.
  images_root      = "${path.module}/images"
  horizonauth_root = abspath("${path.module}/images/shared/horizonauth")
  horizonauth_files = sort([
    for f in fileset(local.horizonauth_root, "**") : f
    if !endswith(f, "_test.go") && (endswith(f, ".go") || endswith(f, ".mod") || endswith(f, ".sum"))
  ])
  horizonauth_image_keys = toset(["horizon-api-app", "module-manager-app", local.portal_image_key])

  docker_context = {
    for name, img in var.images : name => contains(local.horizonauth_image_keys, name) ? local.images_root : local.image_dir[name]
  }
  # An image built from images/ uses the Dockerfile in its own folder, given relative to images/.
  dockerfile = {
    for name, img in var.images : name => coalesce(
      try(img.dockerfile_path, null),
      contains(local.horizonauth_image_keys, name) ? "${trimprefix(abspath(local.image_dir[name]), "${abspath(local.images_root)}/")}/Dockerfile" : "Dockerfile",
    )
  }

  # The portal's cli/ is written during apply by local_file.horizon_cli_docker_src, so it must never be listed:
  # Terraform fails when fileset() returns a different result at apply than at plan.
  # Add any new top-level portal source directory here, or changes to it will not trigger a rebuild.
  portal_context_patterns = ["*", "proxy/**", "public/**", "src/**"]

  # When context_path is set, skip hashing paths that match local npm/build artifacts (like .dockerignore).
  image_files = {
    for name, img in var.images : name => sort([
      for f in setunion([
        for p in(name == local.portal_image_key ? local.portal_context_patterns : ["**"]) : fileset(local.image_dir[name], p)
      ]...) : f
      if try(img.context_path, null) == null ? true : !(
        startswith(f, "node_modules/") || startswith(f, "dist/") || startswith(f, ".git/") || startswith(f, "cli/")
      )
    ])
  }
}

# Copy Horizon CLI sources into the portal Docker context (legacy builder cannot use additional_contexts).
resource "local_file" "horizon_cli_docker_src" {
  for_each = contains(keys(var.images), local.portal_image_key) ? {
    for f in local.horizon_cli_files : f => f
  } : {}

  content  = file("${local.horizon_cli_root}/${each.value}")
  filename = "${local.image_dir[local.portal_image_key]}/cli/${each.value}"
}

resource "docker_image" "sdv-container-images" {
  for_each = var.images

  depends_on = [local_file.horizon_cli_docker_src]

  name = "${var.gcp_region}-docker.pkg.dev/${var.gcp_project_id}/${var.gcp_registry_id}/${each.key}:${each.value.version}"
  build {
    no_cache    = var.container_image_no_cache
    pull_parent = var.container_image_pull_parent

    context    = local.docker_context[each.key]
    tag        = ["${var.gcp_region}-docker.pkg.dev/${var.gcp_project_id}/${var.gcp_registry_id}/${each.key}:${each.value.version}"]
    build_args = each.value.build_args

    dockerfile = local.dockerfile[each.key]
    platform   = try(each.value.platform, null)
  }

  triggers = {
    dir_sha1 = sha1(join("", concat(
      [for f in local.image_files[each.key] : filesha1("${local.image_dir[each.key]}/${f}")],
      contains(local.horizonauth_image_keys, each.key) ? [for f in local.horizonauth_files : filesha1("${local.horizonauth_root}/${f}")] : [],
      contains(local.horizonauth_image_keys, each.key) ? [filesha1("${local.images_root}/.dockerignore")] : [],
    )))

    build_args_sha = sha1(jsonencode(each.value.build_args))

    dockerfile_sha = try(each.value.dockerfile_path, null) != null ? filesha1(each.value.dockerfile_path) : ""

    platform_sha = try(each.value.platform, null) != null ? each.value.platform : ""

    horizon_cli_sha = each.key == local.portal_image_key ? sha1(join("", [
      for f in sort(tolist(local.horizon_cli_files)) :
      filesha1("${local.horizon_cli_root}/${f}")
    ])) : ""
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
