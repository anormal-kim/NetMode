# Third-Party Notices

NetMode (v0.6.1) is distributed under the MIT License (see `LICENSE`). This
file lists every third-party component that is linked into, bundled with, or
served by NetMode, together with its license and attribution.

## License audit summary (v0.6.1)

**No GPL, AGPL, LGPL, or non-commercial (NC) licensed code is linked into or
bundled with any NetMode binary or package.**

The dependency audit was produced with:

```sh
cd core && go list -deps -f '{{if .Module}}{{ .Module.Path }} {{ .Module.Version}}{{end}}' ./... | sort -u
cd android/bind && GOOS=android GOARCH=arm64 go list -deps -f '{{if .Module}}{{ .Module.Path }} {{ .Module.Version}}{{end}}' ./... | sort -u
```

### Go modules compiled into NetMode binaries

| Module | Version | License | Used by |
| --- | --- | --- | --- |
| `gvisor.dev/gvisor` (netstack `pkg/tcpip`) | `v0.0.0-20261007001851-1664d665aed0` (google/gvisor `go` branch, commit `1664d665aed0`) | Apache-2.0 | core/tunnel (Linux, Windows, Android) |
| `github.com/google/btree` | `v1.1.2` | Apache-2.0 | gVisor netstack transitive dependency |
| `golang.org/x/exp` | `v0.0.0-20250711185948-6ae5c78190dc` | BSD-3-Clause | gVisor netstack transitive dependency |
| `golang.org/x/sys` | `v0.44.0` (core), `v0.51.0` (Android bind module graph) | BSD-3-Clause | gVisor netstack, Linux TUN/SO_MARK, Windows Wintun/IP_UNICAST_IF, gomobile |
| `golang.org/x/time` | `v0.15.0` | BSD-3-Clause | gVisor netstack transitive dependency |
| `golang.zx2c4.com/wintun` | `v0.0.0-20230126152724-0fa3db229ce2` | MIT | Windows Wintun bindings (`core/tunnel/wintun_windows.go`) |

Build-only Go modules (never linked into shipped binaries): `golang.org/x/mobile`
(v0.0.0-20261210021432-8278c22f72ca, BSD-3-Clause, gomobile bind tool),
`golang.org/x/mod` v0.44.0, `golang.org/x/sync` v0.25.0, `golang.org/x/tools`
v0.54.0 (BSD-3-Clause; build tooling only).

### Wintun prebuilt `wintun.dll` (Windows, bundled unmodified official binary)

NetMode redistributes the **exact, unmodified official signed `wintun.dll`**
(`amd64`) from <https://www.wintun.net/> alongside NetMode, as permitted by
clause 3.d of the **Wintun Prebuilt Binaries License** (distribution alongside
other software that uses the Software only via the Permitted API):

