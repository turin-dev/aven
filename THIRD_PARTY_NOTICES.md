# Third-party notices

Aven (`aven-server`, `aven-agent`, the `aven` CLI and the embedded dashboard) is licensed under AGPL-3.0-only (see `LICENSE`). It includes the third-party software below, each under its own license. The full license texts are in the linked repositories; the SIL Open Font License text for the bundled fonts is reproduced at the end.

Regenerate this file with `make notices` when dependencies change.

## Go modules (compiled into the binaries)

| Module | License | Source |
| --- | --- | --- |
| `code.dny.dev/ssrf` | MIT | https://github.com/daenney/ssrf/blob/v0.3.0/LICENSE |
| `github.com/BurntSushi/toml` | MIT | https://github.com/BurntSushi/toml/blob/v1.6.0/COPYING |
| `github.com/beevik/etree` | BSD-2-Clause | https://github.com/beevik/etree/blob/v1.8.1/LICENSE |
| `github.com/coder/websocket` | ISC | https://github.com/coder/websocket/blob/v1.8.17/LICENSE.txt |
| `github.com/compose-spec/compose-go/v2` | Apache-2.0 | https://github.com/compose-spec/compose-go/blob/v2.18.0/LICENSE |
| `github.com/compose-spec/compose-go/v2/dotenv` | MIT | https://github.com/compose-spec/compose-go/blob/v2.18.0/dotenv/LICENSE |
| `github.com/crewjam/saml` | BSD-2-Clause | https://github.com/crewjam/saml/blob/v0.6.5/LICENSE |
| `github.com/davecgh/go-spew/spew` | ISC | https://github.com/davecgh/go-spew/blob/v1.1.1/LICENSE |
| `github.com/distribution/reference` | Apache-2.0 | https://github.com/distribution/reference/blob/v0.5.0/LICENSE |
| `github.com/docker/go-connections/nat` | Apache-2.0 | https://github.com/docker/go-connections/blob/v0.4.0/LICENSE |
| `github.com/dustin/go-humanize` | MIT | https://github.com/dustin/go-humanize/blob/v1.1.0/LICENSE |
| `github.com/emicklei/go-restful/v3` | MIT | https://github.com/emicklei/go-restful/blob/v3.12.2/LICENSE |
| `github.com/fxamacker/cbor/v2` | MIT | https://github.com/fxamacker/cbor/blob/v2.9.4/LICENSE |
| `github.com/go-logr/logr` | Apache-2.0 | https://github.com/go-logr/logr/blob/v1.4.3/LICENSE |
| `github.com/go-openapi/jsonpointer` | Apache-2.0 | https://github.com/go-openapi/jsonpointer/blob/v0.21.0/LICENSE |
| `github.com/go-openapi/jsonreference` | Apache-2.0 | https://github.com/go-openapi/jsonreference/blob/v0.20.2/LICENSE |
| `github.com/go-openapi/swag` | Apache-2.0 | https://github.com/go-openapi/swag/blob/v0.23.0/LICENSE |
| `github.com/go-viper/mapstructure/v2` | MIT | https://github.com/go-viper/mapstructure/blob/v2.5.0/LICENSE |
| `github.com/go-webauthn/webauthn` | BSD-3-Clause | https://github.com/go-webauthn/webauthn/blob/v0.18.2/LICENSE |
| `github.com/go-webauthn/x/crypto/secp256k1` | ISC | https://github.com/go-webauthn/x/blob/v0.3.1/crypto/secp256k1/LICENSE |
| `github.com/go-webauthn/x/encoding/asn1` | BSD-3-Clause | https://github.com/go-webauthn/x/blob/v0.3.1/LICENSE |
| `github.com/go-webauthn/x/revoke` | BSD-2-Clause | https://github.com/go-webauthn/x/blob/v0.3.1/revoke/LICENSE |
| `github.com/golang-jwt/jwt/v5` | MIT | https://github.com/golang-jwt/jwt/blob/v5.4.0/LICENSE |
| `github.com/google/gnostic-models` | Apache-2.0 | https://github.com/google/gnostic-models/blob/v0.7.0/LICENSE |
| `github.com/google/go-tpm` | Apache-2.0 | https://github.com/google/go-tpm/blob/v0.9.8/LICENSE |
| `github.com/google/uuid` | BSD-3-Clause | https://github.com/google/uuid/blob/v1.6.0/LICENSE |
| `github.com/gorilla/websocket` | BSD-2-Clause | https://github.com/gorilla/websocket/blob/e064f32e3674/LICENSE |
| `github.com/graphql-go/graphql` | MIT | https://github.com/graphql-go/graphql/blob/v0.8.1/LICENSE |
| `github.com/jonboulle/clockwork` | Apache-2.0 | https://github.com/jonboulle/clockwork/blob/v0.5.0/LICENSE |
| `github.com/josharian/intern` | MIT | https://github.com/josharian/intern/blob/v1.0.0/license.md |
| `github.com/json-iterator/go` | MIT | https://github.com/json-iterator/go/blob/v1.1.12/LICENSE |
| `github.com/klauspost/compress` | Apache-2.0 | https://github.com/klauspost/compress/blob/v1.21.0/LICENSE |
| `github.com/klauspost/compress` | BSD-3-Clause | https://github.com/klauspost/compress/blob/v1.21.0/LICENSE |
| `github.com/klauspost/compress` | MIT | https://github.com/klauspost/compress/blob/v1.21.0/LICENSE |
| `github.com/klauspost/compress/internal/snapref` | BSD-3-Clause | https://github.com/klauspost/compress/blob/v1.21.0/internal/snapref/LICENSE |
| `github.com/klauspost/compress/zstd/internal/xxhash` | MIT | https://github.com/klauspost/compress/blob/v1.21.0/zstd/internal/xxhash/LICENSE.txt |
| `github.com/mailru/easyjson` | MIT | https://github.com/mailru/easyjson/blob/v0.7.7/LICENSE |
| `github.com/mattn/go-shellwords` | MIT | https://github.com/mattn/go-shellwords/blob/v1.0.12/LICENSE |
| `github.com/miekg/dns` | BSD-3-Clause | https://github.com/miekg/dns/blob/v1.1.63/LICENSE |
| `github.com/moby/spdystream` | Apache-2.0 | https://github.com/moby/spdystream/blob/v0.5.0/LICENSE |
| `github.com/modern-go/concurrent` | Apache-2.0 | https://github.com/modern-go/concurrent/blob/bacd9c7ef1dd/LICENSE |
| `github.com/modern-go/reflect2` | Apache-2.0 | https://github.com/modern-go/reflect2/blob/35a7c28c31ee/LICENSE |
| `github.com/munnerz/goautoneg` | BSD-3-Clause | https://github.com/munnerz/goautoneg/blob/a7dc8b61c822/LICENSE |
| `github.com/mxk/go-flowrate/flowrate` | BSD-3-Clause | https://github.com/mxk/go-flowrate/blob/cca7078d478f/LICENSE |
| `github.com/opencontainers/go-digest` | Apache-2.0 | https://github.com/opencontainers/go-digest/blob/v1.0.0/LICENSE |
| `github.com/philhofer/fwd` | MIT | https://github.com/philhofer/fwd/blob/v1.2.0/LICENSE.md |
| `github.com/pmezard/go-difflib/difflib` | BSD-3-Clause | https://github.com/pmezard/go-difflib/blob/v1.0.0/LICENSE |
| `github.com/remyoudompheng/bigfft` | BSD-3-Clause | https://github.com/remyoudompheng/bigfft/blob/24d4a6f8daec/LICENSE |
| `github.com/russellhaering/goxmldsig` | Apache-2.0 | https://github.com/russellhaering/goxmldsig/blob/v1.6.1/LICENSE |
| `github.com/santhosh-tekuri/jsonschema/v6` | Apache-2.0 | https://github.com/santhosh-tekuri/jsonschema/blob/v6.0.1/LICENSE |
| `github.com/sirupsen/logrus` | MIT | https://github.com/sirupsen/logrus/blob/v1.10.2/LICENSE |
| `github.com/tinylib/msgp/msgp` | MIT | https://github.com/tinylib/msgp/blob/v1.6.4/LICENSE |
| `github.com/x448/float16` | MIT | https://github.com/x448/float16/blob/v0.8.4/LICENSE |
| `github.com/xhit/go-str2duration/v2` | BSD-3-Clause | https://github.com/xhit/go-str2duration/blob/v2.1.0/LICENSE |
| `go.yaml.in/yaml/v2` | Apache-2.0 | https://github.com/yaml/go-yaml/blob/v2.4.3/LICENSE |
| `go.yaml.in/yaml/v3` | MIT | https://github.com/yaml/go-yaml/blob/v3.0.5/LICENSE |
| `go.yaml.in/yaml/v4` | Apache-2.0 | https://github.com/yaml/go-yaml/blob/v4.0.0/LICENSE |
| `golang.org/x/crypto` | BSD-3-Clause | https://cs.opensource.google/go/x/crypto/+/v0.62.0:LICENSE |
| `golang.org/x/net` | BSD-3-Clause | https://cs.opensource.google/go/x/net/+/v0.65.0:LICENSE |
| `golang.org/x/oauth2` | BSD-3-Clause | https://cs.opensource.google/go/x/oauth2/+/v0.30.0:LICENSE |
| `golang.org/x/sync` | BSD-3-Clause | https://cs.opensource.google/go/x/sync/+/v0.25.0:LICENSE |
| `golang.org/x/sys` | BSD-3-Clause | https://cs.opensource.google/go/x/sys/+/v0.51.0:LICENSE |
| `golang.org/x/term` | BSD-3-Clause | https://cs.opensource.google/go/x/term/+/v0.49.0:LICENSE |
| `golang.org/x/text` | BSD-3-Clause | https://cs.opensource.google/go/x/text/+/v0.45.0:LICENSE |
| `golang.org/x/time/rate` | BSD-3-Clause | https://cs.opensource.google/go/x/time/+/v0.9.0:LICENSE |
| `google.golang.org/protobuf` | BSD-3-Clause | https://github.com/protocolbuffers/protobuf-go/blob/v1.36.8/LICENSE |
| `gopkg.in/evanphx/json-patch.v4` | BSD-3-Clause | https://github.com/evanphx/json-patch/blob/v4.13.0/LICENSE |
| `gopkg.in/inf.v0` | BSD-3-Clause | https://github.com/go-inf/inf/blob/v0.9.1/LICENSE |
| `gopkg.in/yaml.v3` | MIT | https://github.com/go-yaml/yaml/blob/v3.0.1/LICENSE |
| `k8s.io/api` | Apache-2.0 | https://github.com/kubernetes/api/blob/v0.35.3/LICENSE |
| `k8s.io/apimachinery/pkg` | Apache-2.0 | https://github.com/kubernetes/apimachinery/blob/v0.35.3/LICENSE |
| `k8s.io/apimachinery/third_party/forked/golang` | BSD-3-Clause | https://github.com/kubernetes/apimachinery/blob/v0.35.3/third_party/forked/golang/LICENSE |
| `k8s.io/client-go` | Apache-2.0 | https://github.com/kubernetes/client-go/blob/v0.35.3/LICENSE |
| `k8s.io/klog/v2` | Apache-2.0 | https://github.com/kubernetes/klog/blob/v2.130.1/LICENSE |
| `k8s.io/kube-openapi/pkg` | Apache-2.0 | https://github.com/kubernetes/kube-openapi/blob/589584f1c912/LICENSE |
| `k8s.io/kube-openapi/pkg/internal/third_party/go-json-experiment/json` | BSD-3-Clause | https://github.com/kubernetes/kube-openapi/blob/589584f1c912/pkg/internal/third_party/go-json-experiment/json/LICENSE |
| `k8s.io/kube-openapi/pkg/validation/spec` | Apache-2.0 | https://github.com/kubernetes/kube-openapi/blob/589584f1c912/pkg/validation/spec/LICENSE |
| `k8s.io/utils` | Apache-2.0 | https://github.com/kubernetes/utils/blob/bc988d571ff4/LICENSE |
| `k8s.io/utils/internal/third_party/forked/golang/net` | BSD-3-Clause | https://github.com/kubernetes/utils/blob/bc988d571ff4/internal/third_party/forked/golang/LICENSE |
| `modernc.org/libc` | BSD-3-Clause | https://gitlab.com/cznic/libc/-/blob/v1.80.1/LICENSE |
| `modernc.org/mathutil` | BSD-3-Clause | https://gitlab.com/cznic/mathutil/-/blob/v1.7.1/LICENSE |
| `modernc.org/memory` | BSD-3-Clause | https://gitlab.com/cznic/memory/-/blob/v1.12.1/LICENSE |
| `modernc.org/sqlite` | BSD-3-Clause | https://gitlab.com/cznic/sqlite/-/blob/v1.64.0/LICENSE |
| `sigs.k8s.io/json` | Apache-2.0 | https://github.com/kubernetes-sigs/json/blob/2d320260d730/LICENSE |
| `sigs.k8s.io/json` | BSD-3-Clause | https://github.com/kubernetes-sigs/json/blob/2d320260d730/LICENSE |
| `sigs.k8s.io/randfill` | Apache-2.0 | https://github.com/kubernetes-sigs/randfill/blob/v1.0.0/LICENSE |
| `sigs.k8s.io/structured-merge-diff/v6` | Apache-2.0 | https://github.com/kubernetes-sigs/structured-merge-diff/blob/v6.3.0/LICENSE |
| `sigs.k8s.io/yaml` | Apache-2.0 | https://github.com/kubernetes-sigs/yaml/blob/v1.6.0/LICENSE |
| `sigs.k8s.io/yaml` | BSD-3-Clause | https://github.com/kubernetes-sigs/yaml/blob/v1.6.0/LICENSE |
| `sigs.k8s.io/yaml` | MIT | https://github.com/kubernetes-sigs/yaml/blob/v1.6.0/LICENSE |

