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

# Horizon SDV

## Overview   
Horizon SDV is designed to simplify the deployment and management of Android workloads on Google Kubernetes Engine clusters. By leveraging Infrastructure as Code (IaC) and GitOps, ensuring the cluster consistently matches the desired state, enabling scalable and efficient Android workload operations.

## Table of contents
- Overview [link](#overview)
- Technologies [link](#technologies)
- Project directories and files [link](#project-directories-and-files)
- Configuration Placeholders [link](#configuration-placeholders)
- Section #1 - GCP Foundation Setup [link](#section-1---gcp-foundation-setup)
  - Section #1a - GCP Prerequisites [link](#section-1a---gcp-prerequisites)
  - Section #1b - GCP Project Details [link](#section-1b---gcp-project-details)
  - Section #1c - Create a Bucket in GCP [link](#section-1c---create-a-bucket-in-gcp)
  - Section #1d - Create OAuth2 Client and Secret [link](#section-1d---create-oauth2-client-and-secret)
- Section #2 - Deployment [link](#section-2---deployment)
  - Section #2a - Prerequisites [link](#section-2a---prerequisites)
  - Section #2b - Clone the Repository [link](#section-2b---clone-the-repository)
  - Section #2c - Configure Terraform Variables [link](#section-2c---configure-terraform-variables)
  - Section #2d - Run the Deployment Script [link](#section-2d---run-the-deployment-script)
  - Section #2e - Update the Horizon version [link](#section-2e---update-the-horizon-version)
- Section #3 - Post-Deployment Setup [link](#section-3---post-deployment-setup)
  - Section #3a (Optional) - Domain Setup via GCP [link](#section-3a-optional---domain-setup-via-gcp)
  - Section #3b - Update Nameservers [link](#section-3b---update-nameservers)
    - Update Nameservers for GCP Registered Domains [link](#update-nameservers-for-gcp-registered-domains)
  - Section #3c - Connect to GKE via Connect Gateway [link](#section-3c---connect-to-gke-via-connect-gateway)
  - Section #3d - Setup Keycloak [link](#section-3d---setup-keycloak)
  - Section #3e - Jenkins Access via Keycloak Groups [link](#section-3e---jenkins-access-via-keycloak-groups)
  - Section #3f - Argo CD Access via Keycloak Groups [link](#section-3f---argo-cd-access-via-keycloak-groups)
  - Section #3g - Headlamp Access via Keycloak Groups [link](#section-3g---headlamp-access-via-keycloak-groups)
  - Section #3h - Grafana Access via Keycloak Groups [link](#section-3h---grafana-access-via-keycloak-groups)
  - Section #3i - MCP Gateway Registry Access via Keycloak Groups [link](#section-3i---mcp-gateway-registry-access-via-keycloak-groups)
  - Section #3j - Enable Workloads Modules in Developer Portal [link](#section-3j---enable-workloads-modules-in-developer-portal)
  - Section #3k - Upload the Gerrit plugins [link](#section-3k---upload-the-gerrit-plugins)
  - Section #3l - Developer Portal and Horizon API Access via Keycloak Groups [link](#section-3l---developer-portal-and-horizon-api-access-via-keycloak-groups)
- Section #4 - Run Cluster Apps [link](#section-4---run-cluster-apps)
  - Section #4a - Horizon Landing Page [link](#section-4a---horizon-developer-portal)
  - Section #4b - Argo CD [link](#section-4b---argo-cd)
  - Section #4c - Keycloak [link](#section-4c---keycloak)
  - Section #4d - Gerrit [link](#section-4d---gerrit)
  - Section #4e - Jenkins [link](#section-4e---jenkins)
  - Section #4f - MTK connect [link](#section-4f---mtk-connect)
  - Section #4g - Headlamp [link](#section-4g---headlamp)
  - Section #4h - Grafana [link](#section-4h---grafana)
  - Section #4i - MCP Gateway Registry [link](#section-4i---mcp-gateway-registry)
  - Section #4j - Argo Workflows [link](#section-4j---argo-workflows)
- Section #5 - Optional - GitHub Setup [link](#section-5---optional---github-setup)
  - Section #5a - GitHub Prerequisites [link](#section-5a---github-prerequisites)
  - Section #5b - Create GitHub Organization [link](#section-5b---create-github-organization)
  - Section #5c - Create and Install GitHub Application [link](#section-5c---create-and-install-github-application)
  - Section #5d - Fork the Repository [link](#section-5d---fork-the-repository)
- Section #6 - Troubleshooting [link](#section-6---troubleshooting)
  - Section #6a - Keycloak sign-in failure [link](#section-6a---keycloak-sign-in-failure)
  - Section #6b - Error when reading or editing Certificate [link](#section-6b---error-when-reading-or-editing-certificate)
  - Section #6c - Docker permission denied [link](#section-6c---docker-permission-denied)
  - Section #6d - Docker Container build resource issues [link](#section-6d---docker-container-build-resource-issues)
  - Section #6e - Error creating SslPolicy [link](#section-6e---error-creating-sslpolicy)
  - Section #6f - Homepage not reachable after deployment [link](#section-6f---homepage-not-reachable-after-deployment)
  - Section #6g - Jenkins cannot run pipeline as admin [link](#section-6g---jenkins-cannot-run-pipeline-as-admin)
  - Section #6h - Terraform cannot find versions.yaml [link](#section-6h---terraform-cannot-find-versionsyaml)
  - Section #6i - Horizon version not updated after apply [link](#section-6i---horizon-version-not-updated-after-apply)
  - Section #6j - Gerrit does not start: plugin mirror in Init [link](#section-6j---gerrit-does-not-start-plugin-mirror-in-init)

## Technologies
Technologies being used to provision the infrastructure along with the required applications for the GKE cluster.
* Google Cloud Platform - cloud service provider facilitating infrastructure provisioning.
* Terraform             - IaC tool used to provision the infrastructure and maintain infrastructure consistency.
* Git repository        - source code management where infrastructure configuration, Kubernetes application manifests, and workload scripts are stored. GitHub is one supported option.
* Argo CD               - declarative, GitOps continuous delivery tool for Kubernetes.

## Project directories and files
The project is implemented in the following directories:

+ **gitops**    - Kubernetes application manifests for Argo CD, contains desired state of the cluster.
+ **terraform** - IaC configuration files to provision the infrastructure required for the GKE cluster.
+ **workloads** - Jenkins workflow scripts for the pipeline build jobs.
+ **tools**     - User management and automated deployment scripts.

## Configuration Placeholders
Throughout this document, you will encounter placeholders (e.g., <GCP_PROJECT_ID>) which represent values specific to your environment.
It is required to replace them with actual values as you follow the setup instructions. Below is a list of all the placeholders,

| Placeholder          | Description                                                                           | Example Value                             |
|----------------------|---------------------------------------------------------------------------------------|-------------------------------------------|
| `GCP_PROJECT_NUMBER` | Your GCP Project Number. ([more](#section-1b---gcp-project-details))                 | `9876543210`                              |
| `SUB_DOMAIN`         | The desired subdomain for your cluster apps.                                          | `dev`                                     |
| `HORIZON_DOMAIN`     | Your desired primary domain name.                                                     | `your-domain.com`                         |
| `GCP_PROJECT_ID`     | Your GCP Project ID. ([more](#section-1b---gcp-project-details))                     | `my-cloud-project-abc-123`                |
| `REPOSITORY_URL`     | The URL of your git repository.                                                       | `https://github.com/your-org/horizon-sdv` |
| `BRANCH_NAME`        | The branch of your repository to use for deployment.                                  | `feature-xyz` or `main`                   |
| `scm_repo_url`       | Full git repository URL. Set in [Section #2c - Configure Terraform Variables](#section-2c---configure-terraform-variables). `GIT_REPO_OWNER` and `GIT_REPO_NAME` are not Terraform variables. | `https://github.com/your-org/horizon-sdv` |

## Section #1 - GCP Foundation Setup
This section covers creation and configuration of required Google Cloud Platform (GCP) services.

### Section #1a - GCP Prerequisites
#### Command-line Tools
> [!Note]
> Some of the resources can only be configured via the GUI.

If you do not prefer using the Cloud Shell on GCP Console, install GCP CLI tools like gcloud, gsutil and bq locally. (Install instructions [here](https://cloud.google.com/sdk/docs/install)).

#### Google Cloud Platform
* Configured GCP account/project.
* IAM Roles to be granted to new user accounts added by the owner of the project 
   - Editor
   - Service Account Admin
   - Project IAM Admin
   - Secret Manager Admin
   - Storage Admin
   - Compute Admin
   - Kubernetes Engine Admin
   - Kubernetes Engine Cluster Admin
   - DNS Administrator
   - Artifact Registry Administrator
   - Certificate Manager Admin
   - Parameter Manager Admin

   Refer this document for detailed instructions for adding new user accounts: [Add an account for a new user](https://support.google.com/cloudidentity/answer/33310?sjid=12027755488314741556-NC)

### Section #1b - GCP Project Details
> [!NOTE]
> The details shown below are only for example and may vary on your environment. 

It is required to perform the checks mentioned in this section as this information will be required later in the setup process.     

1. Default Google Compute Engine (GCE) Service Account:
   * On the console, click on IAM & Admin then, click on Service Accounts and confirm a Service Account for the GCE service is present.  
     <img src="images/gcp_gce_sa.png" width="400" />
2. Project ID and Project Number.
   * Click on the Google Cloud logo on the top left of the page which leads to the welcome page.   
      <img src="images/gcp_welcome_page.png" width="400" />
   * Click on Dashboard where you can find the Project ID and Project Number details mentioned in the Project info Card as below.   
      <img src="images/gcp_dashboard.png" width="400" />

<details>
<summary><code>gcloud</code> CLI</summary>
<ol>
<li>
Default Compute Service Account
<pre>
<code>gcloud iam service-accounts list \
   --filter="email ~ [0-9]+-compute@developer.gserviceaccount.com" \
   --format="value(email)"</code>
</pre>
</li>
<li>
GCP Project details
<pre>
<code>gcloud projects describe &lt;GCP_PROJECT_ID&gt;</code>
</pre>
</li>
</ol>
</details>

### Section #1c - Create a Bucket in GCP
In the current GCP project, it is required to create a GCP Bucket to store data related to the infrastructure. Follow the below steps to create a Bucket.
1. On the GCP Console, navigate to Cloud Storage and click on Buckets.
2. Click on CREATE/CREATE BUCKET button.
3. Enter a globally unique name for the bucket. (Example: `my-cloud-project-abc-123-bucket`)
4. Click on CONTINUE with default options for other sections.
5. Click on CREATE.
6. If any pop-up window appears, click on CONFIRM.

<details>
<summary><code>gcloud</code> CLI</summary>
<pre>
<code>gcloud storage buckets create gs://&lt;GCP_BACKEND_BUCKET_NAME&gt;</code>
</details>

### Section #1d - Create OAuth2 Client and Secret

> [!NOTE]
> This section covers setting up Google as the identity provider for Keycloak SSO. It is the documented and tested authentication path.
>
> The platform does not enforce Google as the only option. Keycloak supports many identity providers including Microsoft Entra ID (Azure AD), Okta, GitHub, SAML 2.0, LDAP, and any OIDC-compatible provider. Configuring a different provider is possible but not covered in this guide.
>
> Terraform does not require these credentials during deployment. The GCP Secret Manager entry for the OAuth2 client secret is initialized with a placeholder value by Terraform and must be updated manually after the cluster is running.
>
> If you already have a Google OAuth2 client, you can reuse it by adding the redirect URI: `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/auth/realms/horizon/broker/google/endpoint`
>
> Without completing this section, the platform deploys successfully and admin access via Keycloak username/password still works.

It is required to setup OAuth consent screen before creating the OAuth client and secret. Navigate to APIs & Services and follow the below mentioned steps

#### Setting up OAuth consent screen
Once in APIs & Services, click on OAuth consent screen to start the setup process.

1. Under Overview, click on GET STARTED.
2. Enter "Horizon - SDV" as the App name and select User support email of your choice.
3. Click on NEXT.
4. Under Audience, select External and click on NEXT.
5. Under Contact Information, provide an email address of your choice and click on NEXT.
6. Click on the checkbox under Finish and click on CONTINUE.
7. Click on CREATE.
8. Now, click on Branding. Scroll down and find App domain section.
9. Provide Application home page under App domain, example: `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>`
10. Under Authorized domains, click on ADD DOMAIN and Provide Authorized domain 1 name, example: `<HORIZON_DOMAIN>`
11. Click on SAVE.   
   <img src="images/gcp_oauth_consent_screen.png" width="650" />   

#### Create OAuth client ID
1. Go to APIs & Services, click on Credentials.
2. Click on CREATE CREDENTIALS and select "OAuth client ID" from the list.
3. Select Application type as "Web application".
4. Provide Name as "Horizon".
5. Under Authorized redirect URIs enter the URI which points google endpoint of Keycloak.   
   Example: `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/auth/realms/horizon/broker/google/endpoint`.
6. Clicking on CREATE opens a pop-up window containing client ID and secret which can be copied and saved locally to a file or download the credential detail as a JSON file. Click on OK for the pop-up window to close.  
   > **Note:** Please ensure you save the client secret immediately. For security reasons, the secret will be hidden later and cannot be copied again.   
   <img src="images/gcp_oauth_client_details.png" width="325" />
7. The credential will appear Under OAuth 2.0 Client IDs as below and credential details can be viewed and edited by clicking on the Name of the OAuth 2.0 Client ID.   
   <img src="images/gcp_oauth_client_list.png" width="325" />

<details>
<summary><strong>Managing Client Secret (Rotation & Storage)</strong></summary>

<br>

**If you lose the secret or need to rotate it:**
1. Naviagte to **APIs & Services** and click on **Credentials**.
2. Click on the name of your OAuth 2.0 Client ID (Horizon - SDV) in the Credentials list.
3. Click the **Add secret** button.
4. Copy the new **Client secret** and save it for future use.
5. Click on **Disable** and **Delete** (Bin icon) the old Client secret.
6. Click **Save**.
7. This will immediately revoke the old client secret and generate a new one.

**Store in GCP Secret Manager:**

Terraform creates `keycloak-idp-client-secret` with a base64 placeholder and does not overwrite later versions. Add the real client secret as a new version. The payload must be base64:

```bash
printf '%s' '<CLIENT_SECRET>' | base64 -w0 | gcloud secrets versions add keycloak-idp-client-secret --data-file=- --project=<GCP_PROJECT_ID>
```

If you rotate the OAuth client secret, add another version with the same command. Terraform does not update this value.

</details>

## Section #2 - Deployment
This section covers the steps to deploy the Horizon platform.

### Section #2a - Prerequisites
The below listed tools are required to be installed.
1. [Kubectl](https://kubernetes.io/docs/tasks/tools/) 
2. [Terraform](https://developer.hashicorp.com/terraform/tutorials/aws-get-started/install-cli)
3. Docker ([Linux](https://docs.docker.com/engine/install/) | [Windows](https://docs.docker.com/desktop/setup/install/windows-install/))
4. [Google Cloud CLI](https://docs.cloud.google.com/sdk/docs/install-sdk)
5. The script can be run on [Google Cloud Shell](https://docs.cloud.google.com/shell/docs/launching-cloud-shell), Linux or Windows (with [WSL](https://learn.microsoft.com/en-us/windows/wsl/install)).

Container based (Requires Docker to be installed on the host machine) deployment is also provided with above-listed tools pre-installed. 

### Section #2b - Clone the Repository
Clone the [horizon-sdv](https://github.com/GoogleCloudPlatform/horizon-sdv) OSS repository. If you do not need to customize the platform, you can clone and deploy directly from the upstream repository.

If you wish to customize the platform or host the repository on your own git provider (GitHub, Gerrit, etc.), fork or mirror the repository to a location accessible from wherever you are running Terraform. If you are using GitHub, refer to [Section #5d - Fork the Repository](#section-5d---fork-the-repository) for instructions on creating a fork.

```shell
git clone <REPOSITORY_URL>
```

### Section #2c - Configure Terraform Variables
> [!IMPORTANT]
> The credentials below are for demonstration purposes and may be different for your environment.
> Create a strong password with at least 12 characters in length and containing a combination of,
> - Uppercase letters [A -Z]
> - Lowercase letters [a -z]
> - Numbers [0 - 9]
> - Symbols [!@#$%^&* etc.]
>
> Failing to do so might break the cluster and lead to unstable and insecure cluster behavior.

1. Navigate to `terraform/env` and create a copy of `terraform.tfvars.sample` in the same directory with name `terraform.tfvars`.
2. Edit `terraform.tfvars` and replace `<REQUIRED>` placeholders with actual values.
  - GCP Configuration
    - `sdv_gcp_project_id`: GCP Project ID from [Section #1b - GCP Project Details](#section-1b---gcp-project-details).
    - `sdv_gcp_region`: GCP Region of your choice (default: `europe-west1`).
    - `sdv_gcp_zone`: GCP Zone of your choice (default: `europe-west1-d`).
    - `sdv_build_node_locations` (optional): zones of the Android and ABFS build node pools. When it is left out, the build pools stay in `sdv_gcp_zone`. List several zones that offer the build machine type so that a capacity shortage in one zone does not stop the builds; the node limit then counts for the whole pool, not per zone. All other node pools stay in `sdv_gcp_zone`.
    - `sdv_gcp_compute_sa_email`: GCP Compute Engine service account email from [Section #1b - GCP Project Details](#section-1b---gcp-project-details).
    - `sdv_gcp_backend_bucket`: GCP storage bucket name from [Section #1c - Create a Bucket in GCP](#section-1c---create-a-bucket-in-gcp).
  - Environment Metadata
    - `sdv_env_name`: Environment name of Horizon SDV platform of your choice which will also be used as sub-domain name. Preferably set same value as `<SUB_DOMAIN>`.
    - `sdv_root_domain`: Domain name, same value as `<HORIZON_DOMAIN>`.
  - SCM Configuration (Source Code Management)
    - `scm_type`: Set to `github` for GitHub or `git` for other Git servers (Gerrit, GitLab, etc.).
    - `scm_auth_method`: Select authentication method:
      - `app`: GitHub App authentication (only for GitHub)
      - `userpass`: Username/Password or token (works with any Git server)
      - `none`: Public repository (no authentication required)
    - `scm_repo_url`: Full repository URL (e.g., `https://github.com/owner/repo` or `https://gerrit.example.com/a/project`)
    - `scm_repo_branch`: Branch name to deploy from
    - If using `userpass` authentication:
      - `scm_username`: Username (use `git` for GitHub PAT, actual username for Gerrit/GitLab)
      - `scm_password`: Password or token (GitHub PAT, Gerrit HTTP password, GitLab token, etc.)
    - If using `app` authentication (GitHub only):
      - `sdv_github_app_id`: GitHub App ID from [Section #5c - Create and Install GitHub Application](#section-5c---create-and-install-github-application).
      - `sdv_github_app_install_id`: 
         - Navigate to Organization Settings, GitHub Apps and click on "Configure".
         - Once in the GitHub App configuration page, the `GH_INSTALLATION_ID` is present in the URL of the page as below,
         - `https://github.com/organizations/<GH-ORG-NAME>/settings/installations/<INSTALLATION_ID>`
         - Enter the value of `<INSTALLATION_ID>`
       - `sdv_github_app_private_key`: GitHub App Private key downloaded from [Section #5c - Create and Install GitHub Application](#section-5c---create-and-install-github-application). Paste the content between `-----BEGIN RSA PRIVATE KEY-----` and `-----END RSA PRIVATE KEY-----`.
    - If using `none` authentication (public repos):
      - No credentials needed - simply provide the repository URL and branch
  - Required Admin Secrets
    - `sdv_keycloak_admin_password`: Plain text value following the required password rules mentioned above.
    - `sdv_keycloak_horizon_admin_password`: Plain text value following the required password rules mentioned above.
  - Optional
    - `enable_arm64_dedicated_subnet`: Create dedicated ARM64 subnet/NAT (`true`) or use primary `sdv-subnet` for ARM64 Cuttlefish (`false`; ARM jobs still enabled but using primary subnet).
    - `sdv_enable_network_policies`: Enable or disable network policies for all workloads. Set to `false` to disable the NetworkPolicy resources (useful for debugging connectivity issues); policies that close an access gap stay on, such as the one that limits the Module Manager API to the Developer Portal. Default: `true`.
    - `sdv_keycloak_create_default_users`: Create one default user per Horizon role (admin, developer and viewer) in the `horizon` realm of the main environment and every sub-environment. Default: `false`. See [Default Users](#default-users).
    - `sdv_keycloak_default_admin_username`, `sdv_keycloak_default_developer_username`, `sdv_keycloak_default_viewer_username`: Usernames of the default users. Defaults: `horizon-default-admin`, `horizon-default-developer` and `horizon-default-viewer`.
    - `sdv_keycloak_default_admin_password`, `sdv_keycloak_default_developer_password`, `sdv_keycloak_default_viewer_password`: Temporary passwords of the default users, following the required password rules mentioned above. Required when `sdv_keycloak_create_default_users` is `true`.
    - `sdv_enable_role_checks`: Enforce the viewer, developer and admin roles in Horizon API and Module Manager, for the main environment and every sub-environment. Default: `true`. Setting it to `false`, so that every signed-in user can make every call, is deprecated and will no longer be possible in the next major Horizon release. Read [Section #3l - Developer Portal and Horizon API Access via Keycloak Groups](#section-3l---developer-portal-and-horizon-api-access-via-keycloak-groups) before deploying.
    - `sdv_dns_dnssec_enabled`: Enable DNSSEC for the Cloud DNS zone. Requires domain ownership verification at [Google Search Console](https://search.google.com/search-console). Set to `false` to disable DNSSEC. Default: `true`.
    - `sdv_enable_kms_encryption`: Enable KMS encryption for Kubernetes secrets at rest using customer-managed encryption keys. Set to `false` (default) to skip KMS encryption and allow clean Terraform destroy. Set to `true` to enable application-layer secrets encryption. **Warning:** Once enabled and applied, KMS keyrings cannot be deleted from GCP; the only way to remove them is to delete the entire project.
    - `manual_secrets` : Optional map of secret values that can be set manually instead of being auto-generated by Terraform. Each value must be at least 12 characters and meet the password complexity rules (uppercase, number, symbol). The supported keys are:
      | Key | Secret |
      |-----|--------|
      | `s5` | Argo CD Admin |
      | `s6` | Jenkins Admin |
      | `s9` | Gerrit Admin |
      | `s12` | Grafana Admin |
      | `s14` | PostgreSQL Admin |
      | `s17` | MCP Gateway Registry Admin |

      Example: `manual_secrets = { s6 = "MyJenkins@2026", s9 = "MyGerrit@2026" }`. If a key is omitted, that secret is auto-generated. See the `manual_secrets` block in `terraform/env/terraform.tfvars.sample` for a full commented example.

      > [!Important]
      > Setting the Argo CD Admin password (`s5`) manually is highly recommended. Argo CD manages the entire platform deployment and post-deployment configuration — having a known password ensures you can access and manage it in the event of unexpected deployment or post-deployment setup issues.
    - **Sub-Environments:** To deploy one or more sub-environments on the same cluster, define the `sdv_sub_env_configs` variable in `terraform.tfvars`. See the [Sub-Environment Deployment Guide](guides/sub_environments/sub_environment_deployment_guide.md#configuring-sub-environments) for the variable structure, required passwords, and naming rules.

### Section #2d - Run the Deployment Script
Steps to start the Terraform workflow.

**Containerized deployment:**
1. Navigate to `tools/scripts/deployment`
2. Provisioning can be done by running `./container-deploy.sh [options]` or (Requires **Docker** to be installed on the machine).
>**Options :**
  - `-p, --plan` Preview infrastructure changes without applying them. Example: `./container-deploy.sh -p` or `./container-deploy.sh --plan`
  - `-a, --apply` Provision or update the infrastructure using Terraform. Example: `./container-deploy.sh -a` or `./container-deploy.sh --apply`
  - `-d, --destroy` Deprovision all Terraform-managed infrastructure resources. Example: `./container-deploy.sh -d` or `./container-deploy.sh --destroy`
  - `-h, --help` Display the help message with available commands. Example: `./container-deploy.sh -h` or `./container-deploy.sh --help`

3. The script `./container-deploy.sh` supports [**Google Cloud Shell**](https://docs.cloud.google.com/shell/docs/launching-cloud-shell), Linux or Windows (with [WSL](https://learn.microsoft.com/en-us/windows/wsl/install)).

> [!Note]
> GCE Disks or other GCE resources provisioned by the GKE cluster will not be automatically removed while running
> deployment script with `--destroy` or `-d` flag as they are not managed by Terraform. A manual cleanup is required.
>
> Terraform waits up to 120 minutes for the root Argo CD Application to be deleted. The platform drain gate disables
> enabled modules before the rest of the cascade. If the wait is stuck, check the `module-manager` logs. To give up on
> the drain, run:
> `kubectl -n <prefix>argocd patch configmap platform-drain-gate --type=json -p '[{"op":"remove","path":"/metadata/finalizers"}]'`

**Linux Native deployment:**
> [!Important]
> Use this deployment method ONLY on **Linux** (Ubuntu or Debian based distros), not tested on WSL or other platforms.

1. The below listed tools are required to be installed. kubectl is not required to run `./deploy.sh`. It is required later, in [Section #3c - Connect to GKE via Connect Gateway](#section-3c---connect-to-gke-via-connect-gateway).
   1. [Terraform](https://developer.hashicorp.com/terraform/tutorials/aws-get-started/install-cli)
   2. Docker - [Linux](https://docs.docker.com/engine/install/)
   3. [Google Cloud CLI](https://docs.cloud.google.com/sdk/docs/install-sdk)
   4. curl
2. Navigate to `tools/scripts/deployment`
3. Provisioning can be done by running `./deploy.sh [options]` (Requires all above-mentioned tools to be installed on the machine).
>**Options :**
  - `-p, --plan` Preview infrastructure changes without applying them. Example: `./deploy.sh -p` or `./deploy.sh --plan`
  - `-a, --apply` Provision or update the infrastructure using Terraform. Example: `./deploy.sh -a` or `./deploy.sh --apply`
  - `-d, --destroy` Deprovision all Terraform-managed infrastructure resources. Example: `./deploy.sh -d` or `./deploy.sh --destroy`
  - `-h, --help` Display the help message with available commands. Example: `./deploy.sh -h` or `./deploy.sh --help`

4. The script `./deploy.sh` supports Linux distributions (Ubuntu/Debian based distros).

> [!Note]
> GCE Disks or other GCE resources provisioned by the GKE cluster will not be automatically removed while running
> deployment script with `--destroy` or `-d` flag as they are not managed by Terraform. A manual cleanup is required.
>
> Terraform waits up to 120 minutes for the root Argo CD Application to be deleted. The platform drain gate disables
> enabled modules before the rest of the cascade. If the wait is stuck, check the `module-manager` logs. To give up on
> the drain, run:
> `kubectl -n <prefix>argocd patch configmap platform-drain-gate --type=json -p '[{"op":"remove","path":"/metadata/finalizers"}]'`

### Section #2e - Update the Horizon version

The Horizon version is defined once in the repository-root `versions.yaml` as `components.horizoncore`. Updating it and re-applying Terraform refreshes the Developer Portal image tag, the Horizon CLI binaries served from the portal, and the version shown in the UI.

Example: change `4.3.0` to `5.0.0`.

1. Edit `versions.yaml` and set `components.horizoncore` to the new value (for example `"5.0.0"`).
   The value must be a valid Docker tag (no spaces; letters, digits, `_`, `.`, `-`; no `+`).
2. Commit and push to the branch set in `scm_repo_branch` in `terraform.tfvars` (the deployer clones that remote branch).
3. Re-run the deployment with apply ([Section #2d](#section-2d---run-the-deployment-script)), for example `./container-deploy.sh -a` or `./deploy.sh -a`.
4. Wait for Terraform to build and push `horizon-dev-portal:5.0.0` and for Argo CD to sync the Developer Portal app (new image and ConfigMap).

**Verify on the running instance**

- Artifact Registry contains `…/horizon-dev-portal:5.0.0`.
- After sign-in, the floating tag shows `Horizon 5.0.0` on Developer Portal pages ([Section #4a](#section-4a---horizon-developer-portal)).
- Tools → Horizon CLI: download a binary and run `horizon version` — it should report `5.0.0`.

**Notes**

- Do not change the `horizon-dev-portal` versions in `terraform/modules/base/locals.tf` or `image.tag` in the portal chart values; they follow `versions.yaml`.
- CLI binaries already downloaded to laptops stay on the old version until users download again from the portal.
- Changing only portal code without bumping `components.horizoncore` rebuilds under the same tag and may not roll the pod; bump the version (or restart the portal Deployment) when a rollout is required.

## Section #3 - Post-Deployment Setup

### Section #3a (Optional) - Domain Setup via GCP

>[!NOTE]
> **Optional:** Skip this section if you already own `<HORIZON_DOMAIN>` and manage DNS through your own domain registrar or DNS provider. You still must set `sdv_root_domain` to your domain in [Section #2c - Configure Terraform Variables](#section-2c---configure-terraform-variables), then complete [Section #3b - Update Nameservers](#section-3b---update-nameservers) so `<SUB_DOMAIN>.<HORIZON_DOMAIN>` resolves correctly.

If you do not have a domain registered already, you can register one via GCP Cloud Domains.

1. Go to: Network Services → Cloud Domains → Register Domain
2. Choose a domain name `<HORIZON_DOMAIN>`
3. Select Cloud DNS and enable DNSSEC
4. Click Create

### Section #3b - Update Nameservers
To make your Cloud DNS zone active and reachable on the internet, you must update the Nameservers at your Domain Registrar. You must "point" your domain from the registrar to Google Cloud.

1. Navigate to Network Services, Cloud DNS.
2. Click on the Zone Name you created for`<HORIZON_DOMAIN>` .
3. Look at the list of records. You will see a record with Type NS.
4. Expand that record (if necessary) and copy all 4 values. They will look like:
  - `ns-cloud-a1.googledomains.com.`
  - `ns-cloud-b1.googledomains.com.`
  - `ns-cloud-c1.googledomains.com.`
  - `ns-cloud-d1.googledomains.com.`
5. Update your Domain Registrar with custom nameservers.

The process may differ based on your Domain Registrar.

#### Update Nameservers for GCP Registered Domains

Use this subsection when you completed [Section #3a (Optional) - Domain Setup via GCP](#section-3a-optional---domain-setup-via-gcp) and Terraform created a separate Cloud DNS zone for `<SUB_DOMAIN>.<HORIZON_DOMAIN>`. Terraform names that zone `<SUB_DOMAIN>-horizon-sdv-com` (DNS name: `<SUB_DOMAIN>.<HORIZON_DOMAIN>`).

Grab Terraform's name servers:

1. Go to Network Services → Cloud DNS in your console.
2. Click on the Terraform-managed zone: `<SUB_DOMAIN>-horizon-sdv-com`.
3. Look for the record with type `NS`.
4. Under the **Data** column, copy all 4 lines (they look like `ns-cloud-xx.googledomains.com.`).

Link them in your root zone:

1. Go back to your Cloud DNS zones list and click the root zone for `<HORIZON_DOMAIN>` (GCP typically names this zone with dots replaced by hyphens, for example `your-domain-com` for `your-domain.com`).
2. Click **+ Add Standard** (or **Add Record Set**) at the top.
3. **DNS Name:** type `<SUB_DOMAIN>` (so the full name below reads `<SUB_DOMAIN>.<HORIZON_DOMAIN>`).
4. **Resource Record Type:** select `NS`.
5. **Data:** paste the 4 name server lines you copied earlier.
6. Click **Create**.

#### DNSSEC implementation details (if enabled)

If you set `sdv_dns_dnssec_enabled = true` in `terraform.tfvars`, Terraform creates a Cloud DNS zone with DNSSEC. The following applies only when DNSSEC is enabled; you can set `sdv_dns_dnssec_enabled = false` to skip these steps.

##### Zone creation and authorization

When DNSSEC is enabled, Terraform creates a zone during deployment. You must verify that the account is authorized to create that zone. This can be done in [Google Search Console](https://search.google.com/search-console).

1. In the Domain box on the left, type `<HORIZON_DOMAIN>` and click **Continue**.
2. If it says "Ownership auto-verified": you are done. You can close the tab.
3. If it gives you a TXT record to copy:
   1. Copy the TXT record.
   2. Go back to your root Cloud DNS zone for `<HORIZON_DOMAIN>`.
   3. Click **+ Add Standard**. Leave the DNS name blank (so it applies to the root domain), select **TXT** as the type, paste the code, and save it.
   4. Go back to Search Console and click **Verify**.

##### DS record (optional)

After the zone is created by Terraform, you can retrieve a **DS** record and add it to the root zone for `<HORIZON_DOMAIN>` to make the subdomain fully DNSSEC compliant. The setup works even without this step.

1. Get the key from Terraform:
   1. Go to Network Services → Cloud DNS.
   2. Click on the Terraform-managed zone: `<SUB_DOMAIN>-horizon-sdv-com`.
   3. In the top-right corner, click **Registrar Setup**.
   4. Under **DS Records**, copy the data.
2. Paste the key into your root zone:
   1. Go back to your Cloud DNS zones list and click the root zone for `<HORIZON_DOMAIN>`.
   2. Click **+ Add Standard** (Add record).
   3. **DNS Name:** type `<SUB_DOMAIN>`.
   4. **Resource Record Type:** select `DS`.
   5. **Data:** paste the DS record data you copied.
   6. Click **Create**.

- **Verification:** DNSSEC can be verified on the [DNSSEC Debugger](https://dnssec-debugger.verisignlabs.com/) site.

- **Disabling DNSSEC:** DNSSEC can be disabled in `terraform.tfvars`; in that case the steps above are not needed.

### Section #3c - Connect to GKE via Connect Gateway
Follow the steps mentioned in this section to connect to the GKE cluster using the Connect Gateway.   

1. Install the pre-requisite tools `gcloud` (with `gke-gcloud-auth-plugin` component) and `kubectl` CLI tools.
2. Authenticate to Google Cloud using below command,
    ```
    gcloud auth login
    ```
3. Use the Fleet membership name to generate the credentials. Replace `<MEMBERSHIP_NAME>` with your GKE cluster name.
    ```
    gcloud container fleet memberships get-credentials <MEMBERSHIP_NAME> --project=<GCP_PROJECT_ID>
    ```
4. Verify the connection using below command,
    ```
    kubectl get nodes
    ```

### Section #3d - Setup Keycloak
Follow the steps mentioned in this section once the cluster is provisioned and is running successfully to configure Keycloak.

#### Login as Horizon admin
1. Keycloak UI can be accessed here from the Landing page under 'Admin Applications': `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>`   
   <img src="images/keycloak_launch.png" width="325" />
2. Login to Keycloak as admin with below credentials,
   - username: `horizon-admin`
   - password:  Use value of `sdv_keycloak_horizon_admin_password` as configured in [Section #2c - Configure Terraform Variables](#section-2c---configure-terraform-variables).
3. On your first login, you may be prompted to update your password. Create a new, strong password, confirm it, and click Submit.
4. On the next screen, enter your email address, first name, and last name as below.
   - Email Adress: `horizon.admin@keycloak.com`
   - First name: `horizon`
   - Last name: `admin`
5. Click Submit.

#### Configure Google Identity Provider
1. Login to Keycloak and click on "Identity providers".
2. Click "Add provider" and select "Google" provider.
3. Ensure that the Redirect URI matches the one set in the [Create OAuth client ID](#create-oauth-client-id) section.
4. Enter the values for `Client ID` and `Client Secret` as mentioned in the step 7 of the section [Create OAuth client ID](#create-oauth-client-id).   
   <img src="images/keycloak_google_identity_provider.png" width="750" />
5. Click on Add.

#### Configure a new Authentication flow
1. Login to Keycloak, navigate to Authentication and click "Create flow". Name it as "broker link existing user" and click on Create.
2. Click "Add execution".
3. In the pop-up search box, search for "Detect existing broker user" and click on "Add".   
   <img src="images/keycloak_create_authentication_flow_1.png" width="750" />
4. Switch the value of "Requirement" field for the step "Detect existing broker user" to "Required" from the drop-down list as below   
   <img src="images/keycloak_create_authentication_flow_2.png" width="750" />
5. Click on "Add execution".
6. In the pop-up search box, search for "Automatically set existing user" and click on "Add".   
   <img src="images/keycloak_create_authentication_flow_3.png" width="750" />
7. Switch the value of "Requirement" field for the step "Automatically set existing user" to "Required" from the drop-down list as below   
   <img src="images/keycloak_create_authentication_flow_4.png" width="750" />
8. Next, go to "Identity providers" and select "google".
9. Click on "Advanced settings" look for "First login flow override". Switch the value of "First login flow override" to "broker link existing user" as shown below   
   <img src="images/keycloak_create_authentication_flow_5.png" width="750" />
10. Finally, click on "Save".

#### Create first human admin user
After logging in as the Horizon admin, follow these steps to create a human user account with administrative privileges:

1. Click on Users, then click on Add user.
2. Toggle Email Verified to On.
3. Enter the required details for username, email, first name, and last name. (Note: Use the full email address for both the username and email fields.)
4. Click on Create.
5. On the next page, switch to Role mapping tab and click on Assign role.
6. Click on "Realm roles"   
   <img src="images/keycloak_assign_role_1.png" width="750" />
7. Search for "realm_admin" and click on the checkbox to select the role.
8. Click on Assign.   
   <img src="images/keycloak_assign_role_2.png" width="750" />
9. Switch to the Details tab, click on Save.
10. Click on username on top right corner of the page and click on Sign out.
11. Log in using the newly created human admin account to perform subsequent configurations. (Sign in with Google)

Repeat the above steps to add additional users with the required access privilege level.

### Section #3e - Jenkins Access via Keycloak Groups
>[!NOTE]
>Admin access to Keycloak is required for this section.

This section includes the steps to assign a user to a Keycloak group to enable Jenkins access. Jenkins integrates with Keycloak using Role-based Authorization Strategy (RBAC).
Group membership determines the level of access granted to the user.

#### Available Groups
Below table details the Keycloak to jenkins RBAC mapping with their access level granted to users within the respective groups.

| Keycloak Group                                 | Jenkins Role                         | Access Level                           |
|------------------------------------------------|--------------------------------------|----------------------------------------|
| `administrators`                               | Global: administrators               | Full admin access                      |
| `developers`                                   | Global: developers, Item: developers | Full build/config rights for Workloads |
| `viewers`                                      | Global: viewers, Item: viewers       | View-only access to jobs               |

#### Steps to Assign a User to a Group
>[!NOTE]
>Log out and log in again from Jenkins for the new permissions to take effect.

Follow the below steps to assign a user to required Keycloak group,

1. Keycloak UI can be accessed here from the Landing page under 'Admin Applications': `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>`
   - Login to Keycloak as admin.   
      <img src="images/keycloak_launch.png" width="325" />
2. Find the User
   - Go to `Users` in the left sidebar.
   - Use the search bar to locate the user.
   - Click on the username to open their details.
3. Assign the Group
   - **administrators**
      - Click on the **Groups** tab.
      - Click on **Join Group** which opens a new pop-up window.
      - Select the group `administrators`.
      - Click **Join**.   
         <img src="images/keycloak-jenkins-groups-1.png" width="325" />
   - **developers**
      - Click on the **Groups** tab.
      - Click on **Join Group** which opens a new pop-up window.
      - Select the group `developers`.
      - Click **Join**.   
         <img src="images/keycloak-jenkins-groups-2.png" width="325" />
   - **viewers**
      - Click on the **Groups** tab.
      - Click on **Join Group** which opens a new pop-up window.
      - Select the group `viewers`.
      - Click **Join**.   
         <img src="images/keycloak-jenkins-groups-3.png" width="325" />
4. Verify Group Assignment
   - The group should now appear under the user's "Group Membership".

### Section #3f - Argo CD Access via Keycloak Groups
This section includes the steps to assign a user to a Keycloak group to enable Argo CD access. Group membership determines the level of access granted to the user.

#### Available Groups
Below table details the Keycloak to Argo CD mapping with their access level granted to users within the respective groups.

| Keycloak Group                                 | Argo CD Role                         | Access Level                             |
|------------------------------------------------|--------------------------------------|------------------------------------------|
| `administrators`                               | role: admin                          | Full admin access                        |

#### Steps to Assign a User to a Group
>[!NOTE]
>Log out and log in again from Argo CD for the new permissions to take effect.

Follow the below steps to assign a user to required Keycloak group,

1. Keycloak UI can be accessed here from the Landing page under 'Admin Applications': `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>`
   - Login to Keycloak as admin.   
      <img src="images/keycloak_launch.png" width="325" />
2. Find the User
   - Go to `Users` in the left sidebar.
   - Use the search bar to locate the user.
   - Click on the username to open their details.
3. Assign the Group
   - **administrators**
      - Click on the **Groups** tab.
      - Click on **Join Group** which opens a new pop-up window.
      - Select the group `administrators`.
      - Click **Join**.   
         <img src="images/keycloak-argocd-groups-1.png" width="325" />
4. Verify Group Assignment
   - The group should now appear under the user's "Group Membership".

### Section #3g - Headlamp Access via Keycloak Groups
This section includes the steps to assign a user to a Keycloak group to enable Headlamp access. Group membership determines the level of access granted to the user.

#### Available Groups
Below table details the Keycloak to Headlamp mapping with their access level granted to users within the respective groups.

| Keycloak Group                                 | Headlamp Role                        | Access Level                             |
|------------------------------------------------|--------------------------------------|------------------------------------------|
| `administrators`                               | role: cluster-admin                  | Full admin access                        |

#### Steps to Assign a User to a Group
>[!NOTE]
>Once logged-in to Headlamp, you may not be able to sign-out.

Follow the below steps to assign a user to required Keycloak group,

1. Keycloak UI can be accessed here from the Landing page under 'Admin Applications': `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>`
   - Login to Keycloak as admin.   
      <img src="images/keycloak_launch.png" width="325" />
2. Find the User
   - Go to `Users` in the left sidebar.
   - Use the search bar to locate the user.
   - Click on the username to open their details.
3. Assign the Group
   - **administrators**
      - Click on the **Groups** tab.
      - Click on **Join Group** which opens a new pop-up window.
      - Select the group `administrators`.
      - Click **Join**.
         <img src="images/keycloak-headlamp-groups-1.png" width="325" />
4. Verify Group Assignment
   - The group should now appear under the user's "Group Membership".

### Section #3h - Grafana Access via Keycloak Groups
This section includes the steps to assign a user to a Keycloak group to enable Grafana access. Group membership determines the level of access granted to the user. 

#### Available Groups
Below table details the Keycloak to Grafana mapping with their access level granted to users within the respective groups.

| Keycloak Group                                 | Access Level                                                                   |
|------------------------------------------------|--------------------------------------------------------------------------------|
| `administrators`                               | Full admin access. Edit dashboard, and other settings admin permissions        |

#### Steps to Assign a User to a Group
>[!NOTE]
>Users not in the `administrators` group cannot log in to Grafana.

Follow the below steps to assign a user to required Keycloak group,

1. Keycloak UI can be accessed here from the Landing page under 'Admin Applications': `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>`
   - Login to Keycloak as admin.   
      <img src="images/keycloak_launch.png" width="325" />
2. Find the User
   - Go to `Users` in the left sidebar.
   - Use the search bar to locate the user.
   - Click on the username to open their details.
3. Assign the Group
   - **administrators**
      - Click on the **Groups** tab.
      - Click on **Join Group** which opens a new pop-up window.
      - Select the group `administrators`.
      - Click **Join**.   
         <img src="images/keycloak-grafana-groups-1.png" width="325" />
4. Verify Group Assignment
   - The group should now appear under the user's "Group Membership".

### Section #3i - MCP Gateway Registry Access via Keycloak Groups
This section includes the steps to assign a user to a Keycloak group to enable MCP Gateway Registry access. Group membership determines the level of access granted to the user.

#### Available Groups
Below table details the Keycloak to MCP Gateway Registry mapping with their access level granted to users within the respective groups.

| Keycloak Group                                 | Access Level                                                                   |
|------------------------------------------------|--------------------------------------------------------------------------------|
| `administrators`                               | Full admin access for both UI and API. Add new or Edit registered MCP servers and agents, and other admin permissions        |
| `viewers`                                      | View-only access for UI to view existing MCP Servers and agents added by admins. Full usage access for MCP servers and agents. Read-only access for API.               |

#### Steps to Assign a User to a Group
>[!NOTE]
>Users not assigned to any group can log in to Web UI but cannot see any MCP servers or agents.

Follow the below steps to assign a user to required Keycloak group,

1. Keycloak UI can be accessed here from the Landing page under 'Admin Applications': `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>`
   - Login to Keycloak as admin.   
      <img src="images/keycloak_launch.png" width="325" />
2. Find the User
   - Go to `Users` in the left sidebar.
   - Use the search bar to locate the user.
   - Click on the username to open their details.
3. Assign the Group
   - **administrators** or **viewers**
      - Click on the **Groups** tab.
      - Click on **Join Group** which opens a new pop-up window.
      - Select the group `administrators` or `viewers`.
      - Click **Join**.   
         <img src="images/keycloak_mcp_gateway_registry_groups.png" width="325" />
4. Verify Group Assignment
   - The group should now appear under the user's "Group Membership".


### Section #3j - Enable Workloads Modules in Developer Portal

> [!NOTE]
> Admin access via Keycloak `administrators` group is required. See [Section #3e - Jenkins Access via Keycloak Groups](#section-3e---jenkins-access-via-keycloak-groups) for group assignment steps.

Where Android workloads are required, enable modules in the **Horizon Developer Portal** so that Jenkins seed jobs and workflow templates work properly:

1. Open **Administration → Modules** at
   `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/developer-portal/admin/modules`
2. Under **Administration**, enable **`workloads-common`**, then **`workloads-android`**, in that order.

Skip or adjust modules if your environment intentionally does not use Android workloads.

After modules are enabled, run the Jenkins seed job and regenerate workload templates as described in [`workloads/seed.md`](workloads/seed.md).

### Section #3k - Upload the Gerrit plugins

Gerrit needs plugin JARs that the k8s-gerrit image does not ship, today `zookeeper-refdb`. Horizon keeps them in the private bucket `<GCP_PROJECT_ID>-gerrit-plugins`, which Argo CD creates during the first sync. The `gerrit-plugin-mirror` Deployment serves them to Gerrit inside the cluster. **Gerrit does not start until every JAR listed in `gerrit.plugins.mirrored` of `gitops/apps/gerrit/values.yaml` is in the bucket with its sha1.**

Do this once per GCP project, after the first apply. Sub-environments use the same bucket. Docker and the Google Cloud CLI are required, with an account that can write objects to the bucket.

1. Wait until the bucket exists:
   `gcloud storage buckets describe gs://<GCP_PROJECT_ID>-gerrit-plugins --format='value(name)'`
2. From the repository root, build the JARs, upload them, and check the bucket. A first build takes a few minutes.

   ```bash
   tools/scripts/gerrit/gerrit-plugins.sh build
   tools/scripts/gerrit/gerrit-plugins.sh upload --project <GCP_PROJECT_ID>
   tools/scripts/gerrit/gerrit-plugins.sh check --project <GCP_PROJECT_ID>
   ```

   `build` stops if a JAR does not have the sha1 in `values.yaml`. `upload` never overwrites an object in the bucket.
3. The mirror retries on its own, and Gerrit starts after it. To skip the wait, run:
   `kubectl -n gerrit rollout restart deploy/gerrit-plugin-mirror`
4. Check that the mirror logs `Fetched gs://...` and that `gerrit-0` is Running:
   `kubectl -n gerrit logs deploy/gerrit-plugin-mirror -c fetch`
   `kubectl -n gerrit get pods`

When a Horizon update changes `gerrit.plugins.mirrored`, run step 2 again before or right after the apply. The new version goes to a new object path; the old object stays in the bucket.

### Section #3l - Developer Portal and Horizon API Access via Keycloak Groups
>[!NOTE]
>Admin access to Keycloak is required for this section.

The Developer Portal, Horizon API, Horizon CLI and Module Manager share three roles, viewer, developer and admin, each including the one below it. A user's role comes from their Keycloak group, through a client role on the `horizon-api` client that the `keycloak-post-horizon-api` setup job creates and maps on every deployment.

#### Available Groups
| Keycloak Group | `horizon-api` Client Role | Horizon Role | Access Level |
|----------------|---------------------------|--------------|--------------|
| `administrators` | `admin` | Admin | Developer access, plus manage modules and portal settings, submit Admin-only templates, abort or delete any workflow, and open the Admin applications |
| `developers` | `developer` | Developer | Submit developer templates, abort own workflows, and view workflows and logs in Argo Workflows |
| `viewers`, or no group | none | Viewer | Read-only access to modules, the catalog, workflows, logs and artifacts |

Every signed-in `horizon` realm user is at least a viewer, including users created on first sign-in by an identity provider. Per-endpoint permissions are in [Interfaces](architecture/06_interfaces.md). Users see their role under **Your access** in the Developer Portal and with `horizon auth status`.

#### Steps to Assign a User to a Group
Follow [Section #3e](#section-3e---jenkins-access-via-keycloak-groups) and select `developers` or `administrators`. The change applies when the user's access token expires, or at once after signing in again (`horizon auth login` in the CLI).

#### Service Accounts
Service accounts get client roles directly. `horizon-api-ci`, used by CI with client credentials (see [Horizon CLI](architecture/03_horizon-cli.md)), has `developer`. The `impersonate` client role lets a service account submit on behalf of a user through `submittedBy` or `X-Horizon-Submitted-By`; no account has it by default.

To grant `admin` or `impersonate`, only where a pipeline needs it: in Keycloak open `Clients`, the client, then **Service accounts roles** > **Assign role**, switch to client roles and select the `horizon-api` role. Deployments keep the grant.

#### Default Users
Set `sdv_keycloak_create_default_users = true` with the usernames and temporary passwords from [Section #2c](#section-2c---configure-terraform-variables) to create one user per role in the main environment and every sub-environment:

| Default Username | Keycloak Group |
|------------------|----------------|
| `horizon-default-admin` | `administrators` |
| `horizon-default-developer` | `developers` |
| `horizon-default-viewer` | `viewers` |

Users set a new password at first sign-in. Sign in the first time with **Sign in with SSO (Keycloak)** in the Developer Portal or with `horizon auth login --device`; the portal's username and password form does not accept a temporary password. An existing user is left unchanged: its password is never reset and its groups are never changed. Setting the flag back to `false` deletes no one. The default admin cannot use the Keycloak console, which needs `realm_admin` ([Section #4c](#section-4c---keycloak)).

#### Role Checks
>[!WARNING]
>Role checks are on by default (`sdv_enable_role_checks = true`). Setting it to `false` is deprecated and will no longer be possible in the next major Horizon release.

With role checks off, every signed-in user can make every call; token audience checks and the submitter taken from the token still apply. Before turning them on for existing users and pipelines, follow the [RBAC Upgrade Guide](guides/rbac_upgrade_guide.md). Check the result with `horizon auth status` (`Role checks: enabled`).

#### Adding a Role
1. In `terraform/modules/sdv-container-images/images/keycloak/keycloak-post-horizon-api/keycloak.mjs`, add the client role to `horizonApiClientRoles` and map it to an existing Keycloak group in `clientRoleToGroup`.
2. Insert the role into `roleOrder`, lowest first, identically in `gitops/apps/horizon-api/values.yaml` and `gitops/apps/module-manager/values.yaml`.
3. Increase `build_version` and `deploy_version` of `keycloak-post-horizon-api` in `terraform/modules/base/locals.tf` and run the deployment script.

Templates can then require the role with the `horizon-sdv.io/required-role` annotation, see [Creating Modules](architecture/05_creating-modules.md#2-who-may-submit-an-exposed-template).

---

## Section #4 - Run Cluster Apps
This section details how to sign in to and use cluster applications, including their functionalities within the cluster environment. When using sub-environments, each sub-environment has its own Developer Portal and application URLs at `https://<SUB_ENV_NAME>.<SUB_DOMAIN>.<HORIZON_DOMAIN>`. See the [Sub-Environment Deployment Guide – Accessing Sub-Environment Applications](guides/sub_environments/sub_environment_deployment_guide.md#accessing-sub-environment-applications) for the URL pattern and application list.

### Section #4a - Horizon Developer Portal
The site root (`https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/`) redirects to the Horizon Developer Portal at `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/developer-portal/`. Use the Developer Portal for module administration and workflows; open other cluster apps via the direct URLs in the sections below. See also the [Horizon Portal guide](architecture/02_horizon-portal.md).

After you sign in, every Developer Portal screen shows the Horizon version in a small tag at the bottom right (`Horizon <version>`). The value comes from `versions.yaml` in the repository root, and the tag is not shown if no version is set. The sign-in page does not show it. To change the version on a running deployment, see [Section #2e - Update the Horizon version](#section-2e---update-the-horizon-version).

What you can do in the Developer Portal depends on your role. See [Section #3l - Developer Portal and Horizon API Access via Keycloak Groups](#section-3l---developer-portal-and-horizon-api-access-via-keycloak-groups).

### Section #4b - Argo CD
Argo CD is the GitOps tool being used with a git repository as the "source of truth" where the desired state of Kubernetes applications have been configured. 
It ensures the Kubernetes Cluster (GKE) always matches that desired state. Here, Argo CD is configured to automatically sync so, no user intervention is usually required.  

1. To Access Argo CD UI, go to the Horizon Landing page here: `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>` and click on the Launch button within the Argo CD app card as below.   
   <img src="images/argocd_launch.png" width="325" />
2. Log-in to Argo CD by clicking on the "Log in via Keycloak" button. (Your user must be assigned to `administrators` on Keycloak for SSO access)   

<details>
  <summary>Click for more details on Argo CD</summary>

   #### View Application Status
   Check the health and sync status (synced or out-of-sync) and overall status of the deployed applications as below from the home page.   
   <img src="images/argo_cd_1.png" width="750" />

   #### Monitor Application Health
   Check the health status of individual resources within an application (deployments, services, etc.).
   You can click on any application to further investigate the status and health of individual apps.   
   <img src="images/argo_cd_2.png" width="750" />

   #### Inspect Application Resources
   > :warning: WARNING   
   > It is not recommended to edit files using Argo CD GUI as it may lead to conflict in desired
   > state of the cluster

   View the Kubernetes resources `.yaml` manifests that defines an application. You can do this by clicking on any application of your choice from the home page and then click on any resource you would like to inspect, change to "manifest" tab.   
   <img src="images/argo_cd_3.png" width="750" />

   #### View Application Events
   View events related to application deployment, sync, and health changes. You can do this by clicking on any application of your choice from the home page and then click on any resource you would like to inspect, change to "events" tab.   
   <img src="images/argo_cd_4.png" width="750" />

   #### Trigger Manual Sync
   Force an application to synchronize with the Git repository to apply latest changes. To force an application to sync, you can click the sync button as below,   
   <img src="images/argo_cd_5.png" width="325" />   
   This will open another window where you can further apply more sync options based on your needs and click on "synchronize".

   #### Additional operations that you can perform using Argo CD
   1. View Application History/Rollback: See the deployment history and rollback to a previous application version.
   2. Compare Application Versions (Diff): See the differences between the currently deployed application and the desired state in Git.
   3. Delete Applications: Remove applications deployed by Argo CD.
   4. View Application Logs (Potentially): Access logs of application components (depending on setup and integrations).
</details>   

### Section #4c - Keycloak
Keycloak is the Identity and Access Management (IAM) application provides features like authentication and authorization. It centralizes user management for all applications on the cluster.   

1. Open the Keycloak admin console at `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/auth/admin/horizon/console`.    
   <img src="images/keycloak_launch.png" width="325" />
2. Log-in to Keycloak using the credentials configured in [Section #2c - Configure Terraform Variables](#section-2c---configure-terraform-variables).

The Keycloak card on the landing page opens only for members of `administrators`. The admin console itself also needs the `realm_admin` realm role, which the `administrators` group does not grant. It is held by named users only: `horizon-admin` and the human admin users created in [Create first human admin user](#create-first-human-admin-user). Keep these accounts as break-glass accounts for Keycloak administration.

Refer section [Section #3d - Setup Keycloak](#section-3d---setup-keycloak) for steps to create and manage users.

### Section #4d - Gerrit
Gerrit is a web-based code review tool built on top of the git version control system.

Gerrit starts only after its plugins are uploaded ([Section #3k](#section-3k---upload-the-gerrit-plugins)).

1. Open Gerrit at `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/gerrit`.     
   <img src="images/gerrit_launch.png" width="325" />
2. Login using google sign-in.   
   <img src="images/horizon_login_with_google.png" width="300" />   

Below is a view of Gerrit homepage,   
<img src="images/gerrit_homepage.png" width="750" />

### Section #4e - Jenkins
Jenkins is an open-source automation server. It's primary use-case is to automate tasks related to running Android workloads on the cluster. It is a core tool for Continuous Integration and Continuous Delivery pipelines.

1. Open Jenkins at `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/jenkins`.      
   <img src="images/jenkins_launch.png" width="325" />
2. Login using google sign-in.   
   <img src="images/horizon_login_with_google.png" width="300" />   

Below is a view of the Jenkins dashboard,   
<img src="images/jenkins_dashboard.png" width="750" />

### Section #4f - MTK connect
MTK Connect provides connectivity to remote devices for automated and manual testing.   

1. Open MTK Connect at `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/mtk-connect`.     
   <img src="images/mtk-connect_launch.png" width="325" />
2. Login using google sign-in.   
   <img src="images/horizon_login_with_google.png" width="300" />    

Below is a view of the MTK connect homepage,   
<img src="images/mtk-connect_homepage.png" width="750" />

### Section #4g - Headlamp
The Headlamp application in Kubernetes provides, extensible web-based user interface (UI) designed to simplify the management and visualization of Kubernetes clusters.  

1. Open Headlamp at `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/headlamp`.      
   <img src="images/headlamp_launch.png" width="325" />
2. Login using google sign-in.   
   <img src="images/horizon_login_with_google.png" width="300" /> 

Below is a view of the Headlamp homepage,   
<img src="images/headlamp_home.png" width="750" />

### Section #4h - Grafana
Grafana is an open-source platform for monitoring and observability that enables users to visualize, analyze, metrics, logs, and traces from various data sources. It is widely used to build interactive dashboards for real-time system performance tracking and troubleshooting. Used to monitoring pods and intances in horizon-sdv GCP

1. Open Grafana at `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/grafana`.     
   <img src="images/grafana_launch.png" width="325" />
2. Login using google sign-in.   
   <img src="images/horizon_login_with_google.png" width="300" /> 

Below is a view of the Grafana homepage,   
<img src="images/grafana_home.png" width="750" />

### Section #4i - MCP Gateway Registry
MCP Gateway Registry is a centralized platform for managing, monitoring and authenticating to MCP (Model Context Protocol) servers and agents deployed in Horizon cluster or other environments.

1. To Access MCP Gateway Registry, directly go to `https://mcp.<SUB_DOMAIN>.<HORIZON_DOMAIN>`.
2. Click on "Login with Keycloak" button.   
   <img src="images/mcp_gateway_registry_login_page.png" width="325" />
3. Login using google sign-in.   
   <img src="images/horizon_login_with_google.png" width="300" /> 

Below is a view of the MCP Gateway Registry homepage where you should see the pre-registered gerrit-mcp-server,   
<img src="images/mcp_gateway_registry_home_page.png" width="750" />

### Section #4j - Argo Workflows
Argo Workflows is the workflow orchestration tool used to define and execute automated workflows, such as build and test processes, in Kubernetes. In Horizon SDV, it is alternative/replacement of Jenkins as the workflow orchestrator. Workflows can be triggered through the Developer Portal, Horizon API, or Horizon CLI. 

1. To Access Argo Workflows UI, go to the Horizon Landing page here: `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>` and click on the Open button within the Argo Workflows app card as below.   
   <img src="images/argo_workflows_open.png" width="325" />
2. Log-in to Argo Workflows by clicking on the "Login" with SSO button. (Your user must be assigned to `developers` or `administrators` on Keycloak for SSO access. Members of `developers` have read-only access and submit workflows through the Developer Portal, Horizon API or Horizon CLI.)   

## Section #5 - Optional - GitHub Setup

> [!NOTE]
> This section is only required if you are using GitHub as your git provider. If you are using a GitHub Personal Access Token (PAT) without a GitHub organization, only [Section #5a - GitHub Prerequisites](#section-5a---github-prerequisites) and [Section #5d - Fork the Repository](#section-5d---fork-the-repository) apply. If you are using GitHub App authentication, all sub-sections apply.

### Section #5a - GitHub Prerequisites
#### Command-line Tools
> [!Note]
> Some of the resources can only be configured via the GUI.

- If you prefer using the GitHub CLI install ([windows](https://github.com/cli/cli/blob/trunk/README.md#windows) or [Linux](https://github.com/cli/cli/blob/trunk/docs/install_linux.md#installing-gh-on-linux-and-bsd)) and [login](https://cli.github.com/manual/gh_auth_login).
- [Git](https://git-scm.com/downloads) is installed and configured.

#### GitHub
- Each team-member has a GitHub account.
- Team-member with admin privileges able to update configuration in settings such as Secrets and Variables to customize it to use by the team.

### Section #5b - Create GitHub Organization
> [!Note]
> Creating GitHub Organization is optional. If not using GitHub organization, the repository owner changes to user account forking the repository.

Before we get started on creating a GitHub organization, it is required to have a GitHub account. If you do not have a GitHub account already, sign up [here](https://docs.github.com/en/get-started/start-your-journey/creating-an-account-on-github).

1. Log in to GitHub, click on your profile (profile icon located at top-right corner of the page) and select "Your organizations".
2. Click on "New Organization" under Organizations.
3. Click on "Create a free organization".
4. Enter Organization name of your choice.
5. Enter your email address as the Contact email.
6. Set organization belonging to "My personal account".
7. Complete the verification challenge under Verify your account.
8. Accept the terms of service and click on Next.
9. In the next step, you can add members to the organization or skip and add members later. Click on "Complete setup".

### Section #5c - Create and Install GitHub Application
> [!Note]
> GitHub App creation and installation is optional if using GitHub PAT (Personal Access Token) as the authentication method, more details in later sections of the guide.
>
> When setting up GitHub Apps for your GitHub organization, there are two distinct sections within your GitHub organization's settings where "GitHub Apps" are listed. This can sometimes cause confusion.
> - **Organization settings > GitHub Apps** to see which apps are already connected to your organization.   
> - **Organization settings > Developer settings > GitHub Apps** to create and configure new GitHub Apps that your organization will use or offer.

1. Go to the GitHub organization settings tab, scroll down and click on Developer settings and select "GitHub Apps".
2. Click on "New GitHub App".
   * Enter the GitHub App name as "horizon-sa" (If the name has already been taken, provide your desired post-fix for the app name instead of "sa")
   * Enter `https://github.com/` as the Homepage URL.
   * Scroll down and uncheck the "Active" checkbox Under Webhook.
   * Under Permissions, click on Repository permissions and update Access for Contents to "Read-only". (This change will update Metadata permission to Read-only)   
      <img src="images/github_app_contents_permission.png" width="750" />
3. Click on Create GitHub App.
4. To create a Private Key, 
   * Go to your GitHub organization, Settings, Developer settings, GitHub Apps and click on the "Edit" Button for "horizon-sa".
   * Scroll down and under Private keys, click on "Generate a private key"   
      <img src="images/github_app_private_key_generation.png" width="425" />
   * Download and Save the `.pem` file to your machine locally.   
5. To note down the GitHub App ID, navigate to your GitHub organization, Settings, Developer settings, GitHub Apps and click on "horizon-sa" and note down the info as shown below   
   <img src="images/github_app_id.png" width="450" />
6. Installing the GitHub App
   * Go to your GitHub organization, Settings, Developer settings, GitHub Apps and click on "horizon-sa".
   * Click on Install App.
   * Click on Install, select "All repositories" and click on "Install" again.
7. To verify the installation, go to your GitHub organization settings and click on GitHub Apps and it should look like below.   
   (GitHub App name may differ in your environment)     
   <img src="images/github_app_confirm_installation.png" width="750" />

### Section #5d - Fork the Repository
Use the following steps to fork the [horizon-sdv](https://github.com/GoogleCloudPlatform/horizon-sdv) GitHub repository into your GitHub organization (or your personal account, if not using an organization):

1. Open the [horizon-sdv](https://github.com/GoogleCloudPlatform/horizon-sdv) repository on GitHub.
2. Click the **Fork** button dropdown and select **Create a new fork**, as shown below.  
   <img src="images/github_create_fork_1.png" width="425" />
3. In the **Owner** field, choose your GitHub organization (or your user account), then click **Create fork**.  
   <img src="images/github_fork_horizon_repository.png" width="750" />
4. Once created, the forked repository will appear under your selected GitHub organization (or your user account).
<details>
<summary><code>gh</code> CLI command</summary>

<pre><code>gh repo fork &lt;SOURCE_GITHUB_ORGANIZATION_NAME&gt;/&lt;SOURCE_GITHUB_REPOSITORY_NAME&gt; --org &lt;GITHUB_ORGANIZATION_NAME&gt;</code></pre>
</details>

## Section #6 - Troubleshooting

### Section #6a - Keycloak sign-in failure
Check the below sections for issues related to sign-in after the cluster has been provisioned and Keycloak is setup with google identity provider.

#### Redirect URI mismatch
- Log-in to Keycloak and select "Horizon" realm.
- Go to Identity providers and click on "google" provider.
- Copy the redirect URI available in the google identity provider.
- Now, go to "APIs & Services" click and open "Credentials".
- Click on "Horizon" under OAuth 2.0 Client IDs.
- Make sure the URI mentioned under "Authorized redirect URIs" is the same as the one in Keycloak google provider.
- If the URIs do not match, replace the URI mentioned under "Authorized redirect URIs".

#### User does not exist with google identity provider
If you are getting the error "User <USER_NAME> authenticated with Identity provider google does not exist. Please contact your administrator".   
- Log-in to Keycloak and select "Horizon" realm.
- Go to Users, click on your user.
- Make sure both Username and Email fields have the complete Email address.

### Section #6b - Error when reading or editing Certificate
```shell
│  Error: Error when reading or editing Certificate: googleapi: Error 400: can't delete certificate that is referenced by a CertificateMapEntry or other resources
│ Details:
│ [
│   {
│     "@type": "type.googleapis.com/google.rpc.PreconditionFailure",
│     "violations": [
│       {
│         "description": "can't delete certificate that is referenced by a CertificateMapEntry or other resources",
│         "subject": "projects/<PROJECT_NUMBER>/locations/global/certificates/horizon-sdv",
│         "type": "RESOURCE_STILL_IN_USE"
│       }
│     ]
│   }
│ ]
```
If facing above error, as a workaround, run the below command to temporarily enable edit or removal of the certificate.

```shell
gcloud certificate-manager maps delete horizon-sdv-map
```

### Section #6c - Docker permission denied
If you encounter below error on Linux,
```
Building deployer image...
ERROR: permission denied while trying to connect to the Docker daemon socket at unix:///var/run/docker.sock: Head "http://%2Fvar%2Frun%2Fdocker.sock/_ping": dial unix /var/run/docker.sock: connect: permission denied
```

Follow post-install steps as shown in [Manage Docker as a non-root user](https://docs.docker.com/engine/install/linux-postinstall/)

### Section #6d - Docker Container build resource issues
```shell
│ Error: Error running legacy build: process "/bin/sh -c apt-get update && apt-get install -y     curl     git     build-essential     && rm -rf /var/lib/apt/lists/*" did not complete successfully: exit code: 100
│
│
│
│   with module.base.module.sdv_container_images.docker_image.sdv-container-images["gerrit-mcp-server-app"],
│   on ../modules/sdv-container-images/main.tf line 20, in resource "docker_image" "sdv-container-images":
│   20: resource "docker_image" "sdv-container-images" {
│
```
 Building Docker containers can be resource-intensive. If you encounter build failures (such as `exit code: 100` as shown above or unexpected timeouts), please increase the CPU and Memory allocated to Docker and re-run the deployment script.

### Section #6e - Error creating SslPolicy
```shell
│ Error: Error creating SslPolicy: googleapi: Error 409: The resource 'projects/<PROJECT_ID>/global/sslPolicies/gke-ssl-policy' already exists, alreadyExists
│
│   with module.base.module.sdv_ssl_policy.google_compute_ssl_policy.gke_ssl_policy,
│   on ../modules/sdv-ssl-policy/main.tf line 21, in resource "google_compute_ssl_policy" "gke_ssl_policy":
│   21: resource "google_compute_ssl_policy" "gke_ssl_policy" {
│
```
A manual workaround for this error, run the below command,

```shell
gcloud compute ssl-policies delete gke-ssl-policy --global --project=<GCP_PROJECT_ID>
```

### Section #6f - Homepage not reachable after deployment

If you cannot access `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>` but you can access `https://<SUB_DOMAIN>.<HORIZON_DOMAIN>/argocd`, you most likely have a cluster sync issue.

Log in with the Argo CD admin credentials:

- **Username:** `admin`
- **Password:** Retrieve from GCP Secret Manager under the secret named `argocd-admin-password-b64`. It can also be set via `manual_secrets` key `s5` in `terraform.tfvars` (see the `manual_secrets` block in `terraform/env/terraform.tfvars.sample`).
  - If the password does not work, set a new value in `terraform.tfvars`: `manual_secrets = { s5 = "<your-password>" ... }` and redeploy.
- After logging in to Argo CD, check the health state of the `horizon-sdv` application.
- If it is unhealthy, click **Refresh** and then **Sync**.
- Wait for the cluster to update and recover to **Healthy** state.

### Section #6g - Jenkins cannot run pipeline as admin

If you cannot run pipelines as admin and see an error about insufficient permissions, try the steps below.

>[!NOTE]
>Preferred approach: assign Keycloak groups as described in [Section #3e - Jenkins Access via Keycloak Groups](#section-3e---jenkins-access-via-keycloak-groups), then log out and log back in to Jenkins. Use the steps below only if group assignment did not resolve the issue.

1. Go to **Manage Jenkins** → **Manage and Assign Roles** → **Assign Roles**.
2. Under **Global Roles**:
   1. In the **User/group to add** box, type the exact email you are logged in with (see your user profile in Jenkins), for example `yourname@yourmail.com`.
   2. Click **Add**.
   3. In the new row, check the box for `administrators`.
3. Under **Item Roles**:
   1. In the **User/group to add** box, type your exact email again.
   2. Click **Add**.
   3. Check the box for `developers`.
4. Click **Save** at the bottom of the page.

### Section #6h - Terraform cannot find versions.yaml

Terraform fails during plan or apply with an error similar to:

> Invalid function argument ... no file exists at ".../versions.yaml"

`versions.yaml` in the repository root defines the Horizon version, and Terraform reads it on every run. The deployment clones the branch set in `scm_repo_branch` from `scm_repo_url`, so the file must exist on that branch, not only in your local working copy.

1. Check that `versions.yaml` exists in the repository root and defines `components.horizoncore`.
2. Commit and push the file to the branch set in `scm_repo_branch` in `terraform.tfvars`.
3. Run the deployment script again.

If you run the deployment from a local checkout instead of the container, the file must be present at the root of that checkout.

### Section #6i - Horizon version not updated after apply

If after bumping `components.horizoncore` in `versions.yaml`, pushing to `scm_repo_branch`, and running apply ([Section #2e](#section-2e---update-the-horizon-version)), the Developer Portal still shows the previous version (image tag and floating UI tag), use the steps below.

Terraform updates the **root** Argo CD Application `horizon-sdv` (Helm values: portal image tag and `horizoncore`). The **child** Application `horizon-dev-portal` — and thus the live Deployment and ConfigMap — change only when that root Application syncs. If `horizon-sdv` stays **OutOfSync**, the child can remain on the old tag (for example `:4.3.9`) even though the root values already show the new one (for example `:4.3.10`).

1. Check the root Application:
   `kubectl -n argocd get application horizon-sdv`
2. If the status is **OutOfSync**, sync the root (Argo CD UI → Sync, or
   `kubectl -n argocd patch application horizon-sdv --type merge -p '{"operation":{"sync":{}}}'`).
3. Confirm the child and the live resources:
   - `kubectl -n argocd get application horizon-dev-portal` → **Synced**
   - Deployment image and ConfigMap `HORIZON_VERSION` match `components.horizoncore`

Also confirm `versions.yaml` was pushed to the branch in `scm_repo_branch` (the deployer clones that remote branch, not only a local commit). See [Section #6h](#section-6h---terraform-cannot-find-versionsyaml) if Terraform cannot read the file.

### Section #6j - Gerrit does not start: plugin mirror in Init

`gerrit-0` is missing or waiting, and `kubectl -n gerrit get pods` shows `gerrit-plugin-mirror` in `Init:Error` or `Init:CrashLoopBackOff`. Read the reason:

`kubectl -n gerrit logs deploy/gerrit-plugin-mirror -c fetch`

| Log | Cause | Fix |
|-----|-------|-----|
| `curl: (22) ... 404` | The JAR is not in the bucket at that path. | Upload it ([Section #3k](#section-3k---upload-the-gerrit-plugins)). |
| `curl: (22) ... 403` | `gke-gerrit-plugins-sa` cannot read the bucket. | Run the deployment apply again; Terraform grants the read access. |
| `ERROR: no access token from the metadata server` | The Workload Identity binding of `gke-gerrit-plugins-sa`, or the network policy to the metadata server, is missing. | Run the deployment apply again, then sync the root Argo CD application. |
| `ERROR: sha1 of gs://... is ..., expected ...` | The object in the bucket is not the JAR in `values.yaml`. | Check with `tools/scripts/gerrit/gerrit-plugins.sh check`. The mirror never served this object, so delete it with `gcloud storage rm gs://<GCP_PROJECT_ID>-gerrit-plugins/<object>`, then run `build` and `upload` again. |