| Item | Value |
| --- | --- |
| Official archive | `wintun-0.14.1.zip` from <https://www.wintun.net/builds/wintun-0.14.1.zip> (SHA-256 `07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51`, matching the hash published on wintun.net) |
| File in this repository | `installer/wintun/amd64/wintun.dll` (byte-identical copy of `bin/amd64/wintun.dll` from that archive) |
| Version | Wintun `0.14.1` (PE resource FileVersion `0.14`, ProductName `Wintun Driver`, Copyright `Copyright (c) 2018-2021 WireGuard LLC`) |
| Size | `427,552` bytes |
| SHA-256 | `e5da8447dc2c320edc0fc52fa01885c103de8c118481f683643cacc3220dafce` |
| Authenticode signature | Present (PE certificate table, PKCS#7/SHA-256); signer subject `C=US, ST=Colorado, L=Boulder, O=WireGuard LLC, CN=WireGuard LLC` (DigiCert EV Code Signing CA - SHA2), timestamped by DigiCert |
| Bundled location | `{app}\wintun.dll` next to `NetMode.exe` and `netmode-core.exe` (installed by `installer/NetMode.iss`); the Windows WPF publish output also includes it next to the app |
| License text | `WINTUN_LICENSE.txt` (`installer/wintun/LICENSE.txt`, byte-identical to the archive's `LICENSE.txt`) and the copy of the Wintun Prebuilt Binaries License reproduced at the end of this file, both shipped in `{app}` |

NetMode accesses the DLL only through the documented Wintun API (`wintun.h`)
via the MIT-licensed `golang.zx2c4.com/wintun` Go module
(`core/tunnel/wintun_windows.go`); the DLL itself is not modified, and no
proprietary notices, labels or copyrights are removed from it. The Wintun
project's source code itself is GPL-2.0 and is **not** used or compiled by
NetMode. The prebuilt DLL is distributed by WireGuard LLC under the **Wintun
Prebuilt Binaries License** (a separate proprietary license; it is not GPL and
is not an open-source license). Wintun is a trademark of Jason A. Donenfeld;
NetMode does not use the WireGuard or Wintun names to endorse or promote
itself (clause 3.e).

### Built-in ad & tracker blocklist (`ShadowWhisperer/BlockLists`, Unlicense)

NetMode v0.5.6 embeds a deduplicated, gzip-compressed snapshot of the
**ShadowWhisperer BlockLists** `Ads`, `Tracking`, `Malware` and `Scam` lists as
`core/data/blocklist.txt.gz` (matched by NetMode's own MIT-licensed Go engine in
`core/adblock.go`, zero external dependencies). Each line is `mask<TAB>domain`,
where mask 1 = Ads, 2 = Tracking and 4 = Malware/Scam, so the same snapshot
feeds the three individually toggleable categories (Ads, Tracking,
Malware & Scam).

| Item | Value |
| --- | --- |
| Source repository | <https://github.com/ShadowWhisperer/BlockLists> |
| Raw lists for this snapshot | `RAW/Ads`, `RAW/Tracking`, `RAW/Malware`, `RAW/Scam` on `master` (fetched 2026-12-31) |
| License | **The Unlicense** (public domain dedication) — <https://github.com/ShadowWhisperer/BlockLists/blob/master/LICENSE> (LICENSE file re-verified 2026-12-31: public-domain dedication, no copyleft and no non-commercial clause) |
| Attribution | ShadowWhisperer BlockLists (https://github.com/ShadowWhisperer/BlockLists), dedicated to the public domain under The Unlicense |
| Domains in snapshot | 200,118 unique domains (Ads 31,893 + Tracking 134,821 + Malware/Scam 33,426; counted per category, domains may appear in more than one list) |
| Built-in supplement (v0.5.8, NetMode's own MIT data) | 3 Korean ad hosts merged in memory under the Ads category (`adfit.kakao.com`, `siape.veta.naver.com`, `ads-partners.coupang.com`) — active total 200,121 |
| Uncompressed size | 4,451,886 bytes (4.45 MB, `mask<TAB>domain` per line) |
| Embedded file | `core/data/blocklist.txt.gz` — 1,458,592 bytes (1.39 MiB, gzip -9, deterministic mtime 0) |
| SHA-256 of embedded file | `d722954bc13c7d55570a45094603b0b6c21fef7ecc8b5f87d04de6454854bab1` |
| Optional list refresh | The "Check blocklist updates" action downloads the same four `raw.githubusercontent.com/ShadowWhisperer/BlockLists/master/RAW/...` Unlicense files at runtime, validates their size/domain counts, and saves the merged snapshot on the user's device (`blocklist-update.txt.gz` + `blocklist-update.json`). Offline or on any error the bundled snapshot stays active. |
| Compatible with paid/commercial use | Yes — Unlicense is a public-domain dedication with no copyleft or non-commercial restriction |

Not used (excluded on purpose for commercial licensing safety): AdGuard DNS
filter (GPL-3.0), StevenBlack/hosts (contains MVPS CC BY-NC-SA), HaGeZi
(GPL-3.0), OISD (commercial redistribution restriction), and
`anudeepND/blacklist` (not added — only the verified ShadowWhisperer Unlicense
lists are used).

Deep CNAME cloaking inspection (v0.5.6) and the recent-blocked log with
one-tap allow (v0.5.6) are NetMode's own MIT-licensed Go code written from
scratch. Their ideas were inspired by `0xERR0R/blocky` (Apache-2.0) and
`pommee/goaway` (MIT); **no source code, binaries or list files from either
project are vendored, linked or redistributed** by NetMode.

### Email breach check — LeakCheck Public API (https://leakcheck.io)

NetMode v0.5.7's **Email breach check** looks up an email address with the
**LeakCheck Public API**. No LeakCheck code, library, SDK or data is bundled,
linked or redistributed: NetMode only sends a plain HTTPS GET request using
the Go standard library (`net/http`) and shows the result in its own UI.

| Item | Value |
| --- | --- |
| Provider | LeakCheck — <https://leakcheck.io> |
| Endpoint | `GET https://leakcheck.io/api/public?check={sha256_hex}` |
| Official documentation | <https://docs.leakcheck.io/public-api/lookup> (checked 2026-12-31) |
| Terms | **Public API** — no authentication required and free to use, including for commercial projects, with the one requirement that a small **"Powered by LeakCheck"** link is displayed |
| Attribution in NetMode | Every **Email breach check** dialog (Android, Windows WPF, Linux GTK3) shows a clickable **Powered by LeakCheck** link to <https://leakcheck.io> |
| Privacy | The email address is trimmed, lower-cased and SHA-256 hashed locally; only the 64-character hex hash is sent to the API. The plaintext address is never sent to the API, and manual lookups do not write the email or its hash to disk or log them. When the optional daily breach watch is registered (`[등록]`), the on-device `breachwatch.json` stores the SHA-256 hash and the display email so the watch can re-check it and show which mailbox is monitored; only the hash is ever sent to LeakCheck. |

### .NET / WPF (Windows app)

| Component | Version | License |
| --- | --- | --- |
| .NET 8 runtime and Windows Desktop framework (Microsoft) | 8.0.x | MIT |
| Windows Presentation Foundation / Windows Forms (Microsoft) | 8.0.x | MIT |

The WPF app is published self-contained with the .NET 8 runtime; the Microsoft
.NET license (MIT) applies to those runtime binaries.

### Android app

| Component | Version | License |
| --- | --- | --- |
| Kotlin standard library and kotlin-stdlib-jdk8 | 2.0.21 | Apache-2.0 |
| AndroidX Core (`androidx.core:core-ktx`) and transitive AndroidX libraries | 1.15.0 | Apache-2.0 |
| AndroidX AppCompat (`androidx.appcompat:appcompat`) and transitive AndroidX libraries | 1.7.0 | Apache-2.0 |
| Android Gradle Plugin / Gradle | 8.7.3 / 8.11.1 | Apache-2.0 (build tooling only) |

Android system APIs (`android.*`) are provided by the device's Android
platform and are not redistributed by NetMode.

### Website / documentation assets

| Component | License | Location |
| --- | --- | --- |
| Inter typeface (Rasmus Andersson) | SIL Open Font License 1.1 | `docs/assets/fonts/inter-latin.woff2`; license text in `docs/assets/fonts/OFL.txt` |

### Build and packaging tools (not redistributed)

Go toolchain (BSD-3-Clause), gomobile (BSD-3-Clause), Android SDK/NDK, Gradle
(Apache-2.0), Inno Setup (Inno Setup License, build-time installer compiler),
dpkg-deb (GPL-2.0, build host tool only — no code from these tools is linked
into NetMode).

---

## Full license texts

### The Unlicense (ShadowWhisperer BlockLists)

```
This is free and unencumbered software released into the public domain.

Anyone is free to copy, modify, publish, use, compile, sell, or
distribute this software, either in source code form or as a compiled
binary, for any purpose, commercial or non-commercial, and by any
means.

In jurisdictions that recognize copyright laws, the author or authors
of this software dedicate any and all copyright interest in the
software to the public domain. We make this dedication for the benefit
of the public at large and to the detriment of our heirs and
successors. We intend this dedication to be an overt act of
relinquishment in perpetuity of all present and future rights to this
software under copyright law.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.
IN NO EVENT SHALL THE AUTHORS BE LIABLE FOR ANY CLAIM, DAMAGES OR
OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE,
ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR
OTHER DEALINGS IN THE SOFTWARE.

For more information, please refer to <https://unlicense.org/>
```

### Apache License 2.0

```text
Apache License
                           Version 2.0, January 2004
                        http://www.apache.org/licenses/

   TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION

   1. Definitions.

      "License" shall mean the terms and conditions for use, reproduction,
      and distribution as defined by Sections 1 through 9 of this document.

      "Licensor" shall mean the copyright owner or entity authorized by
      the copyright owner that is granting the License.

      "Legal Entity" shall mean the union of the acting entity and all
      other entities that control, are controlled by, or are under common
      control with that entity. For the purposes of this definition,
      "control" means (i) the power, direct or indirect, to cause the
      direction or management of such entity, whether by contract or
      otherwise, or (ii) ownership of fifty percent (50%) or more of the
      outstanding shares, or (iii) beneficial ownership of such entity.

      "You" (or "Your") shall mean an individual or Legal Entity
      exercising permissions granted by this License.

      "Source" form shall mean the preferred form for making modifications,
      including but not limited to software source code, documentation
      source, and configuration files.

      "Object" form shall mean any form resulting from mechanical
      transformation or translation of a Source form, including but
      not limited to compiled object code, generated documentation,
      and conversions to other media types.

      "Work" shall mean the work of authorship, whether in Source or
      Object form, made available under the License, as indicated by a
      copyright notice that is included in or attached to the work
      (an example is provided in the Appendix below).

      "Derivative Works" shall mean any work, whether in Source or Object
      form, that is based on (or derived from) the Work and for which the
      editorial revisions, annotations, elaborations, or other modifications
      represent, as a whole, an original work of authorship. For the purposes
      of this License, Derivative Works shall not include works that remain
      separable from, or merely link (or bind by name) to the interfaces of,
      the Work and Derivative Works thereof.

      "Contribution" shall mean any work of authorship, including
      the original version of the Work and any modifications or additions
      to that Work or Derivative Works thereof, that is intentionally
      submitted to Licensor for inclusion in the Work by the copyright owner
      or by an individual or Legal Entity authorized to submit on behalf of
      the copyright owner. For the purposes of this definition, "submitted"
      means any form of electronic, verbal, or written communication sent
      to the Licensor or its representatives, including but not limited to
      communication on electronic mailing lists, source code control systems,
      and issue tracking systems that are managed by, or on behalf of, the
      Licensor for the purpose of discussing and improving the Work, but
      excluding communication that is conspicuously marked or otherwise
      designated in writing by the copyright owner as "Not a Contribution."

      "Contributor" shall mean Licensor and any individual or Legal Entity
      on behalf of whom a Contribution has been received by Licensor and
      subsequently incorporated within the Work.

   2. Grant of Copyright License. Subject to the terms and conditions of
      this License, each Contributor hereby grants to You a perpetual,
      worldwide, non-exclusive, no-charge, royalty-free, irrevocable
      copyright license to reproduce, prepare Derivative Works of,
      publicly display, publicly perform, sublicense, and distribute the
      Work and such Derivative Works in Source or Object form.

   3. Grant of Patent License. Subject to the terms and conditions of
      this License, each Contributor hereby grants to You a perpetual,
      worldwide, non-exclusive, no-charge, royalty-free, irrevocable
      (except as stated in this section) patent license to make, have made,
      use, offer to sell, sell, import, and otherwise transfer the Work,
      where such license applies only to those patent claims licensable
      by such Contributor that are necessarily infringed by their
      Contribution(s) alone or by combination of their Contribution(s)
      with the Work to which such Contribution(s) was submitted. If You
      institute patent litigation against any entity (including a
      cross-claim or counterclaim in a lawsuit) alleging that the Work
      or a Contribution incorporated within the Work constitutes direct
      or contributory patent infringement, then any patent licenses
      granted to You under this License for that Work shall terminate
      as of the date such litigation is filed.

   4. Redistribution. You may reproduce and distribute copies of the
      Work or Derivative Works thereof in any medium, with or without
      modifications, and in Source or Object form, provided that You
      meet the following conditions:

      (a) You must give any other recipients of the Work or
          Derivative Works a copy of this License; and

      (b) You must cause any modified files to carry prominent notices
          stating that You changed the files; and

      (c) You must retain, in the Source form of any Derivative Works
          that You distribute, all copyright, patent, trademark, and
          attribution notices from the Source form of the Work,
          excluding those notices that do not pertain to any part of
          the Derivative Works; and

      (d) If the Work includes a "NOTICE" text file as part of its
          distribution, then any Derivative Works that You distribute must
          include a readable copy of the attribution notices contained
          within such NOTICE file, excluding those notices that do not
          pertain to any part of the Derivative Works, in at least one
          of the following places: within a NOTICE text file distributed
          as part of the Derivative Works; within the Source form or
          documentation, if provided along with the Derivative Works; or,
          within a display generated by the Derivative Works, if and
          wherever such third-party notices normally appear. The contents
          of the NOTICE file are for informational purposes only and
          do not modify the License. You may add Your own attribution
          notices within Derivative Works that You distribute, alongside
          or as an addendum to the NOTICE text from the Work, provided
          that such additional attribution notices cannot be construed
          as modifying the License.

      You may add Your own copyright statement to Your modifications and
      may provide additional or different license terms and conditions
      for use, reproduction, or distribution of Your modifications, or
      for any such Derivative Works as a whole, provided Your use,
      reproduction, and distribution of the Work otherwise complies with
      the conditions stated in this License.

   5. Submission of Contributions. Unless You explicitly state otherwise,
      any Contribution intentionally submitted for inclusion in the Work
      by You to the Licensor shall be under the terms and conditions of
      this License, without any additional terms or conditions.
      Notwithstanding the above, nothing herein shall supersede or modify
      the terms of any separate license agreement you may have executed
      with Licensor regarding such Contributions.

   6. Trademarks. This License does not grant permission to use the trade
      names, trademarks, service marks, or product names of the Licensor,
      except as required for reasonable and customary use in describing the
      origin of the Work and reproducing the content of the NOTICE file.

   7. Disclaimer of Warranty. Unless required by applicable law or
      agreed to in writing, Licensor provides the Work (and each
      Contributor provides its Contributions) on an "AS IS" BASIS,
      WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or
      implied, including, without limitation, any warranties or conditions
      of TITLE, NON-INFRINGEMENT, MERCHANTABILITY, or FITNESS FOR A
      PARTICULAR PURPOSE. You are solely responsible for determining the
      appropriateness of using or redistributing the Work and assume any
      risks associated with Your exercise of permissions under this License.

   8. Limitation of Liability. In no event and under no legal theory,
      whether in tort (including negligence), contract, or otherwise,
      unless required by applicable law (such as deliberate and grossly
      negligent acts) or agreed to in writing, shall any Contributor be
      liable to You for damages, including any direct, indirect, special,
      incidental, or consequential damages of any character arising as a
      result of this License or out of the use or inability to use the
      Work (including but not limited to damages for loss of goodwill,
      work stoppage, computer failure or malfunction, or any and all
      other commercial damages or losses), even if such Contributor
      has been advised of the possibility of such damages.

   9. Accepting Warranty or Additional Liability. While redistributing
      the Work or Derivative Works thereof, You may choose to offer,
      and charge a fee for, acceptance of support, warranty, indemnity,
      or other liability obligations and/or rights consistent with this
      License. However, in accepting such obligations, You may act only
      on Your own behalf and on Your sole responsibility, not on behalf
      of any other Contributor, and only if You agree to indemnify,
      defend, and hold each Contributor harmless for any liability
      incurred by, or claims asserted against, such Contributor by reason
      of your accepting any such warranty or additional liability.

   END OF TERMS AND CONDITIONS

   APPENDIX: How to apply the Apache License to your work.

      To apply the Apache License to your work, attach the following
      boilerplate notice, with the fields enclosed by brackets "[]"
      replaced with your own identifying information. (Don't include
      the brackets!)  The text should be enclosed in the appropriate
      comment syntax for the file format. We also recommend that a
      file or class name and description of purpose be included on the
      same "printed page" as the copyright notice for easier
      identification within third-party archives.

   Copyright [yyyy] [name of copyright owner]

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.

------------------

Some files carry the following license, noted at the top of each file:

   Permission is hereby granted, free of charge, to any person obtaining a copy
   of this software and associated documentation files (the "Software"), to deal
   in the Software without restriction, including without limitation the rights
   to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
   copies of the Software, and to permit persons to whom the Software is
   furnished to do so, subject to the following conditions:

   The above copyright notice and this permission notice shall be included in
   all copies or substantial portions of the Software.

   THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
   IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
   FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.  IN NO EVENT SHALL THE
   AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
   LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
   OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
   THE SOFTWARE.

------------------

Some files carry the "BSD" license, noted at the top of each file:

   Redistribution and use in source and binary forms, with or without
   modification, are permitted provided that the following conditions are met:

      * Redistributions of source code must retain the above copyright notice,
      this list of conditions and the following disclaimer.

      * Redistributions in binary form must reproduce the above copyright
      notice, this list of conditions and the following disclaimer in the
      documentation and/or other materials provided with the distribution.

      * Neither the name of Google Inc. nor the names of its contributors may be
      used to endorse or promote products derived from this software without
      specific prior written permission.

   THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
   AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
   IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
   ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER OR CONTRIBUTORS BE
   LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR
   CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF
   SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS
   INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN
   CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE)
   ARISING IN ANY WAY OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE
   POSSIBILITY OF SUCH DAMAGE.
```

### BSD 3-Clause License

```text
Copyright 2009 The Go Authors.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google LLC nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

### MIT License (golang.zx2c4.com/wintun and .NET runtime)

```text
Permission is hereby granted, free of charge, to any person obtaining a copy of
this software and associated documentation files (the "Software"), to deal in
the Software without restriction, including without limitation the rights to
use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies
of the Software, and to permit persons to whom the Software is furnished to do
so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

### Wintun Prebuilt Binaries License

```text
Prebuilt Binaries License
-------------------------

1. DEFINITIONS. "Software" means the precise contents of the "wintun.dll"
   files that are included in the .zip file that contains this document as
   downloaded from wintun.net/builds.

2. LICENSE GRANT. WireGuard LLC grants to you a non-exclusive and
   non-transferable right to use Software for lawful purposes under certain
   obligations and limited rights as set forth in this agreement.

3. RESTRICTIONS. Software is owned and copyrighted by WireGuard LLC. It is
   licensed, not sold. Title to Software and all associated intellectual
   property rights are retained by WireGuard. You must not:
   a. reverse engineer, decompile, disassemble, extract from, or otherwise
      modify the Software;
   b. modify or create derivative work based upon Software in whole or in
      parts, except insofar as only the API interfaces of the "wintun.h" file
      distributed alongside the Software (the "Permitted API") are used;
   c. remove any proprietary notices, labels, or copyrights from the Software;
   d. resell, redistribute, lease, rent, transfer, sublicense, or otherwise
      transfer rights of the Software without the prior written consent of
      WireGuard LLC, except insofar as the Software is distributed alongside
      other software that uses the Software only via the Permitted API;
   e. use the name of WireGuard LLC, the WireGuard project, the Wintun
      project, or the names of its contributors to endorse or promote products
      derived from the Software without specific prior written consent.

4. LIMITED WARRANTY. THE SOFTWARE IS PROVIDED "AS IS" AND WITHOUT WARRANTY OF
   ANY KIND. WIREGUARD LLC HEREBY EXCLUDES AND DISCLAIMS ALL IMPLIED OR
   STATUTORY WARRANTIES, INCLUDING ANY WARRANTIES OF MERCHANTABILITY, FITNESS
   FOR A PARTICULAR PURPOSE, QUALITY, NON-INFRINGEMENT, TITLE, RESULTS,
   EFFORTS, OR QUIET ENJOYMENT. THERE IS NO WARRANTY THAT THE PRODUCT WILL BE
   ERROR-FREE OR WILL FUNCTION WITHOUT INTERRUPTION. YOU ASSUME THE ENTIRE
   RISK FOR THE RESULTS OBTAINED USING THE PRODUCT. TO THE EXTENT THAT
   WIREGUARD LLC MAY NOT DISCLAIM ANY WARRANTY AS A MATTER OF APPLICABLE LAW,
   THE SCOPE AND DURATION OF SUCH WARRANTY WILL BE THE MINIMUM PERMITTED UNDER
   SUCH LAW. ALL EXPRESS OR IMPLIED CONDITIONS, REPRESENTATIONS AND
   WARRANTIES, INCLUDING ANY IMPLIED WARRANTY OF MERCHANTABILITY, FITNESS FOR
   A PARTICULAR PURPOSE OR NON-INFRINGEMENT ARE DISCLAIMED, EXCEPT TO THE
   EXTENT THAT THESE DISCLAIMERS ARE HELD TO BE LEGALLY INVALID.

5. LIMITATION OF LIABILITY. To the extent not prohibited by law, in no event
   WireGuard LLC or any third-party-developer will be liable for any lost
   revenue, profit or data or for special, indirect, consequential, incidental
   or punitive damages, however caused regardless of the theory of liability,
   arising out of or related to the use of or inability to use Software, even
   if WireGuard LLC has been advised of the possibility of such damages.
   Solely you are responsible for determining the appropriateness of using
   Software and accept full responsibility for all risks associated with its
   exercise of rights under this agreement, including but not limited to the
   risks and costs of program errors, compliance with applicable laws, damage
   to or loss of data, programs or equipment, and unavailability or
   interruption of operations. The foregoing limitations will apply even if
   the above stated warranty fails of its essential purpose. You acknowledge,
   that it is in the nature of software that software is complex and not
   completely free of errors. In no event shall WireGuard LLC or any
   third-party-developer be liable to you under any theory for any damages
   suffered by you or any user of Software or for any special, incidental,
   indirect, consequential or similar damages (including without limitation
   damages for loss of business profits, business interruption, loss of
   business information or any other pecuniary loss) arising out of the use or
   inability to use Software, even if WireGuard LLC has been advised of the
   possibility of such damages and regardless of the legal or quitable theory
   (contract, tort, or otherwise) upon which the claim is based.

6. TERMINATION. This agreement is affected until terminated. You may
   terminate this agreement at any time. This agreement will terminate
   immediately without notice from WireGuard LLC if you fail to comply with
   the terms and conditions of this agreement. Upon termination, you must
   delete Software and all copies of Software and cease all forms of
   distribution of Software.

7. SEVERABILITY. If any provision of this agreement is held to be
   unenforceable, this agreement will remain in effect with the provision
   omitted, unless omission would frustrate the intent of the parties, in
   which case this agreement will immediately terminate.

8. RESERVATION OF RIGHTS. All rights not expressly granted in this agreement
   are reserved by WireGuard LLC. For example, WireGuard LLC reserves the
   right at any time to cease development of Software, to alter distribution
   details, features, specifications, capabilities, functions, licensing
   terms, release dates, APIs, ABIs, general availability, or other
   characteristics of the Software.
```