## JavaScript packages (bundled into the dashboard)

| Package | License | Source |
| --- | --- | --- |
| `@fontsource-variable/inter@5.3.2` | OFL-1.1 | https://github.com/fontsource/font-files |
| `@fontsource-variable/jetbrains-mono@5.3.1` | OFL-1.1 | https://github.com/fontsource/font-files |
| `@img/colour@1.1.0` | MIT | https://github.com/lovell/colour |
| `@img/sharp-libvips-linux-x64@1.3.5` | LGPL-3.0-or-later | https://github.com/lovell/sharp-libvips |
| `@img/sharp-linux-x64@0.35.6` | Apache-2.0 | https://github.com/lovell/sharp |
| `@next/env@16.5.3` | MIT | https://github.com/vercel/next.js |
| `@next/safe-image-optimization-linux-x64-gnu@0.0.5` | MIT | https://github.com/vercel-labs/next-safe-image-optimization |
| `@next/safe-image-optimization@0.0.5` | MIT | https://github.com/vercel-labs/next-safe-image-optimization |
| `@next/swc-linux-x64-gnu@16.5.3` | MIT | https://github.com/vercel/next.js |
| `@swc/helpers@0.5.24` | Apache-2.0 | https://github.com/swc-project/swc |
| `@tanstack/query-core@5.108.9` | MIT | https://github.com/TanStack/query |
| `@tanstack/react-query@5.108.9` | MIT | https://github.com/TanStack/query |
| `@types/react@19.3.4` | MIT | https://github.com/DefinitelyTyped/DefinitelyTyped |
| `baseline-browser-mapping@2.11.29` | Apache-2.0 | https://github.com/web-platform-dx/baseline-browser-mapping |
| `caniuse-lite@1.0.30001816` | CC-BY-4.0 | https://github.com/browserslist/caniuse-lite |
| `client-only@0.0.1` | MIT |  |
| `csstype@3.2.3` | MIT | https://github.com/frenic/csstype |
| `detect-libc@2.1.2` | Apache-2.0 | https://github.com/lovell/detect-libc |
| `lucide-react@1.96.0` | ISC | https://github.com/lucide-icons/lucide |
| `nanoid@3.3.20` | MIT | https://github.com/ai/nanoid |
| `next@16.5.3` | MIT | https://github.com/vercel/next.js |
| `picocolors@1.1.1` | ISC | https://github.com/alexeyraspopov/picocolors |
| `postcss@8.5.23` | MIT | https://github.com/postcss/postcss |
| `pretendard@1.3.9` | OFL-1.1 | https://github.com/orioncactus/pretendard |
| `react-dom@19.3.1` | MIT | https://github.com/react/react |
| `react@19.3.1` | MIT | https://github.com/react/react |
| `scheduler@0.28.0` | MIT | https://github.com/react/react |
| `semver@7.8.6` | ISC | https://github.com/npm/node-semver |
| `sharp@0.35.6` | Apache-2.0 | https://github.com/lovell/sharp |
| `simple-icons@16.41.0` | CC0-1.0 | https://github.com/simple-icons/simple-icons |
| `source-map-js@1.2.2` | BSD-3-Clause | https://github.com/7rulnik/source-map-js |
| `styled-jsx@5.1.6` | MIT | https://github.com/vercel/styled-jsx |

