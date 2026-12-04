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

# Delete MTK Connect Offline Testbenches

This Jenkins job is retired. The MTK Connect module deletes an `hz-*` agent that has no testbench, and deletes a testbench that sets `spec.maxLifetime` (the Android pipelines set it) when its agent stays offline longer than `orphanOfflineGrace` (default 2 hours; the check runs every 15 minutes). Android workflows and Jenkins jobs delete their own `MTKConnectTestbench` when the run finishes, including when the run is aborted.

The OpenBSW `delete_mtkc_testbench` job is unchanged.
