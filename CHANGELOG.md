# Changelog

All notable changes to this project will be documented in this file. See [standard-version](https://github.com/conventional-changelog/standard-version) for commit guidelines.

### [1.20.1](https://github.com/unkn0wn-root/resterm/compare/v1.20.0...v1.20.1) (2026-12-28)


### Bug Fixes

* **apply:** read keys in the same order on every run ([61f0ee0](https://github.com/unkn0wn-root/resterm/commit/61f0ee01d3b98d8a7d9d19cec474c933f502357b))
* **apply:** send the last value of a Host or User-Agent list ([0ef5aa5](https://github.com/unkn0wn-root/resterm/commit/0ef5aa5802c378ea1eb6f12c085e5b09a6e597b5))
* **auth:** read a dash in an option name as an underscore ([8e75689](https://github.com/unkn0wn-root/resterm/commit/8e75689bf1bebf9fb4f4b0a15d15608e8a7bff7e))
* **auth:** say what a rejected [@auth](https://github.com/auth) line is missing ([0043d66](https://github.com/unkn0wn-root/resterm/commit/0043d66200955369be6cbb55ec95a36283d0c862))
* **capture:** keep reading until an expression closes ([4441f15](https://github.com/unkn0wn-root/resterm/commit/4441f15dd6547b385d59d83df3be9d9488c7da6f))
* **curl:** import a urlencoded name that starts with @ ([2a1101e](https://github.com/unkn0wn-root/resterm/commit/2a1101ec452243de973284eeb850ce53335a5db1))
* **curl:** join and label data the way curl does ([54a7fb7](https://github.com/unkn0wn-root/resterm/commit/54a7fb7628569948f5b70ae7643d09c56ffc48dd))
* **curl:** keep the value out of the second URL error ([910d1a1](https://github.com/unkn0wn-root/resterm/commit/910d1a125c325703891104a650e1f19c79621be2))
* **curl:** refuse a body that a request file would change ([aea0ba0](https://github.com/unkn0wn-root/resterm/commit/aea0ba00138349107dd9a6e6d0d2600829b8c553))
* **diag:** print repeated errors once [RST-479] ([#557](https://github.com/unkn0wn-root/resterm/issues/557)) ([798e109](https://github.com/unkn0wn-root/resterm/commit/798e109a98d93856300af8de06899b163fed64ee))
* **directive:** keep closed placeholders whole when splitting fields ([e40cd3b](https://github.com/unkn0wn-root/resterm/commit/e40cd3bf27686e00ae48082bb09e71aa2b2ef5e9))
* **graphql:** keep only the query or variables that are sent ([70242a7](https://github.com/unkn0wn-root/resterm/commit/70242a70b8378f3ade537f318ee03ee9c8105e43))
* **grpc:** give response JSON the same spacing in every build ([eeb52b7](https://github.com/unkn0wn-root/resterm/commit/eeb52b79c16b6206285a3da6af30666848f75e2e))
* **history:** keep body options for GraphQL, gRPC and WebSocket ([badcdc6](https://github.com/unkn0wn-root/resterm/commit/badcdc6b53da39444dd18fe5c21b6a9f3499192d))
* **history:** keep GraphQL file references when the body is inline ([6d26789](https://github.com/unkn0wn-root/resterm/commit/6d26789094fa4e92f1e46b30e2730ea2b22e53ac))
* **http:** escape the query of a followed redirect ([21d4dbf](https://github.com/unkn0wn-root/resterm/commit/21d4dbf953cccae540a7b1222e6de85a5f592ccf))
* **oauth:** keep the value out of the unsupported grant error ([ab7bc34](https://github.com/unkn0wn-root/resterm/commit/ab7bc349d84cad6b91a1557762b3d268cc070465))
* **oauth:** refuse an unknown client_auth ([2c22c66](https://github.com/unkn0wn-root/resterm/commit/2c22c66fd6e8d0a4306b28aa928f9e102fa3bda4))
* **oauth:** refuse an unknown grant before any request ([96ffda9](https://github.com/unkn0wn-root/resterm/commit/96ffda9ec51070169df3b27e9a5378f9840ab067))
* **parser,rts:** refuse dropped request lines and fix time.parse [RST-476] ([#553](https://github.com/unkn0wn-root/resterm/issues/553)) ([7c8f39a](https://github.com/unkn0wn-root/resterm/commit/7c8f39a5ea309717ff1f43079b2ef566bf2f344b))
* **parser:** do not quote lines that can hold a secret in errors ([7d8c96b](https://github.com/unkn0wn-root/resterm/commit/7d8c96bff3fc6596152b80c97b77bc2fd7d9a83b))
* **parser:** do not quote the line of an unclosed comment ([d3a48bf](https://github.com/unkn0wn-root/resterm/commit/d3a48bff2fa6ab40e86fd54cabb87fabcef97d18))
* **parser:** keep [@name](https://github.com/name) < file lines as text when includes are off ([ffcd9f7](https://github.com/unkn0wn-root/resterm/commit/ffcd9f7add58e8812cbbfb9f2d760068b24db0bf))
* **parser:** keep the spaces inside a request URL ([f0d64d4](https://github.com/unkn0wn-root/resterm/commit/f0d64d44db03c7d71c62021d4bd78359fffd5b17))
* **parser:** mask declared secrets in every parse error ([2c17b4d](https://github.com/unkn0wn-root/resterm/commit/2c17b4d62877f10ed1ebb82ce9cabc88406bada2))
* **parser:** report a block comment that is never closed ([56ce84e](https://github.com/unkn0wn-root/resterm/commit/56ce84e18d3d2d1fbc4718e0070c87498d0d2c6a))
* **parser:** send variable lines when includes are off ([d02fc6e](https://github.com/unkn0wn-root/resterm/commit/d02fc6e59515ba47f61c774d59674afb35f8f908))
* **parser:** skip a byte order mark at the start of a file ([920bf03](https://github.com/unkn0wn-root/resterm/commit/920bf03d2a4b4f15d2d4751e5f5ce79e42719a8a))
* **parser:** warn when a body has both text and a file ([f3659fa](https://github.com/unkn0wn-root/resterm/commit/f3659fa70710af44dba768ce0cada81fae97fdcd))
* **proxy:** do not print an invalid proxy URL in errors ([7a8f1c5](https://github.com/unkn0wn-root/resterm/commit/7a8f1c58e41c3947c1783abf3c699f880a0121dd))
* **restwriter:** keep the value out of the line break error ([6d7c6a6](https://github.com/unkn0wn-root/resterm/commit/6d7c6a6500fafd31245f746de1965361f0eb0f0d))
* **rts:** write a space as %20 in url.encode ([01c2935](https://github.com/unkn0wn-root/resterm/commit/01c2935faa1f989b341320765d868847f6c26fd8))
* **run:** use the tunnel exit code for all protocols and Kubernetes [RST-477] ([#554](https://github.com/unkn0wn-root/resterm/issues/554)) ([9e0930e](https://github.com/unkn0wn-root/resterm/commit/9e0930e0aa6d35d29d7395caf45a7cf4987cd336))
* **script:** keep file headers when a script adds one ([4762aff](https://github.com/unkn0wn-root/resterm/commit/4762affbaa1c1c1607177d9c96e2522a1c1b7ce8))
* **ssh:** refuse loose words and keep values out of option errors ([0084705](https://github.com/unkn0wn-root/resterm/commit/00847052fa1515743538d64a4056991bd2ae1d9b))
* **template:** allow } inside an expression ([0dfb6a8](https://github.com/unkn0wn-root/resterm/commit/0dfb6a81434fda6384436a3fcb2b7a255aeaebe5))

## [1.20.0](https://github.com/unkn0wn-root/resterm/compare/v1.19.0...v1.20.0) (2026-12-22)


### Features

* **body:** add [@body](https://github.com/body) includes directive to control [@path](https://github.com/path) file includes ([b433735](https://github.com/unkn0wn-root/resterm/commit/b433735cea9666500c67514871f5f997c84fb3b4))
* **http:** add [@body](https://github.com/body) trailing-newline option and warn on unterminated NDJSON ([6a46bcd](https://github.com/unkn0wn-root/resterm/commit/6a46bcd44f1b5c79c0a8b9f1b3000c0687172d3a))
* **http:** auto-terminate inline NDJSON bodies with trailing LF ([4497494](https://github.com/unkn0wn-root/resterm/commit/4497494cc75104ffc3efffc163daa0a406e6f92d))
* **parser:** support key=value and multi-option [@body](https://github.com/body) directives ([fe74fe3](https://github.com/unkn0wn-root/resterm/commit/fe74fe3d60dc1429976699e3f5c3678bc5ea0bd0))


### Bug Fixes

* **auth,directive:** support empty and quoted credentials in [@auth](https://github.com/auth) basic/digest ([302f810](https://github.com/unkn0wn-root/resterm/commit/302f81084ff131a67e40d859f9f5bbd28e0ca932))
* **cli:** write raw binary response bytes for run --body ([fd46e9c](https://github.com/unkn0wn-root/resterm/commit/fd46e9cc0afbe4e6e859b1e4b6792f6ea9fb4c99))
* **collection:** block symlinked and aliased environment files during export ([495121d](https://github.com/unkn0wn-root/resterm/commit/495121d5885e5df3682be8fd2f0b071571ef3642))
* **collection:** bundle json.file() data and never copy env files ([33510a2](https://github.com/unkn0wn-root/resterm/commit/33510a2ebcfc2c2a56694511c62319bd55b71318))
* **collection:** classify missing and invalid file paths as filesystem errors ([2af8b65](https://github.com/unkn0wn-root/resterm/commit/2af8b6509680fa6482c93f4dd03bf7029ef0d4fe))
* **collection:** preserve context error when env scan is canceled ([1363ad9](https://github.com/unkn0wn-root/resterm/commit/1363ad9572d30035e955c71ca051a9c05bc83152))
* **collection:** reserve manifest.json from collection payloads ([4ef0234](https://github.com/unkn0wn-root/resterm/commit/4ef02347d9fe90e786cd08e788b4bc1daf7d3328))
* **collection:** walk workspace for env aliases and harden symlink resolution ([8e0ee48](https://github.com/unkn0wn-root/resterm/commit/8e0ee48c78243000da8d9a04abaf1d4cd064e67e))
* **collection:** warn instead of failing on dynamic body includes ([dc56c9f](https://github.com/unkn0wn-root/resterm/commit/dc56c9f6bd888f22287add5849ea3d16bfed1548))
* **curl,body,directive:** close multipart header injection, urlencode, and lexer edge cases ([93e5af2](https://github.com/unkn0wn-root/resterm/commit/93e5af23dac8d63341690461d208084d009c477c))
* **curl:** end a quoted argument at shell syntax ([c498b67](https://github.com/unkn0wn-root/resterm/commit/c498b6714e90011aa1f1478459c879acbdcee361))
* **curl:** fix -F, --form-string, --data-urlencode, -u, and double-quote escapes ([6b43d24](https://github.com/unkn0wn-root/resterm/commit/6b43d243044d6968cb7b5dc0c3806b2148b41dca))
* **curl:** keep shell text out of the imported request ([71db650](https://github.com/unkn0wn-root/resterm/commit/71db650860d84a2cf8b56472bc4db023f7409ec7))
* **curl:** preserve exact inline NDJSON payloads across all data flags ([c390cbd](https://github.com/unkn0wn-root/resterm/commit/c390cbd299c5d82461118370b6a63906a0d45011))
* **curl:** read a redirect after a line continuation ([5ad61ad](https://github.com/unkn0wn-root/resterm/commit/5ad61ad4b4d6213bfafbc6cd0e198d79db77ba40))
* **diag,run:** track active cycle ancestors and harden save-failure handling ([b9cb024](https://github.com/unkn0wn-root/resterm/commit/b9cb024ff4cf95ef92cdf61f8198de929340fcbd))
* **diag:** report local TLS errors as tls ([a1d663a](https://github.com/unkn0wn-root/resterm/commit/a1d663a1ab466554066d29c5c2d535b9ec3f1042))
* **diag:** show the cause of every joined error ([f9f8dda](https://github.com/unkn0wn-root/resterm/commit/f9f8dda10e3a36313528554b46a0c3e0f0eb4aa0))
* **diag:** stop a crash on errors that cannot be compared ([ffd1df9](https://github.com/unkn0wn-root/resterm/commit/ffd1df93f5d965a7833435381bc8847a3df8d89d))
* **engine,scripts:** normalize stream JSON numbers across captures, gRPC, and JS ([5742554](https://github.com/unkn0wn-root/resterm/commit/574255488c173ee649ae4b30577d82505c27c597))
* **engine:** report interactive websocket errors per request instead of aborting runs ([1f734cd](https://github.com/unkn0wn-root/resterm/commit/1f734cdf1c3b70a7827d8e9811308485e946d1d9))
* **grpc:** count every message of a stream ([ce80638](https://github.com/unkn0wn-root/resterm/commit/ce806389aa84ca7760ae6edbd07faf529f3ceb1d))
* **grpc:** show the status when the server ends a call early ([526d8df](https://github.com/unkn0wn-root/resterm/commit/526d8df302b24f098af7db18e5521f28ec3d8977))
* **grpc:** update the library to refuse a message cut in its prefix ([058adcf](https://github.com/unkn0wn-root/resterm/commit/058adcf2cdc076725118ac3d2d2a22ecf75dec97))
* **history/sqlite:** avoid write lock in MigrateJSON when legacy file is absent ([45a6fcf](https://github.com/unkn0wn-root/resterm/commit/45a6fcfb7537077e04ee6c948ecccbeb04187753))
* **history/sqlite:** serialize schema migrations and WAL cold start ([0f1e4a3](https://github.com/unkn0wn-root/resterm/commit/0f1e4a3d66b90e86075295cbfa69cbce9d6e9382))
* **http:** percent-encode spaces and non-ASCII characters in queries ([757c357](https://github.com/unkn0wn-root/resterm/commit/757c357c772b63ae4d346e78b01f8275e359f8f7))
* **oauth:** require client_id before asking for a token ([b5a85ae](https://github.com/unkn0wn-root/resterm/commit/b5a85ae5bf5bba7260e49cb252025300116fcb33))
* **openapi:** handle explicit YAML mapping keys during discovery ([f140058](https://github.com/unkn0wn-root/resterm/commit/f140058908a5d8cd65c6b38cbf7b4318130515d9))
* **openapi:** memoize visited nodes in YAML merge-key lookup ([7113085](https://github.com/unkn0wn-root/resterm/commit/71130856ae0e0feaa4a82852013df4d257a35b55))
* **openapi:** preserve shared merge sequence precedence and handle commented root props and quoted keys ([b9cf58f](https://github.com/unkn0wn-root/resterm/commit/b9cf58f954e4fec461764657ca4423c2b932672d))
* **openapi:** read spec titles in any YAML form during discovery ([19a38c6](https://github.com/unkn0wn-root/resterm/commit/19a38c6b052a2bd9aaa06c2b80a22871173d36db))
* **openapi:** skip full YAML decode for non-mapping files during discovery ([7605aef](https://github.com/unkn0wn-root/resterm/commit/7605aef1c7b19bdd0394cecd03a46ccbf486d7f9))
* **openapi:** skip mock examples that hold only line breaks ([59ab2d2](https://github.com/unkn0wn-root/resterm/commit/59ab2d228d7ce33baec299a298cf7b130d765d6a))
* **parser:** refuse invalid [@trace](https://github.com/trace) values ([eb842c7](https://github.com/unkn0wn-root/resterm/commit/eb842c737b176eb0916c2b0998ff9f73f890381b))
* **parser:** reject [@trace](https://github.com/trace) with an invalid value ([04ecf60](https://github.com/unkn0wn-root/resterm/commit/04ecf60b7d892315c76c2bfcf028cf43e7b82278))
* **parser:** treat one blank line before ### or end of file as spacing ([db68ecb](https://github.com/unkn0wn-root/resterm/commit/db68ecb5b9cb23b1474ffff27fef24317fe26964))
* **parser:** warn on JSON Lines types and reword the NDJSON warning ([c20043e](https://github.com/unkn0wn-root/resterm/commit/c20043e607cfaa7937c63137ad20ed9671470a03))
* **recorder:** stop cutting off responses while the upload is still open ([0fd5eb9](https://github.com/unkn0wn-root/resterm/commit/0fd5eb91ca3e26274830b51376080b95b384fd9a))
* **redact:** bound percent-decoded needles to percent-escaped spans ([223a69f](https://github.com/unkn0wn-root/resterm/commit/223a69fa7123c19dbe0238bd3410b7cb4384e94d))
* **redact:** mask the decoded form of long URL-encoded secrets ([62c408c](https://github.com/unkn0wn-root/resterm/commit/62c408ca916f779a4b642ca04019b81897c3196b))
* **restwriter:** clarify line-break-only mock body error and expand tests ([239646d](https://github.com/unkn0wn-root/resterm/commit/239646dd6271faff577eccd009c77bb714ca27a5))
* **rts:** enforce exact large-integer invariants across equality, ordering, stdlib, and JSON decode ([96fa6aa](https://github.com/unkn0wn-root/resterm/commit/96fa6aa464431ff718bdf0613a4b906ebe53e8f7))
* **rtshost:** preserve exact large integers in stream events, host ints, and catalog ([a2fe1a7](https://github.com/unkn0wn-root/resterm/commit/a2fe1a7c3eaebd961948231af81a9e7174d3cb9d))
* **rts:** keep every digit of large integers ([8a74f07](https://github.com/unkn0wn-root/resterm/commit/8a74f07c105196afb8c0afed97058a25963e9593))
* **rts:** preserve math.Min/Max Inf/NaN semantics and exact int bounds ([ddf4d2d](https://github.com/unkn0wn-root/resterm/commit/ddf4d2da822d563bf761ceff0cafa58362c58e3f))
* **run:** keep the report when saving fails ([5033385](https://github.com/unkn0wn-root/resterm/commit/50333853011c7c9a1703b12008bbc5d37a1c3bbe))
* **runner:** return history persistence errors so run --history exits 25 ([684459a](https://github.com/unkn0wn-root/resterm/commit/684459afb3dd854c8b5c3975adfce487c02d7842))
* **runview:** preserve binary MIME types and whitespace-only bodies in --body ([9d9ba73](https://github.com/unkn0wn-root/resterm/commit/9d9ba730c4881a4f096a91285cf552363d42a13b))
* **vars:** generate [@const](https://github.com/const) dynamic helpers once per document ([b6b706d](https://github.com/unkn0wn-root/resterm/commit/b6b706db9013bdfdd0a2be5ee2f96df408dea8a4))
* **vars:** reject unknown environment names when no environments are defined ([b178e3d](https://github.com/unkn0wn-root/resterm/commit/b178e3d5a1a326c6bd8ef895913a198a39b9c48c))
* **vars:** show global writes to later reads in the same request ([57677a9](https://github.com/unkn0wn-root/resterm/commit/57677a995ae2c6a6a975245ca3e6092ac4e84898))
* **websocket:** keep every message of a fast burst ([0bf315a](https://github.com/unkn0wn-root/resterm/commit/0bf315a7a1ee31d1ea5ef84660ec70854a36d88c))
* **websocket:** keep the first write error ([ff71ab9](https://github.com/unkn0wn-root/resterm/commit/ff71ab978b2a147d985878fd09f4a41655deac99))
* **websocket:** refuse text that is not valid UTF-8 ([a346929](https://github.com/unkn0wn-root/resterm/commit/a346929ff74a67dbd3d685862d04395afa3efa47))
* **websocket:** report a broken answer to our own close ([cce9894](https://github.com/unkn0wn-root/resterm/commit/cce98948cdee6628431d65fbab25f286325e9ece))
* **websocket:** report a connection lost while closing ([91aa8ca](https://github.com/unkn0wn-root/resterm/commit/91aa8ca4015259eafd25c4e1b030fa1927adb7c2))

## [1.19.0](https://github.com/unkn0wn-root/resterm/compare/v1.18.4...v1.19.0) (2026-12-19)


### Features

* **cli:** add openapi import with filters and --split-by-tag ([5668e0c](https://github.com/unkn0wn-root/resterm/commit/5668e0cf5ddb21f2afb1998a747179f32d8f64a8))
* **cli:** add resterm openapi explore ([ef649e0](https://github.com/unkn0wn-root/resterm/commit/ef649e01092ee4456c0f8fe058dda8c03b5d740e))
* **cli:** list specs and operations as text or JSON ([f9da8eb](https://github.com/unkn0wn-root/resterm/commit/f9da8eb7b975e1aca8c5e5c88ff177cc668bcd7e))
* **fsx:** add WriteAtomicExclusive ([17e6cde](https://github.com/unkn0wn-root/resterm/commit/17e6cde7e5daeb9a41a6fe7ad16638fd372b5988))
* **help:** add an openapi help topic ([0a06a2e](https://github.com/unkn0wn-root/resterm/commit/0a06a2eb70a3d4fd377fd34f3b99db60a25abda5))
* **openapi:** add a confined filesystem for local refs ([d5c646e](https://github.com/unkn0wn-root/resterm/commit/d5c646e571b5f0e2a11c050f15e54803f003dd9b))
* **openapi:** add form, multipart and XML body encoders ([59b3619](https://github.com/unkn0wn-root/resterm/commit/59b3619395762d9374d28dc4ba8b01183d15c7f0))
* **openapi:** check all output paths before exporting by tag ([1b8c968](https://github.com/unkn0wn-root/resterm/commit/1b8c96833360b9ccd9c9a4e271db1887f108b17b))
* **openapi:** discover YAML and JSON specs in directories ([343ebb2](https://github.com/unkn0wn-root/resterm/commit/343ebb2822c9b9f0b5bbff3918c87450b9828556))
* **openapi:** filter operations by tag, method, path and ID ([69bd239](https://github.com/unkn0wn-root/resterm/commit/69bd239a3c87e238dce51437be8481bd1aa0f757))
* **openapi:** group operations by tag and avoid filename collisions ([0951b12](https://github.com/unkn0wn-root/resterm/commit/0951b1257a1bf6e460cbe0bf086f264922f8d330))
* **openapi:** handle multiple auth schemes and distinct API key names ([a6291c3](https://github.com/unkn0wn-root/resterm/commit/a6291c3b0ac6cf9f402d1d3c10c7624229fde193))
* **openapi:** import Swagger 2.0 specs ([8b49e09](https://github.com/unkn0wn-root/resterm/commit/8b49e09c9b1d62042b359678af2f4036ced81906))
* **openapi:** preserve existing requests when appending to a buffer ([da769f6](https://github.com/unkn0wn-root/resterm/commit/da769f619e7084047ec0ddea1b92aaedae1a15db))
* **openapi:** remember source headers per origin ([723441e](https://github.com/unkn0wn-root/resterm/commit/723441e5be1eb26c21c93db9466bb2d6973fe2dc))
* **openapi:** restrict custom headers to same-origin redirects ([d0c1a64](https://github.com/unkn0wn-root/resterm/commit/d0c1a6423ade6de9a971a9874cfefb9add904f8c))
* **openapi:** search folders up to eight deep ([667fa7d](https://github.com/unkn0wn-root/resterm/commit/667fa7dab182b0af75df93476dec25966449c464))
* **openapi:** validate header flags without echoing their values ([51f528d](https://github.com/unkn0wn-root/resterm/commit/51f528db9f40a925796735735bd62d9f02cb8209))
* **site:** add an OpenAPI tab to the landing page ([eaad668](https://github.com/unkn0wn-root/resterm/commit/eaad668e85d56c217d74c37894daa187bba2c246))
* **ui:** add the OpenAPI explorer model and cancellable loads ([fcb1a58](https://github.com/unkn0wn-root/resterm/commit/fcb1a58379e559c8e05378613d68f7cb8710445f))
* **ui:** browse local and remote specs and search operations ([2659661](https://github.com/unkn0wn-root/resterm/commit/2659661bd3b8e73252cc65e7fffade4f3c89fab4))
* **ui:** complete files and directories after :openapi ([43bd22a](https://github.com/unkn0wn-root/resterm/commit/43bd22a9d25be812690f9e37e73f85d7c56f4cdb))
* **ui:** export selected operations to files or the current buffer ([eb38f9e](https://github.com/unkn0wn-root/resterm/commit/eb38f9e44762820a1d282bc2966c5527b0a109ae))
* **ui:** group operations by tag and show schema details ([a0d92d1](https://github.com/unkn0wn-root/resterm/commit/a0d92d172544a20928911fa37bb9576646a36628))
* **ui:** hint :openapi flags in the command picker ([76fc11e](https://github.com/unkn0wn-root/resterm/commit/76fc11ebd00ce307f41581dff0afdde6543e667c))
* **ui:** open the explorer with :openapi and guard unsaved edits ([32bd41e](https://github.com/unkn0wn-root/resterm/commit/32bd41e074563598196485e7ae99d5e5d5e1830a))


### Bug Fixes

* **cli:** print openapi subcommand help once ([87e5570](https://github.com/unkn0wn-root/resterm/commit/87e5570dded65a455e7619b3520274b0b0243bab))
* **openapi:** check that generated files read back as generated ([79719b8](https://github.com/unkn0wn-root/resterm/commit/79719b83474a9d2d6f574bf9ebcc8a463ba72e84))
* **openapi:** clear source errors only when input changes ([ff982b3](https://github.com/unkn0wn-root/resterm/commit/ff982b3c7aa551601a3727b3df567824f24f6a8b))
* **openapi:** drop the trailing slash from server URLs ([db5d343](https://github.com/unkn0wn-root/resterm/commit/db5d343c7cbb20eb112baa37808a171ab908acbc))
* **openapi:** escape spec names in URLs, headers and variables ([4b43bb5](https://github.com/unkn0wn-root/resterm/commit/4b43bb57765865fad3687c15be8e83fb8309ae0a))
* **openapi:** give each auth scheme its own credential variables ([7ed7159](https://github.com/unkn0wn-root/resterm/commit/7ed7159e02c28c18673fb606bd1ed5c079d25647))
* **openapi:** honor explicit root server overrides ([16402be](https://github.com/unkn0wn-root/resterm/commit/16402bed7f6d8e42fde896dc5b7127ba466c9f40))
* **openapi:** keep a tag with spaces as one tag ([539b3c4](https://github.com/unkn0wn-root/resterm/commit/539b3c4d952be081825002efdfb811c2bfa4b66a))
* **openapi:** keep case-variant API key variables distinct ([c65779f](https://github.com/unkn0wn-root/resterm/commit/c65779f7624ea4ef9c8d0dc04f59595fa32475fd))
* **openapi:** keep discovery filters, header masking and input viewports consistent ([e3bad5f](https://github.com/unkn0wn-root/resterm/commit/e3bad5f8dc3c7a0b29aded1f76ac797adfebc838))
* **openapi:** keep request names distinct ignoring case ([00c5919](https://github.com/unkn0wn-root/resterm/commit/00c5919877b459883aa9a0eaad09071524683c66))
* **openapi:** keep spec examples out of templates and request syntax ([048155c](https://github.com/unkn0wn-root/resterm/commit/048155c619a771b59d7c81f93c24058b284be8e6))
* **openapi:** keep suffixed request variable names unique ([3036d71](https://github.com/unkn0wn-root/resterm/commit/3036d711df1f64c364fd10f3026e79830d60b232))
* **openapi:** merge a real Untagged tag with untagged operations ([f9b1ea7](https://github.com/unkn0wn-root/resterm/commit/f9b1ea75f914f364441f5ba4be98e0f2c2448e18))
* **openapi:** percent-encode space and pipe delimiters in array params ([edc438e](https://github.com/unkn0wn-root/resterm/commit/edc438e7532870a9332596382093fe6e907bdba8))
* **openapi:** refuse file destinations that name a folder ([5626173](https://github.com/unkn0wn-root/resterm/commit/5626173b22c4f7ae491940938844b339e424349f))
* **openapi:** refuse inserts that override variables the file uses ([858140d](https://github.com/unkn0wn-root/resterm/commit/858140d361c2331997b04309584b02571d58dc8b))
* **openapi:** refuse inserts that would change an existing mock body ([20a6374](https://github.com/unkn0wn-root/resterm/commit/20a63744ecd1ab4e38635c93b0c9d15c56c84507))
* **openapi:** rename inserted requests whose names the file already uses ([410ed0a](https://github.com/unkn0wn-root/resterm/commit/410ed0a7f53a353480fa51d282da7696393e4618))
* **openapi:** repeat multipart parts for arrays and keep line breaks ([214f8b0](https://github.com/unkn0wn-root/resterm/commit/214f8b07f55b85dfd5bd1809862c6befd45135e9))
* **openapi:** report when the discovery scan limit hides files ([d94f512](https://github.com/unkn0wn-root/resterm/commit/d94f512adf135aa60588f2e0ae345c18596fae32))
* **openapi:** reserve the base variable name ([c3031a2](https://github.com/unkn0wn-root/resterm/commit/c3031a28587efa021fa8e253a1619fa69f3bed3b))
* **openapi:** search nearer folders first ([cd115cd](https://github.com/unkn0wn-root/resterm/commit/cd115cdfc52c9b83fcf3ac2655fcab0d9dd2eb78))
* **openapi:** skip operations whose method request files cannot send ([83f17fd](https://github.com/unkn0wn-root/resterm/commit/83f17fd91e6cbb7e3f6472eda2ad898c2c64732b))
* **openapi:** skip unused base variables and label insert defaults ([fd4e125](https://github.com/unkn0wn-root/resterm/commit/fd4e12515fb29e934a2260b1abd09298fee183a9))
* **openapi:** stop at schema cycles and respect exclusive bounds ([f096c2d](https://github.com/unkn0wn-root/resterm/commit/f096c2d9b79cde0cf6da1bac3b9b65e37de0ad6c))
* **openapi:** URL-encode extra query API keys ([1805ebf](https://github.com/unkn0wn-root/resterm/commit/1805ebfe2bc3adc4f6a9081abe0da95f7fc26622))
* **openapi:** use singular nouns for counts of one ([941b8e0](https://github.com/unkn0wn-root/resterm/commit/941b8e09517c16ee32a345655e584081ace9bc5c))
* **openapi:** use space and pipe delimiters for object params ([dfcfe43](https://github.com/unkn0wn-root/resterm/commit/dfcfe431c93544fcc10179943705a6c92cc2bef9))
* **openapi:** warn when a file constant hides an inserted variable ([2515dfd](https://github.com/unkn0wn-root/resterm/commit/2515dfd93efe48070cc63f10a091a4ea3a3f01b8))
* **openapi:** write examples without exponents or Go formatting ([323bd1f](https://github.com/unkn0wn-root/resterm/commit/323bd1fa0ce5f07292b7199bcdfc7f44d41302f1))
* **restwriter:** avoid clobbering files created during export ([32aaf92](https://github.com/unkn0wn-root/resterm/commit/32aaf92941177f4821df4ee623c1edc6b15fdc09))
* **restwriter:** check that a request body reads back unchanged ([9ca87ec](https://github.com/unkn0wn-root/resterm/commit/9ca87ece7b83c9a9e824f19e501760992c5b2e2a))
* **restwriter:** keep header comments from reading as directives ([8303831](https://github.com/unkn0wn-root/resterm/commit/8303831e56ca49036a1c088fcd4bad7e637357c5))
* **restwriter:** keep the last body's final line break ([7ab4c01](https://github.com/unkn0wn-root/resterm/commit/7ab4c014ea404f7b2d9c170f9afcaab954eb57d5))
* **restwriter:** keep values that start with = or : ([3977675](https://github.com/unkn0wn-root/resterm/commit/39776753ae9e426996514c07f983d791e1ab2365))
* **restwriter:** preserve body line endings between requests ([cf06f63](https://github.com/unkn0wn-root/resterm/commit/cf06f634926e12698360f40936e50708f8cd75fe))
* **restwriter:** refuse line breaks in one-line fields ([6665796](https://github.com/unkn0wn-root/resterm/commit/6665796f46082aaa2f5e45d6c3ea9861384ca38e))
* **restwriter:** share read-back checks for OpenAPI and recorder exports ([c225ea9](https://github.com/unkn0wn-root/resterm/commit/c225ea927af9e3aeac476d7aba6b946d4d543225))
* **restwriter:** share the open comment refusal and cover read-back rules ([2375603](https://github.com/unkn0wn-root/resterm/commit/23756032b902ce8d3abb298fc546ad208f6b60cd))
* **restwriter:** strengthen document and recording verification ([77c7c1c](https://github.com/unkn0wn-root/resterm/commit/77c7c1c46cf62687c746cb87cb70f14c245b73c9))
* **restwriter:** write tags that differ only in case once ([6c1d3ac](https://github.com/unkn0wn-root/resterm/commit/6c1d3ac00e5e79ad8563bcf46671091ad26f98c6))
* **textarea:** clamp selections by rune count ([d4b80b5](https://github.com/unkn0wn-root/resterm/commit/d4b80b5b97c7a4ab655c6d3f0453f04236f3805b))
* **textarea:** hold files of any length ([0db78c9](https://github.com/unkn0wn-root/resterm/commit/0db78c9f614b1a7d849014e82f884e2af143acdf))
* **textarea:** stop word-left at the start of the text ([1250246](https://github.com/unkn0wn-root/resterm/commit/12502462ff1245fc037f66cbf97f8eb090d6cb24))
* **ui:** bound undo history by size ([f39f692](https://github.com/unkn0wn-root/resterm/commit/f39f6923f7856f6a5f8299d40a5c71d8ee098f0a))
* **ui:** clear the selection when the whole text is replaced ([8591fd3](https://github.com/unkn0wn-root/resterm/commit/8591fd3ca63cc625a5dc682fa2bfe42cff2a1cf0))
* **ui:** drop export overwrite when the destination changes ([89886d4](https://github.com/unkn0wn-root/resterm/commit/89886d486a94d470b642f00f83e919667150f9d5))
* **ui:** drop late results from a closed OpenAPI explorer ([213bd45](https://github.com/unkn0wn-root/resterm/commit/213bd451412775cb745ecbbc53255f320fb721d3))
* **ui:** list every command in the help modal ([3111d3a](https://github.com/unkn0wn-root/resterm/commit/3111d3a44cdc10c6e9b54d22c92c2c084799ef4f))
* **ui:** show the cut note when a search finds no specs ([ef6aee7](https://github.com/unkn0wn-root/resterm/commit/ef6aee79b367ef03088117928e97757cbb4bb095))
* **ui:** tie export overwrite consent to the destination path ([7d2ba67](https://github.com/unkn0wn-root/resterm/commit/7d2ba674afdbd5025f819931e2717100bb3d779c))
* **ui:** track editor edits by revision ([f8ea16c](https://github.com/unkn0wn-root/resterm/commit/f8ea16c373f4d1bc2c58b2f45d613fc22d7352c6))

### [1.18.4](https://github.com/unkn0wn-root/resterm/compare/v1.18.3...v1.18.4) (2026-12-11)


### Bug Fixes

* **duration:** accept micro sign units and non-ASCII unit letters ([28d176b](https://github.com/unkn0wn-root/resterm/commit/28d176b88e58ece8c8738387cc5505d89d4124e2))
* **theme:** give daybreak readable method colors ([345c8cb](https://github.com/unkn0wn-root/resterm/commit/345c8cbb1c7a766c954b88247070c456d389df40))
* **ui:** color history status codes from the theme ([20d4aae](https://github.com/unkn0wn-root/resterm/commit/20d4aae16fd8bf3027a1f8e7837489d6412541e9))
* **ui:** color the diff view from the theme ([ab56e1c](https://github.com/unkn0wn-root/resterm/commit/ab56e1c308d6106f9ce66704d20cecb5b5202022))
* **ui:** honor explicit light theme colors and keep selected history readable ([8805297](https://github.com/unkn0wn-root/resterm/commit/8805297d4a81da034e0c4db5321d88a41d469a71))
* **ui:** keep header switch readable on light themes ([afa7efe](https://github.com/unkn0wn-root/resterm/commit/afa7efe67820c2ff0e12f42475882c1bda6a81ff))
* **ui:** keep history and diff colors when a light theme leaves them out ([68eb286](https://github.com/unkn0wn-root/resterm/commit/68eb286dc6b9e4a288334577044c35f9cba3eccf))
* **ui:** keep the response tab badge readable on light themes ([9081dde](https://github.com/unkn0wn-root/resterm/commit/9081ddef2dc7a8f396fae027e95296051281f853))

### [1.18.3](https://github.com/unkn0wn-root/resterm/compare/v1.18.2...v1.18.3) (2026-12-02)


### Bug Fixes

* **curl:** accept an empty -x, --cert, --stderr and --connect-to ([36884db](https://github.com/unkn0wn-root/resterm/commit/36884dbabafda8ed88d4a86e367e7683d91957a3))
* **curl:** import -b the way curl reads it ([3be5d8d](https://github.com/unkn0wn-root/resterm/commit/3be5d8da806da43387027ac59849c17b1118ab0f))
* **curl:** keep empty quoted arguments ([87cf26d](https://github.com/unkn0wn-root/resterm/commit/87cf26d8578739b961c04f4aba2f03858fdc2172))
* **curl:** let -H replace the -A, -e and -b headers ([2e3a10f](https://github.com/unkn0wn-root/resterm/commit/2e3a10f3479d3a0b99ab956f0d6fd63e65be9a20))
* **curl:** reject empty option values ([5ce68dc](https://github.com/unkn0wn-root/resterm/commit/5ce68dc79cf8a5c584e20f9cff0fed90103e2b3c))
* **curl:** send an empty body for empty data ([326062d](https://github.com/unkn0wn-root/resterm/commit/326062d58e1016f5002ed66795ea2a537c0af998))
* **engine:** fail a compare row whose stream failed ([2bfacdf](https://github.com/unkn0wn-root/resterm/commit/2bfacdf7404f09c8fbc2c42a2c3b7566f8967b2d))
* **engine:** fail a workflow step or profile run whose stream failed ([ba7629c](https://github.com/unkn0wn-root/resterm/commit/ba7629c69c5c9e7f25ef8b6d08953da5f5e02d6a))
* **httpx:** do not read a body after a 101 ([5366ded](https://github.com/unkn0wn-root/resterm/commit/5366ded7dd6e1369db5c65595db54a2f700fc332))
* **httpx:** fail a websocket request the server did not upgrade ([f897cca](https://github.com/unkn0wn-root/resterm/commit/f897cca6bd7bf1f4f50bd4b19a6039994d7fb8b0))
* **httpx:** fail an sse request that gets no event stream ([c8b8a5c](https://github.com/unkn0wn-root/resterm/commit/c8b8a5c18facee398f1f6a0b133511693d4ef2c3))
* **httpx:** give the reason a refused sse answer has no body ([a4ff08a](https://github.com/unkn0wn-root/resterm/commit/a4ff08a1c75a46cc71647c531be74dfcb9e3636a))
* **httpx:** keep a refused sse answer whose body is over the size limit ([1d3462f](https://github.com/unkn0wn-root/resterm/commit/1d3462f2ec1310630db03c17791de3d7a9cbf098))
* **httpx:** open an sse stream only on a 200 event stream answer ([2b920d2](https://github.com/unkn0wn-root/resterm/commit/2b920d2b20f00630de364390f07a59d10537d8ce))
* **httpx:** report a refused sse answer when a deadline cuts its body short ([6cdc04f](https://github.com/unkn0wn-root/resterm/commit/6cdc04f66cbd3b3532c74a1cd5248d287e716c2a))
* **httpx:** report an sse duration that ends before the answer as a timeout ([50b307f](https://github.com/unkn0wn-root/resterm/commit/50b307fe9672903dd32ec099379ed410549b0b20))
* **restwriter:** write an empty header without a trailing space ([479102e](https://github.com/unkn0wn-root/resterm/commit/479102e3ed15262839433bc58170a0088f4d2a41))
* **run:** leave a dropped sse body out of the response report ([65ee120](https://github.com/unkn0wn-root/resterm/commit/65ee12037eed82a005599171f89e96a8dea6862c))
* **run:** leave a dropped sse body out of the single-request views ([a6c7dc0](https://github.com/unkn0wn-root/resterm/commit/a6c7dc0afd007c8dcafcd26c813745abec310ed1))
* **run:** mask the grpc status message in the single-request views ([4d3f066](https://github.com/unkn0wn-root/resterm/commit/4d3f066fcfe269137df68a9487aa8865e849b3ee))
* **run:** mask the stream summary in the single-request views ([14db87a](https://github.com/unkn0wn-root/resterm/commit/14db87a3650b4fd77e1cf92d2597f839204870d1))
* **run:** name a failed stream in the single-request views and junit ([0357f61](https://github.com/unkn0wn-root/resterm/commit/0357f61ff973cdd95e6f54ee0626a9dd21493a1f))
* **ui:** report a failing curl line and run the line under the cursor ([55b8488](https://github.com/unkn0wn-root/resterm/commit/55b84889e0b5d80a2e4c869811f63121086f839e))
* **ui:** show the server's answer when a request fails with one ([34f2e5a](https://github.com/unkn0wn-root/resterm/commit/34f2e5a263c65d7812618bac0a9b3e9022e9e846))

### [1.18.2](https://github.com/unkn0wn-root/resterm/compare/v1.18.1...v1.18.2) (2026-11-16)


### Features

* **site:** add a requests pane to example pages ([48ea6f8](https://github.com/unkn0wn-root/resterm/commit/48ea6f838b8bce4a1c2d2bed8de8afe4be1a589e))
* **site:** add the examples section ([00aeea6](https://github.com/unkn0wn-root/resterm/commit/00aeea6216e7752cd5aed460277992692d836cb6))
* **site:** generate the example request index ([0661281](https://github.com/unkn0wn-root/resterm/commit/066128156d0f1f67c3237baff1195804956c2897))
* **site:** link examples from the header ([4ac6737](https://github.com/unkn0wn-root/resterm/commit/4ac67375b690f0b9f7948401370791c9f6f30ebc))
* **site:** link home features to their examples ([46604ee](https://github.com/unkn0wn-root/resterm/commit/46604ee699099ccdf65e0c24e6121d17116dc8f4))


### Bug Fixes

* **examples:** make every example run as described ([1c16551](https://github.com/unkn0wn-root/resterm/commit/1c16551d5168ce96cee3cfab16ac5e40188c386f))
* **settings:** expand templates in the proxy setting ([0d516ca](https://github.com/unkn0wn-root/resterm/commit/0d516ca2401abf1f254bdaf81818a3410636208b))
* **settings:** let the higher scope win across setting names ([685ea31](https://github.com/unkn0wn-root/resterm/commit/685ea31ebf617fd7f1209d6d4a5c71d861cfb042))
* **site:** let example code use the full column width ([1f8e6de](https://github.com/unkn0wn-root/resterm/commit/1f8e6dea463361850887a455487f2852407a7efb))

### [1.18.1](https://github.com/unkn0wn-root/resterm/compare/v1.18.0...v1.18.1) (2026-11-10)


### Bug Fixes

* **coding:** read gzip lazily and decode without a limit ([763a0f5](https://github.com/unkn0wn-root/resterm/commit/763a0f55a91a29ae10b688608d8e0228f8ab316d))
* **curl:** send Accept-Encoding: gzip for --compressed ([d522eec](https://github.com/unkn0wn-root/resterm/commit/d522eecd26b172bdc57dc98ac37818d0aa799446))
* **http:** decode gzip when the request sets its own Accept-Encoding ([2fec774](https://github.com/unkn0wn-root/resterm/commit/2fec774f10a8d102951f7e39d36cb3ce0eb02f24))

## [1.18.0](https://github.com/unkn0wn-root/resterm/compare/v1.17.2...v1.18.0) (2026-11-07)


### Features

* **cli:** add resterm skill command ([15d22c3](https://github.com/unkn0wn-root/resterm/commit/15d22c3ded070ecf62607762752a1f9c86afd759))
* **header:** mask sensitive header lines in text ([8c1c5b1](https://github.com/unkn0wn-root/resterm/commit/8c1c5b10ff8c5060cd917c63ac3a4c4764b2a2ae))
* **history:** add a buffer that masks entries before writing ([975fa17](https://github.com/unkn0wn-root/resterm/commit/975fa173f8e1bd74f52f371950d62114ea3c67a6))
* **run:** add --response for masked responses in json ([620586d](https://github.com/unkn0wn-root/resterm/commit/620586d174008afbb4416e2a70053b9132997822))
* **skills:** embed the resterm agent skill ([49bc5a7](https://github.com/unkn0wn-root/resterm/commit/49bc5a7ca2915f6949fe7adb00f4f2cf8015fc18))


### Bug Fixes

* **auth:** keep each problem of a rejected [@auth](https://github.com/auth) line ([dad0e8c](https://github.com/unkn0wn-root/resterm/commit/dad0e8ca178b4f2867dc2b9a981e6c776ad739e8))
* **cli:** name the record command once in its usage ([df4025a](https://github.com/unkn0wn-root/resterm/commit/df4025aede6f54489fffec29890b6c2b2891f54b))
* **cli:** print collection and history usage before the error ([8c381cd](https://github.com/unkn0wn-root/resterm/commit/8c381cd0229ebd0159789cfc618142303eefdd3f))
* **collection:** clean up when Ctrl-C stops export, pack or unpack ([675abc4](https://github.com/unkn0wn-root/resterm/commit/675abc4183b0398cec05e8418dceb5d21a381a79))
* **collection:** replace a bundle only after the new one is in place ([f6a4954](https://github.com/unkn0wn-root/resterm/commit/f6a495430ab11d9d2c7236d26aa32c6f7095a142))
* **collection:** stop import cleanly on Ctrl-C ([f922547](https://github.com/unkn0wn-root/resterm/commit/f9225470fb92f55a39f55960ef1f5cb5d6da1e5e))
* **collection:** stop pack from deleting a folder ([5f63c53](https://github.com/unkn0wn-root/resterm/commit/5f63c533e7148e4f4faae0a6b17c44943bd206b0))
* **diag:** print joined errors on one header line ([589ed38](https://github.com/unkn0wn-root/resterm/commit/589ed38b840467b39e0140b59c4cf29ccb11f612))
* **fsx:** save files in place without truncating first ([483c473](https://github.com/unkn0wn-root/resterm/commit/483c47333b342612623576cc6c643b83d16d361c))
* **history:** keep masking an entry whose delete failed ([161fc1d](https://github.com/unkn0wn-root/resterm/commit/161fc1d569ce88630f1a9ef0c40bdba0c33f967b))
* **history:** mask secrets before history is written ([9362621](https://github.com/unkn0wn-root/resterm/commit/93626210b7533713a80f89227c9b55e8db59c81b))
* **oauth:** keep the refresh token when a refresh sends none ([38338e9](https://github.com/unkn0wn-root/resterm/commit/38338e9c68707450bfb7ed2b504be3b688c8fa63))
* **oauth:** never open a browser from headless runs ([d9d6471](https://github.com/unkn0wn-root/resterm/commit/d9d647125959fb7683ff0668115e5227650320f5))
* **oauth:** open only http and https auth urls ([e4f77e5](https://github.com/unkn0wn-root/resterm/commit/e4f77e55c68e1fbcb222a9bbbdcc20e669690b49))
* **parser:** keep ssh and k8s profile errors as errors ([550cea5](https://github.com/unkn0wn-root/resterm/commit/550cea54ab612acefb5018f3fd81123f51a01f35))
* **parser:** report each [@mock](https://github.com/mock) option error on its own ([c7c7536](https://github.com/unkn0wn-root/resterm/commit/c7c75369dad138af2dd2534f7f47d4453a48e7cf))
* **redact:** mask short secrets only as whole words ([f58051a](https://github.com/unkn0wn-root/resterm/commit/f58051af4ce267ef74865eb6ef489f2aa750ada2))
* **run:** keep empty response bodies in --response json ([a1ee2dc](https://github.com/unkn0wn-root/resterm/commit/a1ee2dc208b06d90b835225fb6d1507a17428071))
* **run:** mask secrets in everything resterm run writes ([9be6b73](https://github.com/unkn0wn-root/resterm/commit/9be6b73d7a99a9e4743977ed4fc1e0087d78695d))
* **ssh:** print a joined tunnel error on one line ([7bc5a8e](https://github.com/unkn0wn-root/resterm/commit/7bc5a8e8eea9c4b259d949558e681b26406e9bf6))
* **ui:** find masked history entries after a restart ([bfb84ff](https://github.com/unkn0wn-root/resterm/commit/bfb84ffcefa230f23b7e64b39449b1bfafa0a148))
* **ui:** ignore late messages from a canceled request ([27ab119](https://github.com/unkn0wn-root/resterm/commit/27ab119a34fec41acc75af7d15d1791e381a6fb2))
* **ui:** keep a running request cancelable after loading history ([c82f893](https://github.com/unkn0wn-root/resterm/commit/c82f8933d1e8a05364c7e5be06cfb2a49edfa6f2))
* **ui:** keep the buffer when a save fails ([91ef38b](https://github.com/unkn0wn-root/resterm/commit/91ef38bb54f86c275d1fb133885d519d68f61852))
* **ui:** save history in the background ([b05afda](https://github.com/unkn0wn-root/resterm/commit/b05afda4e201635b4fde015e11acde45fb15a8de))
* **ui:** wait for a canceled workflow, compare or profile run ([2b2d125](https://github.com/unkn0wn-root/resterm/commit/2b2d125b55c47a633898e32bd991047050433f43))

### [1.17.2](https://github.com/unkn0wn-root/resterm/compare/v1.17.1...v1.17.2) (2026-10-30)


### Features

* **config:** make the OSC 52 limit configurable ([524f1e1](https://github.com/unkn0wn-root/resterm/commit/524f1e16ea298d5aff4692db7f12a068987aea13))
* **ui:** send copies over OSC 52 when no clipboard tool works ([7b0f94c](https://github.com/unkn0wn-root/resterm/commit/7b0f94c0ed7f4c6c66f8c49cf5a1f7fa02e8572c))


### Bug Fixes

* **config:** keep a settings file that failed to load ([c1941f4](https://github.com/unkn0wn-root/resterm/commit/c1941f414ec763131a722aedfecd99f039e09a73))
* **mock:** stop without waiting for connections that sent nothing ([f54e30b](https://github.com/unkn0wn-root/resterm/commit/f54e30bf5c480ef2b19a61144d182472cd2c5a47))
* **oauth:** finish login without waiting for idle browser connections ([ae86448](https://github.com/unkn0wn-root/resterm/commit/ae86448a25c23613a53e71f2f3f7e6e6214aebd6))
* **recorder:** stop without waiting for connections that sent nothing ([5886912](https://github.com/unkn0wn-root/resterm/commit/5886912be250e30f3659440130069e89bee11def))

### [1.17.1](https://github.com/unkn0wn-root/resterm/compare/v1.17.0...v1.17.1) (2026-10-30)


### Bug Fixes

* **engine:** treat a request loop variable as unset in step conditions ([c1a64bf](https://github.com/unkn0wn-root/resterm/commit/c1a64bfb841d3c5e792a19365e4fb8443624b3da))
* **report:** align step details under the step text ([#498](https://github.com/unkn0wn-root/resterm/issues/498)) ([ccbcd33](https://github.com/unkn0wn-root/resterm/commit/ccbcd33e0a6718cce74dd95fa6b19a2e4c638a61))
* **request:** time out JavaScript tests with the response checks ([be8bc1e](https://github.com/unkn0wn-root/resterm/commit/be8bc1e80b764f09eb652706f05c3e12bcef639e))
* **rts:** add with + only when one side is a string ([1556003](https://github.com/unkn0wn-root/resterm/commit/1556003a8735a5f46794ccb0dd72dcd723fa866e))
* **run:** list failed tests in the text report ([#497](https://github.com/unkn0wn-root/resterm/issues/497)) ([66b43ab](https://github.com/unkn0wn-root/resterm/commit/66b43abb422008c917150eddf4e0350bd728c9db))
* **scripts:** name a failed assert once ([413e5e0](https://github.com/unkn0wn-root/resterm/commit/413e5e07b517753b7d5b313237e8ce2c391c6ca9))

## [1.17.0](https://github.com/unkn0wn-root/resterm/compare/v1.16.1...v1.17.0) (2026-10-27)


### Features

* **httpx:** end GraphQL event streams at complete ([5e8e2e4](https://github.com/unkn0wn-root/resterm/commit/5e8e2e47e2e697a6744f20d50f85cfc5b4c79072))
* **httpx:** run GraphQL over WebSocket with graphql-transport-ws ([9fc9e6c](https://github.com/unkn0wn-root/resterm/commit/9fc9e6c74964339fad9be1625b45ff3ace3a747c))
* **parser:** allow GraphQL over SSE and WebSocket ([0bc8bfc](https://github.com/unkn0wn-root/resterm/commit/0bc8bfc0a5b3aec9e252ace6b0f11862f7dea018))
* **request:** explain GraphQL on SSE and WebSocket requests ([f5ecdc8](https://github.com/unkn0wn-root/resterm/commit/f5ecdc8143eb7c984e1fe6bfb973f9355df5d130))


### Bug Fixes

* **grpc:** report a missing proto file as not found ([98e146f](https://github.com/unkn0wn-root/resterm/commit/98e146f351cb352b6b9bf726a2450d247297bd55))
* **httpx:** end websocket sessions from the read loop ([bb189c8](https://github.com/unkn0wn-root/resterm/commit/bb189c825b312f1ab92ebd05e950ce1c120e130a))
* **httpx:** fail a websocket upgrade with an invalid handshake ([3eb3981](https://github.com/unkn0wn-root/resterm/commit/3eb398125449a46ae4ebf4c6d571e9906cb20290))
* **intellisense:** offer the websocket subprotocol alias ([40fd2a7](https://github.com/unkn0wn-root/resterm/commit/40fd2a7b08990b1b5fc72d2b41e3c9386fa9a715))
* **parser:** reject workflow directives without a comment marker ([967684a](https://github.com/unkn0wn-root/resterm/commit/967684afe5a1a08b6fc04901ba7d0e6e563ab638))
* **parser:** suggest moving use and setting below workflow ([1744235](https://github.com/unkn0wn-root/resterm/commit/17442354bf30a623c1884af307aee1d4aead0e07))
* **rts:** report a missing module at its use line ([6ebc7e3](https://github.com/unkn0wn-root/resterm/commit/6ebc7e3e1f99ffdf11117a4f5c0a23251659d454))
* **ssh:** report why a shared profile is invalid ([da7b599](https://github.com/unkn0wn-root/resterm/commit/da7b599ceca8de0606c1f9ecd6e5d5a7fda01704))
* **ui:** show why a websocket session ended ([ee88b2c](https://github.com/unkn0wn-root/resterm/commit/ee88b2c8fbddce73e3b306e96742be5e758900d2))

### [1.16.1](https://github.com/unkn0wn-root/resterm/compare/v1.16.0...v1.16.1) (2026-10-22)

## [1.16.0](https://github.com/unkn0wn-root/resterm/compare/v1.15.0...v1.16.0) (2026-10-18)


### Features

* **rts:** add append ([64979c1](https://github.com/unkn0wn-root/resterm/commit/64979c17c0e194573a004c715e4491f5c2d5b4cf))
* **rts:** add math.sum ([efe4624](https://github.com/unkn0wn-root/resterm/commit/efe4624be1e847e95424e39324b3dd810041dfe6))
* **rts:** add min and max ([9ac82a1](https://github.com/unkn0wn-root/resterm/commit/9ac82a1f6a1e5332b5736cde6e0d29f4fd82b5cd))
* **rts:** let scripts shadow standard library names ([5310225](https://github.com/unkn0wn-root/resterm/commit/5310225701f412b762e56fe79f46fb662f9aa99f))


### Bug Fixes

* **rts:** check one-item lists in list.sort ([32463f7](https://github.com/unkn0wn-root/resterm/commit/32463f7c624a7ee498383ef215848004f880232b))
* **rts:** reject + on two lists and two dicts ([b270ce7](https://github.com/unkn0wn-root/resterm/commit/b270ce7285255cc36379cc372d8c384174495e21))
* **rts:** reject null in string membership ([3b77379](https://github.com/unkn0wn-root/resterm/commit/3b773798dcc4b98a64897b96bdf12c0fa1381d98))
* **rts:** reject null in text searches ([d06ed1c](https://github.com/unkn0wn-root/resterm/commit/d06ed1cb636141462fda938f5874799aea9056b0))
* **rts:** show module paths like the request file path ([00aef2a](https://github.com/unkn0wn-root/resterm/commit/00aef2a8c44d545f3813dd1521cf99b567d704e0))
* **rts:** word arity errors like the host helpers ([9228a34](https://github.com/unkn0wn-root/resterm/commit/9228a348b8bf14e58993e339205fda1a3b0065c5))

## [1.15.0](https://github.com/unkn0wn-root/resterm/compare/v1.14.1...v1.15.0) (2026-10-16)


### Features

* **rts:** add json.equal and json.diff ([a8c60d3](https://github.com/unkn0wn-root/resterm/commit/a8c60d3a3fa1abf4c5c130d6230e69dd1015c35b))
* **rts:** give rts blocks a larger step budget ([db436ff](https://github.com/unkn0wn-root/resterm/commit/db436ffbbe0ed60cbe269afbdd55fa9a4b40c292))
* **rts:** run rts test blocks after the response ([95d083e](https://github.com/unkn0wn-root/resterm/commit/95d083e89a11ce7905e500b1908c173e259a3b9f))


### Bug Fixes

* **capture:** use the shared json path grammar ([393403f](https://github.com/unkn0wn-root/resterm/commit/393403f804c2c9ca1e66cd061958be5f01663462))
* **diag:** quote each merged error from its own file ([a905bb1](https://github.com/unkn0wn-root/resterm/commit/a905bb1eb63603a3b7c3942f2e49e5599224f08a))
* escape control characters in test text ([c6f1473](https://github.com/unkn0wn-root/resterm/commit/c6f1473a3f16fc03411eda50182fdb608014ec3a))
* **headless:** indent every line of a workflow step message ([a136654](https://github.com/unkn0wn-root/resterm/commit/a1366546b440343040d9238c9d5766070e798e0d))
* **intellisense:** offer only lang after a script kind ([4b26b0f](https://github.com/unkn0wn-root/resterm/commit/4b26b0fde7f7f6bd691e4fa61f24ab8e3b4558e2))
* **jsonpath:** parse paths once with one grammar ([69263a1](https://github.com/unkn0wn-root/resterm/commit/69263a134deca6127e6be7e895a8b6678f9ae1d8))
* keep workflow summaries on one line ([d92904e](https://github.com/unkn0wn-root/resterm/commit/d92904e1f57f66db47ea07781ec4666dbf74bead))
* leave blank lines empty when indenting ([2314848](https://github.com/unkn0wn-root/resterm/commit/2314848dd450c7ad69fb96cef16c2737a33ea8db))
* line up multi-line test messages ([7ed1c83](https://github.com/unkn0wn-root/resterm/commit/7ed1c832730a24402139dc2524e7599ad7d56213))
* **mock:** bound mock patterns ([1916497](https://github.com/unkn0wn-root/resterm/commit/1916497a9d222ee059ddeaffdbb23f3952cdba24))
* **parser:** accept one-line {% %} blocks in every script ([66545d4](https://github.com/unkn0wn-root/resterm/commit/66545d41fa4f15250f08ea1bfc11189490ba09f3))
* **parser:** keep headers after a second method line ([f29b1ca](https://github.com/unkn0wn-root/resterm/commit/f29b1ca6dcbadd60c99b299d777428f9c1a102a5))
* **parser:** reject unclosed quotes in rts test names ([fbac976](https://github.com/unkn0wn-root/resterm/commit/fbac976d1acb1a7004625a826c54b05d9c82133e))
* **parser:** report unknown script options ([178044f](https://github.com/unkn0wn-root/resterm/commit/178044fd5d84008b264adc71fe1a031852abf0f8))
* **parser:** skip spaced options when reading script words ([7d6f5f8](https://github.com/unkn0wn-root/resterm/commit/7d6f5f869a20bb3c7e28edd8d3577fd05f86261c))
* **report:** fold profile failure reasons ([113b10e](https://github.com/unkn0wn-root/resterm/commit/113b10e8fc2f05c7292e5924ab2ef79d6e4bd197))
* **request:** attach the request source once ([2982219](https://github.com/unkn0wn-root/resterm/commit/2982219a2daf098af5c4928e45a0c734b637d682))
* **request:** give response tests their own timeout ([992fc58](https://github.com/unkn0wn-root/resterm/commit/992fc58edeebfc85ad01b99bf32f1de2e3d96603))
* **request:** keep cancel and timeout errors when the context has a cause ([ff16c92](https://github.com/unkn0wn-root/resterm/commit/ff16c92dbe6ef0414c4847cca88ab9e8ce0cc5fb))
* **request:** keep script error details when errors combine ([17e7aa7](https://github.com/unkn0wn-root/resterm/commit/17e7aa705b8d1ac7efcb6deb3ab0b29bb48ae16e))
* **request:** load a request's modules once before its checks ([51a1506](https://github.com/unkn0wn-root/resterm/commit/51a15068937f56e02287fefca524fe95b0bf9639))
* **request:** name the response check timeout ([557f227](https://github.com/unkn0wn-root/resterm/commit/557f227a4e3aee9a03580cb00a5ec8b8d43257c7))
* **request:** report a cancel before the request is sent as canceled ([4dba8a8](https://github.com/unkn0wn-root/resterm/commit/4dba8a8be9a4a5358c0249de8b77576f4b523ed9))
* **request:** report a cancel during response checks as canceled ([f48637e](https://github.com/unkn0wn-root/resterm/commit/f48637e15a695e5ef50af72ecdd8f0d66253d25d))
* **rts:** bound json.equal and json.diff ([d25199c](https://github.com/unkn0wn-root/resterm/commit/d25199cfe8262d8487ab8c047bfa93bb9e0c9ec7))
* **rtshost:** abort when a saved t runs after its block ([a2cb835](https://github.com/unkn0wn-root/resterm/commit/a2cb835cd562fc316d5eb9f26d96b9f648ed3f30))
* **rtshost:** give only test blocks the larger step budget ([f526efa](https://github.com/unkn0wn-root/resterm/commit/f526efad338c02b71b43b1f5780abbb39c7f86c4))
* **rtshost:** limit t messages ([cb9b9ea](https://github.com/unkn0wn-root/resterm/commit/cb9b9eadb1b483f227d2a36b908330132d122c64))
* **rtshost:** show the module line in module errors ([258830f](https://github.com/unkn0wn-root/resterm/commit/258830f62bd417f4fc8ace6e871960c6b90f64d3))
* **rtshost:** stop host objects after their evaluation ends ([1749098](https://github.com/unkn0wn-root/resterm/commit/17490983a21f0b5926f92d493a306522c3f3027e))
* **rts:** label a deadline abort as a timeout ([16f488e](https://github.com/unkn0wn-root/resterm/commit/16f488e3f1067c7d9976524a802cabd50cb95088))
* **rts:** let a halt pass through nested evaluations ([3bd0fae](https://github.com/unkn0wn-root/resterm/commit/3bd0faef04e8890f3a5e3ccd2e29a178068479a5))
* **rts:** quote the text each position was read from ([ff7b7bc](https://github.com/unkn0wn-root/resterm/commit/ff7b7bc0ffc51c9c93b0c191b6efb277327e9ef9))
* **rts:** read json.get and json.has paths through the value ([1e403a4](https://github.com/unkn0wn-root/resterm/commit/1e403a4e7c8da5ac77cdec00f2d88e304e4d526b))
* **rts:** stop writing JSON text at the size limit ([86265e7](https://github.com/unkn0wn-root/resterm/commit/86265e77811f189c6f506d5eb5a07b1ec577f826))
* **run:** quote the failing line in run and headless errors ([41227b1](https://github.com/unkn0wn-root/resterm/commit/41227b1a6a662c99e333aa624f331414bf9f9ba5))
* **runview:** escape test names and messages ([77a7096](https://github.com/unkn0wn-root/resterm/commit/77a7096e7bcdda1acfd82a963ebb17c0e24b4775))
* **ui:** trim test messages before rendering ([d92f438](https://github.com/unkn0wn-root/resterm/commit/d92f43891d438abe5a57f0905c27b760462ee204))
* **ui:** wrap each workflow step message line on its own ([a882e43](https://github.com/unkn0wn-root/resterm/commit/a882e43447d73aac6544c63174ed41f0e119de0f))
* **web:** make the tour text a bit smaller ([#475](https://github.com/unkn0wn-root/resterm/issues/475)) ([5306f9b](https://github.com/unkn0wn-root/resterm/commit/5306f9b45d3505fd5799b214eedb614ca21c23b6))

### [1.14.1](https://github.com/unkn0wn-root/resterm/compare/v1.14.0...v1.14.1) (2026-10-12)


### Bug Fixes

* **parser:** ignore rts comments in the json double-dot warning ([772424c](https://github.com/unkn0wn-root/resterm/commit/772424c437d42017baa6c88782fe5968b936274e))
* **request:** ignore rts comments when expanding json shorthand ([f4e0a14](https://github.com/unkn0wn-root/resterm/commit/f4e0a1407e3a8ca45b786c783fbdd465bda198bb))
* **rts:** name the function on member or index reads ([#471](https://github.com/unkn0wn-root/resterm/issues/471)) ([5a5d35a](https://github.com/unkn0wn-root/resterm/commit/5a5d35a0f34305c50519a6fd981849a2e9355a8b))
* **ui:** indent groups in explain final request ([#473](https://github.com/unkn0wn-root/resterm/issues/473)) ([9d3a894](https://github.com/unkn0wn-root/resterm/commit/9d3a894f50891de1d24d52fa35fc5b00becd9be1))
* **ui:** render the workflow tab with the theme's stats palette ([1d0d113](https://github.com/unkn0wn-root/resterm/commit/1d0d113978dc9961f7557df8406689bde19d6882)), closes [#A6A1](https://github.com/unkn0wn-root/resterm/issues/A6A1) [#E8E9F0](https://github.com/unkn0wn-root/resterm/issues/E8E9F0) [#343B59](https://github.com/unkn0wn-root/resterm/issues/343B59) [#A6A1](https://github.com/unkn0wn-root/resterm/issues/A6A1)

## [1.14.0](https://github.com/unkn0wn-root/resterm/compare/v1.13.3...v1.14.0) (2026-10-10)


### Features

* **headless:** decode report JSON back into reports ([341d039](https://github.com/unkn0wn-root/resterm/commit/341d039e49c2cecdd12d7c0be749cd4df3685c89))
* **headless:** report effective targets and full error details ([f4577cb](https://github.com/unkn0wn-root/resterm/commit/f4577cbb85dc692d9c9d02e90003282a0cc386a5))
* **history:** keep each trace phase's start time ([#468](https://github.com/unkn0wn-root/resterm/issues/468)) ([777509d](https://github.com/unkn0wn-root/resterm/commit/777509d46b35ab16322917e0aff42c774995eeb5))


### Bug Fixes

* **headless:** fail results whose steps, profile runs or stream failed ([132cb15](https://github.com/unkn0wn-root/resterm/commit/132cb1571b7a9dbd035c6fde2a4234bde8a097ef))
* **headless:** marshal report parts in the report JSON format ([516944a](https://github.com/unkn0wn-root/resterm/commit/516944ab8456d24314264cd727daa7820b32dc94))
* **headless:** report bad arguments and unknown formats as usage errors ([3370d3f](https://github.com/unkn0wn-root/resterm/commit/3370d3ffd4206b517b33f1af4f317d8e9b10bacc))
* **headless:** share one failure rule with the runner ([7211be3](https://github.com/unkn0wn-root/resterm/commit/7211be3d08baecd800b159fe12fa4b97cadf46c2))
* **history:** checkpoint after vacuum so compact shrinks the file ([d83f55f](https://github.com/unkn0wn-root/resterm/commit/d83f55fb4cf1bdba2dd1ca8217cb6fede230be71))
* **history:** give every entry a unique ID ([db5682b](https://github.com/unkn0wn-root/resterm/commit/db5682b974e5566d94cda28a9234ae36a670c917))
* **history:** keep the history database private to its owner ([6cf164c](https://github.com/unkn0wn-root/resterm/commit/6cf164c6ef5a69782f2c9b34d87c716163fae598))
* **history:** keep trace budgets when a timeline has no phases ([ef77774](https://github.com/unkn0wn-root/resterm/commit/ef7777441e92cc8deb48d6434dbce0d9d6cbbc02))
* **history:** stop cutting history paths at a question mark ([2ceeeee](https://github.com/unkn0wn-root/resterm/commit/2ceeeeea64bd7926f97410aff748998d17cbd293))
* **history:** use the store handle taken under its lock ([bee3f56](https://github.com/unkn0wn-root/resterm/commit/bee3f567731a41fb5e0dc04308e2db16ce42d645))
* **history:** write backups in rollback journal mode ([c78a23c](https://github.com/unkn0wn-root/resterm/commit/c78a23c5465af59a5e4d7d68f057b14ff0429ff1))
* **history:** write backups through SQLite ([0ff9f67](https://github.com/unkn0wn-root/resterm/commit/0ff9f67d6b06bf6c1547ed164eb06c543949033d))
* **history:** write exports and backups for the owner only ([d9c32fe](https://github.com/unkn0wn-root/resterm/commit/d9c32fe04d2d6a8b71e75d0722f36109228e5503))
* keep the child's chain and frames on inherited failures ([be28aee](https://github.com/unkn0wn-root/resterm/commit/be28aeeea046727fc6fd830c88de6720be203e0c))
* mask secrets in effective targets and URL-encoded errors ([fabd55f](https://github.com/unkn0wn-root/resterm/commit/fabd55f4f3de907fdbf8551b487e0e19a7d9395e))
* **runfmt:** convert the stream directly ([c495aad](https://github.com/unkn0wn-root/resterm/commit/c495aad8b84ce16be0ad8dbbee96932e91d610c9))
* **runner:** write state files atomically for the owner only ([fe1ddd7](https://github.com/unkn0wn-root/resterm/commit/fe1ddd76cb84a25f183c3b80896a6155dc16ea30))
* **util:** keep temp file names short ([81e1514](https://github.com/unkn0wn-root/resterm/commit/81e1514d440e6e8048a2e9015f44d16ef276768c))
* **web:** restore space after git diff ([550dd54](https://github.com/unkn0wn-root/resterm/commit/550dd543b8dcde46a2de3ddd211cc202868ea3a3))

### [1.13.3](https://github.com/unkn0wn-root/resterm/compare/v1.13.2...v1.13.3) (2026-10-08)

### [1.13.2](https://github.com/unkn0wn-root/resterm/compare/v1.13.1...v1.13.2) (2026-10-07)


### Bug Fixes

* **parser:** reject <= in option directives ([02801eb](https://github.com/unkn0wn-root/resterm/commit/02801eb6da921b2149ff8bcaa245d8cce556f62b))

### [1.13.1](https://github.com/unkn0wn-root/resterm/compare/v1.13.0...v1.13.1) (2026-10-07)


### Bug Fixes

* **cli:** exit 2 on conflicting import flags and bad openapi mode ([b3fd224](https://github.com/unkn0wn-root/resterm/commit/b3fd2244bad653949a4af303adb78f63b10f43f1))
* **cli:** exit 2 on usage errors in init, collection and history ([06383b5](https://github.com/unkn0wn-root/resterm/commit/06383b518dfa0ebb338082bf99c0de84e34c40c5))
* **engine:** check a looping step's when per item with the loop variable ([bef569f](https://github.com/unkn0wn-root/resterm/commit/bef569f5aaff5af6c27023ed625195f3a7d978fd))
* **openapi:** drop parameters an API key scheme already sends ([d8840c2](https://github.com/unkn0wn-root/resterm/commit/d8840c22ccfc4c5197cef5d123d003bafe267cdf))
* **openapi:** write cookie API keys as a Cookie header and type apikey placement ([638e205](https://github.com/unkn0wn-root/resterm/commit/638e2050e22f19b68edfec73671b646bd50e5220))
* **parser:** accept when with for-each on a step and name repeated step modifiers ([97cf0d3](https://github.com/unkn0wn-root/resterm/commit/97cf0d3f0c2cc4e8d2275276b39114544c4e0439))
* **trace:** suggest real phase names and warn on unknown trace budgets ([9622ffe](https://github.com/unkn0wn-root/resterm/commit/9622ffeddd93b8690b61bd2ea163dc8a6615e2c0))

## [1.13.0](https://github.com/unkn0wn-root/resterm/compare/v1.12.1...v1.13.0) (2026-10-06)

### [1.12.1](https://github.com/unkn0wn-root/resterm/compare/v1.12.0...v1.12.1) (2026-10-05)


### Bug Fixes

* **mock:** reload same-size edits made within one timestamp step ([7761fa0](https://github.com/unkn0wn-root/resterm/commit/7761fa051143f8093dccac74897278e9cf92f944))
* **rts:** recheck a recently edited module by content ([da442fa](https://github.com/unkn0wn-root/resterm/commit/da442fa1ab46c7d2163b0f3c051faa25e1859767))
* **sse:** preserve leading whitespace in field values ([#448](https://github.com/unkn0wn-root/resterm/issues/448)) ([408cd47](https://github.com/unkn0wn-root/resterm/commit/408cd47800419cacf5872aefe4477b1018e1944c))

## [1.12.0](https://github.com/unkn0wn-root/resterm/compare/v1.11.0...v1.12.0) (2026-10-04)


### Features

* **run:** show script warnings in request reports ([ecdc5de](https://github.com/unkn0wn-root/resterm/commit/ecdc5dee3946b81d8bc739be1281fdc4bc804b94))
* **scripts:** warn about literal templates in request values ([a41df97](https://github.com/unkn0wn-root/resterm/commit/a41df97f98155aa0e34a0d6ebf9b47b9bd88712a))


### Bug Fixes

* **intellisense:** use the parser's script rule for directive args ([8ec92f5](https://github.com/unkn0wn-root/resterm/commit/8ec92f54c7758ae1b7ef1a4ab7507165957a77eb))
* **scripts:** hint at one placeholder and keep interpolate aborts ([c19803c](https://github.com/unkn0wn-root/resterm/commit/c19803ca9277cefd789ac8c47fce9e34fb66d7db))
* **scripts:** show JavaScript errors at their script line without Go frames ([cb35b85](https://github.com/unkn0wn-root/resterm/commit/cb35b854686a461967ee447f4f55f83bc5810b46))
* **scripts:** suggest vars.get for unknown helper names ([47dca9c](https://github.com/unkn0wn-root/resterm/commit/47dca9cfaa53429e03357f5c68bd58d98404d938))

## [1.11.0](https://github.com/unkn0wn-root/resterm/compare/v1.10.3...v1.11.0) (2026-10-02)


### Features

* **parser:** warn when apply or patch strings hold templates ([093e23d](https://github.com/unkn0wn-root/resterm/commit/093e23dfcf5a2bdebf122bd00da687d51162a3c4))
* **rts:** add SHA-512 digest support ([24efccc](https://github.com/unkn0wn-root/resterm/commit/24efccc793f075b28c176bc33f27142058cd3d7a))


### Bug Fixes

* **cli:** preserve the -H header flag ([e6706e6](https://github.com/unkn0wn-root/resterm/commit/e6706e6e632fe3ea94e60906ac34f1b302ac5b36))
* **grpc:** let TLS settings override plaintext defaults ([081254e](https://github.com/unkn0wn-root/resterm/commit/081254edd7c2762f65872c037a9677e1067d6f8a))
* **grpc:** report certificate failures with the TLS exit code ([f31c038](https://github.com/unkn0wn-root/resterm/commit/f31c03897942f979be54be9cf9ec519a97872d4a))
* **oauth:** preserve client auth defaults and cache keys ([812e8ef](https://github.com/unkn0wn-root/resterm/commit/812e8ef6b356ac0835da78547cf8a68a3ad2ff57))
* **openapi:** honor preferred server selection ([6154ee2](https://github.com/unkn0wn-root/resterm/commit/6154ee2d3cf737fc4f2a3f7217a59096509988cb))
* **record:** avoid output files on failed startup ([5762e48](https://github.com/unkn0wn-root/resterm/commit/5762e48294022b0d37e06cffff363dab093723ef))
* **request:** keep runtime writes as literal data ([590bd64](https://github.com/unkn0wn-root/resterm/commit/590bd648224cc1f10712b900c3b1027da32ce839))
* **rts:** report directive errors at their file column ([3056a7c](https://github.com/unkn0wn-root/resterm/commit/3056a7c655a82d53804743d07ce0b8af73f9f4ab))
* **run:** report cancellation and skip remaining requests ([fd7e573](https://github.com/unkn0wn-root/resterm/commit/fd7e5736a64522767c04e0a9dc3f6a3230b468ae))
* **run:** validate compare targets before sending ([26f41d4](https://github.com/unkn0wn-root/resterm/commit/26f41d452c998a28d5253acf68d98f80b9b8ee68))
* **scripts:** give scripts the values the request sends ([19cdb0a](https://github.com/unkn0wn-root/resterm/commit/19cdb0ace72f9dac8fd2ee16f3f1f72ac07159a2))
* **ssh:** report tunnel failures without close noise ([6c9e76e](https://github.com/unkn0wn-root/resterm/commit/6c9e76e8799636de6a63a166d44c45c25d3f63f6))
* **tls:** classify verification errors and peer alerts ([37e1e63](https://github.com/unkn0wn-root/resterm/commit/37e1e63c83749355c359998cf31d0a92970e9fed))
* **trace:** use the current response in captures ([e35baed](https://github.com/unkn0wn-root/resterm/commit/e35baed5371edaf408e7a23d2a1d440637964377))
* **vars:** defer helpers in script variable reads ([2f4a9d2](https://github.com/unkn0wn-root/resterm/commit/2f4a9d2f8d052a3ca6b7ec9593da7acc846e47b2))
* **websocket:** preserve the effective URL scheme ([7f6a091](https://github.com/unkn0wn-root/resterm/commit/7f6a091764341e926a6abad7cc1449bcd91dc9f7))
* **workflow:** preserve skips and assertion failures ([3322a4d](https://github.com/unkn0wn-root/resterm/commit/3322a4dbd83be8295d9a4dded9f0231165280c9b))

### [1.10.3](https://github.com/unkn0wn-root/resterm/compare/v1.10.2...v1.10.3) (2026-10-01)


### Features

* **www:** play the landing page terminal like a live session ([2d4d6cb](https://github.com/unkn0wn-root/resterm/commit/2d4d6cb9203a3829fb5ef82964b28988025aae56))


### Bug Fixes

* **www:** start the terminal when its first line is on screen ([cc8fa0d](https://github.com/unkn0wn-root/resterm/commit/cc8fa0dd649d34e19fde5b635e660900223415bc))

### [1.10.2](https://github.com/unkn0wn-root/resterm/compare/v1.10.1...v1.10.2) (2026-09-29)

### [1.10.1](https://github.com/unkn0wn-root/resterm/compare/v1.10.0...v1.10.1) (2026-09-28)


### Bug Fixes

* **auth:** fail closed on rejected named definitions ([4c29f18](https://github.com/unkn0wn-root/resterm/commit/4c29f18859ce50421c521ab5d16c504b8fcee9b2))

## [1.10.0](https://github.com/unkn0wn-root/resterm/compare/v1.9.1...v1.10.0) (2026-09-28)

### [1.9.1](https://github.com/unkn0wn-root/resterm/compare/v1.9.0...v1.9.1) (2026-09-25)


### Bug Fixes

* **ui:** keep the sending overlay on panes not showing the live profile. ([1c398cf](https://github.com/unkn0wn-root/resterm/commit/1c398cfeded01fc8ae3189c1e39619ecfbc4d4e7))
* **ui:** show the live Profile tab during a profile run ([1bf4880](https://github.com/unkn0wn-root/resterm/commit/1bf4880dc68198cc8384121c4735d90d6453b77a))

## [1.9.0](https://github.com/unkn0wn-root/resterm/compare/v1.8.2...v1.9.0) (2026-09-24)


### Bug Fixes

* **init:** stage all files before writing and roll back on failure ([9cd4343](https://github.com/unkn0wn-root/resterm/commit/9cd4343e4c13dac37b2f5eb2fead603b0a50d155))
* **profile:** leave small-sample percentile deltas uncolored ([43f861f](https://github.com/unkn0wn-root/resterm/commit/43f861ff01c5541b970c855802c01d26b75f62b6))
* **request:** read sent values in asserts, captures, and response predicates ([c0a7576](https://github.com/unkn0wn-root/resterm/commit/c0a75760f17a3293320162413e3df99a81723fcd))
* **ui:** tone down profile latency bars ([e359f80](https://github.com/unkn0wn-root/resterm/commit/e359f80c974657deb25c7213df93f2a821ad8a61))

### [1.8.2](https://github.com/unkn0wn-root/resterm/compare/v1.8.1...v1.8.2) (2026-09-18)

### [1.8.1](https://github.com/unkn0wn-root/resterm/compare/v1.8.0...v1.8.1) (2026-09-16)


### Features

* **restwriter:** write mock json match values without escaping ([846a2d0](https://github.com/unkn0wn-root/resterm/commit/846a2d03206010fbf22ad73d7c57bf98a4eb1336))

## [1.8.0](https://github.com/unkn0wn-root/resterm/compare/v1.7.2...v1.8.0) (2026-09-16)


### Features

* **cli:** add record command ([dc513b8](https://github.com/unkn0wn-root/resterm/commit/dc513b8a0bba37b7f2909ed8e33e451da1801930))
* **recorder:** add capture types and redaction ([11cde86](https://github.com/unkn0wn-root/resterm/commit/11cde8685f57ac2a67304ab428b8269f35fbf8d7))
* **recorder:** export captures as requests and mocks ([f26bf4c](https://github.com/unkn0wn-root/resterm/commit/f26bf4cf402c73e670dbdfcb4b21c0f5f4994409))
* **recorder:** forward and capture HTTP traffic ([8cecffd](https://github.com/unkn0wn-root/resterm/commit/8cecffd7fccee8c8bd9899c658b4b96decdadf1f))
* **ui:** add recorder controls and exports ([f014cf2](https://github.com/unkn0wn-root/resterm/commit/f014cf295994532391efaaaac4335d92b4b0845e))


### Bug Fixes

* **ui:** keep consumed keys out of the response viewport ([4dbe6c1](https://github.com/unkn0wn-root/resterm/commit/4dbe6c194ea690feceaa3255663359ee59240e03))

### [1.7.2](https://github.com/unkn0wn-root/resterm/compare/v1.7.1...v1.7.2) (2026-09-08)

### [1.7.1](https://github.com/unkn0wn-root/resterm/compare/v1.7.0...v1.7.1) (2026-09-08)


### Bug Fixes

* escape invisible runes in the editor pane ([#415](https://github.com/unkn0wn-root/resterm/issues/415)) ([609e314](https://github.com/unkn0wn-root/resterm/commit/609e3147dcc67d8f0148c22f69bb004efd70ba4a))
* keep secrets redacted and --body output unchanged ([#417](https://github.com/unkn0wn-root/resterm/issues/417)) ([ad07508](https://github.com/unkn0wn-root/resterm/commit/ad07508366cf8b35add43f364ea933efd1309310))
* preserve Unicode edit and redacted diagnostic positions ([#414](https://github.com/unkn0wn-root/resterm/issues/414)) ([0c4270a](https://github.com/unkn0wn-root/resterm/commit/0c4270a4ee6632be9efb0e3b883b241972cfa373))

## [1.7.0](https://github.com/unkn0wn-root/resterm/compare/v1.6.0...v1.7.0) (2026-09-08)


### Features

* bind alt+v/h to split response instead of ctrl ([6c4a67e](https://github.com/unkn0wn-root/resterm/commit/6c4a67ea4bb9cd43427e98580dc4cdfe6cfd7a97))


### Bug Fixes

* preserve Unicode edit and redacted diagnostic positions ([236653a](https://github.com/unkn0wn-root/resterm/commit/236653aaf60c797f2ed568069c35f337fe0a85b5))

## [1.6.0](https://github.com/unkn0wn-root/resterm/compare/v1.5.6...v1.6.0) (2026-09-06)


### Bug Fixes

* **intellisense:** preserve expressions and helper args during completion ([a35b82a](https://github.com/unkn0wn-root/resterm/commit/a35b82a27d9bfa4dc3ecd9e9d31e59060dbeda02))
* **intellisense:** refresh completion ranges after edits and advance past separators ([b713ba0](https://github.com/unkn0wn-root/resterm/commit/b713ba08454e4994881bb1c53efb60b8acbe185c))

### [1.5.6](https://github.com/unkn0wn-root/resterm/compare/v1.5.5...v1.5.6) (2026-09-04)

### [1.5.5](https://github.com/unkn0wn-root/resterm/compare/v1.5.4...v1.5.5) (2026-09-03)

### [1.5.4](https://github.com/unkn0wn-root/resterm/compare/v1.5.3...v1.5.4) (2026-09-02)

### [1.5.3](https://github.com/unkn0wn-root/resterm/compare/v1.5.2...v1.5.3) (2026-09-02)


### Features

* 3 space headers separator ([78d0520](https://github.com/unkn0wn-root/resterm/commit/78d052054ffbfeb5b84d711d4a456bc150ba998c))


### Bug Fixes

* old test ([b9d14c8](https://github.com/unkn0wn-root/resterm/commit/b9d14c88fda79e20bca3506909305241143fef4a))

### [1.5.2](https://github.com/unkn0wn-root/resterm/compare/v1.5.1...v1.5.2) (2026-09-02)


### Features

* mute shortcut labels ([f6d3de1](https://github.com/unkn0wn-root/resterm/commit/f6d3de10cc3c02b4614f0e20188b2e3f16a80881))

### [1.5.1](https://github.com/unkn0wn-root/resterm/compare/v1.5.0...v1.5.1) (2026-08-31)

## [1.5.0](https://github.com/unkn0wn-root/resterm/compare/v1.4.1...v1.5.0) (2026-08-29)


### Features

* **stream:** set SSE and WebSocket size limits globally ([#398](https://github.com/unkn0wn-root/resterm/issues/398)) ([4e64087](https://github.com/unkn0wn-root/resterm/commit/4e64087aac0b670d94c780a7d8680330e7461afc))

### [1.4.1](https://github.com/unkn0wn-root/resterm/compare/v1.4.0...v1.4.1) (2026-08-27)


### Bug Fixes

* **poll:** timeout response and repeat durations ([#396](https://github.com/unkn0wn-root/resterm/issues/396)) ([83b31f2](https://github.com/unkn0wn-root/resterm/commit/83b31f2ba5f9710eff95fefd8818e6755bc20c71))

## [1.4.0](https://github.com/unkn0wn-root/resterm/compare/v1.3.1...v1.4.0) (2026-08-26)


### Features

* add failed retry to _examples ([d7a088d](https://github.com/unkn0wn-root/resterm/commit/d7a088df56993d941302b9bec1138f7bb6b1a42e))

### [1.3.1](https://github.com/unkn0wn-root/resterm/compare/v1.3.0...v1.3.1) (2026-08-25)


### Features

* add go toolchain v1.25.0 ([732a37b](https://github.com/unkn0wn-root/resterm/commit/732a37bdbe66f8d8cffb36cf7aca3043a34ce65d))

## [1.3.0](https://github.com/unkn0wn-root/resterm/compare/v1.2.4...v1.3.0) (2026-08-25)


### Features

* bump go version and dependencies ([#392](https://github.com/unkn0wn-root/resterm/issues/392)) ([08db82e](https://github.com/unkn0wn-root/resterm/commit/08db82e8ed01cce24f73f4adc53cd74bd9e3152c))
* update basic.http with setting host example ([df158de](https://github.com/unkn0wn-root/resterm/commit/df158debe8afaae5c05adc86f57e36287bce2057))

### [1.2.4](https://github.com/unkn0wn-root/resterm/compare/v1.2.3...v1.2.4) (2026-08-23)

### [1.2.3](https://github.com/unkn0wn-root/resterm/compare/v1.2.2...v1.2.3) (2026-08-23)


### Bug Fixes

* **parser:** reject invalid workflow definitions ([#387](https://github.com/unkn0wn-root/resterm/issues/387)) ([6419783](https://github.com/unkn0wn-root/resterm/commit/64197839e7a8e0fbec9d4242d6e20ba4217fb782))

### [1.2.2](https://github.com/unkn0wn-root/resterm/compare/v1.2.1...v1.2.2) (2026-08-21)


### Features

* warning on unknown directives ([#386](https://github.com/unkn0wn-root/resterm/issues/386)) ([93cd546](https://github.com/unkn0wn-root/resterm/commit/93cd5461d9d865bb2cd180bb6102a8e12aeaa452))

### [1.2.1](https://github.com/unkn0wn-root/resterm/compare/v1.2.0...v1.2.1) (2026-08-19)

## [1.2.0](https://github.com/unkn0wn-root/resterm/compare/v1.1.1...v1.2.0) (2026-08-18)


### Features

* **vars:** read OS variables from document declarations ([#380](https://github.com/unkn0wn-root/resterm/issues/380)) ([e32f9a8](https://github.com/unkn0wn-root/resterm/commit/e32f9a806ca23b4b1dcb7878f0e3bad6dc33a312))

### [1.1.1](https://github.com/unkn0wn-root/resterm/compare/v1.1.0...v1.1.1) (2026-08-17)


### Features

* **ui:** show aliases in command suggestions ([43d547b](https://github.com/unkn0wn-root/resterm/commit/43d547bf9465b4a0ea5ce5894482f65cb557b876))

## [1.1.0](https://github.com/unkn0wn-root/resterm/compare/v1.0.0...v1.1.0) (2026-08-14)

## [1.0.0](https://github.com/unkn0wn-root/resterm/compare/v0.53.1...v1.0.0) (2026-08-13)


### Features

* add mocks to resterms starterpack ([#373](https://github.com/unkn0wn-root/resterm/issues/373)) ([99215f0](https://github.com/unkn0wn-root/resterm/commit/99215f0d5afaa7e966b4485fbb1598ccf786d193))
* update rts and metadata colors ([ee29248](https://github.com/unkn0wn-root/resterm/commit/ee2924853be9fc29a0d20155d9200af4b2a403fe))


### Bug Fixes

* **delay:** keep percentage deviations in the written form ([9796324](https://github.com/unkn0wn-root/resterm/commit/9796324cc03253ed1912c40d8e22cc7b0666a3fb))
* **parser:** keep grpc and graphql headers out of the body ([#371](https://github.com/unkn0wn-root/resterm/issues/371)) ([a1e54fc](https://github.com/unkn0wn-root/resterm/commit/a1e54fc01c27bf4f53149350e2a218a1160f5d0b))

### [0.53.1](https://github.com/unkn0wn-root/resterm/compare/v0.52.1...v0.53.1) (2026-08-10)


### Bug Fixes

* **examples:** auth_scopes.http wrong scope ([7274064](https://github.com/unkn0wn-root/resterm/commit/7274064281ab9e7342db51b350ee8b29bac314f8))

### [0.52.1](https://github.com/unkn0wn-root/resterm/compare/v0.51.3...v0.52.1) (2026-08-09)


### ⚠ BREAKING CHANGES

* **rts:** reserve default and remove default() (RST-312) (#356)

### Features

* **rts:** reserve default and remove default() (RST-312) ([#356](https://github.com/unkn0wn-root/resterm/issues/356)) ([bbeca96](https://github.com/unkn0wn-root/resterm/commit/bbeca964cfe7fafa7cb685190a21522f8e0b90d6))

### [0.51.3](https://github.com/unkn0wn-root/resterm/compare/v0.51.2...v0.51.3) (2026-08-05)


### Bug Fixes

* **ui:** prevent completion on whitespace and idle deletion ([#352](https://github.com/unkn0wn-root/resterm/issues/352)) ([201b7f4](https://github.com/unkn0wn-root/resterm/commit/201b7f457161b5e48da70a2b7d46fce79ba3c79b))

### [0.51.2](https://github.com/unkn0wn-root/resterm/compare/v0.50.0...v0.51.2) (2026-08-05)


### Bug Fixes

* **grpc:** carry status details into json and headless reports ([#347](https://github.com/unkn0wn-root/resterm/issues/347)) ([9924517](https://github.com/unkn0wn-root/resterm/commit/9924517cbc1129b028a8b94b6c934063365bee7d))
* **ui:** preserve stream and response ownership across split panes ([#350](https://github.com/unkn0wn-root/resterm/issues/350)) ([df561ad](https://github.com/unkn0wn-root/resterm/commit/df561ade966623937c9e12a3554c1c55a05843ac))

### [0.51.1](https://github.com/unkn0wn-root/resterm/compare/v0.50.0...v0.51.1) (2026-08-04)

## [0.50.0](https://github.com/unkn0wn-root/resterm/compare/v0.49.4...v0.50.0) (2026-08-03)

### [0.49.4](https://github.com/unkn0wn-root/resterm/compare/v0.49.3...v0.49.4) (2026-08-01)

### [0.49.3](https://github.com/unkn0wn-root/resterm/compare/v0.49.1...v0.49.3) (2026-07-31)

### [0.49.1](https://github.com/unkn0wn-root/resterm/compare/v0.48.1...v0.49.1) (2026-07-30)

### [0.48.1](https://github.com/unkn0wn-root/resterm/compare/v0.47.3...v0.48.1) (2026-07-27)

### [0.47.3](https://github.com/unkn0wn-root/resterm/compare/v0.47.1...v0.47.3) (2026-07-20)

### [0.47.1](https://github.com/unkn0wn-root/resterm/compare/v0.46.4...v0.47.1) (2026-07-18)

### [0.46.4](https://github.com/unkn0wn-root/resterm/compare/v0.46.3...v0.46.4) (2026-07-11)

### [0.46.3](https://github.com/unkn0wn-root/resterm/compare/v0.46.2...v0.46.3) (2026-07-10)

### [0.46.2](https://github.com/unkn0wn-root/resterm/compare/v0.46.1...v0.46.2) (2026-07-09)

### [0.46.1](https://github.com/unkn0wn-root/resterm/compare/v0.45.2...v0.46.1) (2026-07-08)


### Features

* add strutured markdown to release notes ([#312](https://github.com/unkn0wn-root/resterm/issues/312)) ([f310eda](https://github.com/unkn0wn-root/resterm/commit/f310eda4b9aa34194d52286dca273e2756020f3b))

### [0.45.2](https://github.com/unkn0wn-root/resterm/compare/v0.45.1...v0.45.2) (2026-07-07)

### [0.45.1](https://github.com/unkn0wn-root/resterm/compare/v0.44.7...v0.45.1) (2026-07-07)

### [0.44.7](https://github.com/unkn0wn-root/resterm/compare/v0.44.6...v0.44.7) (2026-07-06)


### Features

* **ui:** add startup sparkline animation ([#307](https://github.com/unkn0wn-root/resterm/issues/307)) ([8508faa](https://github.com/unkn0wn-root/resterm/commit/8508faa345b7647511a4be1501ed43a5cc378dcb))

### [0.44.6](https://github.com/unkn0wn-root/resterm/compare/v0.44.5...v0.44.6) (2026-07-03)

### [0.44.5](https://github.com/unkn0wn-root/resterm/compare/v0.44.4...v0.44.5) (2026-07-01)

### [0.44.4](https://github.com/unkn0wn-root/resterm/compare/v0.44.3...v0.44.4) (2026-06-29)

### [0.44.3](https://github.com/unkn0wn-root/resterm/compare/v0.44.2...v0.44.3) (2026-06-26)

### [0.44.2](https://github.com/unkn0wn-root/resterm/compare/v0.44.1...v0.44.2) (2026-06-25)

### [0.44.1](https://github.com/unkn0wn-root/resterm/compare/v0.43.2...v0.44.1) (2026-06-24)

### [0.43.2](https://github.com/unkn0wn-root/resterm/compare/v0.43.1...v0.43.2) (2026-06-22)

### [0.43.1](https://github.com/unkn0wn-root/resterm/compare/v0.42.1...v0.43.1) (2026-06-22)

### [0.42.1](https://github.com/unkn0wn-root/resterm/compare/v0.41.1...v0.42.1) (2026-06-02)


### Features

* default theme disable base status bar color ([#290](https://github.com/unkn0wn-root/resterm/issues/290)) ([058b342](https://github.com/unkn0wn-root/resterm/commit/058b34287024409854baad4b4f6bfc2c4a800569))

### [0.41.1](https://github.com/unkn0wn-root/resterm/compare/v0.40.1...v0.41.1) (2026-05-29)


### Bug Fixes

* websocket transcript ordering race ([#289](https://github.com/unkn0wn-root/resterm/issues/289)) ([9b24067](https://github.com/unkn0wn-root/resterm/commit/9b240678efb76d34d7a1c1ad0412569c32ebb132))

### [0.40.1](https://github.com/unkn0wn-root/resterm/compare/v0.39.5...v0.40.1) (2026-05-28)


### Bug Fixes

* render response payload ([a621af0](https://github.com/unkn0wn-root/resterm/commit/a621af05b198e647381bb3c03a7da966791aea35))

### [0.39.5](https://github.com/unkn0wn-root/resterm/compare/v0.39.4...v0.39.5) (2026-05-20)

### [0.39.4](https://github.com/unkn0wn-root/resterm/compare/v0.39.3...v0.39.4) (2026-05-18)

### [0.39.3](https://github.com/unkn0wn-root/resterm/compare/v0.39.2...v0.39.3) (2026-05-14)


### Features

* change mode segment and update resterm_base ([64808ae](https://github.com/unkn0wn-root/resterm/commit/64808ae87b7cfb91229ddf5292bba301c6df9242))

### [0.39.2](https://github.com/unkn0wn-root/resterm/compare/v0.39.1...v0.39.2) (2026-05-14)


### Bug Fixes

* remove superscript chars from panes ([ecb8c98](https://github.com/unkn0wn-root/resterm/commit/ecb8c98c63362664a1daa5efee6bb23205154ea0))

### [0.39.1](https://github.com/unkn0wn-root/resterm/compare/v0.38.3...v0.39.1) (2026-05-13)

### [0.38.3](https://github.com/unkn0wn-root/resterm/compare/v0.38.2...v0.38.3) (2026-05-13)


### Bug Fixes

* suppress error modal on workflow step ([#277](https://github.com/unkn0wn-root/resterm/issues/277)) ([45dd582](https://github.com/unkn0wn-root/resterm/commit/45dd582e08f7ba9d6e16d3bbe8520a73144210df))

### [0.38.2](https://github.com/unkn0wn-root/resterm/compare/v0.38.1...v0.38.2) (2026-05-13)


### Bug Fixes

* **ui:** shorten search prompt hints ([772fa9f](https://github.com/unkn0wn-root/resterm/commit/772fa9f6fbe48b014f40c6b1cf331656309e6376))

### [0.38.1](https://github.com/unkn0wn-root/resterm/compare/v0.37.1...v0.38.1) (2026-05-13)

### [0.37.1](https://github.com/unkn0wn-root/resterm/compare/v0.36.3...v0.37.1) (2026-05-08)


### Features

* add Vim style insert entry keys ([#271](https://github.com/unkn0wn-root/resterm/issues/271)) ([728602f](https://github.com/unkn0wn-root/resterm/commit/728602f61d36bdc86f6d102a51c4c2aa3518a0a8))

### [0.36.3](https://github.com/unkn0wn-root/resterm/compare/v0.36.2...v0.36.3) (2026-05-06)

### [0.36.2](https://github.com/unkn0wn-root/resterm/compare/v0.36.1...v0.36.2) (2026-05-06)

### [0.36.1](https://github.com/unkn0wn-root/resterm/compare/v0.35.1...v0.36.1) (2026-05-06)

### [0.35.1](https://github.com/unkn0wn-root/resterm/compare/v0.34.3...v0.35.1) (2026-05-04)

### [0.34.3](https://github.com/unkn0wn-root/resterm/compare/v0.34.2...v0.34.3) (2026-05-03)

### [0.34.2](https://github.com/unkn0wn-root/resterm/compare/v0.34.1...v0.34.2) (2026-05-02)

### [0.34.1](https://github.com/unkn0wn-root/resterm/compare/v0.33.4...v0.34.1) (2026-04-30)


### Features

* add small table to headers and remove head ([#253](https://github.com/unkn0wn-root/resterm/issues/253)) ([eef8926](https://github.com/unkn0wn-root/resterm/commit/eef8926a456b9e0a848291eea0686d05fdcd8112))
* redesign headers tab ([#252](https://github.com/unkn0wn-root/resterm/issues/252)) ([f8dcedb](https://github.com/unkn0wn-root/resterm/commit/f8dcedb772e97e6438a067f1c7e5afdb9c5ed6d0))


### Bug Fixes

* remove extra space for active pane ([#255](https://github.com/unkn0wn-root/resterm/issues/255)) ([b8f84fb](https://github.com/unkn0wn-root/resterm/commit/b8f84fb0b7d561f621ebd3ccd89cde18c071281d))

### [0.33.4](https://github.com/unkn0wn-root/resterm/compare/v0.33.3...v0.33.4) (2026-04-28)


### Bug Fixes

* preserve dirty state and align workspace ref discovery ([7d3e596](https://github.com/unkn0wn-root/resterm/commit/7d3e596c4801a5f59fb14cc1558d27ce8a9b547e))

### [0.33.3](https://github.com/unkn0wn-root/resterm/compare/v0.33.1...v0.33.3) (2026-04-28)


### Features

* add json, js and graphql files ([7caa134](https://github.com/unkn0wn-root/resterm/commit/7caa1342ebaedd09458371518d679ed7482705f5))


### Bug Fixes

* **parser:** bodyref ([8b18084](https://github.com/unkn0wn-root/resterm/commit/8b18084db60bc4d369596fb351e4defa675c5d6b))
* revert line break ([0e4100d](https://github.com/unkn0wn-root/resterm/commit/0e4100d29226a670bb5eac1b38e9c20403095bdd))

### [0.33.1](https://github.com/unkn0wn-root/resterm/compare/v0.32.1...v0.33.1) (2026-04-27)


### Features

* add xml parsing ([1fc67e8](https://github.com/unkn0wn-root/resterm/commit/1fc67e8cd08f49254ce061abfe88da1b809769d5))


### Bug Fixes

* do not accept invalid values as explicit enable flag ([ae05aef](https://github.com/unkn0wn-root/resterm/commit/ae05aef7c32d604558534895b9b7f7fe9754870c))
* **parser:** require spaced body file references ([caf1ecc](https://github.com/unkn0wn-root/resterm/commit/caf1ecc3ea6a8812268f547a84816673b1dbfdba))

### [0.32.1](https://github.com/unkn0wn-root/resterm/compare/v0.31.2...v0.32.1) (2026-04-26)


### Features

* **rts:** add new unix string method ([2b99f0a](https://github.com/unkn0wn-root/resterm/commit/2b99f0ace12fd32d02127fdf1ac6dbeac8ce6e8f))


### Bug Fixes

* classify grpc tunnel conflicts as route failures ([7e4da09](https://github.com/unkn0wn-root/resterm/commit/7e4da091e138543cd82bf73f79c47561f4ebdde5))
* **rts:** parser and VM, remove dead CallMember interface ([0da36b9](https://github.com/unkn0wn-root/resterm/commit/0da36b9bb511d552abe50a500916e5fe6305c8a7))

### [0.31.2](https://github.com/unkn0wn-root/resterm/compare/v0.31.1...v0.31.2) (2026-04-24)


### Features

* limit hints to 15 rows ([f1102b3](https://github.com/unkn0wn-root/resterm/commit/f1102b3f2f5c7ec2ef746e26245a3258a0f16e30))

### [0.31.1](https://github.com/unkn0wn-root/resterm/compare/v0.30.3...v0.31.1) (2026-04-24)


### Features

* redesign workflows ([4460a78](https://github.com/unkn0wn-root/resterm/commit/4460a78cbcba6e712a79fde17658e7e743b6ad06))
* **squashed:** headless api new exit codes ([feace2c](https://github.com/unkn0wn-root/resterm/commit/feace2c42a82ebc0dc4ad046f4637c046317c636))


### Bug Fixes

* ignore low level cache err ([8b3f17c](https://github.com/unkn0wn-root/resterm/commit/8b3f17c41e031815e883dc3f19709ffe4b8322e6))
* **k8s:** keep port-forward key busy while closing failed session ([07bb087](https://github.com/unkn0wn-root/resterm/commit/07bb0877d830efba42198f0a0d85a5314a29eff2))
* **k8s:** keep port-forward key busy while closing stale session ([124012e](https://github.com/unkn0wn-root/resterm/commit/124012e8e7030dffb9d65775f26dd76267d75255))

### [0.30.3](https://github.com/unkn0wn-root/resterm/compare/v0.30.2...v0.30.3) (2026-04-23)


### Features

* **k8s:** improve errors ([934e07a](https://github.com/unkn0wn-root/resterm/commit/934e07aefc36f33f73133cd7138c2cb82b0a2802))
* make cli follow theming of tui ([b30ed68](https://github.com/unkn0wn-root/resterm/commit/b30ed68824d62d81a2a1eec7b05e274fbdab14c7))


### Bug Fixes

* remove leftover wrappers after refactor ([f74a961](https://github.com/unkn0wn-root/resterm/commit/f74a9613bc2f85dde6abd684ce085b000b93472e))
* request selector and response render ([5e2a423](https://github.com/unkn0wn-root/resterm/commit/5e2a423778ca4e97b039502e4acde6ae8171a383))
* tests and allow ovveride header in light theme ([5175b74](https://github.com/unkn0wn-root/resterm/commit/5175b74016cae37eb280fc5f38939e5cfd8d025a))

### [0.30.2](https://github.com/unkn0wn-root/resterm/compare/v0.30.1...v0.30.2) (2026-04-21)


### Features

* **ui:** add request-editor metadata hint popup and preview ([4a819d9](https://github.com/unkn0wn-root/resterm/commit/4a819d9771be9e30f5cd0d576e891d948507faea))

### [0.30.1](https://github.com/unkn0wn-root/resterm/compare/v0.29.2...v0.30.1) (2026-04-21)


### Features

* generic runtime theme picker ([fdb8c6a](https://github.com/unkn0wn-root/resterm/commit/fdb8c6a24030d0a9e431fde16ede635d2fadaab8))
* response snapshot while changing theme ([bdf957d](https://github.com/unkn0wn-root/resterm/commit/bdf957d83f07552a77e8664b435399978e7f567f))


### Bug Fixes

* remove old unused code after refactor ([98eac2e](https://github.com/unkn0wn-root/resterm/commit/98eac2e035651a05ad598decf06be38c86891c42))
* snapshot raw ([3393934](https://github.com/unkn0wn-root/resterm/commit/33939343e09fc2caf328e6917831a4176bc0bad2))
* **ui:** improve contrast for history and help search inputs ([e293b0f](https://github.com/unkn0wn-root/resterm/commit/e293b0f1a3b5e46e5a4bbae0dbcfe795b50e7487))
* **ui:** preserve editor syntax colors on light theme cursor line ([d7f323b](https://github.com/unkn0wn-root/resterm/commit/d7f323b7582f669835829dd2449a09101e59a88b))

### [0.29.2](https://github.com/unkn0wn-root/resterm/compare/v0.29.1...v0.29.2) (2026-04-19)

### [0.29.1](https://github.com/unkn0wn-root/resterm/compare/v0.28.2...v0.29.1) (2026-04-19)


### Features

* **headless,runner:** add reusable run plans for headless execution ([47056a4](https://github.com/unkn0wn-root/resterm/commit/47056a49dae15f92eb3db9956c686242e42d864b))

### [0.28.2](https://github.com/unkn0wn-root/resterm/compare/v0.28.1...v0.28.2) (2026-04-17)


### Features

* make headless api stable ([22a454d](https://github.com/unkn0wn-root/resterm/commit/22a454dce9a90cfbdb7badeaa4ab1446d83875bb))
* use internal string util ([d6aaf6e](https://github.com/unkn0wn-root/resterm/commit/d6aaf6e46b3fc266c8a7e77e3ef59f3c884216a3))

### [0.28.1](https://github.com/unkn0wn-root/resterm/compare/v0.27.3...v0.28.1) (2026-04-17)


### Features

* add cli docs ([8d192e4](https://github.com/unkn0wn-root/resterm/commit/8d192e4b13ebaaf3721154b2d5287db404df9a81))
* add custom cli request picker ([5946175](https://github.com/unkn0wn-root/resterm/commit/5946175f89aacbe321438d6e15621195be39fd27))
* add effective target url and strings util ([fcf8d17](https://github.com/unkn0wn-root/resterm/commit/fcf8d1718d108737403a856a411e5713cf7756b7))
* add histogram ([0c8b8d7](https://github.com/unkn0wn-root/resterm/commit/0c8b8d76a46528f98d22d8b094a172571e5edd3b))
* add PASS badge to the cli ([1e7127d](https://github.com/unkn0wn-root/resterm/commit/1e7127d671705e6c5222a052f279d08ae848a6ee))
* add profile histogram ([c45bb38](https://github.com/unkn0wn-root/resterm/commit/c45bb38815e5e88b579ae733931057429f8143de))
* add some colors to histogram ([3d1f2e8](https://github.com/unkn0wn-root/resterm/commit/3d1f2e8608cf1bca466cfb4953340d42a9f13a43))
* resterm run ([200af87](https://github.com/unkn0wn-root/resterm/commit/200af876cc6fdbcccfc8b517b5ff0eb47e334d2a))


### Bug Fixes

* **auth:** authcmd cache scope and source-dir resolution ([9e5c888](https://github.com/unkn0wn-root/resterm/commit/9e5c8887349bd899131c19214c87f1be2f05b2c2))
* **binaryview:** prefer stable MIME extensions for filename hints ([f0b0eff](https://github.com/unkn0wn-root/resterm/commit/f0b0eff8b421bac2bf9790f7895ca37769768052))
* small code fixes for profiling ([cfcd050](https://github.com/unkn0wn-root/resterm/commit/cfcd050f5dc6440524f9a0719a52c82c440b0266))
* telementry config ([ad482ce](https://github.com/unkn0wn-root/resterm/commit/ad482ce143b20382f80c37ace72f1393e159712d))

### [0.27.3](https://github.com/unkn0wn-root/resterm/compare/v0.27.2...v0.27.3) (2026-04-16)


### ⚠ BREAKING CHANGES

* **headless:** redesign public API and unify run formatting

### Features

* dynamic tab for workflow and profile ([90b280d](https://github.com/unkn0wn-root/resterm/commit/90b280dafd076d402b7b084a315b166b081e6fcf))


### Bug Fixes

* **headless:** restore inferred failure status for public reports ([bf1d3e5](https://github.com/unkn0wn-root/resterm/commit/bf1d3e51012fcd36c5edc283062a4d181109efc4))


* **headless:** redesign public API and unify run formatting ([d611f55](https://github.com/unkn0wn-root/resterm/commit/d611f55eca04a36fa8a99cd78b55da5d33011365))

### [0.27.2](https://github.com/unkn0wn-root/resterm/compare/v0.27.1...v0.27.2) (2026-04-16)


### Features

* add ability to disable cookies per request ([5e7f5b1](https://github.com/unkn0wn-root/resterm/commit/5e7f5b1cf3a020a2b03aa7edbaad9ab055342542))
* add shared store to runtime ([ddac155](https://github.com/unkn0wn-root/resterm/commit/ddac155ba5efef3bb75cdc84fc66a7cf26fe6cd9))
* clean cookie store together with globals ([4404980](https://github.com/unkn0wn-root/resterm/commit/4404980c17252f331c99bb71e0ee8ef3ef7aa6e3))
* cookie store per env ([943a90d](https://github.com/unkn0wn-root/resterm/commit/943a90db7ab6e31206e9a92dedfcb46706d45c32))
* cookies ([0a83cbb](https://github.com/unkn0wn-root/resterm/commit/0a83cbbe1bd9414d1e1863b456c1a22f0c882282))


### Bug Fixes

* add separate hotkey for global cleanup ([81b2f9d](https://github.com/unkn0wn-root/resterm/commit/81b2f9dd6d7a490a11973ded3aa48c4e4d9aae6f))
* better UI names for for-each workflows ([8f92b52](https://github.com/unkn0wn-root/resterm/commit/8f92b52cf5ae120a3805f6638caa3862417f7343))

### [0.27.1](https://github.com/unkn0wn-root/resterm/compare/v0.26.2...v0.27.1) (2026-04-14)


### Features

* add shared registry for globals/locals instead of relying on ui ([347ada6](https://github.com/unkn0wn-root/resterm/commit/347ada6c3d20d30de4a06fb655309326cd880560))
* add websocket and streaming to help modal ([3039487](https://github.com/unkn0wn-root/resterm/commit/30394876ae6f79a810ccb3b7a1d19f11b18ff78c))
* add websocket help test ([e4568de](https://github.com/unkn0wn-root/resterm/commit/e4568de0db57fd345adf9f87f8e6dd8e6c680020))
* **engine,headless,api:** add headless execution engine and workflow runtime ([232f868](https://github.com/unkn0wn-root/resterm/commit/232f86888d5c770f829bf97197ec0d4bd48a77e3))
* move api -> headless and fix some small issues ([cc7565b](https://github.com/unkn0wn-root/resterm/commit/cc7565b51ac5dba43b76eee645c8809fb3f3ac97))
* **oauth:** centralize config normalization ([1eb53a9](https://github.com/unkn0wn-root/resterm/commit/1eb53a9e6c2a02425b2ec82a2235eb5a6759bc1b))


### Bug Fixes

* remove old unused code ([648685e](https://github.com/unkn0wn-root/resterm/commit/648685e33e74a674d81a175683ab84094e7f9da2))
* revert changes made by initial headless runner in resterm ([44d0350](https://github.com/unkn0wn-root/resterm/commit/44d03504c25dda8d6f97306d225597ad1302f2c5))

### [0.26.2](https://github.com/unkn0wn-root/resterm/compare/v0.26.1...v0.26.2) (2026-04-10)


### Features

* add websocket mode bindings ([21c1553](https://github.com/unkn0wn-root/resterm/commit/21c1553cb818222cbc494bcb5f2746134cb485c2))


### Bug Fixes

* focus, keys chord stale and update help ([523d5e3](https://github.com/unkn0wn-root/resterm/commit/523d5e3bf417b9a89b240dce9caf3415d094f4bd))
* websocket persistance conn ([32e58d1](https://github.com/unkn0wn-root/resterm/commit/32e58d169b0c0227c15762295a847ab39e067ec5))

### [0.26.1](https://github.com/unkn0wn-root/resterm/compare/v0.25.2...v0.26.1) (2026-04-08)


### Features

* add global auth ([80d1acf](https://github.com/unkn0wn-root/resterm/commit/80d1acfcbf0d1ebdba80a60156d73ab91a3f1ed4))


### Bug Fixes

* **auth:** same type, same receiver name ([08a9a0f](https://github.com/unkn0wn-root/resterm/commit/08a9a0f203c57d5c0234acbe60070a2f4d487f31))

### [0.25.2](https://github.com/unkn0wn-root/resterm/compare/v0.25.1...v0.25.2) (2026-04-08)


### Features

* make auth command reuse already cached key via cache_key ([19a3335](https://github.com/unkn0wn-root/resterm/commit/19a3335f57dc62af5f750b2bd80f35e3f2eada63))

### [0.25.1](https://github.com/unkn0wn-root/resterm/compare/v0.24.3...v0.25.1) (2026-04-08)


### Features

* add auth hints to the editor ([14a263e](https://github.com/unkn0wn-root/resterm/commit/14a263e032c34ac16ffddfe75bafa64f1bb69574))
* authcmd ([48e4472](https://github.com/unkn0wn-root/resterm/commit/48e4472f975ad1376a85ad7465acd362b2227e6e))


### Bug Fixes

* allow unquoted JSON argv in [@auth](https://github.com/auth) command ([f4bc1a0](https://github.com/unkn0wn-root/resterm/commit/f4bc1a097e32e035d136b70441bfe7394bc688d5))
* **lint:** run_test.go ([fb2366b](https://github.com/unkn0wn-root/resterm/commit/fb2366b71d3cfcc9ba3a84355e0eb980a2e12a46))

### [0.24.3](https://github.com/unkn0wn-root/resterm/compare/v0.24.2...v0.24.3) (2026-04-05)


### Features

* surface environment files in workspace navigator and file listing ([7566c80](https://github.com/unkn0wn-root/resterm/commit/7566c807aabcb99cd04d7a9051be9bc8b504d6e1))
* **ui:** add search/filter to help overlay ([395beb0](https://github.com/unkn0wn-root/resterm/commit/395beb01ae3525366f858ff1708ba7f9ac2818ef))

### [0.24.2](https://github.com/unkn0wn-root/resterm/compare/v0.24.1...v0.24.2) (2026-04-04)

### [0.24.1](https://github.com/unkn0wn-root/resterm/compare/v0.23.6...v0.24.1) (2026-04-02)


### Features

* add Explain preview for request inspection ([8cd0ea5](https://github.com/unkn0wn-root/resterm/commit/8cd0ea5263731bed0630cf2cae987139764c0c7b))

### [0.23.6](https://github.com/unkn0wn-root/resterm/compare/v0.23.5...v0.23.6) (2026-02-26)


### Bug Fixes

* **parser:** ignore unknown commented directives outside req so trailing shorthand vars stay file-scoped ([af3c080](https://github.com/unkn0wn-root/resterm/commit/af3c080d7c4d00a9909fa32deb0c99090cdc9346))

### [0.23.5](https://github.com/unkn0wn-root/resterm/compare/v0.23.4...v0.23.5) (2026-02-23)

### [0.23.4](https://github.com/unkn0wn-root/resterm/compare/v0.23.3...v0.23.4) (2026-02-22)

### [0.23.3](https://github.com/unkn0wn-root/resterm/compare/v0.23.2...v0.23.3) (2026-02-20)

### [0.23.2](https://github.com/unkn0wn-root/resterm/compare/v0.23.1...v0.23.2) (2026-02-16)


### Features

* add $shared env vars ([87bceae](https://github.com/unkn0wn-root/resterm/commit/87bceae396e92f0477c0bdbbf52a8a7958dca65b))
* add resterm import/export/pack/unpack collections ([6c87d67](https://github.com/unkn0wn-root/resterm/commit/6c87d6735217631c12226a1d427a7e0c36523dc3))
* prevent $shared from being used as a concrete env ([0006fcb](https://github.com/unkn0wn-root/resterm/commit/0006fcbf0a267b7557681e78393cb98f7676c32c))

### [0.23.1](https://github.com/unkn0wn-root/resterm/compare/v0.22.0...v0.23.1) (2026-02-15)


### Features

* add Kubernetes port-forward support ([b630a46](https://github.com/unkn0wn-root/resterm/commit/b630a463746f4bcd20cc2bc9c21157a0f08caf79))


### Bug Fixes

* ci ([aea7a09](https://github.com/unkn0wn-root/resterm/commit/aea7a0993e29c9631a550fb089aa7f4b65d584f9))

## [0.22.0](https://github.com/unkn0wn-root/resterm/compare/v0.21.5...v0.22.0) (2026-02-11)


### Features

* **squashed:** sqlite for history ([a8c9d4b](https://github.com/unkn0wn-root/resterm/commit/a8c9d4bd15ec6243e590c63ee49e28313338234f))


### Bug Fixes

* **history:** print subcommand help and skip legacy JSON reads after migration ([db6ba1c](https://github.com/unkn0wn-root/resterm/commit/db6ba1cc7913a825f22a0ea4c0b4cc7cd033dd11))

### [0.21.5](https://github.com/unkn0wn-root/resterm/compare/v0.21.4...v0.21.5) (2026-02-09)


### Features

* **capture:** add strict mode and better warnings ([b58c0da](https://github.com/unkn0wn-root/resterm/commit/b58c0da313570acbb53312b4add4e2e662b9a2bd))
* **capture:** support RST expressions and extract capture evaluator ([cf2cb31](https://github.com/unkn0wn-root/resterm/commit/cf2cb31ad3f1793b36a1402d755e0c2b029568ba))


### Bug Fixes

* **capture:** avoid false legacy template detection for quoted markers ([5fa6938](https://github.com/unkn0wn-root/resterm/commit/5fa69388110394e6b6ee291e2806675a37cd7cc4))
* lint ([aa0cf1b](https://github.com/unkn0wn-root/resterm/commit/aa0cf1b73b00c7175c84a973fe507a8dac700865))

### [0.21.4](https://github.com/unkn0wn-root/resterm/compare/v0.21.3...v0.21.4) (2026-02-07)


### Features

* add [@patch](https://github.com/patch) profiles and extend [@apply](https://github.com/apply) with use=, auth, settings ([4265b56](https://github.com/unkn0wn-root/resterm/commit/4265b566241ef969805180210ea4cd858978a463))

### [0.21.3](https://github.com/unkn0wn-root/resterm/compare/v0.21.2...v0.21.3) (2026-02-05)

### [0.21.2](https://github.com/unkn0wn-root/resterm/compare/v0.21.1...v0.21.2) (2026-02-02)


### Features

* add brew detect to resterm update ([2090caf](https://github.com/unkn0wn-root/resterm/commit/2090cafcb2b652de0107043d7ca53ff58aa99ed6))
* add resterm init cmd ([7388603](https://github.com/unkn0wn-root/resterm/commit/73886035c62aeaa37ee68f4f2898b775c289c51f))


### Bug Fixes

* golci ([10e9440](https://github.com/unkn0wn-root/resterm/commit/10e9440a4a93a74df816289886b8d44b3268381a))
* resterm placeholder on startup ([9970a9d](https://github.com/unkn0wn-root/resterm/commit/9970a9d27e9a3a0ca34c1a28cb2d6b9b25780635))

### [0.21.1](https://github.com/unkn0wn-root/resterm/compare/v0.20.3...v0.21.1) (2026-01-30)


### Features

* rewrite response wrapping logic ([a461e21](https://github.com/unkn0wn-root/resterm/commit/a461e21cab1a6141dba9e831d0f36bcbab2cb851))


### Bug Fixes

* preserve ANSI colors across wraps and avoid indent-only lines ([423df16](https://github.com/unkn0wn-root/resterm/commit/423df16db73c01b646f71ad6f775cead30f436fc))

### [0.20.3](https://github.com/unkn0wn-root/resterm/compare/v0.20.2...v0.20.3) (2026-01-30)


### Features

* async wrap ([d7f5ade](https://github.com/unkn0wn-root/resterm/commit/d7f5ade878f1ee96a5952a1e9ce583e88dd83d5d))
* **ui:** async response formatting with ctx ([c75151b](https://github.com/unkn0wn-root/resterm/commit/c75151b107b42e1bb393111171f087ec7caaa426))


### Bug Fixes

* tests and use new cacheForTab ([747f83b](https://github.com/unkn0wn-root/resterm/commit/747f83b3c75e354251063e3c97919ecbddfc77e1))

### [0.20.2](https://github.com/unkn0wn-root/resterm/compare/v0.20.1...v0.20.2) (2026-01-29)


### Features

* activate cursor with v ([506a162](https://github.com/unkn0wn-root/resterm/commit/506a1622c49c219928518df60facba40fe25714e))


### Bug Fixes

* tests ([79bfc73](https://github.com/unkn0wn-root/resterm/commit/79bfc73363aa7f94caaeaef5c6e8da47c184acaa))
* **ui:** preserve real trailing newlines and skip idle cursor decoration ([4b45f42](https://github.com/unkn0wn-root/resterm/commit/4b45f42dbca9ce33be3809897ce767e992a46117))

### [0.20.1](https://github.com/unkn0wn-root/resterm/compare/v0.20.0...v0.20.1) (2026-01-28)


### Bug Fixes

* repeatable chord to require matching key ([91a8a29](https://github.com/unkn0wn-root/resterm/commit/91a8a2902ac56da59e2818a9a30e9d90639646ab))

## [0.20.0](https://github.com/unkn0wn-root/resterm/compare/v0.19.2...v0.20.0) (2026-01-28)


### Features

* add copy selection to response tab ([5495b0c](https://github.com/unkn0wn-root/resterm/commit/5495b0cd409e3c6768e5ac55e4d4e5b871187cae))
* add cursor ([e568e6c](https://github.com/unkn0wn-root/resterm/commit/e568e6c218615971baac9812bb670c1a4a07c4eb))


### Bug Fixes

* scrolling with cursor enabled ([a756f0b](https://github.com/unkn0wn-root/resterm/commit/a756f0b15264e13d4a718e0e35a99c826eba3fb0))
* scrolling with cursor enabled ([4b6c23f](https://github.com/unkn0wn-root/resterm/commit/4b6c23f51f1496dffc88afa97e4ceec709c4952e))
* tests ([c133745](https://github.com/unkn0wn-root/resterm/commit/c133745e2d64c8d611539e76cf222095fd884621))

### [0.19.2](https://github.com/unkn0wn-root/resterm/compare/v0.19.1...v0.19.2) (2026-01-27)


### Features

* add duration offsets for timestamps and RTS time helpers ([c3679e6](https://github.com/unkn0wn-root/resterm/commit/c3679e6ed865bc9ec131be817ba9195baeda710f))


### Bug Fixes

* **editor:** make visual selection inclusive ([35fe52b](https://github.com/unkn0wn-root/resterm/commit/35fe52bdbbc952e465947e7f29f2d3c6258c7dbf))
* **httpclient:** preserve graphql GET URL mutation and expand override templates ([4307853](https://github.com/unkn0wn-root/resterm/commit/4307853c7944d226c3115ee4d5cd91af3bab1d53))

### [0.19.1](https://github.com/unkn0wn-root/resterm/compare/v0.18.6...v0.19.1) (2026-01-21)


### Features

* http-version setting with strict HTTP/2 enforcement ([5a58adc](https://github.com/unkn0wn-root/resterm/commit/5a58adc42dee2d0b59e4048229f19df6a19b796c))
* **restermscript:** add top level module def ([ce2c670](https://github.com/unkn0wn-root/resterm/commit/ce2c67026c38aa34e6ecedd9bc581f41efee5fb9))
* **rts:** add preflight `[@use](https://github.com/use)` alias resolution ([3e4fd66](https://github.com/unkn0wn-root/resterm/commit/3e4fd66f531cbfe534d5b53d8858b3b9b82afd54))

### [0.18.6](https://github.com/unkn0wn-root/resterm/compare/v0.18.5...v0.18.6) (2026-01-17)


### Bug Fixes

* validate workflow expect values ([ac0570d](https://github.com/unkn0wn-root/resterm/commit/ac0570d78dfe77b78ed2ae85eff05f65fa7d3d70))
* workflow expect status handling ([4e12f64](https://github.com/unkn0wn-root/resterm/commit/4e12f643cc33577e78636fcb91fed940e9fb95fb))

### [0.18.5](https://github.com/unkn0wn-root/resterm/compare/v0.18.4...v0.18.5) (2026-01-14)

### [0.18.4](https://github.com/unkn0wn-root/resterm/compare/v0.18.3...v0.18.4) (2026-01-14)


### Bug Fixes

* template expansion via rts scripts and stdlib ([6799099](https://github.com/unkn0wn-root/resterm/commit/6799099e8f7ea005301980b9c585d0202225edc2))

### [0.18.3](https://github.com/unkn0wn-root/resterm/compare/v0.18.2...v0.18.3) (2026-01-14)

### [0.18.2](https://github.com/unkn0wn-root/resterm/compare/v0.18.1...v0.18.2) (2026-01-13)

### [0.18.1](https://github.com/unkn0wn-root/resterm/compare/v0.17.2...v0.18.1) (2026-01-13)


### Features

* extend std lib and docs ([326c536](https://github.com/unkn0wn-root/resterm/commit/326c5362340edbe730617e70c766d898a5caebd2))

### [0.17.2](https://github.com/unkn0wn-root/resterm/compare/v0.17.1...v0.17.2) (2026-01-13)


### Bug Fixes

* **textarea:** normalize crlf input ([374c72b](https://github.com/unkn0wn-root/resterm/commit/374c72b7bca8699a13254febcbe2a99b5f915e78))

### [0.17.1](https://github.com/unkn0wn-root/resterm/compare/v0.16.3...v0.17.1) (2026-01-11)

### [0.16.3](https://github.com/unkn0wn-root/resterm/compare/v0.16.2...v0.16.3) (2026-01-10)

### [0.16.2](https://github.com/unkn0wn-root/resterm/compare/v0.16.1...v0.16.2) (2026-01-10)

### [0.16.1](https://github.com/unkn0wn-root/resterm/compare/v0.16.0...v0.16.1) (2026-01-09)


### Features

* add latency ascii to headers ([7bb18e1](https://github.com/unkn0wn-root/resterm/commit/7bb18e1d5f4b3df7c9dc74ead41f1ba1c0bfb2cd))
* **history:** add 'gg' and 'G' to jump to first and last and PageUp/Down to jump between pages ([96b2259](https://github.com/unkn0wn-root/resterm/commit/96b225946b0deef833a5bb70d093e1832be0a8ff))
* sending request brings back response tab when minimized ([1872d3a](https://github.com/unkn0wn-root/resterm/commit/1872d3a3b422bb65779eb89ffa94c599d68b118a))
* use status message for unnamed requests in global/file scope ([8eecf3d](https://github.com/unkn0wn-root/resterm/commit/8eecf3d09284473a240a99af35471b46bece0202))


### Bug Fixes

* opening request unminimize editor ([6a261be](https://github.com/unkn0wn-root/resterm/commit/6a261beebb6ede3ab8b9bbaecb4c438ce1c6b54d))

## [0.16.0](https://github.com/unkn0wn-root/resterm/compare/v0.15.2...v0.16.0) (2026-01-09)

### [0.15.2](https://github.com/unkn0wn-root/resterm/compare/v0.15.1...v0.15.2) (2026-01-08)

### [0.15.1](https://github.com/unkn0wn-root/resterm/compare/v0.15.0...v0.15.1) (2026-01-07)


### Bug Fixes

* **editor:** align P paste with Vim semantics ([8b449b2](https://github.com/unkn0wn-root/resterm/commit/8b449b29c55eb04e8f97dbf89e675118cb8ac332))
* **editor:** make visual mode include caret rune for selection ([e20006c](https://github.com/unkn0wn-root/resterm/commit/e20006c6526673b3bc24952350cfb643a104b3d0))
* **editor:** Vim word motions in editor ([3c9bcc4](https://github.com/unkn0wn-root/resterm/commit/3c9bcc4212b3d0802033481cab06f1afdc149e61))
* **textarea:** apply sidescroll margin before overflow ([1b9c7ee](https://github.com/unkn0wn-root/resterm/commit/1b9c7ee25a23674d26662e0ae98f7580b377f208))

## [0.15.0](https://github.com/unkn0wn-root/resterm/compare/v0.14.2...v0.15.0) (2026-01-03)


### Features

* add tls to trace ([103e7cb](https://github.com/unkn0wn-root/resterm/commit/103e7cb25c09294c6ff968bd51b39c36462f45fb))

### [0.14.2](https://github.com/unkn0wn-root/resterm/compare/v0.14.1...v0.14.2) (2026-01-01)

### [0.14.1](https://github.com/unkn0wn-root/resterm/compare/v0.13.6...v0.14.1) (2025-12-30)

### [0.13.6](https://github.com/unkn0wn-root/resterm/compare/v0.13.5...v0.13.6) (2025-12-30)

### [0.13.5](https://github.com/unkn0wn-root/resterm/compare/v0.13.4...v0.13.5) (2025-12-29)


### Features

* add more methods/func coloring to rts editor ([b6ed022](https://github.com/unkn0wn-root/resterm/commit/b6ed022e9b911ea453d6e09240635fe1ff82fcc3))


### Bug Fixes

* don't expand file that has no children ([d865d5b](https://github.com/unkn0wn-root/resterm/commit/d865d5b6dd55972a1f423b0ad50cf15d77d1fd3b))
* when pressing 'l' on .rts file, set focus to the editor ([8b2ad88](https://github.com/unkn0wn-root/resterm/commit/8b2ad88b0326b8f595878a75b0feb7b0a3d9c8ae))

### [0.13.4](https://github.com/unkn0wn-root/resterm/compare/v0.13.3...v0.13.4) (2025-12-29)

### [0.13.3](https://github.com/unkn0wn-root/resterm/compare/v0.13.2...v0.13.3) (2025-12-29)

### [0.13.2](https://github.com/unkn0wn-root/resterm/compare/v0.13.1...v0.13.2) (2025-12-26)

### [0.13.1](https://github.com/unkn0wn-root/resterm/compare/v0.13.0...v0.13.1) (2025-12-26)

## [0.13.0](https://github.com/unkn0wn-root/resterm/compare/v0.12.0...v0.13.0) (2025-12-25)

## [0.12.0](https://github.com/unkn0wn-root/resterm/compare/v0.11.9...v0.12.0) (2025-12-19)


### Features

* rework minimize panes. Hide panes to make more room for other ([6e36871](https://github.com/unkn0wn-root/resterm/commit/6e36871264c031945b9526a00eafb9d0ab2c6b67))

### [0.11.9](https://github.com/unkn0wn-root/resterm/compare/v0.11.8...v0.11.9) (2025-12-19)


### Bug Fixes

* keep cursor based selection safe and sync navigator at EOF ([5dbb7df](https://github.com/unkn0wn-root/resterm/commit/5dbb7df491d4108f9695e1f67f952b8ae2b1785a))

### [0.11.8](https://github.com/unkn0wn-root/resterm/compare/v0.11.7...v0.11.8) (2025-12-19)


### Bug Fixes

* keep navigator state stable and restore cursor request fallback ([c20aac3](https://github.com/unkn0wn-root/resterm/commit/c20aac3a2b3590cc86d0674bc1e7f05060b38d11))

### [0.11.7](https://github.com/unkn0wn-root/resterm/compare/v0.11.6...v0.11.7) (2025-12-19)


### Features

* use reflow when generating hex/base64 and cache the results ([c2c8df9](https://github.com/unkn0wn-root/resterm/commit/c2c8df993fd3d59b2c71640c24701bf0c29506f5))


### Bug Fixes

* flickering on hex/base64 generation ([e00702f](https://github.com/unkn0wn-root/resterm/commit/e00702fd68f3ce0a1656ab21d8a6b82f7041c90c))
* reflow only for hex/base64 ([54f182f](https://github.com/unkn0wn-root/resterm/commit/54f182fcceffa857320af90d098d8e73cf68b8ce))

### [0.11.6](https://github.com/unkn0wn-root/resterm/compare/v0.11.5...v0.11.6) (2025-12-18)

### [0.11.5](https://github.com/unkn0wn-root/resterm/compare/v0.11.4...v0.11.5) (2025-12-18)


### Features

* async loading binary ([cad1dd3](https://github.com/unkn0wn-root/resterm/commit/cad1dd3dde1506b6ea1af2b6d0fe81bcbb4617da))
* cache hex/base64 bin response ([25cf7fa](https://github.com/unkn0wn-root/resterm/commit/25cf7fa4fc627362a51a0a714281a235872ca77b))
* defer large bin responses and add new shortcut to explicitly get whole body ([5c1e7d7](https://github.com/unkn0wn-root/resterm/commit/5c1e7d7ea06444ae99f52bbb76218a653fc8c507))

### [0.11.4](https://github.com/unkn0wn-root/resterm/compare/v0.11.3...v0.11.4) (2025-12-17)


### Bug Fixes

* **websocket:** timeout ([827abd7](https://github.com/unkn0wn-root/resterm/commit/827abd746e57aadc68dd76829d90bc42558f41f5))
* **websocket:** timeout via metadata ([3e1992a](https://github.com/unkn0wn-root/resterm/commit/3e1992afc21351a12455f8218c31dd07c7698ca0))

### [0.11.3](https://github.com/unkn0wn-root/resterm/compare/v0.11.2...v0.11.3) (2025-12-17)


### Bug Fixes

* **raw tab:** remove duplicate headers on empty response ([bcbb2cd](https://github.com/unkn0wn-root/resterm/commit/bcbb2cdd0cb3c4e3ee25304d9fc60e7be669a24f))

### [0.11.2](https://github.com/unkn0wn-root/resterm/compare/v0.11.1...v0.11.2) (2025-12-16)


### Bug Fixes

* add new bin response motions to help modal ([d78fdf9](https://github.com/unkn0wn-root/resterm/commit/d78fdf997756aa8355c9a200341c4a86859441db))

### [0.11.1](https://github.com/unkn0wn-root/resterm/compare/v0.11.0...v0.11.1) (2025-12-16)


### Features

* add gg/G jump up/down for each pane ([eba92c6](https://github.com/unkn0wn-root/resterm/commit/eba92c63784f7887aee0ce22d2954fcb758b4845))
* add quick jump (gg/G) in response tab ([e203244](https://github.com/unkn0wn-root/resterm/commit/e203244a2d894163f82c9086215fab47652bd410))
* input box for saving binary response ([d79d00a](https://github.com/unkn0wn-root/resterm/commit/d79d00af8098cefee750493300ecf91a5cb415ca))


### Bug Fixes

* keep grpc responses json friendly while exposing wire bytes ([f762bbe](https://github.com/unkn0wn-root/resterm/commit/f762bbe1582d7a4f6a781745695120987e5e934c))
* resync panes without clearing the whole terminal ([360f243](https://github.com/unkn0wn-root/resterm/commit/360f2434d4f311ef6dc11171db2f7d1094bb259f))

## [0.11.0](https://github.com/unkn0wn-root/resterm/compare/v0.10.5...v0.11.0) (2025-12-15)


### Features

* add file watcher to watch changes for opened file ([4b96268](https://github.com/unkn0wn-root/resterm/commit/4b962689efed8599a51f9c83376a79bc45343e7d))
* make extended file search opt-in and improve parsing secrets ([8dfe38b](https://github.com/unkn0wn-root/resterm/commit/8dfe38b7ae08c2a54ef5a440615f0c337409c475))


### Bug Fixes

* respect no fallback file lookup ([6cb7016](https://github.com/unkn0wn-root/resterm/commit/6cb701678dfceb96ef48e947777d14f83a9778a6))
* tests ([093074a](https://github.com/unkn0wn-root/resterm/commit/093074a6ad1cd11352c47fe609248ae2d92b5bac))
* **watcher:** show warn modal on local unsaved changes ([dfea2ad](https://github.com/unkn0wn-root/resterm/commit/dfea2ad093b3da8721d6e7927274918a98b71893))

### [0.10.5](https://github.com/unkn0wn-root/resterm/compare/v0.10.4...v0.10.5) (2025-12-12)


### Features

* save custom layout settings to persist after closing resterm ([5c1d41a](https://github.com/unkn0wn-root/resterm/commit/5c1d41a8a8f1a30353956e7c37499f6244470e47))

### [0.10.4](https://github.com/unkn0wn-root/resterm/compare/v0.10.3...v0.10.4) (2025-12-11)


### Features

* add 'type-writer' like scroll to the nav bar, editor and workflows ([510bba8](https://github.com/unkn0wn-root/resterm/commit/510bba88b20c73d204b619050724b40fdf6104e1))
* add jump to request shortcut and focus on request in editor while sending request ([7e0e0d6](https://github.com/unkn0wn-root/resterm/commit/7e0e0d658efd8263cbc02d37233b4ad3b39da7eb))


### Bug Fixes

* space should not bypass view mode ([33ffe45](https://github.com/unkn0wn-root/resterm/commit/33ffe458a0d4a300d9655a5b620de5bd0f02e938))

### [0.10.3](https://github.com/unkn0wn-root/resterm/compare/v0.10.2...v0.10.3) (2025-12-11)


### Bug Fixes

* display 1 script label ([e657615](https://github.com/unkn0wn-root/resterm/commit/e657615f5552f1d67a72451ba3f11cdc9db370e9))

### [0.10.2](https://github.com/unkn0wn-root/resterm/compare/v0.10.1...v0.10.2) (2025-12-10)

### [0.10.1](https://github.com/unkn0wn-root/resterm/compare/v0.10.0...v0.10.1) (2025-12-10)


### Bug Fixes

* don't expand at second right arrow press ([5a87ef0](https://github.com/unkn0wn-root/resterm/commit/5a87ef07c6bc97297b1fcaa378f76b076896b66b))

## [0.10.0](https://github.com/unkn0wn-root/resterm/compare/v0.9.5...v0.10.0) (2025-12-09)

### [0.9.5](https://github.com/unkn0wn-root/resterm/compare/v0.9.4...v0.9.5) (2025-12-07)


### Features

* abstract hints/autocomplete to ui pkg ([3ded126](https://github.com/unkn0wn-root/resterm/commit/3ded1265c621fc7ec39c937b224533a055c4c338))
* add editor hints to setting(s) ([a415db6](https://github.com/unkn0wn-root/resterm/commit/a415db64037e95ef54d73dc52d7d59b073920e62))
* add hints manager ([9fc3070](https://github.com/unkn0wn-root/resterm/commit/9fc3070d0cb5246d8b59a27d7f57f2c01b65318b))

### [0.9.4](https://github.com/unkn0wn-root/resterm/compare/v0.9.3...v0.9.4) (2025-12-06)


### Bug Fixes

* lint ([5b6ea7b](https://github.com/unkn0wn-root/resterm/commit/5b6ea7b76b643d6a8282055e92f547fbd32c800b))

### [0.9.3](https://github.com/unkn0wn-root/resterm/compare/v0.9.2...v0.9.3) (2025-12-06)


### Bug Fixes

* help overlay was swallowing the profile scheduler command ([675512b](https://github.com/unkn0wn-root/resterm/commit/675512bcadda1fc3d3c0aa61ac206327b32e13cc))

### [0.9.2](https://github.com/unkn0wn-root/resterm/compare/v0.9.1...v0.9.2) (2025-12-05)


### Features

* cancel pre-request scripts ([1aa2d19](https://github.com/unkn0wn-root/resterm/commit/1aa2d19e885403205586b15b00afb81979763f1c))


### Bug Fixes

* do not ovveride pinned pane ([c8c1ffb](https://github.com/unkn0wn-root/resterm/commit/c8c1ffb71984435a847bb82c8fba04bfbaba6601))
* pre-requests cancelation ([2d4464f](https://github.com/unkn0wn-root/resterm/commit/2d4464f661c3d3da68fc8877b76978f2e9cfe30e))
* resync response panes after building the summary ([91bb7a3](https://github.com/unkn0wn-root/resterm/commit/91bb7a39243f922b20034e28d54144ab4f7bb4c4))

### [0.9.1](https://github.com/unkn0wn-root/resterm/compare/v0.9.0...v0.9.1) (2025-12-04)

## [0.9.0](https://github.com/unkn0wn-root/resterm/compare/v0.8.5...v0.9.0) (2025-12-04)

### [0.8.5](https://github.com/unkn0wn-root/resterm/compare/v0.8.4...v0.8.5) (2025-12-01)


### Bug Fixes

* clear search in response tab ([1b87b10](https://github.com/unkn0wn-root/resterm/commit/1b87b105cb5d2bd2554559fba93a7087e066ecc7))
* search ([fcd2176](https://github.com/unkn0wn-root/resterm/commit/fcd2176afb55dc323556c71c19d8fc93adcc86b5))
* worflow search and better worflows navigation ([0f8ee5f](https://github.com/unkn0wn-root/resterm/commit/0f8ee5f8f02bc4c2e0ae932ba6845907efc40f0f))

### [0.8.4](https://github.com/unkn0wn-root/resterm/compare/v0.8.3...v0.8.4) (2025-11-29)


### Features

* prettify grpc response in workflows ([cefe457](https://github.com/unkn0wn-root/resterm/commit/cefe45733004751f2b63b1142af8c981350140ba))


### Bug Fixes

* avoid secret leaks in status/list labels and refresh on env change ([c32d638](https://github.com/unkn0wn-root/resterm/commit/c32d638c58e34708a826772b4fd87bed02305bb4))

### [0.8.3](https://github.com/unkn0wn-root/resterm/compare/v0.8.2...v0.8.3) (2025-11-28)


### Features

* improve workflow stats navigation and align gRPC display with HTTP formatting ([3b3dfe7](https://github.com/unkn0wn-root/resterm/commit/3b3dfe798e970d73e90eeebd34e046948e7e1b92))

### [0.8.2](https://github.com/unkn0wn-root/resterm/compare/v0.8.1...v0.8.2) (2025-11-27)


### Features

* add request-headers toggle, capture request metadata, and add scroll to workflows with j/k ([0255878](https://github.com/unkn0wn-root/resterm/commit/02558789597365a33112adcc2b0574c29e36ec15))

### [0.8.1](https://github.com/unkn0wn-root/resterm/compare/v0.8.0...v0.8.1) (2025-11-27)

## [0.8.0](https://github.com/unkn0wn-root/resterm/compare/v0.7.8...v0.8.0) (2025-11-23)


### Features

* wip - ssh ([9ccb01e](https://github.com/unkn0wn-root/resterm/commit/9ccb01e06eedf0e5a899e51129147f68037d679d))


### Bug Fixes

* don't double unlock and panic ([6baa5fd](https://github.com/unkn0wn-root/resterm/commit/6baa5fd55bf267d1237608e0013fb3fc6e288e19))
* grpc via ssh tunnel ([c00b4a4](https://github.com/unkn0wn-root/resterm/commit/c00b4a47f4fc8975b556f8cf48fa62a2f6034038))
* linter ([b73def9](https://github.com/unkn0wn-root/resterm/commit/b73def9d3038d8e14c64d4ed8469eb6128192e49))

### [0.7.8](https://github.com/unkn0wn-root/resterm/compare/v0.7.7...v0.7.8) (2025-11-21)

### [0.7.7](https://github.com/unkn0wn-root/resterm/compare/v0.7.6...v0.7.7) (2025-11-21)

### [0.7.6](https://github.com/unkn0wn-root/resterm/compare/v0.7.5...v0.7.6) (2025-11-20)

### [0.7.5](https://github.com/unkn0wn-root/resterm/compare/v0.7.4...v0.7.5) (2025-11-20)


### Bug Fixes

* profile report window, histogram styling and add profile param hints ([06d875e](https://github.com/unkn0wn-root/resterm/commit/06d875e2c7c8b3a5123706f636417ef93730447c))

### [0.7.4](https://github.com/unkn0wn-root/resterm/compare/v0.7.3...v0.7.4) (2025-11-19)


### Features

* add copy to clipboard shortcut for response ([246a765](https://github.com/unkn0wn-root/resterm/commit/246a7651be03982651135a95c25165cb221eb15b))

### [0.7.3](https://github.com/unkn0wn-root/resterm/compare/v0.7.2...v0.7.3) (2025-11-12)

### [0.7.2](https://github.com/unkn0wn-root/resterm/compare/v0.7.1...v0.7.2) (2025-11-12)


### Features

* read .env file with passing --env-file ([b97846a](https://github.com/unkn0wn-root/resterm/commit/b97846a5e8d775d07620eeb2931466e89eb3d650))

### [0.7.1](https://github.com/unkn0wn-root/resterm/compare/v0.7.0...v0.7.1) (2025-11-11)


### Features

* add configurable keyboard bindings + dynamic help overlay ([1d3c624](https://github.com/unkn0wn-root/resterm/commit/1d3c624e37e8adc1fc982c265cbf2b4df6ca417e))

## [0.7.0](https://github.com/unkn0wn-root/resterm/compare/v0.6.4...v0.7.0) (2025-11-09)


### Features

* **compare:** add multi environment diff workflow ([8928427](https://github.com/unkn0wn-root/resterm/commit/8928427232ed48451b7697bbe2260adb9bbdfb36))


### Bug Fixes

* linter ([0783256](https://github.com/unkn0wn-root/resterm/commit/078325644e88cf477aed96ae74ab6a4e448326a2))

### [0.6.4](https://github.com/unkn0wn-root/resterm/compare/v0.6.3...v0.6.4) (2025-11-06)


### Features

* **ui:** add pane minimization toggles and zoom handling ([81abf38](https://github.com/unkn0wn-root/resterm/commit/81abf3847313463956a6663f5c648a3ae1647f77))


### Bug Fixes

* powershell install script ([f5bd8ba](https://github.com/unkn0wn-root/resterm/commit/f5bd8bac874467ae3f42abbdea99f09f0156d3c3))
* remove old func and var after recent changes ([f829d48](https://github.com/unkn0wn-root/resterm/commit/f829d48e5ed873683a75d650336541f8cbc65baf))

### [0.6.3](https://github.com/unkn0wn-root/resterm/compare/v0.6.2...v0.6.3) (2025-11-01)

### Features

* add pane minimize toggles and zoom mode for sidebar/editor/response panes

### [0.6.2](https://github.com/unkn0wn-root/resterm/compare/v0.6.1...v0.6.2) (2025-11-01)


### Features

* improve response summary content-length rendering ([0ed32ab](https://github.com/unkn0wn-root/resterm/commit/0ed32ab5f5ef7591a811e64b5a2bf55987805518))

### [0.6.1](https://github.com/unkn0wn-root/resterm/compare/v0.6.0...v0.6.1) (2025-10-31)


### Features

* add content-length to the response sum ([596dc5d](https://github.com/unkn0wn-root/resterm/commit/596dc5d99fbe8ecb30cc0c332675b769706340aa))

## [0.6.0](https://github.com/unkn0wn-root/resterm/compare/v0.5.2...v0.6.0) (2025-10-26)


### Features

* add HTTP tracing, timeline UI, and OTEL export support ([af0cee1](https://github.com/unkn0wn-root/resterm/commit/af0cee1708e08b1ecbec577cf2a9365c0bc269d0))

### [0.5.2](https://github.com/unkn0wn-root/resterm/compare/v0.5.1...v0.5.2) (2025-10-24)


### Features

* add subcommands/hints to autocompleter ([9636b05](https://github.com/unkn0wn-root/resterm/commit/9636b05a5c635dccf14b51cec41a3a7c56837d58))

### [0.5.1](https://github.com/unkn0wn-root/resterm/compare/v0.5.0...v0.5.1) (2025-10-24)

## [0.5.0](https://github.com/unkn0wn-root/resterm/compare/v0.4.8...v0.5.0) (2025-10-23)


### Bug Fixes

* remove unused func and fix linter ([baf7c16](https://github.com/unkn0wn-root/resterm/commit/baf7c16f18097b68cbb335e99e6e4fe90d39b7d8))
* response pane width ([e877c17](https://github.com/unkn0wn-root/resterm/commit/e877c17735d9751a6aa79cebe96d531872dcd8b7))
* response pane width ([2673f39](https://github.com/unkn0wn-root/resterm/commit/2673f39ab7cbb12edaafc1d7faf8756af5934c7f))
* response pane width ([3c63b50](https://github.com/unkn0wn-root/resterm/commit/3c63b506012c1f2a3e50ec2698e180978ea39e90))

### [0.4.8](https://github.com/unkn0wn-root/resterm/compare/v0.4.7...v0.4.8) (2025-10-22)


### Features

* add OpenAPI -> resterm import pipeline ([11e76e2](https://github.com/unkn0wn-root/resterm/commit/11e76e2aaeb09f4e285299724154bd7fb2c7c796))

### [0.4.7](https://github.com/unkn0wn-root/resterm/compare/v0.4.6...v0.4.7) (2025-10-20)


### Features

* horizontal response pane ([#62](https://github.com/unkn0wn-root/resterm/issues/62)) ([9ae8f5d](https://github.com/unkn0wn-root/resterm/commit/9ae8f5dbff40fbb71b7977f1e1672f37a1100aef))
* new response wrapper ([3c46110](https://github.com/unkn0wn-root/resterm/commit/3c46110b788a39902c0b8b90d7dba3ff973e3bc0))

### [0.4.6](https://github.com/unkn0wn-root/resterm/compare/v0.4.5...v0.4.6) (2025-10-19)

### [0.4.5](https://github.com/unkn0wn-root/resterm/compare/v0.4.4...v0.4.5) (2025-10-18)


### Bug Fixes

* strips the CommandBar style’s left/right padding before styling and re-inserts it as plain spaces ([#58](https://github.com/unkn0wn-root/resterm/issues/58)) ([73bd114](https://github.com/unkn0wn-root/resterm/commit/73bd114f09d38ca89894f88ab19ebb2ff1f1b54f))

### [0.4.4](https://github.com/unkn0wn-root/resterm/compare/v0.4.3...v0.4.4) (2025-10-18)

### [0.4.3](https://github.com/unkn0wn-root/resterm/compare/v0.4.2...v0.4.3) (2025-10-18)


### Features

* add progress bar to updater ([#56](https://github.com/unkn0wn-root/resterm/issues/56)) ([cbd62df](https://github.com/unkn0wn-root/resterm/commit/cbd62dfb2be20e6e5d167c05684174311261a017))
* **editor:** add 8-column buffer scroll to margin ([#57](https://github.com/unkn0wn-root/resterm/issues/57)) ([560b3d6](https://github.com/unkn0wn-root/resterm/commit/560b3d6e7289b0873cbfdf41961fa45712eaecee))

### [0.4.2](https://github.com/unkn0wn-root/resterm/compare/v0.4.1...v0.4.2) (2025-10-18)


### Features

* stdout update changelog ([#55](https://github.com/unkn0wn-root/resterm/issues/55)) ([3a1f906](https://github.com/unkn0wn-root/resterm/commit/3a1f906d571b938522d2cb84bf38cc257ab49813))

### [0.4.1](https://github.com/unkn0wn-root/resterm/compare/v0.4.0...v0.4.1) (2025-10-18)


### Features

* resterm updater ([#54](https://github.com/unkn0wn-root/resterm/issues/54)) ([369955e](https://github.com/unkn0wn-root/resterm/commit/369955ecff0bca0a5fd310f9067174def95d6de7))

## [0.4.0](https://github.com/unkn0wn-root/resterm/compare/v0.3.1...v0.4.0) (2025-10-18)


### Features

* added custom themes ([1731cf3](https://github.com/unkn0wn-root/resterm/commit/1731cf32a01c64c356493369c03b5ce368a8d1de))
* faint/blur requests when in files ([49819f0](https://github.com/unkn0wn-root/resterm/commit/49819f0a3a14e045fe5648341b283a03218c7225))
* **ui/textarea:** add horizontal scroll and safe ANSI rendering ([3cd7151](https://github.com/unkn0wn-root/resterm/commit/3cd7151c10c94f0730246a4525b5d2f272820635))


### Bug Fixes

* lint and redundant code ([443cbe3](https://github.com/unkn0wn-root/resterm/commit/443cbe3e9a9046c319acb074f0d9a8283d12ba09))

### [0.3.1](https://github.com/unkn0wn-root/resterm/compare/v0.3.0...v0.3.1) (2025-10-16)


### Features

* add files/requests resize (g+h/l) ([501a2b2](https://github.com/unkn0wn-root/resterm/commit/501a2b2938de568b8039b69ce15bdfae0b603438))

## [0.3.0](https://github.com/unkn0wn-root/resterm/compare/v0.2.2...v0.3.0) (2025-10-16)


### Features

* add inline metadata hints (autocomplete) and make some small tweaks to editor ([658a9c2](https://github.com/unkn0wn-root/resterm/commit/658a9c2580f61b78e7693e4da3f8b80983bae449))


### Bug Fixes

* linter ([c9733c2](https://github.com/unkn0wn-root/resterm/commit/c9733c22402badccec47a5d0b9c11bc8b71888a2))

### [0.2.2](https://github.com/unkn0wn-root/resterm/compare/v0.2.1...v0.2.2) (2025-10-16)


### Features

* add version flag and auto install scripts for linux/mac and windows ([fc1ba4a](https://github.com/unkn0wn-root/resterm/commit/fc1ba4aefbc9a4d4cae24acab01b9f95b98199fa))

### [0.2.1](https://github.com/unkn0wn-root/resterm/compare/v0.2.0...v0.2.1) (2025-10-14)

## [0.2.0](https://github.com/unkn0wn-root/resterm/compare/v0.1.25...v0.2.0) (2025-10-13)


### Features

* new lexer for javascript objects to improve prettify ([1c43f8b](https://github.com/unkn0wn-root/resterm/commit/1c43f8b56ed66e591f582d4470471045e3ad28ec))
* **ui:** capture each request for workflow and assign to each workflow task ([5f96868](https://github.com/unkn0wn-root/resterm/commit/5f968687fcf4750a4a709d99075ef495c339969f))


### Bug Fixes

* allow both : / = and direct assigment for gobal/request/var ([4214875](https://github.com/unkn0wn-root/resterm/commit/42148751ba1c1841bf1e6698f965054c01920e63))

### [0.1.25](https://github.com/unkn0wn-root/resterm/compare/v0.1.24...v0.1.25) (2025-10-13)


### Features

* add workflow runner and colorize Stats ([8a6bdfb](https://github.com/unkn0wn-root/resterm/commit/8a6bdfb7b5a8df4a58cf4692a20b708621525789))
* **ui:** refine sidebar resizing and request list layout ([1cfb393](https://github.com/unkn0wn-root/resterm/commit/1cfb393cad7d1747a9253c606815678225e8c240))


### Bug Fixes

* made a mistake. Fix lint ([6e3cfd5](https://github.com/unkn0wn-root/resterm/commit/6e3cfd59c7b02fb659d1bdac331cabab6f194633))

### [0.1.24](https://github.com/unkn0wn-root/resterm/compare/v0.1.23...v0.1.24) (2025-10-11)


### Bug Fixes

* do not log profiler res if no-log is specified ([953be33](https://github.com/unkn0wn-root/resterm/commit/953be3394b0ec792b728152ac7c0dfb8580899a6))

### [0.1.23](https://github.com/unkn0wn-root/resterm/compare/v0.1.22...v0.1.23) (2025-10-11)


### Features

* **history:** record profile runs, add preview modal, enable delete ([bb90292](https://github.com/unkn0wn-root/resterm/commit/bb90292e2cb50fe7a40c7b53ce6e3333fad0dd37))


### Bug Fixes

* lint errors ([e11d388](https://github.com/unkn0wn-root/resterm/commit/e11d388038fada48c72ecb5e7551dda824d5b3c6))

### [0.1.22](https://github.com/unkn0wn-root/resterm/compare/v0.1.21...v0.1.22) (2025-10-10)


### Features

* added new meta  to profile request ([98a0a55](https://github.com/unkn0wn-root/resterm/commit/98a0a55f8055596c4c81b07e3606f7c916cbea46))

### [0.1.21](https://github.com/unkn0wn-root/resterm/compare/v0.1.20...v0.1.21) (2025-10-10)

### [0.1.20](https://github.com/unkn0wn-root/resterm/compare/v0.1.19...v0.1.20) (2025-10-10)


### Features

* add new focus on pane shortcuts ([6cf9cc7](https://github.com/unkn0wn-root/resterm/commit/6cf9cc748eff0248d40c9126635ed3179b3d1ecf))


### Bug Fixes

* suppress tab focus switching in insert mode ([1952a4f](https://github.com/unkn0wn-root/resterm/commit/1952a4f95e728d92508671b6cbfe414d86ef0830))

### [0.1.19](https://github.com/unkn0wn-root/resterm/compare/v0.1.18...v0.1.19) (2025-10-10)


### Features

* mask sensitive history data and decouple history replay from auto-send ([6139108](https://github.com/unkn0wn-root/resterm/commit/6139108d610e29e53beb53180d08765ff5aa2338))

### [0.1.18](https://github.com/unkn0wn-root/resterm/compare/v0.1.17...v0.1.18) (2025-10-10)

### [0.1.17](https://github.com/unkn0wn-root/resterm/compare/v0.1.16...v0.1.17) (2025-10-09)


### Features

* add new temp file ([3bcf158](https://github.com/unkn0wn-root/resterm/commit/3bcf158ec144e6745d410a2da3425ad900861507))
* temporary file and key bindings ([a31d297](https://github.com/unkn0wn-root/resterm/commit/a31d29707c1a4e2a71f4ec776b956290caa8d9e5))

### [0.1.16](https://github.com/unkn0wn-root/resterm/compare/v0.1.15...v0.1.16) (2025-10-09)


### Features

* shorten active header ([d351088](https://github.com/unkn0wn-root/resterm/commit/d35108846fc94afea84880f7fb6cab84e53ca45f))
* use description and tags in requests pane ([7ca1cfb](https://github.com/unkn0wn-root/resterm/commit/7ca1cfb3b0689370a661fd55a57d785d6a0ac784))


### Bug Fixes

* keep current scroll position while changing panes in response panes ([2767633](https://github.com/unkn0wn-root/resterm/commit/276763372340a055200afeb7affda158a954187a))
* sync editor with request selection after opening a req file ([8cfde0e](https://github.com/unkn0wn-root/resterm/commit/8cfde0e969ba330ba4c936b405d882e62baf3f73))

### [0.1.15](https://github.com/unkn0wn-root/resterm/compare/v0.1.14...v0.1.15) (2025-10-09)


### Features

* add oauth2 auth, globals, and capture support ([746d71e](https://github.com/unkn0wn-root/resterm/commit/746d71e8328df035e016c81f2f93680cd51748a0))
* persist [@capture](https://github.com/capture) file/request scopes and document usage ([ff2f9bb](https://github.com/unkn0wn-root/resterm/commit/ff2f9bbb18f659512fee10ab8201c589ad160771))

### [0.1.14](https://github.com/unkn0wn-root/resterm/compare/v0.1.13...v0.1.14) (2025-10-09)


### Features

* add backward search navigation and cover regex behavior ([9b26b64](https://github.com/unkn0wn-root/resterm/commit/9b26b64ecaa4603ef513ff964f626315887691a9))
* added search bar to the response tab ([64a7329](https://github.com/unkn0wn-root/resterm/commit/64a73294c7afcb8b487e27a49ab69dce261889d3))

### [0.1.13](https://github.com/unkn0wn-root/resterm/compare/v0.1.12...v0.1.13) (2025-10-09)


### Features

* **ui:** preserve raw indentation and harden ANSI stripping ([6985454](https://github.com/unkn0wn-root/resterm/commit/6985454f40d0699163d52d815e12dedafce09185))

### [0.1.12](https://github.com/unkn0wn-root/resterm/compare/v0.1.11...v0.1.12) (2025-10-08)


### Features

* add basic model_utils test (wrapper) ([a490629](https://github.com/unkn0wn-root/resterm/commit/a490629ab85e515c720c8dcd9c51876e28ac8ec3))
* add gh ci with lint, tests and build (on release only) ([7bfb06b](https://github.com/unkn0wn-root/resterm/commit/7bfb06b15130bdab2697ea4d2fbe81f5cf131eca))


### Bug Fixes

* graphql query builder from file ([fd12229](https://github.com/unkn0wn-root/resterm/commit/fd12229e0073717a189978fdaa733e1675f920d7))
* wrapToWidth to handle indentation better ([1514674](https://github.com/unkn0wn-root/resterm/commit/1514674240b8c72783c13823356649d6014bc66e))

### [0.1.11](https://github.com/unkn0wn-root/resterm/compare/v0.1.10...v0.1.11) (2025-10-08)

### [0.1.10](https://github.com/unkn0wn-root/resterm/compare/v0.1.9...v0.1.10) (2025-10-08)


### Bug Fixes

* **status:** utf-8 and truncation overflow for narrow width ([a5598cf](https://github.com/unkn0wn-root/resterm/commit/a5598cf045aa43f23585973f26a1620d5e58a1eb))

### [0.1.9](https://github.com/unkn0wn-root/resterm/compare/v0.1.8...v0.1.9) (2025-10-08)

### [0.1.8](https://github.com/unkn0wn-root/resterm/compare/v0.1.7...v0.1.8) (2025-10-08)

### [0.1.7](https://github.com/unkn0wn-root/resterm/compare/v0.1.6...v0.1.7) (2025-10-07)


### Features

* add request separator color ([9ec619d](https://github.com/unkn0wn-root/resterm/commit/9ec619dba65db7facf32a28761fdc0a8cb8af703))
* editor metadata styling ([78f14dd](https://github.com/unkn0wn-root/resterm/commit/78f14dd6108e5e9a855a3ebb91f66b8349ce35e1))

### [0.1.6](https://github.com/unkn0wn-root/resterm/compare/v0.1.5...v0.1.6) (2025-10-07)


### Bug Fixes

* guard history pane so j/k works after switching focus ([0e8b78b](https://github.com/unkn0wn-root/resterm/commit/0e8b78b0cf455647f1b93148324907a5fec4084b))

### [0.1.5](https://github.com/unkn0wn-root/resterm/compare/v0.1.4...v0.1.5) (2025-10-06)

### [0.1.4](https://github.com/unkn0wn-root/resterm/compare/v0.1.3...v0.1.4) (2025-10-04)


### Bug Fixes

* strip ansi seq before applying styles ([4ef6368](https://github.com/unkn0wn-root/resterm/commit/4ef63684913d5822d87e8219852a1832cf162ec7))

### [0.1.3](https://github.com/unkn0wn-root/resterm/compare/v0.1.2...v0.1.3) (2025-10-04)


### Bug Fixes

* **ui:** surface body diffs when viewing headers ([41fbbe6](https://github.com/unkn0wn-root/resterm/commit/41fbbe6516cda2f187cd8891afb3d18383acf26c))

### [0.1.2](https://github.com/unkn0wn-root/resterm/compare/v0.1.1...v0.1.2) (2025-10-04)


### Features

* normalize diff inputs and remove noisy newline warnings ([6f559b5](https://github.com/unkn0wn-root/resterm/commit/6f559b58fa8014c363c193a81372e67438194432))

### [0.1.1](https://github.com/unkn0wn-root/resterm/compare/v0.1.0...v0.1.1) (2025-10-04)


### Features

* add split for response, diff for requests and 'x' now deletes at mark ([786f121](https://github.com/unkn0wn-root/resterm/commit/786f1214a6d1169bed92f2f1020c42612080f16b))

## [0.1.0](https://github.com/unkn0wn-root/resterm/compare/v0.0.9...v0.1.0) (2025-10-04)


### Bug Fixes

* **editor:** normalize clipboard pastes and broaden delete motions ([c6af22c](https://github.com/unkn0wn-root/resterm/commit/c6af22c09f8a32a1e9d96dd6e2919f920e36d1f7))

### [0.0.9](https://github.com/unkn0wn-root/resterm/compare/v0.0.8...v0.0.9) (2025-10-03)


### Features

* add redo/undo, add new editor motions ([bcb1574](https://github.com/unkn0wn-root/resterm/commit/bcb1574bf6236a8e9f03fef05baf57dfed3c11f7))

### [0.0.8](https://github.com/unkn0wn-root/resterm/compare/v0.0.7...v0.0.8) (2025-10-02)


### Bug Fixes

* set the textarea viewport to refresh itself before clamping the scroll offset so non-zero view starts survive even when the viewport hasn’t rendered yet ([adccf37](https://github.com/unkn0wn-root/resterm/commit/adccf37972e202ee1868d7c152392c40360309e2))

### [0.0.7](https://github.com/unkn0wn-root/resterm/compare/v0.0.5...v0.0.7) (2025-10-02)


### Features

* add delete to be able to mark and delete section ([4766ff8](https://github.com/unkn0wn-root/resterm/commit/4766ff8e5fccabcb25d406d4a2a89d0009801c18))
* add undo to deleted buffer ([f600fea](https://github.com/unkn0wn-root/resterm/commit/f600fea8eedfa4c5632cb3b6867c386ad7172682))
* allow loading script blocks from external files ([1d33d6a](https://github.com/unkn0wn-root/resterm/commit/1d33d6ac52d588bdf947f2056416bba3b8a01017))
* respect the current viewport so we don't move editor to deleted line ([b5e11c1](https://github.com/unkn0wn-root/resterm/commit/b5e11c15fae62460c525f02e23cfd78a05fd5073))
* **ui:** add repeatable pane resizing chords and new "g" mode for resizing ([c261653](https://github.com/unkn0wn-root/resterm/commit/c26165306861bbab30b1a18a9889661b36e1c3d8))

### [0.0.6](https://github.com/unkn0wn-root/resterm/compare/v0.0.5...v0.0.6) (2025-10-01)


### Features

* allow loading [@script](https://github.com/script) blocks from external files ([9e9ff60](https://github.com/unkn0wn-root/resterm/commit/9e9ff60390b46bb9c850fd91e4c3bca94fc9d220))

### [0.0.5](https://github.com/unkn0wn-root/resterm/compare/v0.0.4...v0.0.5) (2025-10-01)

### [0.0.4](https://github.com/unkn0wn-root/resterm/compare/v0.0.3...v0.0.4) (2025-10-01)


### Features

* add saveAs for saving directly within editor ([78ef005](https://github.com/unkn0wn-root/resterm/commit/78ef005beac77c5f895d6d95fb4dc07fc008c08a))

### [0.0.3](https://github.com/unkn0wn-root/resterm/compare/v0.0.2...v0.0.3) (2025-10-01)


### Bug Fixes

* disable motions in insert mode ([7fd8985](https://github.com/unkn0wn-root/resterm/commit/7fd8985fd995741dabb0d657b289f0a5cf5208b0))
* inline request sending ([bde3f1f](https://github.com/unkn0wn-root/resterm/commit/bde3f1fc5b27486471cef25e6573cbe8ce1722cf))

### 0.0.2 (2025-10-01)


### Features

* add more vim motions to the editor ([a43a14c](https://github.com/unkn0wn-root/resterm/commit/a43a14c0973133a463e1564a5135f22bd318cf60))
* enable textarea selection highlighting in editor ([8ea748c](https://github.com/unkn0wn-root/resterm/commit/8ea748c185011c876481923c58bddfee360d345a))
* search ([b684ea8](https://github.com/unkn0wn-root/resterm/commit/b684ea839ec7b4efb2b99da221d569b2eece7a6d))


### Bug Fixes

* omit first event on search open ([b0b6f94](https://github.com/unkn0wn-root/resterm/commit/b0b6f94d56a688997024afbf96a05e8d0dcddb85))