Build-time only (not shipped): `caniuse-lite` (CC-BY-4.0) through browserslist, and `sharp`/libvips (LGPL-3.0-or-later), which Next.js installs but the static export does not use.

## Fonts

Inter, JetBrains Mono and Pretendard are bundled through `@fontsource-variable/inter`, `@fontsource-variable/jetbrains-mono` and `pretendard` under the SIL Open Font License 1.1.

- Copyright 2016 The Inter Project Authors (https://github.com/rsms/inter) Inter-Italic[opsz,wght].ttf: Copyright 2016 The Inter Project Authors (https://github.com/rsms/inter)
- Copyright 2020 The JetBrains Mono Project Authors (https://github.com/JetBrains/JetBrainsMono) JetBrainsMono-Italic[wght].ttf: Copyright 2020 The JetBrains Mono Project Authors (https://github.com/JetBrains/JetBrainsMono)
- Copyright (c) 2021, Kil Hyung-jin (https://github.com/orioncactus/pretendard),
- with Reserved Font Name Pretendard.

```text
This Font Software is licensed under the SIL Open Font License, Version 1.1.
This license is copied below, and is also available with a FAQ at:
http://scripts.sil.org/OFL


-----------------------------------------------------------
SIL OPEN FONT LICENSE Version 1.1 - 26 February 2007
-----------------------------------------------------------

PREAMBLE
The goals of the Open Font License (OFL) are to stimulate worldwide
development of collaborative font projects, to support the font creation
efforts of academic and linguistic communities, and to provide a free and
open framework in which fonts may be shared and improved in partnership
with others.

The OFL allows the licensed fonts to be used, studied, modified and
redistributed freely as long as they are not sold by themselves. The
fonts, including any derivative works, can be bundled, embedded,
redistributed and/or sold with any software provided that any reserved
names are not used by derivative works. The fonts and derivatives,
however, cannot be released under any other type of license. The
requirement for fonts to remain under this license does not apply
to any document created using the fonts or their derivatives.

DEFINITIONS
"Font Software" refers to the set of files released by the Copyright
Holder(s) under this license and clearly marked as such. This may
include source files, build scripts and documentation.

"Reserved Font Name" refers to any names specified as such after the
copyright statement(s).

"Original Version" refers to the collection of Font Software components as
distributed by the Copyright Holder(s).

"Modified Version" refers to any derivative made by adding to, deleting,
or substituting -- in part or in whole -- any of the components of the
Original Version, by changing formats or by porting the Font Software to a
new environment.

"Author" refers to any designer, engineer, programmer, technical
writer or other person who contributed to the Font Software.

PERMISSION & CONDITIONS
Permission is hereby granted, free of charge, to any person obtaining
a copy of the Font Software, to use, study, copy, merge, embed, modify,
redistribute, and sell modified and unmodified copies of the Font
Software, subject to the following conditions:

1) Neither the Font Software nor any of its individual components,
in Original or Modified Versions, may be sold by itself.

2) Original or Modified Versions of the Font Software may be bundled,
redistributed and/or sold with any software, provided that each copy
contains the above copyright notice and this license. These can be
included either as stand-alone text files, human-readable headers or
in the appropriate machine-readable metadata fields within text or
binary files as long as those fields can be easily viewed by the user.

3) No Modified Version of the Font Software may use the Reserved Font
Name(s) unless explicit written permission is granted by the corresponding
Copyright Holder. This restriction only applies to the primary font name as
presented to the users.

4) The name(s) of the Copyright Holder(s) or the Author(s) of the Font
Software shall not be used to promote, endorse or advertise any
Modified Version, except to acknowledge the contribution(s) of the
Copyright Holder(s) and the Author(s) or with their explicit written
permission.

5) The Font Software, modified or unmodified, in part or in whole,
must be distributed entirely under this license, and must not be
distributed under any other license. The requirement for fonts to
remain under this license does not apply to any document created
using the Font Software.

TERMINATION
This license becomes null and void if any of the above conditions are
not met.

DISCLAIMER
THE FONT SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO ANY WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT
OF COPYRIGHT, PATENT, TRADEMARK, OR OTHER RIGHT. IN NO EVENT SHALL THE
COPYRIGHT HOLDER BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
INCLUDING ANY GENERAL, SPECIAL, INDIRECT, INCIDENTAL, OR CONSEQUENTIAL
DAMAGES, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
FROM, OUT OF THE USE OR INABILITY TO USE THE FONT SOFTWARE OR FROM
OTHER DEALINGS IN THE FONT SOFTWARE.
```
