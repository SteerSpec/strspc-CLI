# Changelog

## [1.60.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.59.0...v1.60.0) (2027-01-02)


### Features

* **rule:** promote can terminate the rule it supersedes (RULST-012, RULST-014) ([#568](https://github.com/SteerSpec/strspc-CLI/issues/568)) ([8860789](https://github.com/SteerSpec/strspc-CLI/commit/886078960e03896caa453cc4418fda1549b9f29d))


### Bug Fixes

* **check:** diff every text file as text ([#563](https://github.com/SteerSpec/strspc-CLI/issues/563)) ([81ee67d](https://github.com/SteerSpec/strspc-CLI/commit/81ee67d8526189b145fc78d622bd33c6f847b680))
* **check:** keep text files with NUL bytes in the diff ([#573](https://github.com/SteerSpec/strspc-CLI/issues/573)) ([de6d42c](https://github.com/SteerSpec/strspc-CLI/commit/de6d42cd1b310019514b2e7e447db52a5918e6af))
* **deps:** lipgloss v1.1.1, x/sys v0.51.0, blake3 v1.5.3 ([#572](https://github.com/SteerSpec/strspc-CLI/issues/572)) ([a315d45](https://github.com/SteerSpec/strspc-CLI/commit/a315d459fc5abbbddbeadf8d9362a4be30f6d0f1))
* **deps:** strspc-manager v1.77.0 ([#567](https://github.com/SteerSpec/strspc-CLI/issues/567)) ([86935d2](https://github.com/SteerSpec/strspc-CLI/commit/86935d2ed800f7b271df62893a3160a26c42c086))

## [1.59.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.58.1...v1.59.0) (2026-12-16)


### Features

* **check:** evaluate rule files, with edited rules as context ([#557](https://github.com/SteerSpec/strspc-CLI/issues/557)) ([32781cf](https://github.com/SteerSpec/strspc-CLI/commit/32781cf6688def3ab0383ad6a74904ca584cce43))


### Bug Fixes

* **deps:** strspc-manager v1.75.0 ([#555](https://github.com/SteerSpec/strspc-CLI/issues/555)) ([830f071](https://github.com/SteerSpec/strspc-CLI/commit/830f071402230f69fb08d0674fd44b6657dfb6c4))
* **deps:** strspc-manager v1.76.0 ([#558](https://github.com/SteerSpec/strspc-CLI/issues/558)) ([5aa9d82](https://github.com/SteerSpec/strspc-CLI/commit/5aa9d827361628dfc90bad3dba8a913e8192c769))

## [1.58.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.58.0...v1.58.1) (2026-12-16)


### Bug Fixes

* **realm:** resolve sub-realms and local rule sources inside the repository ([#550](https://github.com/SteerSpec/strspc-CLI/issues/550)) ([9da3d6c](https://github.com/SteerSpec/strspc-CLI/commit/9da3d6cbba932d80d9b05e3f7890353651c88628))

## [1.58.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.57.2...v1.58.0) (2026-12-16)


### Features

* **realm:** keep a top-level realm's core dependency, re-pin it with dep add --replace ([#539](https://github.com/SteerSpec/strspc-CLI/issues/539)) ([5576758](https://github.com/SteerSpec/strspc-CLI/commit/5576758cb46e3bcd8e92448f33b4f36434dc1901))


### Bug Fixes

* **check:** don't add an RE002 for a rule the manager already failed ([#546](https://github.com/SteerSpec/strspc-CLI/issues/546)) ([ea757b5](https://github.com/SteerSpec/strspc-CLI/commit/ea757b51f2a94b7bb03a79486feff5fc6352eae9))
* **deps:** strspc-manager v1.74.0 ([#541](https://github.com/SteerSpec/strspc-CLI/issues/541)) ([edf0ecc](https://github.com/SteerSpec/strspc-CLI/commit/edf0ecccd04f6a31a85d1f626cdbbe502b639b3c))
* **diff:** RD037 checks a renamed added_by against the base Realm's contributors; manager v1.74.1 ([#543](https://github.com/SteerSpec/strspc-CLI/issues/543)) ([8af3e96](https://github.com/SteerSpec/strspc-CLI/commit/8af3e963857db54f66fc941430243ac3513fe77d))
* **note:** refuse a second applies_to note and applies_to changes after Draft ([#540](https://github.com/SteerSpec/strspc-CLI/issues/540)) ([1b1f7d5](https://github.com/SteerSpec/strspc-CLI/commit/1b1f7d5eb5d67b681a16dddada5aee7769da6972))
* **realm:** note add refuses an exclusion the linked Standard Realm doesn't list (RM035) ([#545](https://github.com/SteerSpec/strspc-CLI/issues/545)) ([a2d6031](https://github.com/SteerSpec/strspc-CLI/commit/a2d6031525780ae4f80ea2e0af88b5d63680bbe6))
* **realm:** resolve local dependency sources inside the repository ([#548](https://github.com/SteerSpec/strspc-CLI/issues/548)) ([1a6feb9](https://github.com/SteerSpec/strspc-CLI/commit/1a6feb9766c2b918291c73ea6efde22124082856))


### Documentation

* **ci:** say ci init's callers follow STRSPC_CLI_VERSION without --cli-version ([#538](https://github.com/SteerSpec/strspc-CLI/issues/538)) ([6496901](https://github.com/SteerSpec/strspc-CLI/commit/6496901eb2082cccd77a8ad595404350d650179d))

## [1.57.2](https://github.com/SteerSpec/strspc-CLI/compare/v1.57.1...v1.57.2) (2026-12-15)


### Bug Fixes

* **check:** serve pinned GitHub sources and dependencies from the user cache ([#529](https://github.com/SteerSpec/strspc-CLI/issues/529)) ([2748c0e](https://github.com/SteerSpec/strspc-CLI/commit/2748c0e0a0deb77265d11f579bd6c61c12e502a3))
* **deps:** strspc-manager v1.73.0 ([#534](https://github.com/SteerSpec/strspc-CLI/issues/534)) ([9af7daf](https://github.com/SteerSpec/strspc-CLI/commit/9af7daf51b110605cbf7f04d6ed4361cae3efb52))

## [1.57.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.57.0...v1.57.1) (2026-12-14)


### Bug Fixes

* **ci:** warn about OPENAI_API_KEY only for a --workflow-ref older than v1.9.0 ([#526](https://github.com/SteerSpec/strspc-CLI/issues/526)) ([050df30](https://github.com/SteerSpec/strspc-CLI/commit/050df30cfd24a93f385b9a11d29ae96072f2f7f1))
* **cmd:** write files through the same guarded path as init and ci init ([#525](https://github.com/SteerSpec/strspc-CLI/issues/525)) ([04dc148](https://github.com/SteerSpec/strspc-CLI/commit/04dc1484a1506ebaba09a090eb9db970ea37faa5))

## [1.57.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.56.0...v1.57.0) (2026-12-14)


### Features

* **check:** openai provider (experimental) ([#518](https://github.com/SteerSpec/strspc-CLI/issues/518)) ([9e8dc1e](https://github.com/SteerSpec/strspc-CLI/commit/9e8dc1e517ae978e92a732e11941487e0379b875))
* **realm:** --core-version on realm validate ([#511](https://github.com/SteerSpec/strspc-CLI/issues/511)) ([96c161c](https://github.com/SteerSpec/strspc-CLI/commit/96c161c18e7c63663db1a75df4c6b5a4d8327b88))


### Bug Fixes

* **build:** tell a merge commit by MERGE_HEAD in the commit-msg hook ([#510](https://github.com/SteerSpec/strspc-CLI/issues/510)) ([a549225](https://github.com/SteerSpec/strspc-CLI/commit/a549225f4304dd227c492f6a0beb62931b39f895))
* **deps:** strspc-manager v1.72.0 ([#514](https://github.com/SteerSpec/strspc-CLI/issues/514)) ([375ced8](https://github.com/SteerSpec/strspc-CLI/commit/375ced8774e30c83d143991fb8cfae6bc7a2d17e))
* **deps:** strspc-manager v1.72.1 ([#521](https://github.com/SteerSpec/strspc-CLI/issues/521)) ([6d2531a](https://github.com/SteerSpec/strspc-CLI/commit/6d2531adc825993b9c42113098c131938d1a9e98))
* **init:** write files through the same guarded path as ci init and skill ([#506](https://github.com/SteerSpec/strspc-CLI/issues/506)) ([f9b98dd](https://github.com/SteerSpec/strspc-CLI/commit/f9b98dd78cac3683ba442cd303063b83f2d695b2))
* **root:** set SilenceUsage on the root command ([#507](https://github.com/SteerSpec/strspc-CLI/issues/507)) ([c873a30](https://github.com/SteerSpec/strspc-CLI/commit/c873a30e2c365d7b8278d9959e83e8dc0f6d09ff))


### Refactoring

* **diff:** decide Standard Realm files with rulediff.StandardRealmFile ([#515](https://github.com/SteerSpec/strspc-CLI/issues/515)) ([79e05d4](https://github.com/SteerSpec/strspc-CLI/commit/79e05d4860b55fc8133815007bf58fe66b4b7fef))

## [1.56.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.55.1...v1.56.0) (2026-12-12)


### Features

* **cmd:** --core-version overrides the core rules version for one run ([#503](https://github.com/SteerSpec/strspc-CLI/issues/503)) ([9a332ff](https://github.com/SteerSpec/strspc-CLI/commit/9a332ff34beceb00fad5624c973cf566ffe6688c))
* **doctor:** warn when the core pin is older than core's latest release ([#502](https://github.com/SteerSpec/strspc-CLI/issues/502)) ([7c44e59](https://github.com/SteerSpec/strspc-CLI/commit/7c44e59ac1983cac113f8b461db4de162d7aaa37))


### Bug Fixes

* **build:** install the commit-msg hook where git looks for it, worktrees included ([#497](https://github.com/SteerSpec/strspc-CLI/issues/497)) ([d0293f0](https://github.com/SteerSpec/strspc-CLI/commit/d0293f0b33f69dae4509425fe60d3d91bee4526d))
* **check:** only a null provider and static-only mean no evaluator (SPCFG-014); manager v1.71.0 ([#501](https://github.com/SteerSpec/strspc-CLI/issues/501)) ([747da04](https://github.com/SteerSpec/strspc-CLI/commit/747da0425f39960ea65147f7996aa4a3aeeef6a4))

## [1.55.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.55.0...v1.55.1) (2026-12-11)


### Bug Fixes

* **deps:** bump Go to 1.26.12 (GO-2026-7049, GO-2026-7051, GO-2026-7052) ([#494](https://github.com/SteerSpec/strspc-CLI/issues/494)) ([baecd99](https://github.com/SteerSpec/strspc-CLI/commit/baecd99203afd4ef7dd4366ab76b50302e639af0))
* **doctor:** link the README's Installation section, which #install missed ([#493](https://github.com/SteerSpec/strspc-CLI/issues/493)) ([059cf8f](https://github.com/SteerSpec/strspc-CLI/commit/059cf8f17fa8671bc63d602a3882fb6b1930193f))

## [1.55.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.54.0...v1.55.0) (2026-12-10)


### Features

* **check:** wire evaluator.triage (Jev) through to the manager; manager v1.70.0 ([#488](https://github.com/SteerSpec/strspc-CLI/issues/488)) ([043c94e](https://github.com/SteerSpec/strspc-CLI/commit/043c94e246520841464a0a2af29626b999115375))


### Documentation

* **readme:** mark SHA-256 as no rule citation for strspc refs ([#485](https://github.com/SteerSpec/strspc-CLI/issues/485)) ([63bfae6](https://github.com/SteerSpec/strspc-CLI/commit/63bfae6fe9cc94235de0e72ea46f4e24caa91c47))

## [1.54.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.53.0...v1.54.0) (2026-12-06)


### Features

* **check:** name every fail_on state that evaluate_on leaves out (SPCFG-013) ([#480](https://github.com/SteerSpec/strspc-CLI/issues/480)) ([95c42e5](https://github.com/SteerSpec/strspc-CLI/commit/95c42e57a3b02043a637b8530340ed3737308185))
* **rule:** terminate a Standard Realm's Published rule with no successor; manager v1.69.0 ([#477](https://github.com/SteerSpec/strspc-CLI/issues/477)) ([4dc963a](https://github.com/SteerSpec/strspc-CLI/commit/4dc963a806c0e3427463a5543a1448bed09cd399))


### Bug Fixes

* **rule:** terminate a Retired rule without reading realm.json ([#478](https://github.com/SteerSpec/strspc-CLI/issues/478)) ([2be695e](https://github.com/SteerSpec/strspc-CLI/commit/2be695e989eef88a69bc0dfd0fd8d03a61a0a251))

## [1.53.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.52.1...v1.53.0) (2026-12-05)


### Features

* **check:** a fail_on needs an evaluator, and an unjudged rule in it fails ([#472](https://github.com/SteerSpec/strspc-CLI/issues/472)) ([a975776](https://github.com/SteerSpec/strspc-CLI/commit/a975776557790fdf6800a2e0427cf4c24a233438))


### Bug Fixes

* **deps:** bump strspc-manager to v1.68.0 ([#474](https://github.com/SteerSpec/strspc-CLI/issues/474)) ([1503e44](https://github.com/SteerSpec/strspc-CLI/commit/1503e444d02ad904d3e4611efbda6d46744b7e2f))
* **diff:** check RD023 against the base's contributors ([#471](https://github.com/SteerSpec/strspc-CLI/issues/471)) ([a1369e8](https://github.com/SteerSpec/strspc-CLI/commit/a1369e8dbd55ca1551a89595332c686d8d50cd86))
* **diff:** fast in-place diffs, and no false moves from shared IDs or unrelated links ([#473](https://github.com/SteerSpec/strspc-CLI/issues/473)) ([1335cb0](https://github.com/SteerSpec/strspc-CLI/commit/1335cb074ca35962b4eb6724612ddedc2a3142e1))

## [1.52.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.52.0...v1.52.1) (2026-12-04)


### Bug Fixes

* **deps:** bump strspc-manager to v1.67.0 ([#468](https://github.com/SteerSpec/strspc-CLI/issues/468)) ([fd15952](https://github.com/SteerSpec/strspc-CLI/commit/fd159521d09b3d2350609f34f4470bb4622793b9))

## [1.52.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.51.0...v1.52.0) (2026-12-03)


### Features

* **ci:** ci init --gated leaves the API key to the strspc-required gate ([#461](https://github.com/SteerSpec/strspc-CLI/issues/461)) ([4a84bdd](https://github.com/SteerSpec/strspc-CLI/commit/4a84bddffd5951a5a94ac39769d628ee07a85e90))


### Bug Fixes

* **ci:** keep a gated check workflow keyless, and fail ci gate on a keyed one ([#463](https://github.com/SteerSpec/strspc-CLI/issues/463)) ([abcb64f](https://github.com/SteerSpec/strspc-CLI/commit/abcb64f3d580de4055488af3a448a3e6780a78a8))
* **deps:** strspc-manager v1.66.0, RL048 and range and qualified citations ([#462](https://github.com/SteerSpec/strspc-CLI/issues/462)) ([ff56968](https://github.com/SteerSpec/strspc-CLI/commit/ff569684518aa4297f0b1f3a5c5436f2b810d186))

## [1.51.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.50.0...v1.51.0) (2026-12-02)


### Features

* **ci:** ci gate prints, checks or sets the trusted strspc gate's variables ([#455](https://github.com/SteerSpec/strspc-CLI/issues/455)) ([4d9cc8e](https://github.com/SteerSpec/strspc-CLI/commit/4d9cc8ec03defce6d87d23840a379b99bdb963f9))
* **entity:** entity rehash --check reports stale hashes without writing ([#454](https://github.com/SteerSpec/strspc-CLI/issues/454)) ([d17f44b](https://github.com/SteerSpec/strspc-CLI/commit/d17f44b7bcc6912b8e5c01466956608d90392f4d))
* **sources:** sources --local lists the local paths check and refs read ([#456](https://github.com/SteerSpec/strspc-CLI/issues/456)) ([3103e1b](https://github.com/SteerSpec/strspc-CLI/commit/3103e1b9f14ee90e4da79049588688e22807de3b))


### Bug Fixes

* **deps:** strspc-manager v1.65.1, lint reports wrong hashes on contained Entities ([#458](https://github.com/SteerSpec/strspc-CLI/issues/458)) ([68e9d50](https://github.com/SteerSpec/strspc-CLI/commit/68e9d5045bed1322af4c6bf19c224393cc14bd8d))
* **sources:** validate only the dependencies check reads ([#457](https://github.com/SteerSpec/strspc-CLI/issues/457)) ([7362de6](https://github.com/SteerSpec/strspc-CLI/commit/7362de635fb09a9cd481fa5055d2f970e4441b65))

## [1.50.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.49.0...v1.50.0) (2026-12-02)


### Features

* **config:** refuse a fail_on state that evaluate_on leaves out (SPCFG-013) ([#445](https://github.com/SteerSpec/strspc-CLI/issues/445)) ([fcd6977](https://github.com/SteerSpec/strspc-CLI/commit/fcd6977a053358ce52845f6d8a64ec10e2d5e4e3))
* **realm:** realm init declares the dev.steerspec.core dependency it vendors schemas from ([#446](https://github.com/SteerSpec/strspc-CLI/issues/446)) ([3c99b0e](https://github.com/SteerSpec/strspc-CLI/commit/3c99b0e7af49c581cbd6de999be7c9d0c71c854c))
* **refs:** rule files don't count toward a coverage set (SPCFGCOV-007) ([#447](https://github.com/SteerSpec/strspc-CLI/issues/447)) ([bad187e](https://github.com/SteerSpec/strspc-CLI/commit/bad187e8f5756dca03b16f86e675c4bac835f26a))
* **rule:** refuse --overrides in a Standard Realm through strspc-manager v1.65.0 ([#448](https://github.com/SteerSpec/strspc-CLI/issues/448)) ([37801fd](https://github.com/SteerSpec/strspc-CLI/commit/37801fdecac4b821425945054f48a1798d61c2b0))


### Bug Fixes

* **init:** suggest scope global for a project's own rules ([#444](https://github.com/SteerSpec/strspc-CLI/issues/444)) ([bf84939](https://github.com/SteerSpec/strspc-CLI/commit/bf849391f1361fea827994ce6cbbd39a108c5b8e))

## [1.49.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.48.0...v1.49.0) (2026-11-29)


### Features

* **ci:** add strspc ci update ([#430](https://github.com/SteerSpec/strspc-CLI/issues/430)) ([dd333d4](https://github.com/SteerSpec/strspc-CLI/commit/dd333d4b7ad9b3780ebcbda14448334b0e47600a))
* **doctor:** find misconfigured SteerSpec CI workflows ([#428](https://github.com/SteerSpec/strspc-CLI/issues/428)) ([0f3b813](https://github.com/SteerSpec/strspc-CLI/commit/0f3b8135d0e9d5c4f1810f8610faa0c4616ef1e0))
* **rule:** promote by the Realm's kind (STDRLM-010, STDRLM-013); manager v1.64.0 ([#432](https://github.com/SteerSpec/strspc-CLI/issues/432)) ([70068fe](https://github.com/SteerSpec/strspc-CLI/commit/70068fe0cedf8433e049907e464865e346ac8408))


### Bug Fixes

* **ci:** escape control characters in ci update's diff and refusal reasons ([#433](https://github.com/SteerSpec/strspc-CLI/issues/433)) ([e768c0c](https://github.com/SteerSpec/strspc-CLI/commit/e768c0c2ddbfdca874a84d73b2e6de746ddfd21d))
* **doctor:** check the strspc pin of hand-written workflows too ([#435](https://github.com/SteerSpec/strspc-CLI/issues/435)) ([00e0bde](https://github.com/SteerSpec/strspc-CLI/commit/00e0bdeae60e818a6988495a80d4ccf8b943ae2f))


### Documentation

* **readme:** give install steps for Linux and Windows, not only Homebrew ([#431](https://github.com/SteerSpec/strspc-CLI/issues/431)) ([7a74532](https://github.com/SteerSpec/strspc-CLI/commit/7a745321dacc3e991ee3db9c2d2be1fe52b57c6d))

## [1.48.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.47.2...v1.48.0) (2026-11-29)


### Features

* **ci:** give the generated consumer check workflow the pull request notice ([#419](https://github.com/SteerSpec/strspc-CLI/issues/419)) ([1392ecf](https://github.com/SteerSpec/strspc-CLI/commit/1392ecf0dec37b250af23d379577f4562bfa669d))
* **ci:** say that the generated lint workflow is controlled by the PR it gates ([#418](https://github.com/SteerSpec/strspc-CLI/issues/418)) ([f4459fa](https://github.com/SteerSpec/strspc-CLI/commit/f4459fa4f8b163f83a5d3b7b43ef16b1aa1823cb))
* **diff:** list unchanged text that cites a changed rule (RD034, manager v1.63.0) ([#423](https://github.com/SteerSpec/strspc-CLI/issues/423)) ([31f5621](https://github.com/SteerSpec/strspc-CLI/commit/31f562158c440e7bed3b0c9b092cb9e965d7e657))


### Bug Fixes

* **lint:** run the Realm-level checks realm validate runs ([#422](https://github.com/SteerSpec/strspc-CLI/issues/422)) ([2842f2f](https://github.com/SteerSpec/strspc-CLI/commit/2842f2fea645a73bbf8c7b335a60d1a5c9c421f2))
* **rule:** supersede copies clause and profiles only in a Standard Realm (manager v1.62.0) ([#420](https://github.com/SteerSpec/strspc-CLI/issues/420)) ([435f28c](https://github.com/SteerSpec/strspc-CLI/commit/435f28cfeab814302d4ed5e7409a83df05788161))

## [1.47.2](https://github.com/SteerSpec/strspc-CLI/compare/v1.47.1...v1.47.2) (2026-11-28)


### Bug Fixes

* **refs:** validate rule files against their schemas before refs and rule show read them ([#413](https://github.com/SteerSpec/strspc-CLI/issues/413)) ([9d76679](https://github.com/SteerSpec/strspc-CLI/commit/9d766793ee6de3c509b886d95f7bb0dff88eb157))
* **rule:** validate entity files against their schema before reading their rules ([#409](https://github.com/SteerSpec/strspc-CLI/issues/409)) ([cd6bac8](https://github.com/SteerSpec/strspc-CLI/commit/cd6bac8b4a9386076c724d24077ed849c67f2e10))

## [1.47.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.47.0...v1.47.1) (2026-11-28)


### Bug Fixes

* **check:** never evaluate or verify the beads export (.beads/issues.jsonl) ([#405](https://github.com/SteerSpec/strspc-CLI/issues/405)) ([151a394](https://github.com/SteerSpec/strspc-CLI/commit/151a3942016b687147a54bad5df89136a4cc38f9))

## [1.47.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.46.0...v1.47.0) (2026-11-28)


### Features

* **release:** publish the diagnostic codes as a release asset ([#395](https://github.com/SteerSpec/strspc-CLI/issues/395)) ([6bc2e6e](https://github.com/SteerSpec/strspc-CLI/commit/6bc2e6e62b3c4f2d784ce57532e718aa82608163))


### Bug Fixes

* **config:** one config.v1 schema decides; a fresh latest isn't overruled ([#401](https://github.com/SteerSpec/strspc-CLI/issues/401)) ([8a28e53](https://github.com/SteerSpec/strspc-CLI/commit/8a28e5386a84f2c92ae25704b1fc1adf287f95db))
* **config:** validate config.yaml against config.v1 before use; CHK002 is an error ([#396](https://github.com/SteerSpec/strspc-CLI/issues/396)) ([72c228a](https://github.com/SteerSpec/strspc-CLI/commit/72c228a51ab73a2c6af04438f56a52d43db62679))

## [1.46.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.45.0...v1.46.0) (2026-11-27)


### Features

* **cli:** lead from rule add to rule promote and strspc diff; fix help layout ([#388](https://github.com/SteerSpec/strspc-CLI/issues/388)) ([6602b2c](https://github.com/SteerSpec/strspc-CLI/commit/6602b2c26bba80b794cc56291970c2a1033faf8f))
* **refs:** check that every rule of a coverage set is cited (refs.coverage) ([#387](https://github.com/SteerSpec/strspc-CLI/issues/387)) ([0ba0577](https://github.com/SteerSpec/strspc-CLI/commit/0ba0577f73b7c50bfab14d4525182d3916e354c3))
* **refs:** check the citations in coverage set files ([#390](https://github.com/SteerSpec/strspc-CLI/issues/390)) ([f9feeaf](https://github.com/SteerSpec/strspc-CLI/commit/f9feeafa9a602ddcbdf10d5c24970521bf182502))


### Bug Fixes

* **diff:** skip an unchanged file in single-file mode, like directory mode ([#385](https://github.com/SteerSpec/strspc-CLI/issues/385)) ([7db7d64](https://github.com/SteerSpec/strspc-CLI/commit/7db7d642b05b9db64047793e3c5bd20ca6d2104b))
* **realm:** next steps carry --dir, and realm validate accepts --dir ([#386](https://github.com/SteerSpec/strspc-CLI/issues/386)) ([3a5f50d](https://github.com/SteerSpec/strspc-CLI/commit/3a5f50d06120786d4401d80b039f0edcc8dad6ef))
* **realm:** realm add-subrealm falls back to cached schemas offline ([#392](https://github.com/SteerSpec/strspc-CLI/issues/392)) ([9543ffc](https://github.com/SteerSpec/strspc-CLI/commit/9543ffc45aecffc59082c28c996a434671bef2e7))
* **realm:** realm init reads and fills the schema cache, and works offline ([#389](https://github.com/SteerSpec/strspc-CLI/issues/389)) ([e4c56c8](https://github.com/SteerSpec/strspc-CLI/commit/e4c56c81d146d8005e1c1de82742b708b917b2fe))


### Refactoring

* **cmd:** one --dir helper for next steps ([#391](https://github.com/SteerSpec/strspc-CLI/issues/391)) ([c66fa33](https://github.com/SteerSpec/strspc-CLI/commit/c66fa33bec512b2fa050f296e2d95858918215bc))

## [1.45.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.44.0...v1.45.0) (2026-11-27)


### Features

* **check:** per-provider endpoint policy, one provider table and check --effort ([#358](https://github.com/SteerSpec/strspc-CLI/issues/358)) ([3ef5c11](https://github.com/SteerSpec/strspc-CLI/commit/3ef5c11e0123d7c09900b23ff0dafdff6c985e27))
* **ci:** cache the strspc archive in setup-strspc ([#363](https://github.com/SteerSpec/strspc-CLI/issues/363)) ([3f3c971](https://github.com/SteerSpec/strspc-CLI/commit/3f3c971287953b06b125a204b715f77724793ccf))
* **deps:** bump strspc-manager to v1.56.0 for the override model of core 1.26.0 ([#364](https://github.com/SteerSpec/strspc-CLI/issues/364)) ([51427e7](https://github.com/SteerSpec/strspc-CLI/commit/51427e79758006b0e5e3c6368641010f1b3df253))
* **deps:** bump strspc-manager to v1.57.0 for inherited visibility ([#378](https://github.com/SteerSpec/strspc-CLI/issues/378)) ([612ae90](https://github.com/SteerSpec/strspc-CLI/commit/612ae9073293d02cd5a416782d5168e64fee0876))
* **deps:** bump strspc-manager to v1.58.0 ([#381](https://github.com/SteerSpec/strspc-CLI/issues/381)) ([991cec3](https://github.com/SteerSpec/strspc-CLI/commit/991cec37ece480557ca7e141dfff074cea2db779))
* **realm:** bump the config.yaml core pin in realm dep upgrade ([#360](https://github.com/SteerSpec/strspc-CLI/issues/360)) ([d9e60d6](https://github.com/SteerSpec/strspc-CLI/commit/d9e60d654e7136683015156e58e1ceb1ab3487f3))
* **realm:** rewrite-added-by also rewrites the authors of Realm Notes ([#370](https://github.com/SteerSpec/strspc-CLI/issues/370)) ([9db13a2](https://github.com/SteerSpec/strspc-CLI/commit/9db13a2ae7f3f8812723f8f5fa6bdadbeac6312a))
* **realm:** rewrite-added-by lists the override_ack notes it keeps (manager v1.59.0) ([#382](https://github.com/SteerSpec/strspc-CLI/issues/382)) ([08502cf](https://github.com/SteerSpec/strspc-CLI/commit/08502cfb34b3837a41c1a62890b8b8a765cb1db9))
* **rule:** rule show accepts rule IDs in their realm's rendered form ([#366](https://github.com/SteerSpec/strspc-CLI/issues/366)) ([dd35257](https://github.com/SteerSpec/strspc-CLI/commit/dd3525744f529924e03e401099d4e69ff792d983))


### Bug Fixes

* **check:** evaluate an inherited rule once when its owner is a configured source ([#379](https://github.com/SteerSpec/strspc-CLI/issues/379)) ([f4f2403](https://github.com/SteerSpec/strspc-CLI/commit/f4f2403b2fe9b412e02a23a1e092211c80f9741b))

## [1.44.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.43.0...v1.44.0) (2026-11-26)


### Features

* **ci:** attest release archives and verify provenance in setup-strspc ([#352](https://github.com/SteerSpec/strspc-CLI/issues/352)) ([e439592](https://github.com/SteerSpec/strspc-CLI/commit/e4395924531c57ff20bb1962858b76c26fc5508e))
* **realm:** add --json output to realm dep upgrade ([#354](https://github.com/SteerSpec/strspc-CLI/issues/354)) ([a62b5a3](https://github.com/SteerSpec/strspc-CLI/commit/a62b5a382e03280848536f93ca94154f855a11a6))


### Bug Fixes

* **verify:** confirm evidence excerpts the model returned HTML-escaped ([#351](https://github.com/SteerSpec/strspc-CLI/issues/351)) ([1111dda](https://github.com/SteerSpec/strspc-CLI/commit/1111dda57c25ab759fa54d41d063d78f4a88ee21))
* **verify:** keep verdicts when the API refuses a rule's schema as too large ([#355](https://github.com/SteerSpec/strspc-CLI/issues/355)) ([f96c934](https://github.com/SteerSpec/strspc-CLI/commit/f96c934a6f95c514165a727e3c4f8114064172e5))

## [1.43.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.42.0...v1.43.0) (2026-11-26)


### Features

* **ci:** generate the deps-bump workflow in ci init ([#346](https://github.com/SteerSpec/strspc-CLI/issues/346)) ([7c79b9d](https://github.com/SteerSpec/strspc-CLI/commit/7c79b9d2fde0a0620c90e1b1b4eaa88dca83a959))
* **rule:** set the revision against a base with note update and rule update --base ([#345](https://github.com/SteerSpec/strspc-CLI/issues/345)) ([07d601e](https://github.com/SteerSpec/strspc-CLI/commit/07d601e8a5171e605d22b55177f89f30a3511f79))

## [1.42.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.41.1...v1.42.0) (2026-11-26)


### Features

* **check:** skip Standard Realm rules in check and rule verify ([#340](https://github.com/SteerSpec/strspc-CLI/issues/340)) ([56f3d29](https://github.com/SteerSpec/strspc-CLI/commit/56f3d29743d826217e59ee3a495c1519cdbed6fe))
* **schema:** add strspc schema and keep every schema in one cache ([#337](https://github.com/SteerSpec/strspc-CLI/issues/337)) ([57d87da](https://github.com/SteerSpec/strspc-CLI/commit/57d87da96d0855c28fff5adb6d50a3e9216a7eb5))


### Bug Fixes

* **config:** refuse network and device paths as local rule sources ([#339](https://github.com/SteerSpec/strspc-CLI/issues/339)) ([16742fb](https://github.com/SteerSpec/strspc-CLI/commit/16742fb1a0d31dabc1f02737a94edbf9f0f5d8a1))
* **diff:** compare every file the resolver reads and refuse links and submodules ([#342](https://github.com/SteerSpec/strspc-CLI/issues/342)) ([38f710d](https://github.com/SteerSpec/strspc-CLI/commit/38f710d84ef47a527bb4cb65cf2aed5bbeff2a65))
* **http:** require HTTPS for endpoints and the CLI's own requests, except to loopback ([#336](https://github.com/SteerSpec/strspc-CLI/issues/336)) ([01f921e](https://github.com/SteerSpec/strspc-CLI/commit/01f921e01074a1874a0158e22d6919ac6aa05b4d))
* **realm:** resolve the realm in realm validate as check does ([#341](https://github.com/SteerSpec/strspc-CLI/issues/341)) ([0d91fea](https://github.com/SteerSpec/strspc-CLI/commit/0d91fea9fe6760b2e91a7fe58c99674c00418f2f))
* **validate:** check rule files and realm manifests against their schemas before use ([#338](https://github.com/SteerSpec/strspc-CLI/issues/338)) ([507d459](https://github.com/SteerSpec/strspc-CLI/commit/507d45932e0aadb9c41463a0cf0497c5ef68ec98))

## [1.41.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.41.0...v1.41.1) (2026-11-14)


### Bug Fixes

* **deps:** build with Go 1.26.11 and update stale dependencies ([#329](https://github.com/SteerSpec/strspc-CLI/issues/329)) ([e404d56](https://github.com/SteerSpec/strspc-CLI/commit/e404d567f6497f2c61feb20e47856443f71d2372))
* **deps:** update strspc-manager to v1.52.1 ([#333](https://github.com/SteerSpec/strspc-CLI/issues/333)) ([ce10040](https://github.com/SteerSpec/strspc-CLI/commit/ce10040bd4342ed524f36874a0164dc13cb9ba93))

## [1.41.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.40.0...v1.41.0) (2026-11-11)


### Features

* **rule:** add rule terminate for superseded Published rules (RULST-012) ([#324](https://github.com/SteerSpec/strspc-CLI/issues/324)) ([4bdf637](https://github.com/SteerSpec/strspc-CLI/commit/4bdf637fad091d84ef640ddc93a070ad8490f925))


### Bug Fixes

* **lint:** lint a Standard Realm's rules as a Standard Realm's ([#319](https://github.com/SteerSpec/strspc-CLI/issues/319)) ([f4fc516](https://github.com/SteerSpec/strspc-CLI/commit/f4fc5163cf17ce895d4bd485c7a46f7bc0e5d507))
* **rule:** wrap rule retire and terminate errors with %w (CONV-004) ([#326](https://github.com/SteerSpec/strspc-CLI/issues/326)) ([6b29626](https://github.com/SteerSpec/strspc-CLI/commit/6b29626be4539547460985928af8e1f9dacf636c))

## [1.40.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.39.0...v1.40.0) (2026-11-09)


### Features

* **check:** default the AI evaluator to claude-haiku-5-5 ([#315](https://github.com/SteerSpec/strspc-CLI/issues/315)) ([a53fd98](https://github.com/SteerSpec/strspc-CLI/commit/a53fd98bb334cf8eaacd21d6871ac78b275945e7))
* **rule:** author Standard Realms with rule add --clause and realm init --kind ([#311](https://github.com/SteerSpec/strspc-CLI/issues/311)) ([#313](https://github.com/SteerSpec/strspc-CLI/issues/313)) ([16bdaa8](https://github.com/SteerSpec/strspc-CLI/commit/16bdaa87a4ebe3061bd88ad865050f0008ad42c4))
* **standards:** gate CI on standards coverage ([#239](https://github.com/SteerSpec/strspc-CLI/issues/239)) ([#310](https://github.com/SteerSpec/strspc-CLI/issues/310)) ([1692100](https://github.com/SteerSpec/strspc-CLI/commit/16921002f4205184a2edaff5426fa16253db2538))
* **standards:** gate coverage against a baseline report ([#239](https://github.com/SteerSpec/strspc-CLI/issues/239)) ([#312](https://github.com/SteerSpec/strspc-CLI/issues/312)) ([8157e4b](https://github.com/SteerSpec/strspc-CLI/commit/8157e4b2e9c5eb494c4dca10f298826200eaad56))


### Bug Fixes

* **render:** name the file in an entity parse error ([#314](https://github.com/SteerSpec/strspc-CLI/issues/314)) ([eaa5e41](https://github.com/SteerSpec/strspc-CLI/commit/eaa5e41efaf2069ccb1b094391db393940481352))

## [1.39.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.38.0...v1.39.0) (2026-11-08)


### Features

* **cli:** add skill command to print or install the agent skill ([#287](https://github.com/SteerSpec/strspc-CLI/issues/287)) ([6c0ac0a](https://github.com/SteerSpec/strspc-CLI/commit/6c0ac0a96fa6e65ff8a14dd2eb0fd1e8f31f9214))
* **cli:** guide new users in root help and uninitialized status ([#283](https://github.com/SteerSpec/strspc-CLI/issues/283)) ([72a7ba2](https://github.com/SteerSpec/strspc-CLI/commit/72a7ba2e71fce0f33300c40a005cb2e7c15debb5))
* **realm:** author Realm Notes and exclusions ([#295](https://github.com/SteerSpec/strspc-CLI/issues/295)) ([ba53468](https://github.com/SteerSpec/strspc-CLI/commit/ba5346835652269d4fc1d5df06fff840944862c4))
* **realm:** recompute the manifest hash on every write, and add realm rehash ([#292](https://github.com/SteerSpec/strspc-CLI/issues/292)) ([d516644](https://github.com/SteerSpec/strspc-CLI/commit/d516644f3360c391c6e06bccd26381eb78f7f424))
* **rule:** add experimental rule verify command ([#291](https://github.com/SteerSpec/strspc-CLI/issues/291)) ([#293](https://github.com/SteerSpec/strspc-CLI/issues/293)) ([f96a98d](https://github.com/SteerSpec/strspc-CLI/commit/f96a98d2b04d810b61fbabe7a76598699fbedd9a))
* **rule:** rule promote records the verify evidence it rested on ([#305](https://github.com/SteerSpec/strspc-CLI/issues/305)) ([941db00](https://github.com/SteerSpec/strspc-CLI/commit/941db006f5d383962255b6f24f7b547b56462941))
* **rule:** rule promote verifies the code before Published → Implemented ([#300](https://github.com/SteerSpec/strspc-CLI/issues/300)) ([7f0d9da](https://github.com/SteerSpec/strspc-CLI/commit/7f0d9da594b669b29deed9dd365690c9c27f6833))
* **rule:** verify audits the code as it stands ([#299](https://github.com/SteerSpec/strspc-CLI/issues/299)) ([f74f99f](https://github.com/SteerSpec/strspc-CLI/commit/f74f99f1a69e449fe5d41ccd4eed34319a9c4963))
* **standards:** coverage against linked Standard Realms, with excluded, unmapped and figures ([#301](https://github.com/SteerSpec/strspc-CLI/issues/301)) ([00842be](https://github.com/SteerSpec/strspc-CLI/commit/00842be90d56665e24c6917c3b8a2218c37e4670))
* **standards:** link a Standard Reference to a Standard Realm ([#294](https://github.com/SteerSpec/strspc-CLI/issues/294)) ([8494c6e](https://github.com/SteerSpec/strspc-CLI/commit/8494c6eeea62581b1d1a398d6da27a0b1224375c))


### Bug Fixes

* **note:** refuse structured and standard notes under a core pin that predates them ([#302](https://github.com/SteerSpec/strspc-CLI/issues/302)) ([8ddfb95](https://github.com/SteerSpec/strspc-CLI/commit/8ddfb95462c2d5de14340fbbcc70a237bb905250))
* **realm:** give realm note list a Long description, and test every command has both ([#306](https://github.com/SteerSpec/strspc-CLI/issues/306)) ([b270814](https://github.com/SteerSpec/strspc-CLI/commit/b270814ad2904138fb2b591364bb2aed6f34bf40))
* **realm:** keep Realm Notes and the manifest hash on every realm.json write ([#288](https://github.com/SteerSpec/strspc-CLI/issues/288)) ([bf60f69](https://github.com/SteerSpec/strspc-CLI/commit/bf60f6922bcffea7d93fbdf8a42842476c3cb31b))
* **realm:** refuse a Standard Reference realm the tree doesn't depend on (STDREF-017) ([#307](https://github.com/SteerSpec/strspc-CLI/issues/307)) ([8b00b97](https://github.com/SteerSpec/strspc-CLI/commit/8b00b970f4e1e97bd05b15ac38ebcb3a7519cbc9))
* **rule:** explain a refused promotion with verify's diagnostics ([#303](https://github.com/SteerSpec/strspc-CLI/issues/303)) ([bafebda](https://github.com/SteerSpec/strspc-CLI/commit/bafebda644a08603d3b719c2987e2ed73dc7fc98))

## [1.38.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.37.0...v1.38.0) (2026-11-07)


### Features

* **cli:** show licence and steerspec.dev in --version, version and root help ([#280](https://github.com/SteerSpec/strspc-CLI/issues/280)) ([fee294f](https://github.com/SteerSpec/strspc-CLI/commit/fee294f78b50a66a3373e6e50a6037b1d71aaa82))


### Bug Fixes

* **check:** exit 4 when the report can't be written (CMD-007) ([#269](https://github.com/SteerSpec/strspc-CLI/issues/269)) ([bc4df31](https://github.com/SteerSpec/strspc-CLI/commit/bc4df3117932e48a34954d17ec2e33d639efef3a))
* **output:** exit 4 when JSON output can't be written ([#271](https://github.com/SteerSpec/strspc-CLI/issues/271)) ([eaa25c9](https://github.com/SteerSpec/strspc-CLI/commit/eaa25c9555e967f5cbc395e782cadbfd98067429))
* **output:** exit 4 when status, explain or render can't write --json ([#274](https://github.com/SteerSpec/strspc-CLI/issues/274)) ([a0f134e](https://github.com/SteerSpec/strspc-CLI/commit/a0f134e7bc1e2905683b3f97bc840335e98f60ce))

## [1.37.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.36.0...v1.37.0) (2026-11-07)


### Features

* **contributors:** require contributor identifiers in added_by (strspc-manager v1.42.0) ([#252](https://github.com/SteerSpec/strspc-CLI/issues/252)) ([c40e4f3](https://github.com/SteerSpec/strspc-CLI/commit/c40e4f367e7bda3b8bfb30aa19bbfbe04234ec86))
* **history:** add strspc history and rule history ([#197](https://github.com/SteerSpec/strspc-CLI/issues/197)) ([#257](https://github.com/SteerSpec/strspc-CLI/issues/257)) ([5a8b6d3](https://github.com/SteerSpec/strspc-CLI/commit/5a8b6d3db9db681fa81c79c6bef5e34cd517d8a9))
* **realm:** vendor schemas from the pinned core release ([#260](https://github.com/SteerSpec/strspc-CLI/issues/260)) ([c752610](https://github.com/SteerSpec/strspc-CLI/commit/c7526105715ce0b01b5b729c3c110ea597bb643d))
* **refs:** pass the Realm Manifest's declared standards to rulerefs ([#256](https://github.com/SteerSpec/strspc-CLI/issues/256)) ([#263](https://github.com/SteerSpec/strspc-CLI/issues/263)) ([c6593bc](https://github.com/SteerSpec/strspc-CLI/commit/c6593bcbce17a0b501cd23ef8d174a1fa3f13c07))
* **rule:** add strspc rule show to look up rules by ID or entity ([#196](https://github.com/SteerSpec/strspc-CLI/issues/196)) ([#254](https://github.com/SteerSpec/strspc-CLI/issues/254)) ([fe07f70](https://github.com/SteerSpec/strspc-CLI/commit/fe07f700fb289075b253abe8d91f92964c5dc070))


### Bug Fixes

* **entity:** never write through a symlinked entity file ([#251](https://github.com/SteerSpec/strspc-CLI/issues/251)) ([1f5fac9](https://github.com/SteerSpec/strspc-CLI/commit/1f5fac9bed16f2c2b67bf2b7853c5d3427ea08ff))
* **realm:** reject a core dependency whose source tag disagrees with its version ([#262](https://github.com/SteerSpec/strspc-CLI/issues/262)) ([227425b](https://github.com/SteerSpec/strspc-CLI/commit/227425be7b76cbbc1843975af50cc7a87e3db8be))


### Documentation

* **readme:** align with brand rules, fix drift and move the manual to docs/ ([#255](https://github.com/SteerSpec/strspc-CLI/issues/255)) ([4badf82](https://github.com/SteerSpec/strspc-CLI/commit/4badf82753c23f469aff6df46be4cf13e0ad5aee))

## [1.36.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.35.0...v1.36.0) (2026-11-05)


### Features

* **realm:** add realm contributor commands and an --added-by default ([#245](https://github.com/SteerSpec/strspc-CLI/issues/245)) ([3f6c004](https://github.com/SteerSpec/strspc-CLI/commit/3f6c00450189cc12e514c6aaf66d9770366ed7b6))


### Bug Fixes

* **entity:** never follow a symlinked entity file in entity rehash ([#248](https://github.com/SteerSpec/strspc-CLI/issues/248)) ([2e6c46b](https://github.com/SteerSpec/strspc-CLI/commit/2e6c46b0a693719a724fe4f89dff3cfe3d73fad9))

## [1.35.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.34.1...v1.35.0) (2026-11-04)


### Features

* **realm:** check added_by against contributors and add rewrite-added-by (manager v1.41.0) ([#238](https://github.com/SteerSpec/strspc-CLI/issues/238)) ([f1a395e](https://github.com/SteerSpec/strspc-CLI/commit/f1a395eb93a546ec8c3e1b402814c9a8c056cef0))


### Documentation

* **standards:** describe the planned coverage gate and standard realms ([#240](https://github.com/SteerSpec/strspc-CLI/issues/240)) ([7288a12](https://github.com/SteerSpec/strspc-CLI/commit/7288a121ae5b056d6a69d1a2e0632473b747d80b))
* **standards:** gate only pull requests into develop in the CI example ([#241](https://github.com/SteerSpec/strspc-CLI/issues/241)) ([08a55e2](https://github.com/SteerSpec/strspc-CLI/commit/08a55e2f544c90173d677504b1c6b451c51eb452))

## [1.34.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.34.0...v1.34.1) (2026-11-03)


### Bug Fixes

* **doctor:** token remedy for HTTP 401 and name GH_TOKEN ([#230](https://github.com/SteerSpec/strspc-CLI/issues/230)) ([3fc2c52](https://github.com/SteerSpec/strspc-CLI/commit/3fc2c5239202084940553cdfe83be589a039d1a0))
* **realm:** accept and keep realm.contributors (manager v1.40.0) ([#234](https://github.com/SteerSpec/strspc-CLI/issues/234)) ([1955bca](https://github.com/SteerSpec/strspc-CLI/commit/1955bca25a238cadba308997f1e2f1315b41c791))

## [1.34.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.33.0...v1.34.0) (2026-11-03)


### Features

* **doctor:** add --online release and source reachability checks ([#224](https://github.com/SteerSpec/strspc-CLI/issues/224)) ([a29257f](https://github.com/SteerSpec/strspc-CLI/commit/a29257fe4ae03b13a30fbf0ecb28ae74a190a31c))


### Bug Fixes

* **deps:** bump strspc-manager to v1.39.0 ([#227](https://github.com/SteerSpec/strspc-CLI/issues/227)) ([5b7def3](https://github.com/SteerSpec/strspc-CLI/commit/5b7def3abdafe05a501b44dd725cc3f9942f9fdf))
* **doctor:** exit 4 on output errors, and implement CMD-006 and CMD-007 ([#226](https://github.com/SteerSpec/strspc-CLI/issues/226)) ([5e67d5f](https://github.com/SteerSpec/strspc-CLI/commit/5e67d5fc77f7958425e719f36bde7691677a375e))

## [1.33.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.32.0...v1.33.0) (2026-11-02)


### Features

* **doctor:** add strspc doctor diagnostic command ([#219](https://github.com/SteerSpec/strspc-CLI/issues/219)) ([4692931](https://github.com/SteerSpec/strspc-CLI/commit/4692931e89d977e16b5dbd0f3e6191c222c443d3))
* **standards:** add entity and realm standards commands ([#204](https://github.com/SteerSpec/strspc-CLI/issues/204)) ([#206](https://github.com/SteerSpec/strspc-CLI/issues/206)) ([e246cc4](https://github.com/SteerSpec/strspc-CLI/commit/e246cc424972bf1a2f0fa02cd3fa1bff6d275476))
* **standards:** add entity and realm standards update ([#209](https://github.com/SteerSpec/strspc-CLI/issues/209)) ([ca5037e](https://github.com/SteerSpec/strspc-CLI/commit/ca5037ea5bbe48eb5b61cbad00af2a3a7b33b891))
* **standards:** refuse standards add on a realm pinned to core before 1.15.0 ([#208](https://github.com/SteerSpec/strspc-CLI/issues/208)) ([dc2efd3](https://github.com/SteerSpec/strspc-CLI/commit/dc2efd325380c248a5916fe2c16d47e0d3775a21))


### Bug Fixes

* **entity:** validate the EUID in every command that resolves an entity file ([#207](https://github.com/SteerSpec/strspc-CLI/issues/207)) ([4570dce](https://github.com/SteerSpec/strspc-CLI/commit/4570dceae683930c0515894f336020a7a1c1c81b))
* **lint:** check a pinned sub-realm's entities only against its own pin ([#213](https://github.com/SteerSpec/strspc-CLI/issues/213)) ([5737a6e](https://github.com/SteerSpec/strspc-CLI/commit/5737a6e0c0c4b827995468d77085b474338bc7fe))
* **realm:** accept only realm IDs the realm schema allows ([#215](https://github.com/SteerSpec/strspc-CLI/issues/215)) ([3cc5fcf](https://github.com/SteerSpec/strspc-CLI/commit/3cc5fcf7e8a68b55c8272d70b1c246c79b90f58c))


### Documentation

* **readme:** list the standard note type ([#214](https://github.com/SteerSpec/strspc-CLI/issues/214)) ([777eacf](https://github.com/SteerSpec/strspc-CLI/commit/777eacf72a1f3310ba07a66b2e9db8221aa3f519))

## [1.32.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.31.0...v1.32.0) (2026-11-01)


### Features

* **realm:** sync _schema files when upgrading dev.steerspec.core ([#200](https://github.com/SteerSpec/strspc-CLI/issues/200)) ([e250ed3](https://github.com/SteerSpec/strspc-CLI/commit/e250ed39a040de7dde9f47da27a4349745738959))
* **standards:** add strspc standards coverage ([#201](https://github.com/SteerSpec/strspc-CLI/issues/201)) ([d096cdf](https://github.com/SteerSpec/strspc-CLI/commit/d096cdf1356cc44742d7b75071acff1e7e1c88f5))

## [1.31.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.30.0...v1.31.0) (2026-11-01)


### Features

* **realm:** keep realm.language when rewriting realm.json ([#193](https://github.com/SteerSpec/strspc-CLI/issues/193)) ([8366da3](https://github.com/SteerSpec/strspc-CLI/commit/8366da3c3d1cfe46e54f451a3a03115c1c7e0413))
* **status:** show how a project's rules stand ([#192](https://github.com/SteerSpec/strspc-CLI/issues/192)) ([8b03ad2](https://github.com/SteerSpec/strspc-CLI/commit/8b03ad2c3e304d73529d3c3cc4dd887b9aa4406b))


### Bug Fixes

* **output:** make printed diagnostics safe to show ([#189](https://github.com/SteerSpec/strspc-CLI/issues/189)) ([ef51cc0](https://github.com/SteerSpec/strspc-CLI/commit/ef51cc04bcb6a94728c56d57f189034250aefff3))


### Documentation

* **readme:** drop core versions the pin tool does not move ([#188](https://github.com/SteerSpec/strspc-CLI/issues/188)) ([0086442](https://github.com/SteerSpec/strspc-CLI/commit/00864428e0506dcb137de1b7b031c197253e99d4))
* **readme:** list the refs input of strspc-lint.yml ([#191](https://github.com/SteerSpec/strspc-CLI/issues/191)) ([d0b02f4](https://github.com/SteerSpec/strspc-CLI/commit/d0b02f4eb2ebbdce5a0e8967fe75626ca2ca6e76))

## [1.30.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.29.0...v1.30.0) (2026-10-31)


### Features

* **check:** pick up entity visibility from strspc-manager 1.33.0 ([#184](https://github.com/SteerSpec/strspc-CLI/issues/184)) ([88b117c](https://github.com/SteerSpec/strspc-CLI/commit/88b117c2190161febf2e219e1fe1a6f3518f225b))
* **explain:** add strspc explain and an --explain flag ([#183](https://github.com/SteerSpec/strspc-CLI/issues/183)) ([15ab276](https://github.com/SteerSpec/strspc-CLI/commit/15ab276789faf4d10da379bc470f8163bc3f0aca))
* **refs:** validate rule citations in text files ([#182](https://github.com/SteerSpec/strspc-CLI/issues/182)) ([ca7bee6](https://github.com/SteerSpec/strspc-CLI/commit/ca7bee6b49199f4dab0b50ae66b5ec8abfbb00ac))


### Documentation

* rework the README against the manager spec ([#180](https://github.com/SteerSpec/strspc-CLI/issues/180)) ([ce0a359](https://github.com/SteerSpec/strspc-CLI/commit/ce0a359993ac89fda7a6eff6c1212723e7fac5f2))

## [1.29.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.28.0...v1.29.0) (2026-10-31)


### Features

* **check:** send the rules an extends note names to the evaluator ([#177](https://github.com/SteerSpec/strspc-CLI/issues/177)) ([6baafb8](https://github.com/SteerSpec/strspc-CLI/commit/6baafb8935e511be49a31ca318ec0af7c0c0a455))

## [1.28.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.27.0...v1.28.0) (2026-10-31)


### Features

* **check:** report broken references in relation notes ([#174](https://github.com/SteerSpec/strspc-CLI/issues/174)) ([e5a9202](https://github.com/SteerSpec/strspc-CLI/commit/e5a9202076a21d36821537f120679649c8405a00))
* **realm:** send the GitHub token only to allowed owners ([#172](https://github.com/SteerSpec/strspc-CLI/issues/172)) ([bcd3f3f](https://github.com/SteerSpec/strspc-CLI/commit/bcd3f3f776ee88acabe17455be523c655521c0cd))


### Bug Fixes

* **check:** run realm-resolve for every realm ([#173](https://github.com/SteerSpec/strspc-CLI/issues/173)) ([a716b0c](https://github.com/SteerSpec/strspc-CLI/commit/a716b0c6fa1ca180fa2b71cd30273bc2cccb579e))
* **realm:** drop the false RM005 note from validate --recursive ([#171](https://github.com/SteerSpec/strspc-CLI/issues/171)) ([4af3eaa](https://github.com/SteerSpec/strspc-CLI/commit/4af3eaa1b0810bb53151b14d789dda252d0feccd))

## [1.27.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.26.0...v1.27.0) (2026-10-30)


### Features

* **realm:** validate against the schemas of the pinned core version ([#163](https://github.com/SteerSpec/strspc-CLI/issues/163)) ([1f434ce](https://github.com/SteerSpec/strspc-CLI/commit/1f434cec411b09eba55c6ba7831fd93f81b839d6))


### Bug Fixes

* **realm:** neutralise realm.json values in dep upgrade output ([a4fc45b](https://github.com/SteerSpec/strspc-CLI/commit/a4fc45bf62a2895539d31a66e8fac35dd371453d))
* **realm:** neutralise realm.json values in dep upgrade output ([944855f](https://github.com/SteerSpec/strspc-CLI/commit/944855f0ccd03da6d86070bf1c9699ca8037b696))


### Documentation

* squash pull requests into develop ([#164](https://github.com/SteerSpec/strspc-CLI/issues/164)) ([50cf1ff](https://github.com/SteerSpec/strspc-CLI/commit/50cf1ffdc9a3509e84718bb31781aa674870ed41))

## [1.26.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.25.0...v1.26.0) (2026-10-30)


### Features

* **release:** ship Windows builds ([b1eeac7](https://github.com/SteerSpec/strspc-CLI/commit/b1eeac7b41f37d2c20fccbff5c48023dc47c7885))
* **release:** ship Windows builds ([42dee0a](https://github.com/SteerSpec/strspc-CLI/commit/42dee0af9ae834a9337081858905717d39f9d018))


### Bug Fixes

* **ci:** extract the Windows archive with PowerShell ([37fe87c](https://github.com/SteerSpec/strspc-CLI/commit/37fe87ca665de521707709c60192674d1a0c3bbf))
* **realm:** treat rooted Windows paths as non-relative ([99dee35](https://github.com/SteerSpec/strspc-CLI/commit/99dee356605f8241e979482673fdad0d04ad73a5))

## [1.25.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.24.0...v1.25.0) (2026-10-30)


### Features

* **ci:** add --cli-version to ci init ([4a8e5d4](https://github.com/SteerSpec/strspc-CLI/commit/4a8e5d437a5f163f491e031153f6f6f206e8c313))
* **ci:** add --cli-version to ci init ([64a3075](https://github.com/SteerSpec/strspc-CLI/commit/64a30754bcd25024e20245a34964d6f9ce970c1a))
* **realm:** add 'realm dep upgrade' to bump github:// dependencies ([8be69b1](https://github.com/SteerSpec/strspc-CLI/commit/8be69b12b8fa6b5477d6c048e022e065924e4687))
* **realm:** add 'realm dep upgrade' to bump github:// dependencies ([762fa76](https://github.com/SteerSpec/strspc-CLI/commit/762fa760e0d85c7d62aedee94e21c0a4d36033c4))
* **realm:** compare a realm with its pinned dependencies ([3a5bb32](https://github.com/SteerSpec/strspc-CLI/commit/3a5bb32911a4850b85d9582982c4910f34adda14))
* **realm:** compare a realm with its pinned dependencies ([3265ff3](https://github.com/SteerSpec/strspc-CLI/commit/3265ff3e561eee3f1360f4f832fbc605875ffe43))


### Bug Fixes

* **check:** refuse invalid UTF-8 with control characters ([fed9d1a](https://github.com/SteerSpec/strspc-CLI/commit/fed9d1a48675b869fe0d40af63a4d2c6009f9b6f))
* **check:** treat C1 characters as control characters ([2c488e3](https://github.com/SteerSpec/strspc-CLI/commit/2c488e35fcd995853cfffd9e144edc7021e03bd4))
* **realm:** keep control characters out of dep output ([1a06e75](https://github.com/SteerSpec/strspc-CLI/commit/1a06e75b21f2f45401a98192ff46937cf2b85e28))
* **realm:** keep control characters out of dependency output ([abe80c2](https://github.com/SteerSpec/strspc-CLI/commit/abe80c2eb962018d043efe3085cf070fa8b317e7))
* **realm:** keep sub_realms when rewriting realm.json; skip SHA-pinned sources ([4a6511f](https://github.com/SteerSpec/strspc-CLI/commit/4a6511f76286d6d351575ef36193d8969b18e56c))
* **realm:** quote an invalid realm ID in dep list ([4a109d1](https://github.com/SteerSpec/strspc-CLI/commit/4a109d13e372a7e4d23f51c69e6c501311ad565a))
* **realm:** refuse control characters in a dependency source ([d9c76cc](https://github.com/SteerSpec/strspc-CLI/commit/d9c76cc2f64274d7c655ab0531acec9a87562fda))
* **realm:** upgrade only sources pinned to a release tag ([c36b967](https://github.com/SteerSpec/strspc-CLI/commit/c36b967df3ad703a5b6d0b1d90c22a1c40672e2b))

## [1.24.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.23.0...v1.24.0) (2026-10-30)


### Features

* **check:** evaluate the effective rule set of inheriting entities ([e01f359](https://github.com/SteerSpec/strspc-CLI/commit/e01f359d6b974226f1ecf7803b8db757ae2ad65b)), closes [#122](https://github.com/SteerSpec/strspc-CLI/issues/122)
* **render:** list inherited rules in Markdown and --json ([5839f57](https://github.com/SteerSpec/strspc-CLI/commit/5839f57ac1a256614af263224cca97eb07df367c)), closes [#122](https://github.com/SteerSpec/strspc-CLI/issues/122)
* wire entity inheritance into check and render ([96c1168](https://github.com/SteerSpec/strspc-CLI/commit/96c1168b99c43f0a33adaa6bab1e7a684cc8280b))


### Bug Fixes

* **check:** resolve dependency-free realms that only declare overrides ([a59014f](https://github.com/SteerSpec/strspc-CLI/commit/a59014f1e840e3b259dcfb8f24dbc6189a590796))
* **render:** keep an empty inherited array for a resolved chain ([3210199](https://github.com/SteerSpec/strspc-CLI/commit/32101995633a3201ac96fbb78ea82fccffebd4a3))


### Documentation

* describe inheritance in check and render ([3619d4f](https://github.com/SteerSpec/strspc-CLI/commit/3619d4f4a43604b3a43db88a0111670dd4f94258))

## [1.23.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.22.0...v1.23.0) (2026-10-30)


### Features

* **cli:** add ci init ([1ba7b94](https://github.com/SteerSpec/strspc-CLI/commit/1ba7b94e5f7a3eade34d876232328eb3db7c30f0))
* **cli:** add ci init to wire SteerSpec rule workflows into CI ([8dac793](https://github.com/SteerSpec/strspc-CLI/commit/8dac7937ee5619c25831c5b3a0aaa5a594d128d0))
* **cmd:** add --inherits and --overrides flags ([1cab555](https://github.com/SteerSpec/strspc-CLI/commit/1cab555f7ce6dd98798b1cd278bb3b450c645b0c))
* **cmd:** add --inherits and --overrides flags ([8d9981d](https://github.com/SteerSpec/strspc-CLI/commit/8d9981d5f72f946bdbfa79da6e93606ed78838ba))


### Bug Fixes

* **cli:** reject unsafe values interpolated into ci init YAML ([6541edf](https://github.com/SteerSpec/strspc-CLI/commit/6541edfd153787bf8d2fcfa5669f5943b78b8a97))
* **cli:** reject YAML indicator-leading values in ci init ([5ee05c0](https://github.com/SteerSpec/strspc-CLI/commit/5ee05c0a5ad0f1173482044868133647a67bff4d))
* **cli:** reword ci init validation error for staticcheck ([1a588f0](https://github.com/SteerSpec/strspc-CLI/commit/1a588f032ee7d5b72005f460da2f98ed5373f92a))
* **cli:** target the default branch and forward STRSPC_GITHUB_TOKEN in ci init ([4e95bc4](https://github.com/SteerSpec/strspc-CLI/commit/4e95bc4402f6a13145b9218c21e49403ad2f4708))
* **cli:** write .strspc/.gitignore and refuse symlinked destinations in ci init ([182542c](https://github.com/SteerSpec/strspc-CLI/commit/182542cef276477a4be31e9207097db3f7e939cc))
* **cli:** write ci init files through os.Root ([c71e888](https://github.com/SteerSpec/strspc-CLI/commit/c71e888574438d3736b4e5f7300dabff137c452d))
* **cmd:** reject realm-qualified self-inheritance ([e9c4326](https://github.com/SteerSpec/strspc-CLI/commit/e9c4326c0227f680cb252fa60d2e919a5cf34958))


### Documentation

* **cli:** document --branch and STRSPC_GITHUB_TOKEN for ci init ([ac43f22](https://github.com/SteerSpec/strspc-CLI/commit/ac43f22e978da8cb4f23eba819e1836bd48ca080))
* **cmd:** name the source of the realm-id grammar for inheritance flags ([6dcbee3](https://github.com/SteerSpec/strspc-CLI/commit/6dcbee3d21da5ec60b6e25913b693e7ffb018a71))

## [1.22.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.21.0...v1.22.0) (2026-10-29)


### Features

* **cli:** add --version flag and document brew trust ([f01ed21](https://github.com/SteerSpec/strspc-CLI/commit/f01ed21f6e4f6e7c0e1f90b7eaecf861cc30008e))
* **cli:** add --version flag and document brew trust ([db73bdd](https://github.com/SteerSpec/strspc-CLI/commit/db73bdd086cf77bc4f36c8f5c2f2cdf58ea59678))
* **render:** honour the realm's rule_identifier_format ([92ebbce](https://github.com/SteerSpec/strspc-CLI/commit/92ebbce57876514519a6af87e49d57af513c3e5b))
* **render:** honour the realm's rule_identifier_format ([d520777](https://github.com/SteerSpec/strspc-CLI/commit/d5207772a72f9539ea457afac5c37631dfa9cf37)), closes [#133](https://github.com/SteerSpec/strspc-CLI/issues/133)


### Bug Fixes

* **realm:** validate dependency version as SemVer ([eb18b79](https://github.com/SteerSpec/strspc-CLI/commit/eb18b790437a082f619c594ab0ce46a4f6d427ce))
* **realm:** validate dependency version as SemVer ([3b131d0](https://github.com/SteerSpec/strspc-CLI/commit/3b131d00c88cd7afbcbe62194e8df17fcef3bd01)), closes [#121](https://github.com/SteerSpec/strspc-CLI/issues/121)
* **render:** cache renderers per format and reject invalid realm.json ([28c383d](https://github.com/SteerSpec/strspc-CLI/commit/28c383d3681cab22c1bff16b8b8cc485b14cffb3))

## [1.21.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.20.2...v1.21.0) (2026-10-28)


### Features

* **note:** add note update; note add stamps revision 0 ([6fa7f8a](https://github.com/SteerSpec/strspc-CLI/commit/6fa7f8a5f3decd25aad1315cea5bdf6573042b47))
* **note:** add note update; note add stamps revision 0 ([5318516](https://github.com/SteerSpec/strspc-CLI/commit/53185161fc02a06b7d79c427611f34975f562e84)), closes [#126](https://github.com/SteerSpec/strspc-CLI/issues/126)


### Bug Fixes

* **note:** reject non-numeric note ID suffix in note update ([64b5a1e](https://github.com/SteerSpec/strspc-CLI/commit/64b5a1e5a45bdb73cb6363ed3d995d0e603a6380))

## [1.20.2](https://github.com/SteerSpec/strspc-CLI/compare/v1.20.1...v1.20.2) (2026-10-27)


### Bug Fixes

* **release:** require all five MACOS_* secrets before signing ([74a1945](https://github.com/SteerSpec/strspc-CLI/commit/74a19456e906fca3e4a2187ccac5cdfbd9ef2b77))

## [1.20.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.20.0...v1.20.1) (2026-10-27)


### Bug Fixes

* **release:** stop auto-removing macOS quarantine from cask ([48d5afc](https://github.com/SteerSpec/strspc-CLI/commit/48d5afce3676de9e31e3fdd67d202d4bbe403303))
* **release:** use install_steps for cask quarantine hook ([c22dfa1](https://github.com/SteerSpec/strspc-CLI/commit/c22dfa1e8d27e5dbbfee0927af48e12c26541a2f))

## [1.20.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.19.1...v1.20.0) (2026-10-27)


### Features

* **entity:** add entity add command for sub-entities ([321ba7c](https://github.com/SteerSpec/strspc-CLI/commit/321ba7ca39554b8e77b4698a3bc547c43ae42196))
* **entity:** add entity add command for sub-entities ([b6389de](https://github.com/SteerSpec/strspc-CLI/commit/b6389de26eef1205bf8a1cb01584a4d2cb6a1e62)), closes [#115](https://github.com/SteerSpec/strspc-CLI/issues/115)


### Bug Fixes

* **entity:** validate --parent and abort uniqueness scan on parse errors ([e09ca95](https://github.com/SteerSpec/strspc-CLI/commit/e09ca956d2a5f43796ceacb323ba7c4cc174e5d7))

## [1.19.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.19.0...v1.19.1) (2026-10-24)


### Bug Fixes

* **deps:** bump strspc-manager to v1.19.0 ([752cfce](https://github.com/SteerSpec/strspc-CLI/commit/752cfce11cacbbcc5d71a30efec4ef0a21c8e84d))
* **deps:** bump strspc-manager to v1.19.0 ([c81f9e5](https://github.com/SteerSpec/strspc-CLI/commit/c81f9e54a34bf9de5e7172b0c13934b9b7b060c7))

## [1.19.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.18.2...v1.19.0) (2026-10-24)


### Features

* **check:** validate config.yaml structure before resolving sources ([e9f035a](https://github.com/SteerSpec/strspc-CLI/commit/e9f035ae93a1c313aef9a2c0a2518ad9006d0192))
* **check:** validate config.yaml structure before resolving sources ([3207e79](https://github.com/SteerSpec/strspc-CLI/commit/3207e799caf0245c3d5810611a2d37bf10666ce4)), closes [#94](https://github.com/SteerSpec/strspc-CLI/issues/94)

## [1.18.2](https://github.com/SteerSpec/strspc-CLI/compare/v1.18.1...v1.18.2) (2026-10-22)


### Bug Fixes

* **init:** pin the default core source to strspc-rules v1.7.0 ([2d0b5e9](https://github.com/SteerSpec/strspc-CLI/commit/2d0b5e9c5c01209cbd816112a3facd3cbd500164))
* **init:** pin the default core source to strspc-rules v1.7.0 ([27b835c](https://github.com/SteerSpec/strspc-CLI/commit/27b835c623642d1383e0ea9e78c31dbf4bca3158))

## [1.18.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.18.0...v1.18.1) (2026-10-21)


### Bug Fixes

* **deps:** bump strspc-manager to v1.18.0 and pass the check context to evalcache.Open ([d5081e4](https://github.com/SteerSpec/strspc-CLI/commit/d5081e42065837657cde7831bea8cb5e946a3123))
* **deps:** bump strspc-manager to v1.18.0 and pass the check context to evalcache.Open ([34d3f7f](https://github.com/SteerSpec/strspc-CLI/commit/34d3f7fc468a7a24e11f714b6acb5b05f146ecf0))

## [1.18.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.17.3...v1.18.0) (2026-10-21)


### Features

* **deps:** bump strspc-manager to v1.17.0 and pass the command context to the linters ([4a36f95](https://github.com/SteerSpec/strspc-CLI/commit/4a36f95be7559eb2724e1782692a0ed0b185a3a2))
* **deps:** bump strspc-manager to v1.17.0 and pass the command context to the linters ([0bdfb74](https://github.com/SteerSpec/strspc-CLI/commit/0bdfb74372985a01f97babe89ef6729113dcf601))

## [1.17.3](https://github.com/SteerSpec/strspc-CLI/compare/v1.17.2...v1.17.3) (2026-10-21)


### Bug Fixes

* **deps:** bump strspc-manager to v1.16.5 for the corrupt-cache recovery fix ([22cb1dd](https://github.com/SteerSpec/strspc-CLI/commit/22cb1ddd32a334250f83602bd022e4c5100cbe93))
* **deps:** bump strspc-manager to v1.16.5 for the corrupt-cache recovery fix ([4eec04f](https://github.com/SteerSpec/strspc-CLI/commit/4eec04f987b2a42893e0324c0c8ec0df3a21f626))

## [1.17.2](https://github.com/SteerSpec/strspc-CLI/compare/v1.17.1...v1.17.2) (2026-10-20)


### Bug Fixes

* **deps:** bump strspc-manager to v1.16.2 so the evaluator stops failing PRs on fixtures ([e33dc73](https://github.com/SteerSpec/strspc-CLI/commit/e33dc73f0cc40f48d5f4fe7e618cb516f8771948))
* **deps:** bump strspc-manager to v1.16.2 so the evaluator stops failing PRs on fixtures ([f97a7c2](https://github.com/SteerSpec/strspc-CLI/commit/f97a7c2776768a0ef57cb7defa82733491f55d30))

## [1.17.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.17.0...v1.17.1) (2026-10-20)


### Bug Fixes

* **setup-strspc:** tolerate a release whose assets are still uploading ([#92](https://github.com/SteerSpec/strspc-CLI/issues/92)) ([1ce43e4](https://github.com/SteerSpec/strspc-CLI/commit/1ce43e4484d9451083c0774a9926178889d684f2))

## [1.17.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.16.0...v1.17.0) (2026-10-20)


### Features

* **rules:** promote CMD-001 and CMD-002 to Implemented ([#90](https://github.com/SteerSpec/strspc-CLI/issues/90)) ([a5713d5](https://github.com/SteerSpec/strspc-CLI/commit/a5713d5f8ac5eda757ffa541a6d28cd53274cfd8))

## [1.16.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.15.0...v1.16.0) (2026-10-20)


### Features

* **rules:** core dependency, new conventions, publish command and config rules ([#86](https://github.com/SteerSpec/strspc-CLI/issues/86)) ([4e1c0ab](https://github.com/SteerSpec/strspc-CLI/commit/4e1c0abd515ddf2dc24333ea40da02aeb9d8cc79))


### Bug Fixes

* **check:** exit 3 when every provider request failed ([#88](https://github.com/SteerSpec/strspc-CLI/issues/88)) ([5ab6953](https://github.com/SteerSpec/strspc-CLI/commit/5ab6953d1f5ec956de106704c814e85261305c74))

## [1.15.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.14.2...v1.15.0) (2026-10-19)


### Features

* **check:** evaluate diffs against resolved rules with Claude ([#80](https://github.com/SteerSpec/strspc-CLI/issues/80)) ([756dea2](https://github.com/SteerSpec/strspc-CLI/commit/756dea209bd01506765f1647aff6ff0381e91ede))
* **cli:** valid init defaults, note add, entity rehash, sub-entity rule ops ([#79](https://github.com/SteerSpec/strspc-CLI/issues/79)) ([502c389](https://github.com/SteerSpec/strspc-CLI/commit/502c389c389574d88dd4cf73c5ed93acf6b9c7b5))


### Bug Fixes

* **check:** resolve sibling dependencies of remote realms through realmresolve origin ([#82](https://github.com/SteerSpec/strspc-CLI/issues/82)) ([16a623e](https://github.com/SteerSpec/strspc-CLI/commit/16a623e0142614c8639b1a87afc58e5f1f917658))

## [1.14.2](https://github.com/SteerSpec/strspc-CLI/compare/v1.14.1...v1.14.2) (2026-08-20)


### Documentation

* add the LICENSE the README already advertises ([#76](https://github.com/SteerSpec/strspc-CLI/issues/76)) ([e194b6c](https://github.com/SteerSpec/strspc-CLI/commit/e194b6c997353cdb0ab5ce242beae6b773ab3220))

## [1.14.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.14.0...v1.14.1) (2026-03-28)


### Bug Fixes

* bump strspc-manager to v1.14.1 ([4dab185](https://github.com/SteerSpec/strspc-CLI/commit/4dab185693e11548676b9c0bdc6a4be8c1cebd66))

## [1.14.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.13.0...v1.14.0) (2026-03-26)


### Features

* **realm:** add --recursive flag to realm validate ([b51b2fb](https://github.com/SteerSpec/strspc-CLI/commit/b51b2fbf44a11b3f5a7e73819fa93d5a269cb2ff))
* **realm:** add --recursive flag to realm validate ([5ffaef4](https://github.com/SteerSpec/strspc-CLI/commit/5ffaef406cc45463b0a3ab481edc166c2c77d76d)), closes [#44](https://github.com/SteerSpec/strspc-CLI/issues/44)


### Bug Fixes

* **realm:** address PR [#68](https://github.com/SteerSpec/strspc-CLI/issues/68) review comments ([c413b21](https://github.com/SteerSpec/strspc-CLI/commit/c413b21286f3ff598284b8e7703bb666d69852ae))
* **realm:** address PR [#68](https://github.com/SteerSpec/strspc-CLI/issues/68) round-2 review comments ([d52ff84](https://github.com/SteerSpec/strspc-CLI/commit/d52ff842e9cfdf0eb0bc846b1e6b7c3bb070e8d6))
* **realm:** assert err==nil in RL012 cross-ref test ([fb47a66](https://github.com/SteerSpec/strspc-CLI/commit/fb47a66edac7d0793ed8c3a7960f1f9c6f8c62e7))

## [1.13.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.12.0...v1.13.0) (2026-03-25)


### Features

* **check:** add strspc check command — wrap ruleeval (CLI[#17](https://github.com/SteerSpec/strspc-CLI/issues/17)) ([d61a3cb](https://github.com/SteerSpec/strspc-CLI/commit/d61a3cbd82b2a2357ed2471b18f6ffb46943a2c1))
* **check:** add strspc check command — wrap ruleeval (CLI[#17](https://github.com/SteerSpec/strspc-CLI/issues/17)) ([30eac5d](https://github.com/SteerSpec/strspc-CLI/commit/30eac5d96aeaa4eebbefa163b524e0b46401d337))


### Bug Fixes

* **check:** address PR review comments (round 1) ([38e55fb](https://github.com/SteerSpec/strspc-CLI/commit/38e55fb6adf3a4335e1ee366a73aa5e70756a0fc))
* **check:** address round-2 PR review comments ([42f4fc9](https://github.com/SteerSpec/strspc-CLI/commit/42f4fc91c2fdd7114324cd569763ec1d1e1d6263))
* **ci:** use repo root for strspc check (not rules/ subdir) ([a93674e](https://github.com/SteerSpec/strspc-CLI/commit/a93674e3e571e43efc0a928ad2be782792f28920))


### Refactoring

* **check:** simplify via shared config helpers and remove no-op strict flag ([70a3876](https://github.com/SteerSpec/strspc-CLI/commit/70a38766dda536c5607715f68b6a4dfaaed7b5c2))

## [1.12.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.11.0...v1.12.0) (2026-03-25)


### Features

* MVP self-hosting — manager v1.9.0 upgrade, strspc sync, and CLI bootstrap ([52e712d](https://github.com/SteerSpec/strspc-CLI/commit/52e712d0e45cd68968d51f618f1e4683683d0bd1))
* **sync:** add strspc sync command — wrap ruleresolve (CLI[#16](https://github.com/SteerSpec/strspc-CLI/issues/16)) ([210a543](https://github.com/SteerSpec/strspc-CLI/commit/210a5431b086581d9a92dbc385ae7e5bd0fb065b))


### Bug Fixes

* **diff:** use baseRefOid instead of baseRefSha for gh pr view --json ([6c32e86](https://github.com/SteerSpec/strspc-CLI/commit/6c32e86ef24b75aef2e87456319079fb6e76e1d4))
* **sync:** address PR review comments ([35807ab](https://github.com/SteerSpec/strspc-CLI/commit/35807ab85ce3c7ea65f658ce311ff5e22dffae55))
* **sync:** address second round of PR review comments ([270311b](https://github.com/SteerSpec/strspc-CLI/commit/270311b58a0463991f95fb21afac510c76eb8462))
* **sync:** address third round of PR review comments ([f9a524a](https://github.com/SteerSpec/strspc-CLI/commit/f9a524a5ac240edccc1c76f600ca1d4cf274bc58))

## [1.11.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.10.0...v1.11.0) (2026-03-24)


### Features

* **diff:** add strspc diff command — wrap rulediff (CLI[#15](https://github.com/SteerSpec/strspc-CLI/issues/15)) ([687b81f](https://github.com/SteerSpec/strspc-CLI/commit/687b81f5b32bcc2b91b846c377ee4c61d18e23a7))
* **diff:** add strspc diff command — wrap rulediff (CLI[#15](https://github.com/SteerSpec/strspc-CLI/issues/15)) ([6bfa85d](https://github.com/SteerSpec/strspc-CLI/commit/6bfa85d995da110b79e4df30d5a5d509356a328a))


### Bug Fixes

* **diff:** address PR review comments ([501be09](https://github.com/SteerSpec/strspc-CLI/commit/501be095dba4362e94fa79679131eaf2a722d22b))
* **diff:** address second round of PR review comments ([758f50b](https://github.com/SteerSpec/strspc-CLI/commit/758f50b0827668e45953d0f5f9377009602652f4))
* **diff:** surface gh/git stderr and guard empty dir (PR review round 3) ([81047c2](https://github.com/SteerSpec/strspc-CLI/commit/81047c24fccd83fa991fee4ecb0d6dcc8fc023ce))

## [1.10.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.9.0...v1.10.0) (2026-03-24)


### Features

* **realm:** add realm add-subrealm command ([a1eb070](https://github.com/SteerSpec/strspc-CLI/commit/a1eb0704170bb42028015ee5a193fb60e8afb9ea))
* **realm:** add realm add-subrealm command ([583f456](https://github.com/SteerSpec/strspc-CLI/commit/583f456d1b88ff9703dd3c9618c03948168e20e9)), closes [#43](https://github.com/SteerSpec/strspc-CLI/issues/43)


### Bug Fixes

* **realm:** add same-dir guard and parent ID hierarchy check ([eff7935](https://github.com/SteerSpec/strspc-CLI/commit/eff79352c10ca29fa3b1cd1a8e238f4fbd325a47))
* **realm:** address PR review comments on add-subrealm ([baf11af](https://github.com/SteerSpec/strspc-CLI/commit/baf11af0e90502f1aafc3446ec4992be9ce6984b))
* **realm:** error when parent _schema/ exists but is not a directory ([31ec2ef](https://github.com/SteerSpec/strspc-CLI/commit/31ec2ef6d22a349c662d6b5aedfded1adb489e1d))


### Documentation

* **realm:** update add-subrealm help text and copySchemas comment ([2b9cd46](https://github.com/SteerSpec/strspc-CLI/commit/2b9cd46fec7c93a80ea709909595aeb1dbdcc3e5))

## [1.9.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.8.1...v1.9.0) (2026-03-23)


### Features

* **rule:** add rule lifecycle commands ([47b6c46](https://github.com/SteerSpec/strspc-CLI/commit/47b6c46d5ad0df2af4ac2b15cf7beddf1a9a3525))
* **rule:** add rule lifecycle commands (add, update, promote, retire, abandon, supersede) ([113e439](https://github.com/SteerSpec/strspc-CLI/commit/113e439451f06cb788a650fd9df53027db189125))


### Bug Fixes

* **rule:** add revision to add/supersede JSON, fix retire transition display ([5b7c5f0](https://github.com/SteerSpec/strspc-CLI/commit/5b7c5f0f4a96270ad7ec954a05961916a1e1ca6f))
* **rule:** show old → new state transition in promote, retire, abandon ([ff76223](https://github.com/SteerSpec/strspc-CLI/commit/ff76223931ff4160078fd1df03add6f4210283e7))
* **rule:** show version bump transition and fix retire verb ([9c93c7e](https://github.com/SteerSpec/strspc-CLI/commit/9c93c7eb23975552cd46f411a6d3f655b79997df))
* **rule:** use old_state/new_state in transition JSON, add retired supersede test ([9e1c5ba](https://github.com/SteerSpec/strspc-CLI/commit/9e1c5baeead8f80cdbb2741b930d57a9b4d6c553))

## [1.8.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.8.0...v1.8.1) (2026-03-23)


### Documentation

* add Rule Manager Spec reference to CLAUDE.md ([988fc25](https://github.com/SteerSpec/strspc-CLI/commit/988fc259a968d0632e15074948f5beff6889a3a5))
* add Rule Manager Spec reference to CLAUDE.md ([3193622](https://github.com/SteerSpec/strspc-CLI/commit/31936224814ccc61168dac9c462a3ba223e7ea90))

## [1.8.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.7.0...v1.8.0) (2026-03-23)


### Features

* **realm:** add strspc realm dep add/remove/list ([44cf1c3](https://github.com/SteerSpec/strspc-CLI/commit/44cf1c31e711e086c77e6f5fd4defa7ec9d98e12))
* **realm:** add strspc realm dep add/remove/list commands ([213b83c](https://github.com/SteerSpec/strspc-CLI/commit/213b83cf504ed0e832ea6f8f697293ccfd3ed9df)), closes [#38](https://github.com/SteerSpec/strspc-CLI/issues/38)


### Bug Fixes

* **realm:** address second round of PR review comments ([ce08168](https://github.com/SteerSpec/strspc-CLI/commit/ce08168d916060476a805878ed02e00f3c6c3355))
* **realm:** improve error handling in realm dep commands ([0399e11](https://github.com/SteerSpec/strspc-CLI/commit/0399e110f1c119b0447a90076b61530797ab71da))

## [1.7.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.6.0...v1.7.0) (2026-03-23)


### Features

* **realm:** add strspc realm add command ([1fdb0cd](https://github.com/SteerSpec/strspc-CLI/commit/1fdb0cdb56c53c3409fc22e3040e36fc2d88f6d9))
* **realm:** add strspc realm add command ([9b3e9a0](https://github.com/SteerSpec/strspc-CLI/commit/9b3e9a02c5b302cc23f71234473da63f4608c59e)), closes [#10](https://github.com/SteerSpec/strspc-CLI/issues/10)


### Bug Fixes

* **realm:** improve error handling in realm add command ([956708a](https://github.com/SteerSpec/strspc-CLI/commit/956708a9862c695d1c1dfa333ed1fe3b687e8190))

## [1.6.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.5.0...v1.6.0) (2026-03-22)


### Features

* **realm:** add strspc realm validate command ([aa55c32](https://github.com/SteerSpec/strspc-CLI/commit/aa55c32cb244a23a54595fdeeed5fbcc0bad7378))
* **realm:** add strspc realm validate command ([f247c4e](https://github.com/SteerSpec/strspc-CLI/commit/f247c4e38b46fe072391edd9801c52047726b26b)), closes [#11](https://github.com/SteerSpec/strspc-CLI/issues/11)


### Bug Fixes

* **lint:** use command-specific error messages in JSON output ([3b4e923](https://github.com/SteerSpec/strspc-CLI/commit/3b4e923b7aefc36124e582904bdc4bee690611be))

## [1.5.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.4.0...v1.5.0) (2026-03-22)


### Features

* **lint:** add strspc lint command wrapping rulelint ([ec8bf7e](https://github.com/SteerSpec/strspc-CLI/commit/ec8bf7ecbf9cd41b417f67fa6f6b0a74082d2a2c))
* **lint:** add strspc lint command wrapping rulelint ([7d125ba](https://github.com/SteerSpec/strspc-CLI/commit/7d125ba7c123cd68284aeff67a12642bc17bd941)), closes [#14](https://github.com/SteerSpec/strspc-CLI/issues/14)


### Bug Fixes

* **lint:** address PR review comments ([65df826](https://github.com/SteerSpec/strspc-CLI/commit/65df826925f2f7f22644ae228752f7d8c4e82f64))
* **lint:** address second round of PR review comments ([5f12561](https://github.com/SteerSpec/strspc-CLI/commit/5f125619c5b958ef3381498c0e5cce9950e96217))
* **lint:** error when directory contains no entity files ([318727d](https://github.com/SteerSpec/strspc-CLI/commit/318727d0d32094fa9b59869ec5c1fdfe2fd6387d))

## [1.4.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.3.0...v1.4.0) (2026-03-22)


### Features

* **realm:** add --dependency flag to realm init ([554c27b](https://github.com/SteerSpec/strspc-CLI/commit/554c27b8bf64be87a184de4dd0ad7ca02a970bcc)), closes [#37](https://github.com/SteerSpec/strspc-CLI/issues/37) [#36](https://github.com/SteerSpec/strspc-CLI/issues/36)


### Bug Fixes

* address PR [#39](https://github.com/SteerSpec/strspc-CLI/issues/39) review comments ([c6781ae](https://github.com/SteerSpec/strspc-CLI/commit/c6781ae498c646fdd8678b2177a349dc9d76b120))
* address second round of PR [#39](https://github.com/SteerSpec/strspc-CLI/issues/39) review comments ([a7e4665](https://github.com/SteerSpec/strspc-CLI/commit/a7e466588ae124b1d20a5b395af2f81dc4686987))
* **init:** bridge fixes for init and realm init ([ab5700d](https://github.com/SteerSpec/strspc-CLI/commit/ab5700d44bd9cdaed1e84242520ade449cc97757))
* **init:** comment out unimplemented github:// source in default config ([554c27b](https://github.com/SteerSpec/strspc-CLI/commit/554c27b8bf64be87a184de4dd0ad7ca02a970bcc))
* trim idVersion after Cut, rephrase coming soon text ([8b06907](https://github.com/SteerSpec/strspc-CLI/commit/8b06907f7017b144dfa66dc312c9e386eebbfeff))


### Refactoring

* **render:** replace local schema validation with manager imports ([935f0d6](https://github.com/SteerSpec/strspc-CLI/commit/935f0d6c7c84a244b3e2109a391fd438a2136519))
* **render:** replace local schema validation with manager imports ([f9ef012](https://github.com/SteerSpec/strspc-CLI/commit/f9ef0125475f9d4c0458e345b7e133012c46ff00)), closes [#27](https://github.com/SteerSpec/strspc-CLI/issues/27)

## [1.3.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.2.2...v1.3.0) (2026-03-22)


### Features

* implement strspc init and strspc realm init commands ([9a1480e](https://github.com/SteerSpec/strspc-CLI/commit/9a1480e49978d81a74fb1b1b02527e7f8d158ec3))
* **init:** implement strspc init command ([bbbd362](https://github.com/SteerSpec/strspc-CLI/commit/bbbd36263d52eeb6a84c851beb51e4dff1c471f2)), closes [#4](https://github.com/SteerSpec/strspc-CLI/issues/4)
* **realm:** implement strspc realm init command ([095cd77](https://github.com/SteerSpec/strspc-CLI/commit/095cd77447fefcfc80987bc9a2bdd5fb9f232c4c)), closes [#9](https://github.com/SteerSpec/strspc-CLI/issues/9)


### Bug Fixes

* address PR [#28](https://github.com/SteerSpec/strspc-CLI/issues/28) review comments ([bdf2f16](https://github.com/SteerSpec/strspc-CLI/commit/bdf2f163a644259a1c353039edee37f2a2a94738))

## [1.2.2](https://github.com/SteerSpec/strspc-CLI/compare/v1.2.1...v1.2.2) (2026-03-22)


### Refactoring

* import entity + render from strspc-manager ([7f19f96](https://github.com/SteerSpec/strspc-CLI/commit/7f19f967ba64bb636266e14e2cf196990a9a5042))
* import entity + render from strspc-manager, delete internal duplicates ([e5fe93c](https://github.com/SteerSpec/strspc-CLI/commit/e5fe93cc3774363a5cd5d002699059efa8ea0dce)), closes [#24](https://github.com/SteerSpec/strspc-CLI/issues/24)

## [1.2.1](https://github.com/SteerSpec/strspc-CLI/compare/v1.2.0...v1.2.1) (2026-03-22)


### Bug Fixes

* **ci:** use PAT in release-please to trigger GoReleaser ([2248dcd](https://github.com/SteerSpec/strspc-CLI/commit/2248dcddb5cb99480fd0dacfce288b43f4e08017))
* **ci:** use PAT in release-please to trigger GoReleaser ([83850c8](https://github.com/SteerSpec/strspc-CLI/commit/83850c8d84d2fce152c271b4ccfd4f083193e2fe)), closes [#21](https://github.com/SteerSpec/strspc-CLI/issues/21)

## [1.2.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.1.0...v1.2.0) (2026-03-22)


### Features

* **render:** fix schema validation for realm files and add --json flag ([acddd87](https://github.com/SteerSpec/strspc-CLI/commit/acddd87f52b01b4b8691c50313d4d256ae136870))
* **render:** fix schema validation for realm files and add --json flag ([7e629ae](https://github.com/SteerSpec/strspc-CLI/commit/7e629aeb60b612ed9b195dfd4564bbc95506afc5)), closes [#18](https://github.com/SteerSpec/strspc-CLI/issues/18)


### Bug Fixes

* **render:** address PR review feedback ([7b2b6d4](https://github.com/SteerSpec/strspc-CLI/commit/7b2b6d4394232f1945aa1f15cbcdbf06fd98eb5f))
* **render:** address round 2 PR review feedback ([3736041](https://github.com/SteerSpec/strspc-CLI/commit/3736041a196973542b964962035c76486c58c436))
* **render:** address round 3 PR review feedback ([75fcdb8](https://github.com/SteerSpec/strspc-CLI/commit/75fcdb86d13cf5d2074222aadeb47f3dccc6fa51))


### Documentation

* overhaul README with install, usage, and architecture ([127800b](https://github.com/SteerSpec/strspc-CLI/commit/127800bff88059d669c176d9fd969e8c457121e7))

## [1.1.0](https://github.com/SteerSpec/strspc-CLI/compare/v1.0.0...v1.1.0) (2026-03-22)


### Features

* **render:** implement rule-render module (JSON → Markdown) ([dde7067](https://github.com/SteerSpec/strspc-CLI/commit/dde7067793609f504feab52e49f59230603f5401))
* **render:** implement rule-render module (JSON → Markdown) ([1e8e8b7](https://github.com/SteerSpec/strspc-CLI/commit/1e8e8b760dcdfd88bc99b146dbdce4c5dbf4dc12)), closes [#1](https://github.com/SteerSpec/strspc-CLI/issues/1)


### Bug Fixes

* **render:** address PR review feedback ([f986674](https://github.com/SteerSpec/strspc-CLI/commit/f9866744f1808f5c59c7757a07345da7f6aac93d))
* **render:** address round 2 PR review feedback ([f5d9dca](https://github.com/SteerSpec/strspc-CLI/commit/f5d9dca3c32015233e86e345288874487d419f32))
* **render:** skip underscore-prefixed directories in directory walk ([35f9cc3](https://github.com/SteerSpec/strspc-CLI/commit/35f9cc3ed5dfccff54ede456174059ee69f9ebe3))

## 1.0.0 (2026-03-21)


### Features

* initialize CLI with Cobra and lipgloss styling ([9f1908f](https://github.com/SteerSpec/strspc-CLI/commit/9f1908f10d1229676d66b4310c6405901a47a233))
* initialize CLI with Cobra and lipgloss styling ([bb2948c](https://github.com/SteerSpec/strspc-CLI/commit/bb2948c4e38982c5844d360182bcd8762cfbbf8c))


### Bug Fixes

* address PR review comments ([7eaa656](https://github.com/SteerSpec/strspc-CLI/commit/7eaa65677212620b8d5cd94f72eec04e346e4160))
* context-aware help and remove committed credential key ([40f9c32](https://github.com/SteerSpec/strspc-CLI/commit/40f9c323113f2250d1e2eb9f6a9dfb0983a60878))
* restore versionInfo state in tests with t.Cleanup ([7cbd5bf](https://github.com/SteerSpec/strspc-CLI/commit/7cbd5bfa0252262eb4b752eee919072a6e8531c6))


### Refactoring

* use command factories for test isolation ([e471740](https://github.com/SteerSpec/strspc-CLI/commit/e471740fefe59a92b1bdc385bea76846bc4a192a))


### Documentation

* add rule sources section with steerspec.dev URLs ([8c881a3](https://github.com/SteerSpec/strspc-CLI/commit/8c881a3c9d73dfd77e26bee88b010975c852fa7f))
* add rule sources with steerspec.dev URLs ([30b0b63](https://github.com/SteerSpec/strspc-CLI/commit/30b0b63f6e9436651ea430751bd1cbf8a1496f64))
