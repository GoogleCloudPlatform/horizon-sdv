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
#
# Gerrit's gerrit_plugin rule stamps every JAR entry with the build time and
# zips in directory order, so the same sources produce a different sha1 on
# every build. This keeps the entry bytes and writes a fixed time, mode, and
# order. The gerrit-plugin-mirror image fails the build unless the result
# matches the sha1 in gitops/apps/gerrit/values.yaml.

import sys
import zipfile

src, dst = sys.argv[1], sys.argv[2]
first = ["META-INF/", "META-INF/MANIFEST.MF"]
with zipfile.ZipFile(src) as zin:
    names = zin.namelist()
    order = [n for n in first if n in names] + sorted(n for n in names if n not in first)
    with zipfile.ZipFile(dst, "w") as zout:
        for name in order:
            entry = zipfile.ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0))
            entry.create_system = 3
            if name.endswith("/"):
                entry.external_attr = (0o40755 << 16) | 0x10
                entry.compress_type = zipfile.ZIP_STORED
                zout.writestr(entry, b"")
            else:
                entry.external_attr = 0o644 << 16
                entry.compress_type = zipfile.ZIP_DEFLATED
                zout.writestr(entry, zin.read(name), compresslevel=9)
