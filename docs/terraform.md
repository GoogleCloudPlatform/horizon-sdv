<!-- Copyright (c) 2026 Accenture, All Rights Reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

        http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License. -->


# Terraform

## Table of contents
- [Introduction](#introduction)
- [Overview](#overview)
- [Modules Overview](#modules-overview)
- [Modules Description](#modules-description)
- [Module - env](#module---env)
- [Module - base](#module---base)
- [Module - sdv-apis](#module---sdv-apis)
- [Module - sdv-artifact-registry](#module---sdv-artifact-registry)
- [Module - sdv-certificate-manager](#module---sdv-certificate-manager)
- [Module - sdv-gcs](#module---sdv-gcs)
- [Module - sdv-gke-cluster](#module---sdv-gke-cluster)
- [Module - sdv-iam](#module---sdv-iam)
- [Module - sdv-network](#module---sdv-network)
- [Module - sdv-sa-key-secret](#module---sdv-sa-key-secret)
- [Module - sdv-secrets](#module---sdv-secrets)
- [Module - sdv-ssl-policy](#module---sdv-ssl-policy)
- [Module - sdv-wi](#module---sdv-wi)
- [Execute terraform scripts](#execute-terraform-scripts)




 ## Introduction <a name="Introduction"></a>

Terraform is an open-source tool developed by HashiCorp that allows you to define and provision infrastructure using a high-level configuration language. 
It allows managing infrastructure as code, which means it's possible to write, put it under version control, and share the infrastructure configuration.
In Horizon platfrom terraform is used to create the infrastucture in GCP (Google Cloud Platform).

## Overview 

Teraform scripts in Horizon SDV project define and create GCP infrastructure and configure services using terraform code.
Terraform use declarative language to describe the desired state of infrastructure, and takes care of provisioning and managing the resources to match that state.
GCP is used as a cloud platform for creating and configuring infrastructure, hosts, and other services that are needed by Horizon SDV platform. Google Cloud is also used in the Horizon SDV project for managing secrets and running scripts that interact with the Standard GKE cluster through Fleet. 
Main list of resources created by terraform scripts in the GCP Cloud is mentioned below:

- GKE Cluster (Google Kubernetes Engine Cluster) with 4 node pools:
  - sdv-node-pool - used for Horizon SDV services
  - sdv-build-node-pool - used for Android workloads
  - sdv-openbsw-build-node-pool - used for OpenBSW workloads
  - sdv-utility-node-pool - used for Gemini/Vertex utility workloads
- Main Horizon SDV Service Account, required secrets and other Service Accounts for GKE (Google Kubernetes Engine)
- Artifact Registry to store docker images for services, for example the Horizon Developer Portal (`horizon-dev-portal`), Post Jobs, Cron Jobs and AAOS Builder
- Certificate Manager, Certificate Manager Map and DNS authorization resources - for managing the TLS certificate
- GCS (Google Cloud Storage) - storage bucket that stores Android build output results, infastructure state and deployment helper script
- IAM (Identity and Access Management) area that helps managing IAM roles for users and Service Accounts
- VPC (Virtual Private Cloud) - that configures the Horizon SDV plaform networking
- Secret Manager - stores all Horizon SDV platform required secrets, most of them are then bridged to the inside if GKE Kubernetes Cluster

Terraform implementation in the Horizon SDV poject repository is organized into following subdirectories:

- modules - implementation of the terraform modules
- env - stores all environmetn specific configuration options (most of them are needed to be provided up front with `terraform.tfvars`)


## Modules Overview

Main entry point for terraform execution is `env/main.tf` file. This file contains all input configuration parameters that are needed to be provided before execution. Input configuration parameters are defined in `terraform/env/variables.tf` and can be set by copying `terraform/env/terraform.tfvars.sample` to `terraform/env/terraform.tfvars` and filling in the required values.

- scm_type (SCM type: 'github' or 'git')
- scm_auth_method (Authentication method: 'app', 'userpass', or 'none')
- scm_repo_url (Full repository URL)
- scm_repo_branch (Repository branch)
- scm_username (SCM username, default: 'git')
- scm_password (SCM password or token)
- sdv_github_app_id (GitHub App ID, for app authentication)
- sdv_github_app_install_id (GitHub App Installation ID, for app authentication)
- sdv_github_app_private_key (GitHub App Private Key, for app authentication)
- sdv_keycloak_admin_password (Keycloak initial admin account password)
- sdv_keycloak_horizon_admin_password (Keycloak initial horizon realm admin account password)
- sdv_keycloak_create_default_users (optional; create one default user per Horizon role, default: false)
- sdv_keycloak_default_admin_username, sdv_keycloak_default_developer_username, sdv_keycloak_default_viewer_username (optional; usernames of the default users)
- sdv_keycloak_default_admin_password, sdv_keycloak_default_developer_password, sdv_keycloak_default_viewer_password (temporary passwords of the default users, required when sdv_keycloak_create_default_users is true)
- sdv_enable_role_checks (optional; enforce the Horizon roles, default: true. Setting false is deprecated and removed in the next major release)
- sdv_env_name (Environment and SubDomain name)
- sdv_root_domain (Top level Domain Name)
- sdv_gcp_project_id (GCP Project ID)
- sdv_gcp_compute_sa_email (Main GCE Computer Service Account)
- sdv_gcp_region (GCP Cloud Region)
- sdv_gcp_zone (GCP Cloud Zone)
- sdv_build_node_locations (optional; zones of the Android and ABFS build node pools. Empty = they stay in sdv_gcp_zone. With several zones the node limit counts for the whole pool; all other node pools stay in sdv_gcp_zone)
- sdv_gcp_backend_bucket (GCP Backend Bucket to store tfstate)
- enable_arm64_dedicated_subnet (Create dedicated ARM64 VPC subnet/NAT in arm64_region; false = ARM64 uses primary sdv-subnet, jobs still supported)
- arm64_region, arm64_zone, arm64_subnetwork (ARM64 Cuttlefish placement; independent of sdv_gcp_region/sdv_gcp_zone)
- manual_secrets (Set Application Admin secret manually)



Each module directory should contain files eg:
- `main.tf` - main terraform implementation file
- `variables.tf` - variables definition
- `output.tf` - (optional) - output variable definition 

env/main.tf file include all modules by its dependencies:

1. `base` - Define all list of needed modules. Each module defines source path, dependency and needed data eg. resource name, project_id, network data etc. 
2. `sdv-apis` - Defines list of google APIs to include. APIs is needed to most implementation modules.
3. `sdv-artifact-registry` - Defines restistry and roles for Artifacts Registry resource. Registry is an universal package manager for build artifacts and dependencies.
4. `sdv-certificate-manager` - Define certificate manager maps and DNS authorization for specific domain.
5. `sdv-container-images` - Build and push container images to Artifact Registry.
6. `sdv-dns-zone` - Create and manage Cloud DNS Zone for the environment. Manages DNS records within it.
7. `sdv-gcs` - Creates Google Cloud Storage buckets. `base` no longer calls it: the project buckets `{project_id}-aaos` and `{project_id}-openbsw` are Config Connector `StorageBucket` resources of the `storage-gcs` module (`gitops/modules/storage-gcs-module/templates/kcc-buckets.yaml`), and `removed { lifecycle { destroy = false } }` blocks in `terraform/modules/base/main.tf` drop the former `module.sdv_gcs` / `module.sdv_gcs_openbsw` from state without deleting the buckets.
8. `sdv-gke-apps` - Module which deployes essential apps once the Standard GKE cluster has been provisioned.
9. `sdv-gke-cluster` - Defines Google Kubernetes Engine Cluster for project with proper configuration and properties.
10. `sdv-iam` - Configures IAM roles for users and Service Accounts.
11. `sdv-network` - Configures networking including, subnets, IP address ranges and filrewall.
12. `sdv-parameters` - Manages configuration data in Google Parameter Manager. Store non-sensitive environment data.
13. `sdv-sa-key-secret` - Creates a JSON Key from the defined SA and saves it as a GCP Secret. Gives access to the defined GKE Service Account to the created secret.
14. `sdv-secrets` - Creates required secrets and gives the access to the defined Kubernetes Service Accounts.
15. `sdv-ssh-keypair` - Module to Generate SSH keys and saves them to local files.
16. `sdv-ssl-policy` - Creates a SSL Policy. SSL policies specify the set of SSL features that GCP load balancers use when negotiating SSL with clients. 
17. `sdv-wi` - module creates GCP Service Accounts which are going to be used in various parts of the Horizon SDV project ensuring a trust relationship between them. It helps using these account without setting any additional authentication methods like passwords. Also assigns required roles to these Service Accounts.

## Modules Description

Implementation consist of several modules responsible for particular feature or GCP service. List of modules:

- base
- sdv-apis
- sdv-artifact-registry   
- sdv-certificate-manager
- sdv-container-images
- sdv-dns-zone
- sdv-gcs
- sdv-gke-apps
- sdv-gke-cluster
- sdv-iam
- sdv-network
- sdv-parameters
- sdv-sa-key-secret
- sdv-secrets
- sdv-ssh-keypair
- sdv-ssl-policy
- sdv-wi


## Module - env
Contains main configuration file , which contains GCP project details such as  project ID, region, zone, network etc. Set up service accounts and required secrets.
- The configuration uses a module 'base' sourced from ../modules/base and sets up various parameters such as project ID, region, zone, network, and subnetwork.
- Defines a list of GCP APIs to be enabled, including Compute, DNS, Monitoring, Secret Manager, IAM, and more.
- It sets up service accounts for many purposes, such as Jenkins, ArgoCD, Keycloak, and Gerrit, with specific roles and permissions.
- Defines a cluster named sdv-cluster with four node pools: sdv-node-pool, sdv-build-node-pool, sdv-openbsw-build-node-pool, and sdv-utility-node-pool. Additional configurations are also provided for Fleet-based cluster access.
- Configuration includes a map of secrets with their IDs, values, and access rules for different GKE (Google Kubernetes Engine) namespaces and service accounts. Secrets include GitHub App ID, installation ID, private key, initial passwords for ArgoCD, Jenkins, Keycloak, etc.
 
## Module - base
Main configuration file for the "base" module. Configure and set data to for other modules to provision various resources.
Module `base` is responsible to set and config following parts:

- Modules - The configuration uses multiple modules eg ../sdv-apis, ../sdv-secrets, ../sdv-wi, ../sdv-gcs, ../sdv-network, etc. Each module is responsible for specific tasks such as managing APIs, secrets, parameters service accounts, network configurations, DNS Zone management, GKE cluster setup, artifact registry, Container images, certificate management, SSL policy, and IAM roles. Additional buckets (`{project_id}-sample-workloads-data` via `sample-data` after `storage-gcs`; `{project_id}-argo-workflows` via `gitops/templates/argo-workflows-bucket.yaml` in the root `horizon-sdv` app) are provisioned via Argo CD, and so are `{project_id}-aaos` and `{project_id}-openbsw` (Config Connector `StorageBucket` resources of the `storage-gcs` module; on a fresh installation they exist only once `storage-gcs` is enabled).
- Service Accounts and IAM Roles - Sets up IAM roles for the service account ${var.sdv_gcp_compute_sa_email} including roles/storage.objectUser, roles/compute.instanceAdmin.v1, roles/compute.networkAdmin, roles/iap.tunnelResourceAccessor, and roles/iam.serviceAccountUser.
- GKE Cluster Configuration - It defines a GKE cluster with four node pools: main, Android build, OpenBSW build, and utility. The node pools set specific configurations for machine types, node counts, and locations.
- Secrets Management - The configuration includes a module for managing secrets with a map of secrets and their access rules for different GKE namespaces and service accounts.
- Network configuration - Sets up a network and subnetwork with a router for network egress. A custom VPN firewall rule is defined to allow TCP port 22 for the service account ${var.sdv_gcp_compute_sa_email}.
- Artifact Registry and Certificate Management - The configuration includes modules for setting up an artifact registry and managing SSL certificates with specific parameters like sdv_artifact_registry_repository_id, location, sdv_ssl_certificate_name or domain_name.

## Module - sdv-apis
This module enables the specified Google Cloud APIs from a provided list. List of APIs to set is defined in module `env`. This allows management of a each API service for the project.

## Module - sdv-artifact-registry
Creates Google Artifact Registry repository for docker repository for Horizon SDV. Assign memebers for role registry_writer or registry_reader with required IAM resources.

## Module - sdv-certificate-manager
- Certificate Manager Certificate - The configuration creates a google_certificate_manager_certificate resource named horizon_sdv_cert. It specifies the project ID, certificate name, and scope as "DEFAULT". The certificate is managed with domains and DNS authorizations provided by the google_certificate_manager_dns_authorization resource.
- DNS Authorization - A google_certificate_manager_dns_authorization resource is created only when `certificate_authorization_type = "dns"`. One authorization is created per entry in `var.domains`, named `horizon-sdv-dns-auth` for the main environment and `horizon-sdv-dns-auth-<env>` for sub-environments.
- Certificate Map - The configuration creates a google_certificate_manager_certificate_map resource named horizon_sdv_map. It includes the project ID, map name, and a description "Certificate Manager Map for Horizon SDV".
- Certificate Map Entry- A google_certificate_manager_certificate_map_entry is created per domain. Entries match by hostname. One entry is created for the apex, plus `*.<domain>` when DNS authorization is used, or `mcp.<domain>` when load-balancer authorization is used.

## Module - sdv-container-images
Builds and pushes the required container images to Google Artifact Registry. Detects changes in container build files within `images/`, rebuilds and pushes images to Google Artifact Registry.

`sdv_container_image_no_cache` defaults to `false`: Docker reuses unchanged layers. Set the environment variable `TF_VAR_sdv_container_image_no_cache=true` before the script to rerun every Dockerfile instruction for that apply, including `apk` and `apt` upgrades. Set it back to `false` before the next run to reuse the cache again.

`sdv_container_image_pull_parent` defaults to `false`: Docker uses the parent image already on the build host, so a normal rebuild does not pull it again. A parent that is not present locally is still pulled once. Set the environment variable `TF_VAR_sdv_container_image_pull_parent=true` before the script for one apply when a floating base tag has moved and the copy on the build host would be older download of that tag. Set it back to `false` before the next run to keep the local parent.

## Module - sdv-dns-zone
Creates and configures Google Cloud DNS Zone. Manages DNS records within the Cloud DNS Zone. Creates Google certificate manager certificate CNAME record required for DNS Authz.

## Module - sdv-gcs
Creates Google Cloud Storage (GCS) buckets. Uniform bucket-level access is enabled (ACLs disabled; bucket-level IAM only). The base module no longer uses it for `{project_id}-aaos` and `{project_id}-openbsw`: they moved to the `storage-gcs` module (Config Connector `StorageBucket`, `deletion-policy: abandon`, public access prevention enforced), and the former module instances are `removed` from state with `destroy = false`. Optional lifecycle rules (for example object age-based delete) are supported via `lifecycle_delete_age_days`.

## Module - sdv-gke-apps
Deploys and configures required Kubernetes resources post Standard GKE Cluster creation.
- Deploy External Secrets and Argo CD via Helm.
- Create required Service accounts, Secrets and Secret Stores.
- Apply cluster-scoped Config Connector via GitOps: the operator is `gitops/apps/configconnector-operator` (child Argo Application from `gitops/templates/configconnector-operator.yaml`), and the `ConfigConnector` CR is in the root app (`gitops/templates/config-connector-init.yaml`); Workload Identity uses `gke-config-connector-sa` (env `sa11`). The operator is Git-pinned, not the GKE add-on. Discovery RBAC and the webhook monitor are in the same root template. The Argo Workflows `StorageBucket` CR in the root app still uses `SkipDryRunOnMissingResource=true` until `storage.cnrm` CRDs exist.
- Create Argo CD App Project and Argo CD Application.

## Module - sdv-gke-cluster
Creates and manages a Google Kubernetes Engine (GKE) cluster along with its node pools.
This terraform configuration sets up a GKE cluster with specific configurations for network, security, maintenance, and add-ons (Config Connector GKE add-on is **disabled**; KCC is GitOps-pinned), along with four node pools (main, Android build, OpenBSW build, utility) with their respective configurations.

Resource "google_container_cluster" "sdv_cluster" defines a GKE cluster with various configurations:
- Project and Location: Specifies the project ID, cluster name, location, network, and subnetwork.
- Node Pool Management: Removes the default node pool and prepares to create 4 Horizon SDV node pools.
- Workload Identity: Enables Workload Identity for the cluster.
- Network Configuration: Disables public CIDR access and configures IP allocation policies.
- Private Cluster: Enables private nodes and private endpoint with a specified master IPv4 CIDR block.
- Secret Manager: Enables Secret Manager integration.
- Maintenance Policy: Defines a recurring maintenance window (only days: Sat and Sun).
- Gateway API: Enables the Gateway API with the standard channel.
- Add-ons: Enables Load Balancing and the Filestore CSI driver. The Config Connector GKE add-on is disabled (`config_connector_config.enabled = false`); do not re-enable it after the Git-pinned operator is in place (CRD downgrade is unsupported).
- Autoscaling is disabled.

Resource "google_container_node_pool" "sdv_main_node_pool", "google_container_node_pool" "sdv_build_node_pool", "google_container_node_pool" "sdv_openbsw_build_node_pool" and "google_container_node_pool" "sdv_utility_node_pool" define a main node pool, Android build, OpenBSW build, and utility node pools for the GKE cluster with the configurations:
- Node Pool Details: configures the name, location, cluster, node count, and node locations.
- Node Configuration: specifies the machine type, service account, OAuth scopes, and workload metadata.
- Autoscaling: Configures autoscaling with minimum and maximum node counts (for `sdv_main_node_pool`, `sdv_build_node_pool`, `sdv_openbsw_build_node_pool` and `sdv_utility_node_pool`).

## Module - sdv-iam
Module updates IAM policy to grant a role to a member or Service Account.

## Module - sdv-network
Module creates and manages a Virtual Private Cloud (VPC) network in GCP. Sets project ID, network name, and routing mode for the VPC.
Defines a subnet within the VPC with the following configurations:
- Private IP Google Access: Enables private IP Google access.

Module defines secondary IP ranges (secondary_ranges) for the subnet, which are used to differentiate GKE internal resources within the Cluster such as pod ranges and services ranges.
Module configure also route within the VPC with the following configurations:
- Route Name and Description: Specifies the route name and description.
- Destination Range: Sets the destination range for the route (any IP address)
- Sets the next hop to the internet gateway (IGW).
- Enables private IP Google access.

## Module - sdv-parameters
Manages configuration data in Google Parameter Manager. It acts as a store for non-sensitive environment variables like environment name, domain name, GCP Project ID, GCP Region, etc. 

## Module - sdv-sa-key-secret
Creates JSON service account key and enable access for GKE cluster.
Defines replication policy of secret attached to the Secret.

## Module - sdv-secrets
Module manages secrets in Google Cloud Secret Manager by creating secrets, their versions, and setting IAM bindings for access control. The secrets are replicated to the configured location. `google_secret_manager_secret_version.sdv_gsmsv_use_git_value` creates versions for secrets with `apply_value = true` and applies changes to `secret_data`. `google_secret_manager_secret_version.sdv_gsmsv_dont_use_git_value` creates versions for the other secrets with `apply_value = false` and also applies changes to `secret_data`, so password and SSH key rotation still publishes a new version. `google_secret_manager_secret_version.sdv_gsmsv_keycloak_idp_placeholder` creates `keycloak-idp-client-secret` and ignores changes to `secret_data`, so a later apply does not replace an operator-added client secret. `google_secret_manager_secret_iam_binding.sdv_secret_accessor` grants `roles/secretmanager.secretAccessor` to the configured members.

## Module - sdv-ssh-keypair
Module to Generate SSH keys required for Gerrit and Cuttlefish VMs. Converts the generated keys into required format and saves them to local files with required file system permissions.

## Module - sdv-ssl-policy
Module creates SSL policy to be used by the cluster. Profile and name is set.

## Module - sdv-wi
Module Workload Identity is used to manage Google Cloud Service Accounts and their roles. Key components:
- google_service_account.sdv_wi_sa: Creates service accounts for each entry in var.wi_service_accounts.
- flattened_roles_with_sa and flattened_gke_sas: Flattens the roles associated with each service account into a list.
- roles_with_sa_map and gke_sas_with_sa_map: Maps each role-service account combination to a unique key.
- google_project_iam_member.sdv_wi_sa_iam_2: Assigns **project** roles (Secret Manager, storage, etc.) to each GSA email based on roles_with_sa_map.
- google_service_account_iam_member.sdv_wi_sa_workload_identity_user: Grants **roles/iam.workloadIdentityUser** on each **Google service account** to the corresponding GKE principal `serviceAccount:PROJECT_ID.svc.id.goog[namespace/ksa]` from gke_sas_with_sa_map (required for GKE Workload Identity; not project IAM).

See **[terraform_sdv_wi_workload_identity_bindings.md](guides/terraform_sdv_wi_workload_identity_bindings.md)** for symptoms, rationale, and apply notes.


## Execute terraform scripts
The automated deployment scripts are located in `tools/scripts/deployment/`. These scripts standardize the deployment of the Horizon SDV platform infrastructure to the required GCP Project.

### What the script does
1. Requirements Check
2. Authentication Check
3. Terraform Initialization
4. Execution (Terraform apply or destroy based on supplied flag)

**Path**: `tools/scripts/deployment/`
**Main deployment script**: `deploy.sh`
**Container wrapper**: `container-deploy.sh` (Requires Docker to be installed on the host machine)

### Execution methods
There are two ways to run the deployment. Via Docker and Host Machine.

Both variables default to `false`. To pull each `FROM` image again and skip the layer cache for that run, set both to `true` on the command:

```shell
TF_VAR_sdv_container_image_no_cache=true TF_VAR_sdv_container_image_pull_parent=true ./container-deploy.sh --apply
TF_VAR_sdv_container_image_no_cache=true TF_VAR_sdv_container_image_pull_parent=true ./deploy.sh --apply
```

Set each one back to `false` before the next run if need to re-use docker layer cache and don't pull FROM image again.

#### Docker
This runs the deployment script within a containerized environment. The host needs Git and the Docker CLI with access to a Docker daemon; Terraform and the Google Cloud CLI run inside the container.

**Script Path**: `/tools/scripts/deployment/`
**Dockerfile Path**: `/tools/scripts/deployment/container/`
**Command**: 
```shell
./container-deploy.sh [args]
```

1. Builds the horizon-sdv-deployer Docker container image with pinned tool versions (Terraform 1.14.2, Docker CLI 29.1.3, gcloud 549.0.1).
2. Creates a persistent Docker Volume to store `gcloud` login credentials.
3. Mounts `terraform.tfvars`, `deploy.sh` and `migrate-gerrit-operator-api.sh` from the checkout. Inside the container, `deploy.sh` clones the configured repository and branch.
4. Executes `deploy.sh` within the container.

**First Run**: You will be prompted to authenticate by clicking/copying a link and pasting a code. Credentials are **saved to the volume**.

#### Host Machine
Runs the script directly on host machine. Ensure all the tools with the required versions are installed.

**Prerequisites**:
- Terraform `v1.14.2+`
- Docker `v29.1.3+`
- Google Cloud CLI `v549.0.1+`
- curl
- Authenticated gcloud session (gcloud auth login)

**Script Path**: `/tools/scripts/deployment`
**Command**: 
```shell
./deploy.sh [args]
```

### Arguments usage
Both scripts (Containerized and Host Machine) accept the same arguments, which `deploy.sh` interprets to display help or select the Terraform operation.

#### Deploy (Apply):
- Initializes Terraform and runs `terraform apply -auto-approve`.   

**Containerized**:
```shell
TF_VAR_sdv_container_image_no_cache=true TF_VAR_sdv_container_image_pull_parent=true ./container-deploy.sh --apply
```

**Host Machine**:
```shell
TF_VAR_sdv_container_image_no_cache=true TF_VAR_sdv_container_image_pull_parent=true ./deploy.sh --apply
```

Set both variables to `false` when the run should use the docker layer cache and not pull the parent image.

### Destroy (Teardown):
Initializes Terraform and runs `terraform destroy -auto-approve`.

**Containerized**:
```shell
./container-deploy.sh --destroy
```

**Host Machine**:
```shell
./deploy.sh --destroy
```

For more details about Terraform please reach the official documentation: https://cloud.google.com/docs/terraform/terraform-overview
