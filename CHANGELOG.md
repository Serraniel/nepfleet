# Changelog

## [0.4.0](https://github.com/Serraniel/nepfleet/compare/v0.3.4...v0.4.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* stacks take updates by themselves unless they opt out ([#392](https://github.com/Serraniel/nepfleet/issues/392))
* stacks apply by themselves unless they opt into review ([#388](https://github.com/Serraniel/nepfleet/issues/388))

### Features

* add and remove notification channels over the API ([#343](https://github.com/Serraniel/nepfleet/issues/343)) ([dd86c68](https://github.com/Serraniel/nepfleet/commit/dd86c689ebf2cfd1b7291f3777f797643e169aa9))
* alerts from shoutrrr URLs, and NEPFLEET_API_HOST ([#338](https://github.com/Serraniel/nepfleet/issues/338)) ([26923ac](https://github.com/Serraniel/nepfleet/commit/26923ac982d0fcbfa05c96f704efb4a7a065d118))
* an edge channel for testing main before a release ([#372](https://github.com/Serraniel/nepfleet/issues/372)) ([c668307](https://github.com/Serraniel/nepfleet/commit/c668307fef6bc1968e79ba1110129dd95d5e5063))
* **api:** a metrics scope that reads only /metrics, and templates can generate one ([#493](https://github.com/Serraniel/nepfleet/issues/493)) ([047cce8](https://github.com/Serraniel/nepfleet/commit/047cce8e748531c84014b42fed219ceb79a13033))
* **api:** a stack's containers, and restart, stop or start a service ([#363](https://github.com/Serraniel/nepfleet/issues/363)) ([2362106](https://github.com/Serraniel/nepfleet/commit/236210620284a1a62f37e1d597bff56e6b7240eb))
* **api:** a stack's inputs, and setting several in one commit ([#398](https://github.com/Serraniel/nepfleet/issues/398)) ([38503fc](https://github.com/Serraniel/nepfleet/commit/38503fc1cd5d7a1783f26f0e151ef035904e7cff))
* **api:** compare a stack's running state with the repository ([#468](https://github.com/Serraniel/nepfleet/issues/468)) ([22898f3](https://github.com/Serraniel/nepfleet/commit/22898f331414a6ad13a0b050427b5797807ff657))
* **api:** follow a container's logs as they come ([#377](https://github.com/Serraniel/nepfleet/issues/377)) ([08e7208](https://github.com/Serraniel/nepfleet/commit/08e720887dfc94e1b12a74595cf15cc63b27712b))
* **api:** people have roles: read, apply, edit or admin, optionally per stack ([#495](https://github.com/Serraniel/nepfleet/issues/495)) ([343598c](https://github.com/Serraniel/nepfleet/commit/343598c78a072db75dd42c87a99b36347d84830b))
* **api:** POST /api/v1/network/ipv6, the doctor's IPv6 fix for the app ([#480](https://github.com/Serraniel/nepfleet/issues/480)) ([65c82cf](https://github.com/Serraniel/nepfleet/commit/65c82cf45c7125282bc8a98d6c5e686e9310cad6))
* **api:** read and replace notification routes ([#378](https://github.com/Serraniel/nepfleet/issues/378)) ([477ffa7](https://github.com/Serraniel/nepfleet/commit/477ffa72da41cb46d72a93633286925edcdc13b9))
* **api:** read and set sign-on for the fleet and its stacks ([#417](https://github.com/Serraniel/nepfleet/issues/417)) ([f138ba9](https://github.com/Serraniel/nepfleet/commit/f138ba98d28edda1af784a36d85d95a8ebf5f656))
* **api:** roles from the identity provider: --oidc-roles group:ops=apply ([#496](https://github.com/Serraniel/nepfleet/issues/496)) ([c0e3e87](https://github.com/Serraniel/nepfleet/commit/c0e3e879455bb091b2fbcd092fed8516ebdc732c))
* **api:** say whether the fleet repository has a remote ([#407](https://github.com/Serraniel/nepfleet/issues/407)) ([33efdcf](https://github.com/Serraniel/nepfleet/commit/33efdcf002eb20e968f4e673981e72fa52cb971b))
* **api:** serve this release's JSON Schemas for editors ([#505](https://github.com/Serraniel/nepfleet/issues/505)) ([e6abaa7](https://github.com/Serraniel/nepfleet/commit/e6abaa7234ba66052ff8812ae0720abcb80fe6f7))
* **api:** set up repository mirrors with deploy keys ([#418](https://github.com/Serraniel/nepfleet/issues/418)) ([aac71f3](https://github.com/Serraniel/nepfleet/commit/aac71f315189cec043125010946a7409a382464f))
* **api:** stacks say what keeps them from being planned or updated ([#433](https://github.com/Serraniel/nepfleet/issues/433)) ([1231642](https://github.com/Serraniel/nepfleet/commit/1231642127a168eae3141af6eec9e4598c5d8e9c))
* **api:** templates list which of them run on the server's host ([#365](https://github.com/Serraniel/nepfleet/issues/365)) ([40812fb](https://github.com/Serraniel/nepfleet/commit/40812fbb2b256c90b4780f409e1025831d85f060))
* **api:** the last lines of a stack's container logs ([#364](https://github.com/Serraniel/nepfleet/issues/364)) ([04dfb84](https://github.com/Serraniel/nepfleet/commit/04dfb84035efbcd77ba5cb462b9268b5daaba1e5))
* applies report their phase, for progress bars ([#341](https://github.com/Serraniel/nepfleet/issues/341)) ([bae3330](https://github.com/Serraniel/nepfleet/commit/bae333055a9f4ec98915ab76127e949197bf6797))
* check for disk space before updating a host ([#380](https://github.com/Serraniel/nepfleet/issues/380)) ([30421cb](https://github.com/Serraniel/nepfleet/commit/30421cb8fb00db38dee8ff98faf59c54f39509ea))
* **cli:** nepfleet restore --list shows a stack's backup archives ([#502](https://github.com/Serraniel/nepfleet/issues/502)) ([738cd4c](https://github.com/Serraniel/nepfleet/commit/738cd4c4612efed910b51742b100cbfa8a25daf2))
* **cli:** new and apply commit what they write, like the API ([#424](https://github.com/Serraniel/nepfleet/issues/424)) ([57ffc3e](https://github.com/Serraniel/nepfleet/commit/57ffc3ed2fb59282a6ef2cc98b4b1ba2ecdcfc30))
* **control:** Arch news since a machine's last upgrade ([#360](https://github.com/Serraniel/nepfleet/issues/360)) ([108f730](https://github.com/Serraniel/nepfleet/commit/108f7309678e6dc63c19a51e197764d806599752))
* **control:** check a machine's pending host updates over SSH ([#359](https://github.com/Serraniel/nepfleet/issues/359)) ([fc52af8](https://github.com/Serraniel/nepfleet/commit/fc52af87427de0268469dfa5a9abbf7a2b3c599b))
* **control:** one daemon, restarts in place after updates, keys kept ([#426](https://github.com/Serraniel/nepfleet/issues/426)) ([cc025c7](https://github.com/Serraniel/nepfleet/commit/cc025c79b3eed6ba35cdbc24b78e5b0d254c04f8))
* **control:** restart the daemon after nepfleet is updated ([#382](https://github.com/Serraniel/nepfleet/issues/382)) ([1979cb6](https://github.com/Serraniel/nepfleet/commit/1979cb64cf3e4a068e1a557847c519455bf59df4))
* **control:** setup jobs report their current step ([#353](https://github.com/Serraniel/nepfleet/issues/353)) ([2340ba1](https://github.com/Serraniel/nepfleet/commit/2340ba16560942c28314419baca8e198ec6fc3d7))
* **deploy:** say which image an apply is pulling, and of how many ([#501](https://github.com/Serraniel/nepfleet/issues/501)) ([435b249](https://github.com/Serraniel/nepfleet/commit/435b249ee778bf9ddd9ac3bfea99922a2866e8b1))
* **doctor:** check that each stack's domain resolves ([#354](https://github.com/Serraniel/nepfleet/issues/354)) ([db6694a](https://github.com/Serraniel/nepfleet/commit/db6694a45af6f7db7d5bfba31000eedc7bb6b411))
* **doctor:** offer a key backup on the Key copy warning ([#410](https://github.com/Serraniel/nepfleet/issues/410)) ([9084276](https://github.com/Serraniel/nepfleet/commit/90842766da95f323e8878e993e6899db57689dee))
* **doctor:** the security check reports time sync, kernel settings, confinement, swap and log rotation ([#500](https://github.com/Serraniel/nepfleet/issues/500)) ([8f2a375](https://github.com/Serraniel/nepfleet/commit/8f2a3758b41d8ef51c64fa4853636517e5915ada))
* fix domains that don't resolve by letting Caddy keep the DNS records ([#374](https://github.com/Serraniel/nepfleet/issues/374)) ([f15adac](https://github.com/Serraniel/nepfleet/commit/f15adac770dd4c98872440a5fa0b5925810e5b29))
* **fleet:** fleet-wide mail settings for templates ([#412](https://github.com/Serraniel/nepfleet/issues/412)) ([56ccd6e](https://github.com/Serraniel/nepfleet/commit/56ccd6e0aba78362d3f521f67e2926575c769eaa))
* git sync can require commits signed by allowed SSH keys ([#349](https://github.com/Serraniel/nepfleet/issues/349)) ([5e889ac](https://github.com/Serraniel/nepfleet/commit/5e889acb38b08e6b1772666942fb30d56faa136e))
* input help that depends on another input's value ([#340](https://github.com/Serraniel/nepfleet/issues/340)) ([5fcbb0a](https://github.com/Serraniel/nepfleet/commit/5fcbb0a83449a858b89206040eafd3a725832561))
* **install:** a pinned NepFleet takes its line's patch releases by itself ([#490](https://github.com/Serraniel/nepfleet/issues/490)) ([d8f1f30](https://github.com/Serraniel/nepfleet/commit/d8f1f30c38b3359d367cc8d20c6a4217a249264f))
* installs and updates verify the server image's signature ([#346](https://github.com/Serraniel/nepfleet/issues/346)) ([445717d](https://github.com/Serraniel/nepfleet/commit/445717db999429513cbdcdf12a82a963a3868aad))
* mark versions that ran stably, and roll back to the last one ([#467](https://github.com/Serraniel/nepfleet/issues/467)) ([88e44fe](https://github.com/Serraniel/nepfleet/commit/88e44fe00446c7e6d03b365c3e0df4cc7ea7cf64))
* **mcp:** let AI agents manage and debug stacks over MCP ([#464](https://github.com/Serraniel/nepfleet/issues/464)) ([ffee104](https://github.com/Serraniel/nepfleet/commit/ffee104c17042cc78f2ebf258c8967e5c950230c))
* **mcp:** verify_stack, so an agent can check a fix the way nepfleet verify does ([#474](https://github.com/Serraniel/nepfleet/issues/474)) ([7d14c4d](https://github.com/Serraniel/nepfleet/commit/7d14c4d7f00f96d88287eaf516c4af8c19c6a228))
* nepfleet verify compares what Docker runs with the repository ([#453](https://github.com/Serraniel/nepfleet/issues/453)) ([86dce6c](https://github.com/Serraniel/nepfleet/commit/86dce6c811ad0850fcae996f7cec678b335ab941))
* **notify:** record each channel's last delivery and serve it ([#414](https://github.com/Serraniel/nepfleet/issues/414)) ([ab930f3](https://github.com/Serraniel/nepfleet/commit/ab930f3db93866f3953c053fd310cc4fda78d0f1))
* **remote:** a host update on Arch brings the update checkers ([#383](https://github.com/Serraniel/nepfleet/issues/383)) ([d9e3fa1](https://github.com/Serraniel/nepfleet/commit/d9e3fa1c98f76be1f3f2cfc29449c56607733ce8))
* **remote:** reboot a machine and verify it comes back ([#362](https://github.com/Serraniel/nepfleet/issues/362)) ([aae48ab](https://github.com/Serraniel/nepfleet/commit/aae48ab9f5457a31d8c8eec98cd53ceb41dd9265))
* **remote:** repair a half-done install from the doctor's findings ([#356](https://github.com/Serraniel/nepfleet/issues/356)) ([0e7c1b5](https://github.com/Serraniel/nepfleet/commit/0e7c1b50e1c3fe3fc57af4db43f235523b52cfce))
* **remote:** the remote doctor passes on the key backup action ([#491](https://github.com/Serraniel/nepfleet/issues/491)) ([f99595a](https://github.com/Serraniel/nepfleet/commit/f99595a272aa8f483c2f40b42cec76736867c557))
* **remote:** turn off SSH password logins as a reviewed plan ([#366](https://github.com/Serraniel/nepfleet/issues/366)) ([0e76d32](https://github.com/Serraniel/nepfleet/commit/0e76d323df1732a874a2f86c779bb3920bf4aba2))
* **remote:** update a machine's packages as a reviewed plan ([#361](https://github.com/Serraniel/nepfleet/issues/361)) ([bbf8dc9](https://github.com/Serraniel/nepfleet/commit/bbf8dc9fac659b368a9d3e55eb1103c53b32b2a4))
* **render:** SMTP TLS mode as true/false built-ins ([#416](https://github.com/Serraniel/nepfleet/issues/416)) ([d9eefa6](https://github.com/Serraniel/nepfleet/commit/d9eefa69c487ae7bc0a3befa882aba82ed52f9b1))
* restore and updates jobs report their step, for progress bars ([#352](https://github.com/Serraniel/nepfleet/issues/352)) ([cbecec6](https://github.com/Serraniel/nepfleet/commit/cbecec620110c13d2d2fdb1491d89ff522f5237e))
* run nepfleet doctor on a machine from the control daemon ([#342](https://github.com/Serraniel/nepfleet/issues/342)) ([afa56ca](https://github.com/Serraniel/nepfleet/commit/afa56cad64c5c0d6bc6ac0b123f9206f458ff7ac))
* scheduled tasks per stack (spec.tasks) ([#503](https://github.com/Serraniel/nepfleet/issues/503)) ([31f9bff](https://github.com/Serraniel/nepfleet/commit/31f9bff21cb1f2e8fe473c4630e8f8a9e57001b2))
* **serve:** stacks move to newer templates of the same major by themselves ([#390](https://github.com/Serraniel/nepfleet/issues/390)) ([29e2eb0](https://github.com/Serraniel/nepfleet/commit/29e2eb086a54c08397ec8dccab64f8c1735f70b9))
* **signon:** integrated sign-on through a Pocket ID stack in the fleet ([#413](https://github.com/Serraniel/nepfleet/issues/413)) ([e366b6e](https://github.com/Serraniel/nepfleet/commit/e366b6eadb3ad740dcc728980f51938f26c4a366))
* **signon:** support Pocket ID 3's admin API ([#504](https://github.com/Serraniel/nepfleet/issues/504)) ([a2cd903](https://github.com/Serraniel/nepfleet/commit/a2cd9030593d25d1f66869a386540d7c4b4f07df))
* stacks apply by themselves unless they opt into review ([#388](https://github.com/Serraniel/nepfleet/issues/388)) ([b121422](https://github.com/Serraniel/nepfleet/commit/b1214221cb1d140d6048ce5f165733ae52196d79))
* stacks get NepFleet's API address and their own notify token ([#336](https://github.com/Serraniel/nepfleet/issues/336)) ([19810e2](https://github.com/Serraniel/nepfleet/commit/19810e2d6e3c3e7428e91951ed3af3c6d6eb7e16))
* stacks take updates by themselves unless they opt out ([#392](https://github.com/Serraniel/nepfleet/issues/392)) ([57bcc1b](https://github.com/Serraniel/nepfleet/commit/57bcc1b5b92e84634da9d87b5ef40c87520f7e73))
* **stacks:** remove a stack completely ([#434](https://github.com/Serraniel/nepfleet/issues/434)) ([6de95ba](https://github.com/Serraniel/nepfleet/commit/6de95ba7b8e799bc47d62eeb6ff9a89b02db7092))
* start a machine's stopped NepFleet from the doctor ([#345](https://github.com/Serraniel/nepfleet/issues/345)) ([b9c1785](https://github.com/Serraniel/nepfleet/commit/b9c1785e8b736bfaff2fdde9e714ecb80dac0cd8))
* **sync:** accept commits signed by listed OpenPGP keys ([#358](https://github.com/Serraniel/nepfleet/issues/358)) ([7c48fcf](https://github.com/Serraniel/nepfleet/commit/7c48fcf6b05a1cc30e7a7787937794b7ca0f282f))
* **template:** generate a bcrypt hash of another value ([#391](https://github.com/Serraniel/nepfleet/issues/391)) ([43bacbf](https://github.com/Serraniel/nepfleet/commit/43bacbfc7fc6fbe64c75e4cb17ea948cccd6ecdc))
* templates get the host's docker group ID as NEPFLEET_DOCKER_GID ([#335](https://github.com/Serraniel/nepfleet/issues/335)) ([3ba4725](https://github.com/Serraniel/nepfleet/commit/3ba4725121ce3b4a825ee4d8e2ce5f86e5719e42))
* **templates:** a migration step can declare how long it may take ([#489](https://github.com/Serraniel/nepfleet/issues/489)) ([9a734e4](https://github.com/Serraniel/nepfleet/commit/9a734e4b263dfdb6d975bcc9065cd861d6a2394a))
* **template:** templates name the oldest NepFleet that runs them ([#438](https://github.com/Serraniel/nepfleet/issues/438)) ([1ca6681](https://github.com/Serraniel/nepfleet/commit/1ca6681895414fcc8916f67f6d7472b8164ff753))
* update a machine's NepFleet to the app's version, as a reviewed plan ([#344](https://github.com/Serraniel/nepfleet/issues/344)) ([0f9eac3](https://github.com/Serraniel/nepfleet/commit/0f9eac3cd1fb7ab600c34083284e5ae6356303fc))
* **updates:** say once when an automatic update waits, and why ([#485](https://github.com/Serraniel/nepfleet/issues/485)) ([14ce730](https://github.com/Serraniel/nepfleet/commit/14ce73017ccb8f9a99a0e7d26ce3d1f23f51d5fc))
* **verify:** ask Caddy, Homepage and Uptime Kuma whether they acted ([#455](https://github.com/Serraniel/nepfleet/issues/455)) ([e161e4a](https://github.com/Serraniel/nepfleet/commit/e161e4aab2b058e6c074758a4914a0067c1a433d))
* **verify:** report monitors that Kuma's status page doesn't list ([#466](https://github.com/Serraniel/nepfleet/issues/466)) ([cf60ee5](https://github.com/Serraniel/nepfleet/commit/cf60ee5137eb6e8b805afb0dda906b4d938d1e33))
* **verify:** report Uptime Kuma monitors that stay down ([#510](https://github.com/Serraniel/nepfleet/issues/510)) ([3eeceb5](https://github.com/Serraniel/nepfleet/commit/3eeceb595ab32522d18e9379a9b71d4957f431f3))
* **watch:** report container recoveries after health and crash problems ([#440](https://github.com/Serraniel/nepfleet/issues/440)) ([56675a5](https://github.com/Serraniel/nepfleet/commit/56675a5237c56ff4a3c0e2036214b49c961499de))
* **watch:** report unreachable hosts, drained nodes and pending OS updates ([#442](https://github.com/Serraniel/nepfleet/issues/442)) ([0ab5af1](https://github.com/Serraniel/nepfleet/commit/0ab5af1e107c1292c28e5798508b49a28c6084e7))


### Bug Fixes

* **api:** an alert can't trigger itself, and repeats are held back ([#429](https://github.com/Serraniel/nepfleet/issues/429)) ([2d6770b](https://github.com/Serraniel/nepfleet/commit/2d6770b479bceb9d2d9b16409a91dead8c6ee2d0))
* **api:** bound commits and template fetches; refuse edits that break dependants ([#355](https://github.com/Serraniel/nepfleet/issues/355)) ([fc136c0](https://github.com/Serraniel/nepfleet/commit/fc136c01639bd6afcf9a4f6b52bae18bcd9718ae))
* **api:** taking image updates over the API no longer fails as a changed plan ([#389](https://github.com/Serraniel/nepfleet/issues/389)) ([a7d41bc](https://github.com/Serraniel/nepfleet/commit/a7d41bc6f0bb6f06760a2fbf6ae97803f3f6edd4))
* **cli:** nepfleet enable --help shows its usage ([#521](https://github.com/Serraniel/nepfleet/issues/521)) ([3fd0b1a](https://github.com/Serraniel/nepfleet/commit/3fd0b1a6cba03f229a2a91efe35e19c2f81b62f6))
* **cli:** nepfleet init --help prints usage instead of creating a directory named --help ([#494](https://github.com/Serraniel/nepfleet/issues/494)) ([0411916](https://github.com/Serraniel/nepfleet/commit/04119160c13dc72bc57be249c42800067a80bf36))
* **cli:** nepfleet key unlock uses the control daemon's own SSH agent ([#497](https://github.com/Serraniel/nepfleet/issues/497)) ([ae8be03](https://github.com/Serraniel/nepfleet/commit/ae8be03d44faa7b0115fb011a0a4f9ef33a4e404))
* **control:** answer every request taken during a restart in place ([#437](https://github.com/Serraniel/nepfleet/issues/437)) ([b9f5920](https://github.com/Serraniel/nepfleet/commit/b9f5920274fadac1eb5e8939a314f55dcdcdd195))
* **control:** keep a busy SSH agent and its keys instead of replacing it ([#531](https://github.com/Serraniel/nepfleet/issues/531)) ([7d92754](https://github.com/Serraniel/nepfleet/commit/7d92754a184c38d3d857af3fbf5800e972d012fc))
* **control:** no stale check errors, and no login retries that get this computer penalised ([#432](https://github.com/Serraniel/nepfleet/issues/432)) ([e284334](https://github.com/Serraniel/nepfleet/commit/e28433487ff7218b277e915df2b66a6a915414b9))
* **control:** replace a dead SSH agent instead of failing every unlock ([#428](https://github.com/Serraniel/nepfleet/issues/428)) ([24550c4](https://github.com/Serraniel/nepfleet/commit/24550c4bf84113abe9b29d9c2f5e0a47d455d894))
* **control:** the app's port allows PUT and PATCH ([#394](https://github.com/Serraniel/nepfleet/issues/394)) ([8a3da09](https://github.com/Serraniel/nepfleet/commit/8a3da09dee217695580f086e6102f31599437a37))
* **deploy:** let run-once services finish instead of failing apply ([#405](https://github.com/Serraniel/nepfleet/issues/405)) ([ce569c4](https://github.com/Serraniel/nepfleet/commit/ce569c41b6e3fb42cf4b84c829c95625bb1e3acc))
* **deploy:** write and delete a stack's files through a root at its working directory ([#498](https://github.com/Serraniel/nepfleet/issues/498)) ([21d2722](https://github.com/Serraniel/nepfleet/commit/21d27220d2bccbcc07516aa35adca2e6335362ab))
* **deploy:** write the manifest, lock and settings whole or not at all ([#512](https://github.com/Serraniel/nepfleet/issues/512)) ([32a4a2d](https://github.com/Serraniel/nepfleet/commit/32a4a2ddf9c3f7893f0a6c75518ba46bc89a76ef))
* **deploy:** write the migration mark whole or not at all ([#519](https://github.com/Serraniel/nepfleet/issues/519)) ([97e40b7](https://github.com/Serraniel/nepfleet/commit/97e40b77f74089cce2a683f3b58bdc256e305da7))
* **deps:** Go 1.27.5 and x/net 0.64.0 for GO-2026-7052 ([#454](https://github.com/Serraniel/nepfleet/issues/454)) ([b94afa9](https://github.com/Serraniel/nepfleet/commit/b94afa92df2893efccf29a70f32173f23f2c42b1))
* **deps:** gorilla/websocket with a random mask key (GO-2026-6278) ([#401](https://github.com/Serraniel/nepfleet/issues/401)) ([9408daa](https://github.com/Serraniel/nepfleet/commit/9408daa51f608a8ca6a2b5b2e17127f95f4e5f60))
* **doctor:** measure Docker's disk from inside the container ([#403](https://github.com/Serraniel/nepfleet/issues/403)) ([726ae5c](https://github.com/Serraniel/nepfleet/commit/726ae5c427d18360ddaebb2683b84cff145add5e))
* **doctor:** say why an image's architecture couldn't be checked ([#520](https://github.com/Serraniel/nepfleet/issues/520)) ([5938e39](https://github.com/Serraniel/nepfleet/commit/5938e397574340049fdb50e52dd220f26fc854c5))
* don't skip a migration when NepFleet's record of a stack is lost ([#465](https://github.com/Serraniel/nepfleet/issues/465)) ([8f04cb7](https://github.com/Serraniel/nepfleet/commit/8f04cb724fcbb3a52f3722b4d3539bec85e2e202))
* **events:** relayed events keep the time they happened ([#420](https://github.com/Serraniel/nepfleet/issues/420)) ([46a5c5a](https://github.com/Serraniel/nepfleet/commit/46a5c5a7855ae25e3beb25574d7e559adcbcbe3a))
* **kuma:** reach a stack's Kuma by its address when NepFleet runs on the host ([#515](https://github.com/Serraniel/nepfleet/issues/515)) ([c432091](https://github.com/Serraniel/nepfleet/commit/c432091a06511b36477d89db02f9edb4d43c457f))
* **mail:** fairer test limit, user-less settings, a real EHLO name ([#415](https://github.com/Serraniel/nepfleet/issues/415)) ([87ee0d3](https://github.com/Serraniel/nepfleet/commit/87ee0d30dcd7b7c96fef99adc1d52ad5d037e92e))
* **migrate:** mark a migration that NepFleet was killed in ([#507](https://github.com/Serraniel/nepfleet/issues/507)) ([cd51d6a](https://github.com/Serraniel/nepfleet/commit/cd51d6a654f0eb337fe12125f8625f3596cfde44))
* **mirror:** keep mirror credentials out of reach of other paths ([#421](https://github.com/Serraniel/nepfleet/issues/421)) ([6b731b4](https://github.com/Serraniel/nepfleet/commit/6b731b4fcf2b5b96cf779db7174199a05f379b07))
* **network:** IPv6 on a new ingress network only when the host has public IPv6 ([#484](https://github.com/Serraniel/nepfleet/issues/484)) ([17cbb66](https://github.com/Serraniel/nepfleet/commit/17cbb66877e53bc762d80ca01a6537231860c89e))
* **network:** the ingress network has IPv6, and doctor --fix ipv6 gives an existing one IPv6 ([#479](https://github.com/Serraniel/nepfleet/issues/479)) ([6f28d31](https://github.com/Serraniel/nepfleet/commit/6f28d31abbaf45f45dfb6bc913c933d8848c70ad))
* **packaging:** never build an old main when updating the clone failed ([#425](https://github.com/Serraniel/nepfleet/issues/425)) ([bc5a03b](https://github.com/Serraniel/nepfleet/commit/bc5a03bb201c693a597004478ab8a0690ec1d8c8))
* **reconcile:** auto stacks take template changes that keep the version, such as Dependabot's image updates ([#475](https://github.com/Serraniel/nepfleet/issues/475)) ([8b7c2c0](https://github.com/Serraniel/nepfleet/commit/8b7c2c011125c1d64e1acc3cebb4903c0e88b632))
* **reconcile:** don't move a stack to a template version whose inputs it doesn't set ([#473](https://github.com/Serraniel/nepfleet/issues/473)) ([1dacc00](https://github.com/Serraniel/nepfleet/commit/1dacc00501d4ff885f2121548f29043564e35157))
* **reconcile:** move the pin when a newer template revision renders the same files ([#476](https://github.com/Serraniel/nepfleet/issues/476)) ([3d91400](https://github.com/Serraniel/nepfleet/commit/3d9140019a76c7e9e1cf6947b76f1a9e2d2184d2))
* refuse an older signed server image under a newer tag ([#348](https://github.com/Serraniel/nepfleet/issues/348)) ([7a6850d](https://github.com/Serraniel/nepfleet/commit/7a6850d7bbab2b4b0d7164044ab357e4336c51b1))
* **remote:** ask only for the passphrase of a key the machine accepts ([#327](https://github.com/Serraniel/nepfleet/issues/327)) ([448956f](https://github.com/Serraniel/nepfleet/commit/448956fe32bb462c20f9ab1fd3f331a65afb36f7))
* **remote:** say whether a host updates check is fresh ([#376](https://github.com/Serraniel/nepfleet/issues/376)) ([a088656](https://github.com/Serraniel/nepfleet/commit/a0886569012073f1bd457acb51edc67fbd2ceaa0))
* **remote:** undo the SSH change by itself unless a new login confirms it ([#508](https://github.com/Serraniel/nepfleet/issues/508)) ([94a2a96](https://github.com/Serraniel/nepfleet/commit/94a2a96044dc22887cc52862e53e887d931f257e))
* **remove:** keep the DNS record of a name a stack on another host serves ([#528](https://github.com/Serraniel/nepfleet/issues/528)) ([7ae9a12](https://github.com/Serraniel/nepfleet/commit/7ae9a1222f228d73f7f03e454e169fdcc9b0af7f))
* **remove:** keep the DNS record of a name Caddy still serves from elsewhere ([#523](https://github.com/Serraniel/nepfleet/issues/523)) ([a42cc32](https://github.com/Serraniel/nepfleet/commit/a42cc32604f95453076d85895dcd773d1c9634a4))
* render shows swarm stacks as docker stack gets them; apply creates the API network ([#339](https://github.com/Serraniel/nepfleet/issues/339)) ([35ab07e](https://github.com/Serraniel/nepfleet/commit/35ab07e36e33cfd58bed35ace344b12005bab3d4))
* **render:** interpolate variables in label keys when labels become a mapping ([#518](https://github.com/Serraniel/nepfleet/issues/518)) ([389b349](https://github.com/Serraniel/nepfleet/commit/389b3495aad51ec59e302dd613f8f3a8d22620a8))
* **render:** keep value-less environment entries in flow style ([#409](https://github.com/Serraniel/nepfleet/issues/409)) ([9e70eaf](https://github.com/Serraniel/nepfleet/commit/9e70eaf75e2211f0c8abba6074c307ed92d63e8a))
* **render:** Kuma monitors of names on Caddy's own CA skip the certificate check ([#511](https://github.com/Serraniel/nepfleet/issues/511)) ([92f5353](https://github.com/Serraniel/nepfleet/commit/92f5353751b2a4d6839a59e91a36f269ce03c6e5))
* **render:** write only the built-ins a stack uses ([#406](https://github.com/Serraniel/nepfleet/issues/406)) ([58d3568](https://github.com/Serraniel/nepfleet/commit/58d356809cf975afae994b5ea60592896ba5f0c0))
* repair stacks whose containers are gone or changed ([#456](https://github.com/Serraniel/nepfleet/issues/456)) ([5c42623](https://github.com/Serraniel/nepfleet/commit/5c4262351b2bf68374fced95bf8421a299cbec6a))
* **rollback:** a rolled-back stack stays, instead of moving forward on the next round ([#477](https://github.com/Serraniel/nepfleet/issues/477)) ([828e1a2](https://github.com/Serraniel/nepfleet/commit/828e1a2a88f9b798ca8780c910e4e2db0e8a24a4))
* **serve:** say plainly when its container belongs to another Docker ([#513](https://github.com/Serraniel/nepfleet/issues/513)) ([bd1df04](https://github.com/Serraniel/nepfleet/commit/bd1df046fd237f6d2d4ffd790dff14427fb25528))
* **source:** with no network, use the cached template source once ([#514](https://github.com/Serraniel/nepfleet/issues/514)) ([6aa9963](https://github.com/Serraniel/nepfleet/commit/6aa996303d905923752f0b8c76320e1969092220))
* swarm accepts templates with one-shots and depends_on conditions ([#337](https://github.com/Serraniel/nepfleet/issues/337)) ([b9a520f](https://github.com/Serraniel/nepfleet/commit/b9a520fa46593760b2509b1dc79536819e0e596c))
* **swarm:** deploys refused the compose project name; bound the wait ([#368](https://github.com/Serraniel/nepfleet/issues/368)) ([db890ae](https://github.com/Serraniel/nepfleet/commit/db890ae47424f18896adf8d1e25be8cfe12d6445))
* **swarm:** drop compose profiles from the swarm form ([#371](https://github.com/Serraniel/nepfleet/issues/371)) ([80f3307](https://github.com/Serraniel/nepfleet/commit/80f3307f31ca3120bf865ef6c98002ff85e04b8f))
* **swarm:** keep services with local volumes on the node that has them ([#367](https://github.com/Serraniel/nepfleet/issues/367)) ([a6e2faf](https://github.com/Serraniel/nepfleet/commit/a6e2faf123a49356ccf75be210055b336aaabd7b))
* **swarm:** one-shots run as swarm jobs ([#370](https://github.com/Serraniel/nepfleet/issues/370)) ([2b98744](https://github.com/Serraniel/nepfleet/commit/2b9874458d7097494aa77984df54d77c79f4d5b7))
* **swarm:** tmpfs as mounts, published ports as numbers ([#369](https://github.com/Serraniel/nepfleet/issues/369)) ([823cba4](https://github.com/Serraniel/nepfleet/commit/823cba42314010f507cc1ac6b7aa9ff0cfdb8061))
* tag AutoKuma monitors so they are found again ([#458](https://github.com/Serraniel/nepfleet/issues/458)) ([e4d34db](https://github.com/Serraniel/nepfleet/commit/e4d34db4bbc398dfbd736e9b9fe1b9b6bff86da0))
* **template:** a minor template upgrade below 1.0 needs no migration ([#387](https://github.com/Serraniel/nepfleet/issues/387)) ([70405ce](https://github.com/Serraniel/nepfleet/commit/70405cec4442b4fe34e26e4d28b0c00536526e30))
* **template:** plan stacks whose pinned template revision predates spec.requires ([#472](https://github.com/Serraniel/nepfleet/issues/472)) ([cbc9c0a](https://github.com/Serraniel/nepfleet/commit/cbc9c0afaba372c220276df2734d4ad9a2d79e04))
* **updates:** don't call stacks current that couldn't be checked ([#487](https://github.com/Serraniel/nepfleet/issues/487)) ([8443c36](https://github.com/Serraniel/nepfleet/commit/8443c36bccd3107f21845208ad611005769b41a2))
* **updates:** don't offer the releases inside a floating tag as updates ([#488](https://github.com/Serraniel/nepfleet/issues/488)) ([1c997d0](https://github.com/Serraniel/nepfleet/commit/1c997d04f5eb3d15335918d95cec7035710f0ab6))
* **updates:** don't retry a rebuilt image that failed its health gate every run ([#516](https://github.com/Serraniel/nepfleet/issues/516)) ([7dea547](https://github.com/Serraniel/nepfleet/commit/7dea54752a6bccee6e50041322cee7be59eaedbf))
* Uptime Kuma stacks count as the fleet's Kuma ([#375](https://github.com/Serraniel/nepfleet/issues/375)) ([3f1d661](https://github.com/Serraniel/nepfleet/commit/3f1d661009b125d100cb5def1b2ff83018c0ab67))
* **verify:** ask an integration once more when it doesn't answer in time ([#526](https://github.com/Serraniel/nepfleet/issues/526)) ([7af20a9](https://github.com/Serraniel/nepfleet/commit/7af20a9388ea745966dd9f02ed9e2b45af3781a2))
* **verify:** don't call a check that couldn't run drift ([#527](https://github.com/Serraniel/nepfleet/issues/527)) ([533067b](https://github.com/Serraniel/nepfleet/commit/533067bc51bccdf3cfcdc4841350b7be7b6efe3e))
* **verify:** lost state isn't drift; an apply without state recreates nothing ([#481](https://github.com/Serraniel/nepfleet/issues/481)) ([909e8ed](https://github.com/Serraniel/nepfleet/commit/909e8ed1c9bfb806ad166cccc3651de2cfcf6da4))


### Dependencies

* Bump alpine from `6944791` to `deacde4` ([#462](https://github.com/Serraniel/nepfleet/issues/462)) ([7086ec7](https://github.com/Serraniel/nepfleet/commit/7086ec7bcea1ed3673cdc72f7fbe278103a834e0))
* Bump alpine from 3.24 to 3.25 ([#446](https://github.com/Serraniel/nepfleet/issues/446)) ([8c84432](https://github.com/Serraniel/nepfleet/commit/8c84432be2ef43026591792c7c2b997519221feb))
* Bump golang from `0a5f7fe` to `70bd7dd` ([#381](https://github.com/Serraniel/nepfleet/issues/381)) ([54300e9](https://github.com/Serraniel/nepfleet/commit/54300e9663c7bcb2efe6b3c9df9e36a310455713))
* Bump golang from `116c17d` to `8a75a68` ([#461](https://github.com/Serraniel/nepfleet/issues/461)) ([b062b05](https://github.com/Serraniel/nepfleet/commit/b062b055e511cc6da0441ba2bb77ae15d2311451))
* Bump the go group with 2 updates ([#373](https://github.com/Serraniel/nepfleet/issues/373)) ([186c5d3](https://github.com/Serraniel/nepfleet/commit/186c5d31772b7fef375090d1aeeaa83d7cde2ef5))
* Bump the go group with 2 updates ([#399](https://github.com/Serraniel/nepfleet/issues/399)) ([b4f7698](https://github.com/Serraniel/nepfleet/commit/b4f76985f5fde5e6f44a5aac94fe5e233ac6a51c))
* Bump the go group with 2 updates ([#443](https://github.com/Serraniel/nepfleet/issues/443)) ([b21629e](https://github.com/Serraniel/nepfleet/commit/b21629e8c9333564ddb0466a6246a3f069df2f78))
* Bump the go group with 2 updates ([#452](https://github.com/Serraniel/nepfleet/issues/452)) ([777043b](https://github.com/Serraniel/nepfleet/commit/777043bf68e2fdcb9d50ae4b946c2ab0535d2978))
* Bump the go group with 6 updates ([#459](https://github.com/Serraniel/nepfleet/issues/459)) ([a75a23f](https://github.com/Serraniel/nepfleet/commit/a75a23f7bccb98aa3064e717cb2b7f95c1f9dae9))

## [0.3.4](https://github.com/Serraniel/nepfleet/compare/v0.3.3...v0.3.4) (2026-11-14)


### Bug Fixes

* **remote:** host install adds the age recipient through nepfleet, checks it, and commits ([#322](https://github.com/Serraniel/nepfleet/issues/322)) ([70a36aa](https://github.com/Serraniel/nepfleet/commit/70a36aa4ecf1a32d9e742fd54bab62b1910ff6c5))

## [0.3.3](https://github.com/Serraniel/nepfleet/compare/v0.3.2...v0.3.3) (2026-11-14)


### Bug Fixes

* changing commands finish when their output pipe closes ([#316](https://github.com/Serraniel/nepfleet/issues/316)) ([60009e9](https://github.com/Serraniel/nepfleet/commit/60009e94295545644a651246be9d6f77164153ca))

## [0.3.2](https://github.com/Serraniel/nepfleet/compare/v0.3.1...v0.3.2) (2026-11-14)


### Bug Fixes

* **control:** desktop connections get an admin token, so the app can edit ([#309](https://github.com/Serraniel/nepfleet/issues/309)) ([9ac7e07](https://github.com/Serraniel/nepfleet/commit/9ac7e070fbd4285d88fa51148fe27a2b6cdf2b3c))

## [0.3.1](https://github.com/Serraniel/nepfleet/compare/v0.3.0...v0.3.1) (2026-11-14)


### Security

* [GHSA-f23x-qmgj-2656](https://github.com/Serraniel/nepfleet/security/advisories/GHSA-f23x-qmgj-2656): log injection in the API's server log (low), fixed.
* [GO-2026-5932](https://pkg.go.dev/vuln/GO-2026-5932): golang.org/x/crypto updated past the unmaintained, unsafe openpgp package (upstream).

### Bug Fixes

* **api:** one log line per entry, whatever names and requests hold ([#302](https://github.com/Serraniel/nepfleet/issues/302)) ([07c6d92](https://github.com/Serraniel/nepfleet/commit/07c6d92a62db8cd966efa0c7544a3d66f13e6f4c))
* **deps:** golang.org/x/crypto v0.59.0 (GO-2026-5932) ([#301](https://github.com/Serraniel/nepfleet/issues/301)) ([6bef54c](https://github.com/Serraniel/nepfleet/commit/6bef54c4f768bee14fd7061978a8bdd34a5bc761))

## [0.3.0](https://github.com/Serraniel/nepfleet/compare/v0.2.0...v0.3.0) (2026-11-14)


### Features

* **api:** a stack's rendered files, secrets masked ([#275](https://github.com/Serraniel/nepfleet/issues/275)) ([97eab73](https://github.com/Serraniel/nepfleet/commit/97eab735804a691ab4f2ab60a3a7ac64aa9900b8))
* **api:** allow egress to hosts from the app ([#274](https://github.com/Serraniel/nepfleet/issues/274)) ([ab6bd03](https://github.com/Serraniel/nepfleet/commit/ab6bd033380625abec519a476ca897ca0be4eb81))
* **api:** back up the age key to your public keys ([#277](https://github.com/Serraniel/nepfleet/issues/277)) ([00e688e](https://github.com/Serraniel/nepfleet/commit/00e688e66079da4988c957190ea2ec6f4c5536ac))
* **api:** create a stack from a template (POST /api/v1/stacks) ([#265](https://github.com/Serraniel/nepfleet/issues/265)) ([da05a53](https://github.com/Serraniel/nepfleet/commit/da05a53799c067e599265c0eafd6d278a898664a))
* **api:** download SBOMs per stack and for the fleet ([#271](https://github.com/Serraniel/nepfleet/issues/271)) ([759b577](https://github.com/Serraniel/nepfleet/commit/759b5778b6d781fd894c6bc6a127c0281b16d797))
* **api:** import a Compose project of the host ([#282](https://github.com/Serraniel/nepfleet/issues/282)) ([5876d1b](https://github.com/Serraniel/nepfleet/commit/5876d1b1bc7f3b1ba94dd912aa9fb52729f0d0c0))
* **api:** list notification channels and send a test message ([#270](https://github.com/Serraniel/nepfleet/issues/270)) ([5da5336](https://github.com/Serraniel/nepfleet/commit/5da5336e21407675c819dab2efea5ea26a47ac3e))
* **api:** list the features nepfleet enable offers ([#268](https://github.com/Serraniel/nepfleet/issues/268)) ([258fe7c](https://github.com/Serraniel/nepfleet/commit/258fe7c53f9fe9d1f82682a702aa7734913cd627))
* **api:** manage API tokens over the API ([#269](https://github.com/Serraniel/nepfleet/issues/269)) ([6f868de](https://github.com/Serraniel/nepfleet/commit/6f868de7f4f58101630deb6c73a5ce5ad6162f9f))
* **api:** manage people and their passkeys ([#273](https://github.com/Serraniel/nepfleet/issues/273)) ([40dbeeb](https://github.com/Serraniel/nepfleet/commit/40dbeebd9fb237640f80affa907a416231233217))
* **api:** mirror status and push now ([#278](https://github.com/Serraniel/nepfleet/issues/278)) ([261b04f](https://github.com/Serraniel/nepfleet/commit/261b04fb80014576eb462f18e500c45619db8bda))
* **api:** restore a stack's volumes from a backup ([#281](https://github.com/Serraniel/nepfleet/issues/281)) ([f1ea0a8](https://github.com/Serraniel/nepfleet/commit/f1ea0a83331c6fc9cb375f819ccb13a6fcfb14e0))
* **api:** run the fleet's updates now, as a job ([#276](https://github.com/Serraniel/nepfleet/issues/276)) ([b058883](https://github.com/Serraniel/nepfleet/commit/b058883a55b14a60b8fe24676ba28cbdd9a563ec))
* **api:** the host's doctor and security checks ([#272](https://github.com/Serraniel/nepfleet/issues/272)) ([ec5be7a](https://github.com/Serraniel/nepfleet/commit/ec5be7a6a903124b309c7e28a6f479ebd0d8e104))
* **api:** which templates fit a plain stack ([#280](https://github.com/Serraniel/nepfleet/issues/280)) ([2c35420](https://github.com/Serraniel/nepfleet/commit/2c35420722a2c6f9470a25780de199b31a5a3d36))
* **api:** write-only secrets over the API ([#267](https://github.com/Serraniel/nepfleet/issues/267)) ([c333ee7](https://github.com/Serraniel/nepfleet/commit/c333ee7efd7d6f4b6ef1af9f1514ff8f041ba8bc))
* **control:** set up a machine's network mounts from the app ([#283](https://github.com/Serraniel/nepfleet/issues/283)) ([04651e0](https://github.com/Serraniel/nepfleet/commit/04651e0ac88dc5645b64675aada33cc51a37dfc8))
* Git sync: pull the fleet repository and apply changed auto stacks ([#266](https://github.com/Serraniel/nepfleet/issues/266)) ([f1ce3f6](https://github.com/Serraniel/nepfleet/commit/f1ce3f693f233b619389da824acba08e03f32123))
* **remote:** ask for the sudo password instead of requiring passwordless sudo ([#256](https://github.com/Serraniel/nepfleet/issues/256)) ([8a831f4](https://github.com/Serraniel/nepfleet/commit/8a831f479dc710da6e97aa63e8f7c6a3751c69f0))
* **remote:** unlock SSH keys with a passphrase from the app and the CLI ([#264](https://github.com/Serraniel/nepfleet/issues/264)) ([e5b8cca](https://github.com/Serraniel/nepfleet/commit/e5b8cca2771d92d89ae2c2561a12b8f8db855c60))


### Bug Fixes

* **control:** a setup job reads as done only after the new state is saved ([#279](https://github.com/Serraniel/nepfleet/issues/279)) ([27e8761](https://github.com/Serraniel/nepfleet/commit/27e876128c4fde0c3dccf2082e0bf95021ab8963))
* **control:** derive a valid name for a remote added by IP address ([#251](https://github.com/Serraniel/nepfleet/issues/251)) ([bea5259](https://github.com/Serraniel/nepfleet/commit/bea5259811c03b4e024a2fb1b3e886c63944f58d))
* **control:** refuse Connect while the machine has no NepFleet ([#254](https://github.com/Serraniel/nepfleet/issues/254)) ([77dc4bb](https://github.com/Serraniel/nepfleet/commit/77dc4bb27b76a74d899b8d3d7d6f901e852e80aa))

## [0.2.0](https://github.com/Serraniel/nepfleet/compare/v0.1.0...v0.2.0) (2026-11-13)


### Features

* **api:** edit stack files over the API, with an edit scope ([#239](https://github.com/Serraniel/nepfleet/issues/239)) ([083b9c1](https://github.com/Serraniel/nepfleet/commit/083b9c1865b38f374cdfc3b83cda0b53c5ef26ed))
* **api:** stack state in the stack list ([#241](https://github.com/Serraniel/nepfleet/issues/241)) ([df080f4](https://github.com/Serraniel/nepfleet/commit/df080f46403fb86e1b5355cd872c29f367e9600b))
* Arch package for the CLI (nepfleet-bin) ([#234](https://github.com/Serraniel/nepfleet/issues/234)) ([da5684c](https://github.com/Serraniel/nepfleet/commit/da5684c5e441b05210cfbd5862970784be833a46))
* **control:** prepare and install a remote from the local daemon ([#238](https://github.com/Serraniel/nepfleet/issues/238)) ([dddc409](https://github.com/Serraniel/nepfleet/commit/dddc40929b827b97d2786e6f1a652b773b0c25fc))
* **doctor:** explain port 53 held by systemd-resolved ([#248](https://github.com/Serraniel/nepfleet/issues/248)) ([9ab26f7](https://github.com/Serraniel/nepfleet/commit/9ab26f742c0107d78fd06fc954118cbe69ca94ac))
* nepfleet host install sets NepFleet up on a machine over SSH ([#233](https://github.com/Serraniel/nepfleet/issues/233)) ([7b5f0bd](https://github.com/Serraniel/nepfleet/commit/7b5f0bd07d98e4304826934065a5efce4d5cda7b))
* template files the app edits are written only when missing ([#242](https://github.com/Serraniel/nepfleet/issues/242)) ([5568fdb](https://github.com/Serraniel/nepfleet/commit/5568fdb953e281e35a097784ae3d4194a2103550))


### Bug Fixes

* register binfmt emulators again when serve starts after a reboot ([#240](https://github.com/Serraniel/nepfleet/issues/240)) ([c0e89cc](https://github.com/Serraniel/nepfleet/commit/c0e89cc690ce9fa2ea361438bd06e0b8fc44d8ad))
* say that a key with a passphrase must be in the SSH agent ([#231](https://github.com/Serraniel/nepfleet/issues/231)) ([a23aab0](https://github.com/Serraniel/nepfleet/commit/a23aab048be8ee8750b7c805d384c2077a526fa9))


### Dependencies

* Bump alpine from `be26560` to `f59abe6` ([#246](https://github.com/Serraniel/nepfleet/issues/246)) ([9fd5253](https://github.com/Serraniel/nepfleet/commit/9fd52530df84876aae13dfb86f826f5261f921fe))
* Bump golang from `d200d2d` to `fa3d596` ([#237](https://github.com/Serraniel/nepfleet/issues/237)) ([96a5628](https://github.com/Serraniel/nepfleet/commit/96a5628d02a1972b9d71c293aa0aa03102449c7a))
* Bump the go group with 3 updates ([#243](https://github.com/Serraniel/nepfleet/issues/243)) ([a7a59dd](https://github.com/Serraniel/nepfleet/commit/a7a59dddf8152dcdeea7df377fb5f4b08410e6a4))

## 0.1.0 (2026-11-08)


### Security

* **deps:** Bump github.com/go-jose/go-jose/v4 from 4.1.4 to 4.1.6 (GHSA-4w3g-jfj2-cw2q, GHSA-mgcc-cww5-fp2q, GHSA-vvm8-gf78-28g4) ([#191](https://github.com/Serraniel/nepfleet/issues/191)) ([464c4f5](https://github.com/Serraniel/nepfleet/commit/464c4f50123d9d61da7d15c4bc2a5208915677be))


### Features

* a template can name the service its bot check goes in front of ([#218](https://github.com/Serraniel/nepfleet/issues/218)) ([85cce90](https://github.com/Serraniel/nepfleet/commit/85cce90c4e5835f63c2366735b3047ea14dbf11a))
* access modes: stacks on a LAN port instead of a domain ([#145](https://github.com/Serraniel/nepfleet/issues/145)) ([2acd61a](https://github.com/Serraniel/nepfleet/commit/2acd61acb252a85ed1c1c5164675ab6b59311e77))
* adding a passkey needs a recent proof it's still you ([#214](https://github.com/Serraniel/nepfleet/issues/214)) ([5e00382](https://github.com/Serraniel/nepfleet/commit/5e00382538cacf4b5ed8b8b3d0142892b7c70fcd))
* alerts from other tools through the notification channels, with a notify token scope ([#212](https://github.com/Serraniel/nepfleet/issues/212)) ([3612b42](https://github.com/Serraniel/nepfleet/commit/3612b42335608162816c6929541c3151d378ddff))
* API applies the reviewed plan as a background job ([#149](https://github.com/Serraniel/nepfleet/issues/149)) ([164586f](https://github.com/Serraniel/nepfleet/commit/164586f67ae71f9956f0fe09efe0f89a1804f981))
* API lists the fleet's template catalogues ([#166](https://github.com/Serraniel/nepfleet/issues/166)) ([cde4343](https://github.com/Serraniel/nepfleet/commit/cde4343829fc2f21a34b2cc23f970cd229fe877f))
* API reads a stack's plan and history ([#148](https://github.com/Serraniel/nepfleet/issues/148)) ([d5593a8](https://github.com/Serraniel/nepfleet/commit/d5593a8980acc8639ec7bc6db871dfef30eba6ec))
* API serves TLS and refuses plain HTTP beyond loopback ([#150](https://github.com/Serraniel/nepfleet/issues/150)) ([5992364](https://github.com/Serraniel/nepfleet/commit/599236498a2200b1788c2b37c045abbeafaabe13))
* apply refuses images this host cannot run, unless emulated ([#100](https://github.com/Serraniel/nepfleet/issues/100)) ([941275b](https://github.com/Serraniel/nepfleet/commit/941275b80a5b3204f605d5e0d2b917675f454020))
* automatic image updates, for a timer ([#195](https://github.com/Serraniel/nepfleet/issues/195)) ([202857f](https://github.com/Serraniel/nepfleet/commit/202857f46906187bc0e755d76fb8e0c5c93ff217))
* block known telemetry hosts in every service ([#136](https://github.com/Serraniel/nepfleet/issues/136)) ([2d45b58](https://github.com/Serraniel/nepfleet/commit/2d45b58b7974e8797fef9e9b7ecb89eaa25c7b98))
* builtins for backups: the fleet's age recipients and volumes not to back up ([#132](https://github.com/Serraniel/nepfleet/issues/132)) ([6f2d4ad](https://github.com/Serraniel/nepfleet/commit/6f2d4ad1de48762aa3157b71a0003d43ab98719b))
* check a host's security, over SSH or locally ([#178](https://github.com/Serraniel/nepfleet/issues/178)) ([4bc8d3b](https://github.com/Serraniel/nepfleet/commit/4bc8d3b8f42c52352564b258719660c043b6ed9c))
* **cli:** nepfleet new, a wizard that creates a stack from a template ([#94](https://github.com/Serraniel/nepfleet/issues/94)) ([b06ab7e](https://github.com/Serraniel/nepfleet/commit/b06ab7eb0d9b8b8abb0e8b6dcdeaf0287ca711a2))
* config files versioned with a stack in stacks/&lt;name&gt;/files/ ([#151](https://github.com/Serraniel/nepfleet/issues/151)) ([f0a5c80](https://github.com/Serraniel/nepfleet/commit/f0a5c8018ca81b7dcd3f22b3a078855275626c66))
* connect to a remote fleet through an SSH tunnel ([#168](https://github.com/Serraniel/nepfleet/issues/168)) ([54cdc34](https://github.com/Serraniel/nepfleet/commit/54cdc34c5bf72e009df7322edf6838f535969fe0))
* control daemon on a guarded loopback port for browsers ([#169](https://github.com/Serraniel/nepfleet/issues/169)) ([459e00f](https://github.com/Serraniel/nepfleet/commit/459e00f40b47cc699f7fa06ba96b9b3f9b837ced))
* copies of the age key and mirrors of the fleet repository ([#123](https://github.com/Serraniel/nepfleet/issues/123)) ([584f01b](https://github.com/Serraniel/nepfleet/commit/584f01bfc8a6a2f61629ee176e6d02e290a7a937))
* cross-stack values: use another stack's value or secret ([#121](https://github.com/Serraniel/nepfleet/issues/121)) ([e1cac00](https://github.com/Serraniel/nepfleet/commit/e1cac0065debafde818abb279429012eaccf8e5d))
* data-safe rollback in nepfleet apply ([#117](https://github.com/Serraniel/nepfleet/issues/117)) ([fef131f](https://github.com/Serraniel/nepfleet/commit/fef131f3c903ef02b91957524441817f5a371202))
* deny a stack's outbound traffic unless it is allowed ([#184](https://github.com/Serraniel/nepfleet/issues/184)) ([f26f262](https://github.com/Serraniel/nepfleet/commit/f26f262629361b593487246be86ce0c612e3af41))
* describe the API in OpenAPI, and serve the document ([#187](https://github.com/Serraniel/nepfleet/issues/187)) ([2ada95c](https://github.com/Serraniel/nepfleet/commit/2ada95c0ecaecc62357d13c6cf801f225cfe5052))
* device and gpu inputs: USB sticks, /dev/dri and NVIDIA in templates ([#118](https://github.com/Serraniel/nepfleet/issues/118)) ([4232139](https://github.com/Serraniel/nepfleet/commit/4232139fd511a51574a390a861e3eb170796c2e8))
* doctor lists stacks with egress limited or recorded ([#217](https://github.com/Serraniel/nepfleet/issues/217)) ([c2f76d1](https://github.com/Serraniel/nepfleet/commit/c2f76d19bdda17a334c35e9e17af4bf1d58aaa3e))
* **doctor:** check that a host can run what is planned for it ([#90](https://github.com/Serraniel/nepfleet/issues/90)) ([ebb2061](https://github.com/Serraniel/nepfleet/commit/ebb2061b76f72d9e67324164eba635c9481bcd95))
* draft a template from a compose file ([#194](https://github.com/Serraniel/nepfleet/issues/194)) ([c98d8aa](https://github.com/Serraniel/nepfleet/commit/c98d8aa9acac21b7d299ea212578b37b41609ea4))
* egress enforce logs what it refuses, and suggest names it ([#215](https://github.com/Serraniel/nepfleet/issues/215)) ([a93322b](https://github.com/Serraniel/nepfleet/commit/a93322bd1d50b0454c91fcb890d1d30e4bbffadb))
* egress mode log, and an allowlist from what a stack did ([#202](https://github.com/Serraniel/nepfleet/issues/202)) ([60bb539](https://github.com/Serraniel/nepfleet/commit/60bb539d9efcebe553673d142655f83b3e6cee2d))
* first run creates a status page; restore takes the stack lock ([#171](https://github.com/Serraniel/nepfleet/issues/171)) ([cfc14c9](https://github.com/Serraniel/nepfleet/commit/cfc14c97633566e5a721b03efffefa5138c13f22))
* GET /api/v1/maintenance lists Uptime Kuma's maintenance windows ([#226](https://github.com/Serraniel/nepfleet/issues/226)) ([c50924b](https://github.com/Serraniel/nepfleet/commit/c50924b9d73f791b8ca04b2fea7046d991f47905))
* GET /api/v1/stacks/{name}/egress ([#228](https://github.com/Serraniel/nepfleet/issues/228)) ([b5208b8](https://github.com/Serraniel/nepfleet/commit/b5208b884d17c148bb627a3a2cd5aa2e64289d23))
* GET /api/v1/stacks/{name}/updates ([#219](https://github.com/Serraniel/nepfleet/issues/219)) ([7d6ce37](https://github.com/Serraniel/nepfleet/commit/7d6ce37d8d8228bc5933c83f3281fcdbae2be42e))
* import can move small config folders into the fleet repository ([#189](https://github.com/Serraniel/nepfleet/issues/189)) ([3f10bf3](https://github.com/Serraniel/nepfleet/commit/3f10bf3cb02d6a38753a06b406c0ddd99528bbf4))
* import portainer --copy-config ([#227](https://github.com/Serraniel/nepfleet/issues/227)) ([60d5583](https://github.com/Serraniel/nepfleet/commit/60d55834d08abccbdfa3db3e1da77f158af03d37))
* **import:** adopt running Compose projects ([#77](https://github.com/Serraniel/nepfleet/issues/77)) ([04a4aa2](https://github.com/Serraniel/nepfleet/commit/04a4aa28d39ced149f6523706eef49a626594e08))
* initial version ([84cdc35](https://github.com/Serraniel/nepfleet/commit/84cdc3583371ae0e9c3c307691b2f0eb6a90ec5c))
* JSON Schemas for fleet.yaml, stack.yaml and template.yaml ([#98](https://github.com/Serraniel/nepfleet/issues/98)) ([afbcda8](https://github.com/Serraniel/nepfleet/commit/afbcda8e9e66470a22a897fc9ba4e66fa2ee57eb))
* **kuma:** maintenance windows around applies ([#92](https://github.com/Serraniel/nepfleet/issues/92)) ([4d65f86](https://github.com/Serraniel/nepfleet/commit/4d65f862d958acf31aede8ebe893d0070cfcb2eb))
* lock a copied passkey for good; list and remove single passkeys ([#213](https://github.com/Serraniel/nepfleet/issues/213)) ([2a64e58](https://github.com/Serraniel/nepfleet/commit/2a64e58c2f0c21f943b76bf5fbb7189eac1a7402))
* **lock:** pin image digests in lock.yaml ([#78](https://github.com/Serraniel/nepfleet/issues/78)) ([38ca781](https://github.com/Serraniel/nepfleet/commit/38ca7815c726181cfb5a7fe57d1b3eb3d641f8ac))
* look up known vulnerabilities in what the fleet runs ([#199](https://github.com/Serraniel/nepfleet/issues/199)) ([9993c57](https://github.com/Serraniel/nepfleet/commit/9993c572d90ecf1a12de5eb42fafaa71cf358515))
* nepfleet adopt, for a new installation taking over a fleet ([#206](https://github.com/Serraniel/nepfleet/issues/206)) ([db85586](https://github.com/Serraniel/nepfleet/commit/db85586293e7c0c7648f33bbd0b49e5acf84ce75))
* nepfleet control, a local daemon that keeps running ([#165](https://github.com/Serraniel/nepfleet/issues/165)) ([8c755a5](https://github.com/Serraniel/nepfleet/commit/8c755a55e08e64da722572f9c29ca0d967cec6eb))
* nepfleet enable &lt;feature&gt; adds a system stack ([#130](https://github.com/Serraniel/nepfleet/issues/130)) ([3fd2065](https://github.com/Serraniel/nepfleet/commit/3fd2065a41c5c4f597af183a08ed20497fdf65e7))
* nepfleet host bootstrap prepares a machine over SSH ([#180](https://github.com/Serraniel/nepfleet/issues/180)) ([5aa646f](https://github.com/Serraniel/nepfleet/commit/5aa646f8263c4169bb7649afc4e6cd760f78f629))
* nepfleet import portainer adopts stacks from Portainer ([#105](https://github.com/Serraniel/nepfleet/issues/105)) ([84af382](https://github.com/Serraniel/nepfleet/commit/84af38266a46d650daa5472a5c4f5757ab1edd58))
* nepfleet remote probe looks at a machine over SSH ([#162](https://github.com/Serraniel/nepfleet/issues/162)) ([e202191](https://github.com/Serraniel/nepfleet/commit/e20219188e6d56d7220a1fde1889f967e3e52644))
* nepfleet restore puts a stack's volumes back from a backup archive ([#135](https://github.com/Serraniel/nepfleet/issues/135)) ([e045fdb](https://github.com/Serraniel/nepfleet/commit/e045fdb11a24f29c29ae9d886528684defd16996))
* nepfleet sbom, what the fleet runs as CycloneDX ([#198](https://github.com/Serraniel/nepfleet/issues/198)) ([e29f602](https://github.com/Serraniel/nepfleet/commit/e29f6027e7e8afafd9b62901856c5d56162cf81b))
* nepfleet template index prints the catalogue as index.json ([#101](https://github.com/Serraniel/nepfleet/issues/101)) ([3d18542](https://github.com/Serraniel/nepfleet/commit/3d1854264832dc6e0906c599a500abdf85cae937))
* nepfleet template match tells which template covers a plain stack ([#142](https://github.com/Serraniel/nepfleet/issues/142)) ([50c95b6](https://github.com/Serraniel/nepfleet/commit/50c95b6462f466b810ea03e0dd050b09efd17821))
* nepfleet tui, a terminal client of the control daemon ([#172](https://github.com/Serraniel/nepfleet/issues/172)) ([992af8e](https://github.com/Serraniel/nepfleet/commit/992af8e68ba9f056f2729dc2c562da492e181c56))
* nepfleet updates reports image updates per stack ([#133](https://github.com/Serraniel/nepfleet/issues/133)) ([19f4ce7](https://github.com/Serraniel/nepfleet/commit/19f4ce720184045f44fb14fd7f8181c4f6f329e2))
* nepfleet watch reports container crashes, OOM kills and failed health checks ([#146](https://github.com/Serraniel/nepfleet/issues/146)) ([da6d152](https://github.com/Serraniel/nepfleet/commit/da6d152b5efe8a88834fe88c9fba5e9894cbf86c))
* network shares on a host, and stacks that wait for them ([#181](https://github.com/Serraniel/nepfleet/issues/181)) ([600dcce](https://github.com/Serraniel/nepfleet/commit/600dcceac5157ce1bb5ca9a7dda92be88b69e7ff))
* notification dedup and quiet hours ([#188](https://github.com/Serraniel/nepfleet/issues/188)) ([ae897d2](https://github.com/Serraniel/nepfleet/commit/ae897d2a2a77cc64666958a5fd88ac25f884dcd4))
* notifications name stack and host, link to the UI, summarize applies ([#143](https://github.com/Serraniel/nepfleet/issues/143)) ([fb8605c](https://github.com/Serraniel/nepfleet/commit/fb8605c680ec23599cbc8169d7c023e91883de79))
* notifications through shoutrrr channels and routes ([#134](https://github.com/Serraniel/nepfleet/issues/134)) ([051c326](https://github.com/Serraniel/nepfleet/commit/051c3265dfe437599a7104872d18acdc4eb18b67))
* pin each stack's template source commit in lock.yaml ([#131](https://github.com/Serraniel/nepfleet/issues/131)) ([b873de9](https://github.com/Serraniel/nepfleet/commit/b873de92f77d543c7c66a5a0de5c0bffbb836de0))
* plan shows a stack's egress mode ([#216](https://github.com/Serraniel/nepfleet/issues/216)) ([b48b6de](https://github.com/Serraniel/nepfleet/commit/b48b6de219cb7a61cf9d8407a9ae6d2e67a69a66))
* **plan:** ordered steps of everything apply will do ([#93](https://github.com/Serraniel/nepfleet/issues/93)) ([51cc731](https://github.com/Serraniel/nepfleet/commit/51cc7319caacf6d18f39711f09a24a899a579ca2))
* port checks see every port a stack publishes ([#193](https://github.com/Serraniel/nepfleet/issues/193)) ([eed3a79](https://github.com/Serraniel/nepfleet/commit/eed3a79438797d1dbf92c373d1ed7666cad94367))
* Prometheus metrics from nepfleet serve ([#204](https://github.com/Serraniel/nepfleet/issues/204)) ([98c6a21](https://github.com/Serraniel/nepfleet/commit/98c6a217702c349c86c4b73b1e08c4a3887e2f49))
* put Anubis in front of a stack's web UI with botCheck ([#209](https://github.com/Serraniel/nepfleet/issues/209)) ([3a28c60](https://github.com/Serraniel/nepfleet/commit/3a28c6088fa2e64ed603d83314bb8ec6060bf4d4))
* record notification events and serve them as a feed ([#176](https://github.com/Serraniel/nepfleet/issues/176)) ([fc5cfd7](https://github.com/Serraniel/nepfleet/commit/fc5cfd73a207813cf6328a0b17d95a7dd984baab))
* roll back over the API; API changes are commits ([#179](https://github.com/Serraniel/nepfleet/issues/179)) ([7f56e1a](https://github.com/Serraniel/nepfleet/commit/7f56e1a353ef9713918d777fa9da5427ecd71994))
* rotating container logs by default ([#116](https://github.com/Serraniel/nepfleet/issues/116)) ([03f97e1](https://github.com/Serraniel/nepfleet/commit/03f97e161b602ac9b3e6fc2720d24b202081e95c))
* run template migrations on upgrade ([#185](https://github.com/Serraniel/nepfleet/issues/185)) ([2499653](https://github.com/Serraniel/nepfleet/commit/2499653cf8aefbcfc952d975ebe190c3f6a45229))
* safe rolling-update defaults for swarm services ([#129](https://github.com/Serraniel/nepfleet/issues/129)) ([898943b](https://github.com/Serraniel/nepfleet/commit/898943bd585d5bede794927e7afdf5ffac6e150f))
* sbom --contents reads an image's SBOM attestation before scanning ([#220](https://github.com/Serraniel/nepfleet/issues/220)) ([47cd35a](https://github.com/Serraniel/nepfleet/commit/47cd35a38b5ab37b0906fbf6e30b4e7204b2a940))
* scoped, expiring API tokens and GET /api/v1/stacks ([#144](https://github.com/Serraniel/nepfleet/issues/144)) ([761a2f6](https://github.com/Serraniel/nepfleet/commit/761a2f69ed3f3da27a62982f961ebc16cb0a269c))
* **secrets:** refuse plaintext secret files in commits ([#81](https://github.com/Serraniel/nepfleet/issues/81)) ([0f3a1c6](https://github.com/Serraniel/nepfleet/commit/0f3a1c6aa034708898f7226caa7559ada9772638))
* security check names who publishes a port, and can alert ([#192](https://github.com/Serraniel/nepfleet/issues/192)) ([94cca8e](https://github.com/Serraniel/nepfleet/commit/94cca8ed5d7107f860b6664d5f2fd1783f85e7f8))
* self-updates of the NepFleet container through neptide ([#104](https://github.com/Serraniel/nepfleet/issues/104)) ([9c24f6b](https://github.com/Serraniel/nepfleet/commit/9c24f6b3ab92dd89f92fffdc607f595d7ee23812))
* set up Uptime Kuma right after its first apply ([#140](https://github.com/Serraniel/nepfleet/issues/140)) ([e7ed844](https://github.com/Serraniel/nepfleet/commit/e7ed844199ad700634665d17efd0f01132bc06ae))
* shared folders: named host paths that stacks refer to as [@name](https://github.com/name) ([#119](https://github.com/Serraniel/nepfleet/issues/119)) ([5aeb00b](https://github.com/Serraniel/nepfleet/commit/5aeb00b30eee0e8165b17a2a75d3a67f79bef63e))
* sign in through an OpenID Connect provider ([#190](https://github.com/Serraniel/nepfleet/issues/190)) ([49318c9](https://github.com/Serraniel/nepfleet/commit/49318c9c86174bec0bfd2b8d3f21cd4d2097ccbc))
* sign in with a code when no passkey is at hand ([#186](https://github.com/Serraniel/nepfleet/issues/186)) ([3ce8b2c](https://github.com/Serraniel/nepfleet/commit/3ce8b2c36dd6b710d1c522b767d2124974355d6d))
* sign in with passkeys ([#182](https://github.com/Serraniel/nepfleet/issues/182)) ([816da01](https://github.com/Serraniel/nepfleet/commit/816da016b0eeb056c551b5d713f29497f3211afc))
* signed JSON webhooks for notifications ([#139](https://github.com/Serraniel/nepfleet/issues/139)) ([9ce6757](https://github.com/Serraniel/nepfleet/commit/9ce67576ddf589e7ca6e724d0a318058f9ac0e8d))
* stack volumes on network storage (CIFS/SMB, NFS) ([#137](https://github.com/Serraniel/nepfleet/issues/137)) ([b2215f8](https://github.com/Serraniel/nepfleet/commit/b2215f84938f0bb095a5521ed017ef44f596060b))
* supports.metrics and nepfleet.metrics.* labels for Prometheus ([#122](https://github.com/Serraniel/nepfleet/issues/122)) ([f3dc38f](https://github.com/Serraniel/nepfleet/commit/f3dc38fc8b4fd9cc0c391b1d2ef4ac2bd8c74400))
* swarm rolling updates as a status-page incident, not maintenance ([#126](https://github.com/Serraniel/nepfleet/issues/126)) ([5506018](https://github.com/Serraniel/nepfleet/commit/5506018c9f38ea4b66c88c79afb8ff5ea133f935))
* template match --diff shows how services differ ([#153](https://github.com/Serraniel/nepfleet/issues/153)) ([27cbca4](https://github.com/Serraniel/nepfleet/commit/27cbca4af485a89466f29578dee89c3fe8a22129))
* templates declare paths that skip the bot check; keep Anubis's key ([#211](https://github.com/Serraniel/nepfleet/issues/211)) ([26f26de](https://github.com/Serraniel/nepfleet/commit/26f26de0e405b9fe789fe0682d986ce6144ffce2))
* **template:** supports flags must match the wired labels ([#80](https://github.com/Serraniel/nepfleet/issues/80)) ([cebc38a](https://github.com/Serraniel/nepfleet/commit/cebc38a66ef9527303b87cc00f22d6c0a5e693c1))
* the API lists the values a stack takes from others ([#201](https://github.com/Serraniel/nepfleet/issues/201)) ([748ebae](https://github.com/Serraniel/nepfleet/commit/748ebae609c79c86ab42a94dd27001ae0330d055))
* the API plans and applies with an updated lock ([#225](https://github.com/Serraniel/nepfleet/issues/225)) ([25dc621](https://github.com/Serraniel/nepfleet/commit/25dc6215354a21c28b82f29c5b893b62a9a91b4f))
* the API says where a stack can be looked at ([#200](https://github.com/Serraniel/nepfleet/issues/200)) ([14ca774](https://github.com/Serraniel/nepfleet/commit/14ca774748297e2f9c5a58c9f5b2c60553378e23))
* the client side builds and runs on Windows and macOS ([#170](https://github.com/Serraniel/nepfleet/issues/170)) ([873226d](https://github.com/Serraniel/nepfleet/commit/873226d0d8fefc2a5d595e4ecab2d3fd3f8ac48f))
* the control daemon merges the event feeds of all fleets ([#177](https://github.com/Serraniel/nepfleet/issues/177)) ([15e3b8f](https://github.com/Serraniel/nepfleet/commit/15e3b8fc5f3070df34ebfef64964537c8c1c5b31))
* the event feed live, as server-sent events ([#196](https://github.com/Serraniel/nepfleet/issues/196)) ([aac33f1](https://github.com/Serraniel/nepfleet/commit/aac33f1fee7f2fee63c157c7073b5cffad5761f9))
* turn on the control daemon's HTTP port at runtime ([#173](https://github.com/Serraniel/nepfleet/issues/173)) ([5713813](https://github.com/Serraniel/nepfleet/commit/5713813c2235bfff71298e36aff9cb000d68ec02))
* watch reports refused egress connections as notifications ([#221](https://github.com/Serraniel/nepfleet/issues/221)) ([35a4807](https://github.com/Serraniel/nepfleet/commit/35a4807a9d113a86bd855de549043c97326721cb))


### Bug Fixes

* a failed snapshot says its cause first ([#224](https://github.com/Serraniel/nepfleet/issues/224)) ([7a2e268](https://github.com/Serraniel/nepfleet/commit/7a2e2680312454d04f2aee9862210e75a0afcba1))
* an empty value for a typed input means its default ([#124](https://github.com/Serraniel/nepfleet/issues/124)) ([2797901](https://github.com/Serraniel/nepfleet/commit/2797901af3bcb4481890c6055b57b0a59642d619))
* **deps:** neptide skips containers removed during a snapshot's check ([#223](https://github.com/Serraniel/nepfleet/issues/223)) ([dadfe64](https://github.com/Serraniel/nepfleet/commit/dadfe64e008b4be3469f7e98d1937a1a0154f524))
* one passkey per person, and distinct addresses for non-Latin names ([#205](https://github.com/Serraniel/nepfleet/issues/205)) ([0362b0f](https://github.com/Serraniel/nepfleet/commit/0362b0f6cec8f96c74af8b3268bb45fb5467b796))
* run the container setup with nothing but Docker on the host ([#97](https://github.com/Serraniel/nepfleet/issues/97)) ([3ee735f](https://github.com/Serraniel/nepfleet/commit/3ee735fdb70f2a87c599c4afb5da8e7f312076ef))
* secret marks in plans are keyed, not plain hash prefixes ([#141](https://github.com/Serraniel/nepfleet/issues/141)) ([52cbb86](https://github.com/Serraniel/nepfleet/commit/52cbb86f513935d06e3651e533111c29b506c2b0))
* **swarm:** move docker-volume-backup labels to deploy.labels ([#96](https://github.com/Serraniel/nepfleet/issues/96)) ([83fc65b](https://github.com/Serraniel/nepfleet/commit/83fc65bd7f2577f03cc53d84ac50fa7b0c9eba26))
* wait and retry when a registry rate-limits a pull ([#208](https://github.com/Serraniel/nepfleet/issues/208)) ([34d0e8d](https://github.com/Serraniel/nepfleet/commit/34d0e8d3aa5273d63c938b0b92ae4b1f13573496))


### Dependencies

* Bump alpine from 3.23 to 3.24 ([#2](https://github.com/Serraniel/nepfleet/issues/2)) ([c3e7866](https://github.com/Serraniel/nepfleet/commit/c3e78663e43a94fd1d10f35b66aa32c1576ec10f))
