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

pipelineJob('Utilities/Gemini AI Assistant') {
  description("""
    <br/><h3 style="margin-bottom: 10px;">AI Review Utility</h3>
    <p>This Jenkins job runs AI review (Antigravity) against selected artifacts that will be
       downloaded to the workspace. Supply a command to fetch artifacts; the agent selects skills from
       <code>workloads/common/agentic-ai/antigravity/skills/</code>.<br/><br/>
    <b>Parameters:</b></br/>
    <ul><li><b>GEMINI_ARTIFACTS_COMMAND:</b> A command to run to download the artifacts to be analysed.</li></ul>
    <b>Usage:</b><br/>
    <ul><li>Specify the command to retrieve the artifacts to process.</li>
        <li>Run the job to execute AI review.</li>
        <li>Review the generated artifacts (<code>gemini-assist/*</code>, traces) stored with the job.</li></ul></p>
    <p><b>Offline analysis:</b> use this job against archived artifacts from any pipeline — no re-run of the original job needed.</p>
    <ul>
      <li><b>Build, CVD or CTS log analysis:</b> point <code>GEMINI_ARTIFACTS_COMMAND</code> at the archived workspace or <code>test-results/</code> for the run you want to investigate. Works for passes <i>and</i> failures.</li>
    </ul>
        <br/><div style="border-top: 1px solid #ccc; width: 100%;"></div><br/>""")


  environmentVariables {
    env('GEMINI_PREVIEW_FEATURES', ${GEMINI_PREVIEW_FEATURES})
    env('GEMINI_LOCATION_GLOBAL', ${GEMINI_LOCATION_GLOBAL})
    env('GEMINI_MODEL', '${GEMINI_MODEL}')
  }

  parameters {
    separator {
      name('Agentic AI: Configuration (Experimental)')
      sectionHeader('Agentic AI: Configuration (Experimental)')
      sectionHeaderStyle("${HEADER_STYLE}")
      separatorStyle("${SEPARATOR_STYLE}")
    }

    stringParam {
      name('GEMINI_ARTIFACTS_COMMAND')
      defaultValue('')
      description("""<p>Mandatory: Command to copy content to be used for analysis, e.g.<br/>
        <ul><li><code>gcloud storage cp -r gs://${ANDROID_BUILD_BUCKET_ROOT_NAME}/Android/Tests/CTS_Execution/&lt;BUILD_NUMBER&gt;/test-results/ .</code></li>
            <li><code>gcloud storage cp gs://${ANDROID_BUILD_BUCKET_ROOT_NAME}/Android/Builds/AAOS_Builder/&lt;BUILD_NUMBER&gt;/aaos* .</code></li></ul></p>""")
      trim(true)
    }

    choiceParam {
      name('AI_EXECUTION_TIMEOUT_MINUTES')
      description('''
        <p>Maximum duration in minutes allowed for AI review to run before automatic termination.</p>
        <p><i>Note: This safety limit prevents hung processes and optimizes resource usage.</i></p>''')
      choices(['60', '45', '30', '20', '10', '90', '120'])
    }

  }

  logRotator {
    artifactDaysToKeep(60)
    artifactNumToKeep(100)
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
      scriptPath('workloads/utilities/gemini_ai_assistant/Jenkinsfile')
    }
  }
}
