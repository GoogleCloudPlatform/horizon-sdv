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

terraform {
  required_version = ">= 1.14.2"

  required_providers {
    google = {
      source = "hashicorp/google"
      # HORIZON_VERSION_TF_GOOGLE
      version = "8.12.0"
    }
    google-beta = {
      source = "hashicorp/google-beta"
      # HORIZON_VERSION_TF_GOOGLE_BETA
      version = "8.12.0"
    }
    helm = {
      source = "hashicorp/helm"
      # HORIZON_VERSION_TF_HELM
      version = "3.3.0"
    }
    kubernetes = {
      source = "hashicorp/kubernetes"
      # HORIZON_VERSION_TF_KUBERNETES
      version = "3.6.0"
    }
    docker = {
      source = "kreuzwerker/docker"
      # HORIZON_VERSION_TF_DOCKER
      version = "4.7.0"
    }
    kubectl = {
      source = "gavinbunney/kubectl"
      # HORIZON_VERSION_TF_KUBECTL
      version = "1.19.0"
    }
    tls = {
      source = "hashicorp/tls"
      # HORIZON_VERSION_TF_TLS
      version = "4.4.2"
    }
    local = {
      source = "hashicorp/local"
      # HORIZON_VERSION_TF_LOCAL
      version = "2.9.1"
    }
    external = {
      source = "hashicorp/external"
      # HORIZON_VERSION_TF_EXTERNAL
      version = "2.4.2"
    }
    random = {
      source = "hashicorp/random"
      # HORIZON_VERSION_TF_RANDOM
      version = "3.9.1"
    }
    null = {
      source = "hashicorp/null"
      # HORIZON_VERSION_TF_NULL
      version = "3.3.2"
    }
  }
}
