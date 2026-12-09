// Copyright (c) 2025-2026 Accenture, All Rights Reserved.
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

def model = ('${GEMINI_MODEL}' && '${GEMINI_MODEL}' != 'null' && !'${GEMINI_MODEL}'.contains('${')) ? "--model ${'${GEMINI_MODEL}'} " : ""

pipelineJob('Android/Builds/AAOS Builder ABFS') {
  description("""
    <br/><h3 style="margin-bottom: 10px;">Android Build Filesystem Builder</h3>
    <p>This job is used to build Android Automotive virtual devices and platform targets using the source and build caches from the Android Build Filesystem.</p>
    <h4 style="margin-bottom: 10px;">Supported Builds</h4>
    <ul>
      <li><a href="https://source.android.com/docs/automotive/start/avd/android_virtual_device" target="_blank">Android Virtual Devices</a> for use with <a href="https://source.android.com/docs/automotive/start/avd/android_virtual_device#share-an-avd-image-with-android-studio-users" target="_blank">Android Studio</a></li>
      <li><a href="https://source.android.com/docs/devices/cuttlefish" target="_blank">Cuttlefish Virtual Devices</a> for use with <a href="https://source.android.com/docs/compatibility/cts" target="_blank">CTS</a></li>
      <li>Reference hardware platforms such as <a href="https://source.android.com/docs/automotive/start/pixelxl" target="_blank">Pixel Tablets</a></li>
      <li><a href="https://source.android.com/docs/compatibility/cts/development" target="_blank">CTS development</a>, reference <a href="https://source.android.com/docs/compatibility/cts" target="_blank">Compatibility Test Suite</a> and <a href="https://source.android.com/docs/core/tests/tradefed" target="_blank">CTS Trade Federataion</a></a>.</li>
    </ul>
    <p>Users have the ability to retain the ABFS cache and ABFS source mount point in persistent storage, this may improve build times. Simply enable <code>ABFS_CACHED_BUILD</code> and a persistent volume will be created to store the cache and source mount path.</p>
    <p>For <i>CTS development builds</i>, select a cuttlefish variety of <code>AAOS_LUNCH_TARGET</code> and enable <code>AAOS_BUILD_CTS</code> to build and create <code>android-cts.zip</code> for use in the <i>CTS Execution</i> test job.
    <br/>Note: only the test suite will be built when this option is selected (no other target images will be built).</p>
    <h4 style="margin-bottom: 10px;">Build Outputs</h4>
    <p>Build outputs are stored in a Google Cloud Storage bucket (refer to build artifact for location).</p>
    <h4 style="margin-bottom: 10px;">Viewing Artifacts on Google Cloud</h4>
    <p><a href="https://cloud.google.com/docs/authentication/gcloud" target="_blank">Sign in to Google Cloud</a> and run the following command: <br/>
    <code>gcloud storage ls gs://${ANDROID_BUILD_BUCKET_ROOT_NAME}/Android/Builds/AAOS_Builder_ABFS/&lt;BUILD_NUMBER&gt;</code></p>
    <h4 style="margin-bottom: 10px;">Important</h4>
    <p>Regardless of the build outcome, the <code>abfs_repository_list.txt</code> file will be generated. This file is
crucial for correlating <code>ABFS_VERSION</code> and <code>ABFS_CASFS_VERSION</code> with the build instance kernel revision.<br/>
    Please review the output of this file and update the <code>Seed Workloads</code> values for ABFS versions accordingly. This ensures you utilize the latest versions provided by Google, as they are subject to updates.</p>
    <h4 style="margin-bottom: 10px;">Prerequisites</h4>
    <p>Refer to abfs.md for setting up ABFS for the GCP project.</p>
    <br/><div style="border-top: 1px solid #ccc; width: 100%;"></div><br/>""")

  environmentVariables {
    env('GEMINI_PREVIEW_FEATURES', ${GEMINI_PREVIEW_FEATURES})
    env('GEMINI_LOCATION_GLOBAL', ${GEMINI_LOCATION_GLOBAL})
    env('GEMINI_MODEL', '${GEMINI_MODEL}')
  }

  parameters {
    stringParam {
      name('AAOS_REVISION')
      defaultValue('android-17.0.0_r1')
      description('''<p>Android revision tag/branch name<br/>
      <b>Note:</b> ensure the ABFS uploader has been run on your branch.</p>''')
      trim(true)
    }

    stringParam {
      name('AAOS_MANIFEST_NAME')
      defaultValue('default.xml')
      description('''<p>Android Manifest filename.</p>''')
      trim(true)
    }

    stringParam {
      name('AAOS_LUNCH_TARGET')
      defaultValue('aosp_cf_x86_64_auto-cp2a-userdebug')
      description('''<p>Build Android cuttlefish, virtual devices and Pixel target.<br/>
      <b>Note:</b> RPi not supported with ABFS.</p>''')
      trim(true)
    }

    booleanParam {
      name('AAOS_BUILD_CTS')
      defaultValue(false)
      description('''<p>Build the Android Automotive Compatibility Test Suite.<br/>
        Only applicable for CF lunch targets, i.e aosp_cf.<br/>
        Note: only the test suite will be built when this option is selected (no other target images will be built).</b>
        </p>''')
    }

    choiceParam {
      name('ANDROID_VERSION')
      description('''<p>Version of Android required for SDK generation of addons and devices.</p>''')
      choices(['17','16','15'])
    }

    booleanParam {
      name('ABFS_CACHED_BUILD')
      defaultValue(true)
      description('''<p>The ABFS cache and source mount path will be stored in a persistent volume for other builds to use.<br>
        Used in conjunction with <code>ABFS_CACHEMAN_TIMEOUT</code> and may improve future build times.</p>''')
    }

    stringParam {
      name('ABFS_CACHEMAN_TIMEOUT')
      defaultValue('180')
      description('''<p>Cacheman timeout in seconds. Only applicable if <code>ABFS_CACHED_BUILD</code>.</p>''')
      trim(true)
    }

    booleanParam {
      name('ABFS_CLEAN_CACHE')
      defaultValue(false)
      description('''<p>Clean the ABFS cache directory</p>''')
    }

    stringParam {
      name('POST_REPO_COMMAND')
      defaultValue('')
      description('''<p>Optional additional commands post repo sync/fetch, git clone and prior to build/make.<br/>
        The build/soong sandbox fix ABFS needs is applied automatically per Android version (Android 15 cherry-picks plus soong.go sed, Android 16 sandboxPath sed, Android 17 relative LOG_DIR). Android 17 also raises pogreb MaxValueLength. Leave empty unless extra commands are needed.<br/>
        <b>Note: </b>Single command line only, use logical operators to execute subsequent commands.<br/><br/></p>''')
      trim(true)
    }

    stringParam {
      name('OVERRIDE_MAKE_COMMAND')
      defaultValue('')
      description('''<p>Optional override default make command.<br/>
        <b>Note: </b>Single command line only, use logical operators to execute subsequent commands.</p>''')
      trim(true)
    }

    stringParam {
      name('AAOS_PARALLEL_BUILD_JOBS')
      defaultValue('16')
      description('''<p>Parallel build jobs (-j). Default: 16. Empty lets the build system decide. If the ABFS cacheman socket gets overloaded during the build, the value may be too high.</p>''')
      trim(true)
    }

    choiceParam {
      name('INSTANCE_RETENTION_TIME')
      description('''<p>Time in minutes to retain the instance after build completion.<br/>
        Useful for debugging build issues, reviewing target outputs etc.</p>''')
      choices(['0', '15', '30', '45', '60', '120', '180'])
    }

    separator {
      name('Storage Options')
      sectionHeader('Storage Options')
      sectionHeaderStyle("${HEADER_STYLE}")
      separatorStyle("${SEPARATOR_STYLE}")
    }

    stringParam {
      name('AAOS_ARTIFACT_STORAGE_SOLUTION')
      defaultValue('GCS_BUCKET')
      description('''<p>Android Artifact Storage:<br/>
        <ul><li>GCS_BUCKET will store to cloud bucket storage</li>
        <li>Empty will result in nothing stored</li></ul></p>''')
      trim(true)
    }

    stringParam {
      name('STORAGE_BUCKET_DESTINATION')
      defaultValue('')
      description('''<p>Storage bucket destination:<br/>
        Leave empty for build to create default, e.g. gs://${ANDROID_BUILD_BUCKET_ROOT_NAME}/Android/Builds/AAOS_Builder_ABFS/<BUILD_NUMBER><br/>
        Alternatively, override path, e.g gs://${ANDROID_BUILD_BUCKET_ROOT_NAME}/Android/Releases/010129</p>''')
      trim(true)
    }

    stringParam {
      name('STORAGE_LABELS')
      defaultValue('')
      description('''<p>Optional, list one or more labels to be applied to the artifacts being uploaded to storage.
      <br>Use spaces or commas to seperate. Neither keys nor values should contain spaces. (e.g. Release=X.Y.Z,Workload=Android)</p>''')
      trim(true)
    }

    separator {
      name('ABFS Version Options')
      sectionHeader('ABFS Version Options')
      sectionHeaderStyle("${HEADER_STYLE}")
      separatorStyle("${SEPARATOR_STYLE}")
    }

    stringParam {
      name('ABFS_VERSION')
      defaultValue("${ABFS_VERSION}")
      description('''<p>ABFS version, e.g. 0.1.14</p>''')
      trim(true)
    }

    stringParam {
      name('ABFS_CASFS_VERSION')
      defaultValue("${ABFS_CASFS_VERSION}")
      description('''<p>ABFS CASFS version, if differs from ABFS version, e.g. 0.1.14</p>''')
      trim(true)
    }

    stringParam {
      name('ABFS_REPOSITORY')
      defaultValue("${ABFS_REPOSITORY}")
      description('''<p>ABFS aptitude repository, e.g. abfs-apt-alpha-public. </p>''')
      trim(true)
    }

    stringParam {
      name('ABFS_SERVER')
      defaultValue("${ABFS_SERVER}")
      description('''<p>ABFS server endpoint (<code>host:port</code>) passed to <code>abfs config -w</code>.
      <br>Build pods run in the <code>jenkins</code> namespace, so the ABFS server Service needs its
      fully qualified name, e.g. abfs-server.abfs.svc.cluster.local:50051. Use the internal load
      balancer IP:port if the ABFS server is outside this cluster.</p>''')
      trim(true)
    }

    stringParam {
      name('ABFS_CLIENT_FLAGS')
      defaultValue('--disable-tls=true --auth-type gcpsa --auth-audience abfs-user')
      description('''<p>Flags passed to the ABFS client commands. They must match how the ABFS server runs:<br/>
        <code>--disable-tls=true --auth-type gcpsa --auth-audience abfs-user</code> (default), or
        <code>--disable-tls=true --auth-type none</code> when abfs-service-module is deployed with <code>auth.enabled=false</code>.</p>''')
      trim(true)
    }

    stringParam {
      name('UPLOADER_MANIFEST_SERVER')
      defaultValue("${UPLOADER_MANIFEST_SERVER}")
      description('''<p>Gerrit/Git repo manifest server. Must match the uploader pusher ConfigMap seed.</p>''')
      trim(true)
    }

    separator {
      name('Agentic AI: Configuration (Experimental)')
      sectionHeader('Agentic AI: Configuration (Experimental)')
      sectionHeaderStyle("${HEADER_STYLE}")
      separatorStyle("${SEPARATOR_STYLE}")
    }

    booleanParam {
      name('ENABLE_GEMINI_AI_ASSISTANT')
      defaultValue(true)
      description('''<p>Enable Gemini AI assistant to provide potential solutions to any build failures.</p>''')
    }

    choiceParam {
      name('AI_REVIEW_RUNTIME')
      description('''<p>AI Review runtime: <code>agy</code> (Antigravity SDK, default) or <code>gemini-cli</code> (CLI).</p>''')
      choices(['agy', 'gemini-cli'])
    }
  
    stringParam {
      name('GEMINI_COMMAND_LINE')
      defaultValue("gemini ${model} --yolo --output-format json")
      description('''<p>The headless <a href="https://geminicli.com/docs/cli/headless/" target="_blank">gemini cli</a>.</p>
        <p>Use this to define such things as <a href="https://ai.google.dev/gemini-api/docs/models" target="_blank">Gemini model</a> to use.</p>
        <p><b>Note:</b> We use <b>stdin</b> to pipe the prompt to gemini-cli and redirect output to json file.</p>''')
      trim(true)
    }

    choiceParam {
      name('GEMINI_AI_EXECUTION_TIMEOUT_MINUTES')
      description('''
        <p>Maximum duration in minutes allowed for the Gemini assistant to run before automatic termination.</p>
        <p><i>Note: This safety limit prevents hung processes and optimizes resource usage.</i></p>''')
      choices(['60', '45', '30', '20', '10', '90', '120'])
    }

    separator {
      name('Gerrit Changeset Options')
      sectionHeader('Gerrit Changeset Options')
      sectionHeaderStyle("${HEADER_STYLE}")
      separatorStyle("${SEPARATOR_STYLE}")
    }

    stringParam {
      name('AAOS_GERRIT_MANIFEST_URL')
      defaultValue("https://${HORIZON_DOMAIN}/gerrit/android/platform/manifest")
      description('''<p>Gerrit manifest URL for patchset.<br>
        Manifest is required so project can be matched to path within the source tree in order to fetch the change.</p>''')
      trim(true)
    }

    stringParam {
      name('GERRIT_TOPIC')
      defaultValue('')
      description('''<p>Optional, define the Gerrit Topic to build multiple changes.</p>''')
      trim(true)
    }

    stringParam {
      name('GERRIT_PROJECT')
      defaultValue('')
      description('''<p>Optional, define Gerrit Project with open review.</p>''')
      trim(true)
    }

    stringParam {
      name('GERRIT_CHANGE_NUMBER')
      defaultValue('')
      description('''<p>Optional, define Gerrit review item change number.</p>''')
      trim(true)
    }

    stringParam {
      name('GERRIT_PATCHSET_NUMBER')
      defaultValue('')
      description('''<p>Optional, define Gerrit review item patchset number.</p>''')
      trim(true)
    }
  }

  logRotator {
    daysToKeep(7)
    numToKeep(50)
  }

  definition {
    cpsScm {
      lightweight()
      scm {
        git {
          remote {
            url("${HORIZON_SCM_URL}")
            credentials('jenkins-scm-creds')
          }
          branch("*/${HORIZON_SCM_BRANCH}")
        }
      }
      scriptPath('workloads/android/pipelines/builds/aaos_abfs_builder/Jenkinsfile')
    }
  }
}
