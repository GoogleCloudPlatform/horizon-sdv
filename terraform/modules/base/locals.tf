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
  connect_gateway_url = format(
    "https://connectgateway.googleapis.com/v1/projects/%s/locations/%s/gkeMemberships/%s",
    data.google_project.project.number,
    module.sdv_gke_cluster.location,
    module.sdv_gke_cluster.name
  )

  # nginx image tag for GitOps sidecars (token-injector, module-overview) and the
  # gerrit-plugin-mirror runtime stage (build-arg NGINX_VERSION). Source: tools.nginx.tag
  # in the repo-root versions.yaml; do not hardcode it here.
  common_nginx_version = local.versions.tools.nginx.tag

  # Alpine image tag for in-cluster workflow steps. Source: tools.alpine.tag
  # in the repo-root versions.yaml; do not hardcode it here.
  common_alpine_version = local.versions.tools.alpine.tag

  # Horizon platform version(s) from the repo-root versions.yaml. components.horizoncore is also the
  # Developer Portal image tag (build_version / deploy_version of "horizon-dev-portal" below).
  # tools.nginx.tag from the same file feeds common_nginx_version above.
  # tools.go.version is the Go image patch passed as build-arg GO_VERSION.
  # tools.kubectl.version is the kubectl release passed as build-arg KUBECTL_VERSION.
  # tools.nodejs.version is the Node image tag passed as build-arg NODE_VERSION.
  # tools.pip.version is the pip release passed as build-arg PIP_VERSION.
  versions             = yamldecode(file("${path.module}/../../../versions.yaml"))
  horizon_core_version = local.versions.components.horizoncore
  go_version           = local.versions.tools.go.version
  kubectl_version      = local.versions.tools.kubectl.version
  nodejs_version       = local.versions.tools.nodejs.version
  pip_version          = local.versions.tools.pip.version

  images = {
    # build_version: version of container images to be built and pushed to Artifact Registry.
    # deploy_version: version of container images to be used for Argo CD post-jobs.
    # Both values come from the images map in the repo-root versions.yaml.

    "storage-gcs-module-app" = {
      directory      = "storage-gcs-module"
      build_version  = local.versions.images["storage-gcs-module-app"]
      deploy_version = local.versions.images["storage-gcs-module-app"]
    }
    "cloud-workstations-module-app" = {
      directory      = "cloud-workstations-module"
      build_version  = local.versions.images["cloud-workstations-module-app"]
      deploy_version = local.versions.images["cloud-workstations-module-app"]
    }
    "mtk-connect-module-app" = {
      directory      = "mtk-connect-module"
      build_version  = "0.3.9"
      deploy_version = "0.3.9"
    }
    "storage-mirror-module-app" = {
      directory      = "storage-mirror-module"
      build_version  = local.versions.images["storage-mirror-module-app"]
      deploy_version = local.versions.images["storage-mirror-module-app"]
    }
    "storage-mirror-sync" = {
      directory      = "storage-mirror-module"
      build_version  = local.versions.images["storage-mirror-sync"]
      deploy_version = local.versions.images["storage-mirror-sync"]
    }
    "gerrit-mcp-server-app" = {
      directory      = "gerrit-mcp-server"
      build_version  = local.versions.images["gerrit-mcp-server-app"]
      deploy_version = local.versions.images["gerrit-mcp-server-app"]
    }
    "gerrit-post" = {
      directory      = "gerrit"
      build_version  = local.versions.images["gerrit-post"]
      deploy_version = local.versions.images["gerrit-post"]
    }
    # Bazelisk in this image is the linux/amd64 binary. The runtime stage is nginx.
    "gerrit-plugin-mirror" = {
      directory      = "gerrit"
      build_version  = local.versions.images["gerrit-plugin-mirror"]
      deploy_version = local.versions.images["gerrit-plugin-mirror"]
      platform       = "linux/amd64"
    }
    "grafana-post" = {
      directory      = "grafana"
      build_version  = local.versions.images["grafana-post"]
      deploy_version = local.versions.images["grafana-post"]
    }
    "keycloak-post-mcp-gateway-registry" = {
      directory      = "keycloak"
      build_version  = local.versions.images["keycloak-post-mcp-gateway-registry"]
      deploy_version = local.versions.images["keycloak-post-mcp-gateway-registry"]
    }
    "keycloak-post" = {
      directory      = "keycloak"
      build_version  = local.versions.images["keycloak-post"]
      deploy_version = local.versions.images["keycloak-post"]
    }
    "keycloak-post-gerrit" = {
      directory      = "keycloak"
      build_version  = local.versions.images["keycloak-post-gerrit"]
      deploy_version = local.versions.images["keycloak-post-gerrit"]
    }
    "keycloak-post-jenkins" = {
      directory      = "keycloak"
      build_version  = local.versions.images["keycloak-post-jenkins"]
      deploy_version = local.versions.images["keycloak-post-jenkins"]
    }
    "keycloak-post-argocd" = {
      directory      = "keycloak"
      build_version  = local.versions.images["keycloak-post-argocd"]
      deploy_version = local.versions.images["keycloak-post-argocd"]
    }
    "keycloak-post-headlamp" = {
      directory      = "keycloak"
      build_version  = local.versions.images["keycloak-post-headlamp"]
      deploy_version = local.versions.images["keycloak-post-headlamp"]
    }
    "keycloak-post-grafana" = {
      directory      = "keycloak"
      build_version  = local.versions.images["keycloak-post-grafana"]
      deploy_version = local.versions.images["keycloak-post-grafana"]
    }
    "keycloak-post-argo-workflows" = {
      directory      = "keycloak"
      build_version  = local.versions.images["keycloak-post-argo-workflows"]
      deploy_version = local.versions.images["keycloak-post-argo-workflows"]
    }
    "keycloak-post-horizon-api" = {
      directory      = "keycloak"
      build_version  = local.versions.images["keycloak-post-horizon-api"]
      deploy_version = local.versions.images["keycloak-post-horizon-api"]
    }
    # Developer portal (Vite + Go proxy). context_path is set so sdv-container-images trigger hashing skips node_modules/dist (same as former external client tree).
    # Image tag (build_version / deploy_version) follows components.horizoncore from the repo-root versions.yaml; do not edit here.
    "horizon-dev-portal" = {
      directory      = "horizon-dev-portal"
      build_version  = local.horizon_core_version
      deploy_version = local.horizon_core_version
      context_path   = abspath("${path.module}/../sdv-container-images/images/horizon-dev-portal/horizon-dev-portal")
      platform       = "linux/amd64"
    }
    "module-manager-app" = {
      directory      = "module-manager"
      build_version  = local.versions.images["module-manager-app"]
      deploy_version = local.versions.images["module-manager-app"]
    }
    "workflow-namespace-drain-app" = {
      directory      = "workflow-namespace-drain"
      build_version  = local.versions.images["workflow-namespace-drain-app"]
      deploy_version = local.versions.images["workflow-namespace-drain-app"]
    }
    "horizon-api-app" = {
      directory      = "horizon-api"
      build_version  = local.versions.images["horizon-api-app"]
      deploy_version = local.versions.images["horizon-api-app"]
    }
    "kcc-webhook-cert-monitor" = {
      directory      = "kcc-webhook-cert-monitor"
      build_version  = local.versions.images["kcc-webhook-cert-monitor"]
      deploy_version = local.versions.images["kcc-webhook-cert-monitor"]
      platform       = "linux/amd64"
    }
  }

  # Merge Main + Sub-Envs into one map (for certificate manager domains)
  cert_domains = merge(
    { main = "${var.env_name}.${var.domain_name}" },
    { for env in var.sdv_sub_environments : env => "${env}.${var.env_name}.${var.domain_name}" }
  )
}