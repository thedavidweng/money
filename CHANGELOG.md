# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/), and this project adheres to [Semantic Versioning](https://semver.org/).

## [0.6.2](https://github.com/thedavidweng/money/compare/v0.6.1...v0.6.2) (2026-12-27)


### Performance

* add native SQLite store fast paths ([#104](https://github.com/thedavidweng/money/issues/104)) ([8a547a4](https://github.com/thedavidweng/money/commit/8a547a4a3060c048c1361c011c5d9fd461f36b38))
* batch SnapTrade sync and pool signing ([#107](https://github.com/thedavidweng/money/issues/107)) ([d6b6850](https://github.com/thedavidweng/money/commit/d6b6850f5a0bef4151847550469c3ef352a85c91))
* buffer local IDs and streamline imports ([#106](https://github.com/thedavidweng/money/issues/106)) ([12b9723](https://github.com/thedavidweng/money/commit/12b97231aa345a777c3197c05f6ba5353fee5275))
* **cli:** pool table rendering scratch ([#103](https://github.com/thedavidweng/money/issues/103)) ([55ce00f](https://github.com/thedavidweng/money/commit/55ce00fe139a045dd51a14ccae93873528e2bd95))

## [0.6.1](https://github.com/thedavidweng/money/compare/v0.6.0...v0.6.1) (2026-12-26)


### Performance

* optimize store batching and rule evaluation ([#101](https://github.com/thedavidweng/money/issues/101)) ([ede2c10](https://github.com/thedavidweng/money/commit/ede2c1055f189f793b34ea77a456be393f749fb1))

## [0.6.0](https://github.com/thedavidweng/money/compare/v0.5.0...v0.6.0) (2026-12-21)


### Features

* **store:** batch writes and versioned migrations ([#93](https://github.com/thedavidweng/money/issues/93)) ([07d5c6e](https://github.com/thedavidweng/money/commit/07d5c6ebe912c3b140947a68de16af958ed232a5))


### Bug Fixes

* **plaid:** sync investment transactions ([#94](https://github.com/thedavidweng/money/issues/94)) ([d18e745](https://github.com/thedavidweng/money/commit/d18e7455989e13356dc665e084c072e015cb19d9))


### Performance

* **cli,core:** fast money formatting, streaming table renderer, link command split ([#90](https://github.com/thedavidweng/money/issues/90)) ([e7222c3](https://github.com/thedavidweng/money/commit/e7222c32b6ad5cbe2db631bb7987c13d7950b5ec))
* **import:** compact parsing and batch upsert fast path ([#92](https://github.com/thedavidweng/money/issues/92)) ([1c31e09](https://github.com/thedavidweng/money/commit/1c31e094e3b7ac4982f6afd4511bb3341f126926))
* **providers,syncer:** parallelize provider sync and split clients ([#89](https://github.com/thedavidweng/money/issues/89)) ([7310723](https://github.com/thedavidweng/money/commit/7310723e2990069ea95c19739a201351cb26adeb))

## [0.5.0](https://github.com/thedavidweng/money/compare/v0.4.6...v0.5.0) (2026-12-20)


### Features

* **plaid:** implement QueryHoldings for investments sync ([#85](https://github.com/thedavidweng/money/issues/85)) ([3475f9b](https://github.com/thedavidweng/money/commit/3475f9bdb9a6cd69d28d6660c8ed14e25b7b80a7))
* **snaptrade:** add SnapTrade provider adapter ([#86](https://github.com/thedavidweng/money/issues/86)) ([136020c](https://github.com/thedavidweng/money/commit/136020cbe9e9c7c503b072ff13c505f70776d14a))

## [0.4.6](https://github.com/thedavidweng/money/compare/v0.4.5...v0.4.6) (2026-12-13)


### Performance

* batch transaction upserts and deduplicate syncer ([#78](https://github.com/thedavidweng/money/issues/78)) ([35a5f90](https://github.com/thedavidweng/money/commit/35a5f90edc240b73ffd0e28cdfdd6dc77531aa86))
* **store:** decompose SQLite store and batch rule updates ([#79](https://github.com/thedavidweng/money/issues/79)) ([447fa81](https://github.com/thedavidweng/money/commit/447fa8116a0df57f77a9278a5d8619c8a1b02d65))


### Refactoring

* deduplicate provider clients and batch sync writes ([#80](https://github.com/thedavidweng/money/issues/80)) ([791d548](https://github.com/thedavidweng/money/commit/791d548851eb15986d3e67fd30939916cb5517ed))

## [0.4.5](https://github.com/thedavidweng/money/compare/v0.4.4...v0.4.5) (2026-12-07)


### Refactoring

* split cli setup into doctor/configure_provider, speed up CSV imports ([#74](https://github.com/thedavidweng/money/issues/74)) ([e39d7fd](https://github.com/thedavidweng/money/commit/e39d7fdb34658a4a4a56c7f5507abc65c49dd03c))

## [0.4.4](https://github.com/thedavidweng/money/compare/v0.4.3...v0.4.4) (2026-12-04)


### Bug Fixes

* **ci:** verify Codecov uploader before execution ([#59](https://github.com/thedavidweng/money/issues/59)) ([0af4ad3](https://github.com/thedavidweng/money/commit/0af4ad36999479fdf3d5fe68a0e5d9cde7b1114b))

## [0.4.3](https://github.com/thedavidweng/money/compare/v0.4.2...v0.4.3) (2026-10-26)


### Bug Fixes

* **release:** notarize macOS executables and refresh Go tooling ([#51](https://github.com/thedavidweng/money/issues/51)) ([14ee369](https://github.com/thedavidweng/money/commit/14ee369181157b3ccc6574c53ea1c976ce08073a))

## [0.4.2](https://github.com/thedavidweng/money/compare/v0.4.1...v0.4.2) (2026-10-11)


### Documentation

* refactor agent instructions with progressive disclosure ([#44](https://github.com/thedavidweng/money/issues/44)) ([cedbdaa](https://github.com/thedavidweng/money/commit/cedbdaa9c1316c06281fdc7343e8b1296b172b57))

## [0.4.1](https://github.com/thedavidweng/money/compare/v0.4.0...v0.4.1) (2026-09-21)


### Bug Fixes

* let release-please create tags and releases ([e038993](https://github.com/thedavidweng/money/commit/e0389937023bf25a465d5e1e8c6f1309363e351c))


### Documentation

* remove retired Go Report Card badge ([0f25f70](https://github.com/thedavidweng/money/commit/0f25f70beeb883cd3b360a35db223e1c1d67b437))

## [0.4.0](https://github.com/thedavidweng/money/compare/v0.3.1...v0.4.0) (2026-07-25)


### Features

* align with CLI fleet standard ([c1f355e](https://github.com/thedavidweng/money/commit/c1f355e97fa88064663030c77097e3e6ef893278))
* unify JSON envelope with the fleet core schema ([554a84e](https://github.com/thedavidweng/money/commit/554a84e9af6d8811a2cbfd2ad02eef661f092be2))


### Bug Fixes

* add force_push and fetch-depth: 0 ([958a29e](https://github.com/thedavidweng/money/commit/958a29e009f76e4685a7a9caf8edab5f36d17d29))
* add force_push and fetch-depth: 0 ([8733c25](https://github.com/thedavidweng/money/commit/8733c2587a8eea604cb68e24bacba805895231e1))
* address Go production audit findings ([cd52f55](https://github.com/thedavidweng/money/commit/cd52f55a2c9490a018f329105d0f8e14ab8ba952))
* address PR review — golangci-lint v2 config and benchmark reset ([15799f3](https://github.com/thedavidweng/money/commit/15799f37114f708e796a0b81edb35d39d1b20a52))
* correct mirror action SHA ([e282135](https://github.com/thedavidweng/money/commit/e28213528e17dae471d92c4b0a9b28b4fcbfcba1))
* correct mirror action SHA ([a82ea2b](https://github.com/thedavidweng/money/commit/a82ea2b59823f119b4aeaaa1ed4d7ac5c6905a51))
* **deps:** clear all security advisories and adopt tablewriter v1 ([6205c8b](https://github.com/thedavidweng/money/commit/6205c8b801548b6db5682140d56ff872ca0bbe76))
* gofmt test files and normalize configSkeleton paths for Windows ([a7b7f3a](https://github.com/thedavidweng/money/commit/a7b7f3a514ebc1f607c1094683654b653e20654e))
* mock openBrowser in TestFeedbackHumanMode ([e71ec6e](https://github.com/thedavidweng/money/commit/e71ec6ec9f2e0775626e64e5daef0a67c85f9223))
* move codecov ignore to top level ([9fcff5a](https://github.com/thedavidweng/money/commit/9fcff5adb598434bbef0728c84b7e287adfda8c6))
* pin action SHA, remove test.txt, add permissions ([f604b46](https://github.com/thedavidweng/money/commit/f604b463b25f6c37ad383832d011bcb1ebf4ef87))
* remove invalid generate_completions_from_executable from cask hooks ([464bd06](https://github.com/thedavidweng/money/commit/464bd067ae03b94db52a33cc8d260b1474f03dc8))
* repair release-please workflow YAML ([c60bc35](https://github.com/thedavidweng/money/commit/c60bc35f8ce7c30cfb85fe0ba310ab6b70049436))


### Documentation

* add Go Report Card badge ([197948f](https://github.com/thedavidweng/money/commit/197948f35778794e5b372602e58bf75c72db7085))
* remove completed plans and stale agent docs ([48a9b1d](https://github.com/thedavidweng/money/commit/48a9b1d6eabaa8f51e111989d49c822172f7cf36))
* remove old Astro website, point to unified VitePress site ([1e17ca0](https://github.com/thedavidweng/money/commit/1e17ca08c57d9cc60a9345f97a6b5be22b1fc051))
* standardize README badges ([01d6d0f](https://github.com/thedavidweng/money/commit/01d6d0f30680af44386b4a5b074bc7e6f260c3b5))

## [Unreleased]

## [0.3.0] - 2026-06-03

### Added
- SECURITY.md with vulnerability reporting policy and known limitations.
- CHANGELOG.md to track changes across releases.
- SCHEMA.md updated with investment (securities, holdings), liability, budget, and rules table DDL.
- CONTRIBUTING.md expanded with Go version prerequisite, race-detected testing, and release workflow instructions.
- `money doctor` now includes Links and Sync diagnostic sections.
- `money doctor --fix` can remove errored provider items and mark stuck sync runs as interrupted.
- Structured logging (slog) in doctor diagnostics when stderr is a TTY.
- `LatestSyncRuns` and `MarkStuckSyncRunsInterrupted` store methods.

### Fixed
- GETTING_STARTED.md license reference corrected from MIT to Apache 2.0.
- Go version requirement updated to 1.26 across go.mod, README, and documentation.
- README command list updated with cashflow, net-worth, budgets, rules, import, and tx alias commands.
- README architecture section now lists all internal packages.
- README removed unimplemented MX/Finicity provider references.
- Release workflow now runs `go test ./... -race` before GoReleaser.
- ARCHITECTURE.md future features (cleanup, accounts update, --pretty) marked as [Planned].
- Website license references corrected from MIT to Apache 2.0.
- README monarch import description corrected (CSV → data sources).
- Removed dead staticProvider code from providers/registry.go.

### Changed
- GoReleaser config: added auto-changelog, GPG signing, SBOM generation, macOS universal binaries.
- Release workflow: added Syft (SBOM) and GPG key import steps.

## [0.2.0] - 2026-05-17

### Fixed
- GoReleaser post-install xattr hook for macOS quarantine removal.

## [0.1.0] - 2026-05-10

### Added
- Initial release with 23 CLI commands.
- Encrypted SQLite store with Adiantum VFS.
- Plaid and Bridge provider adapters.
- Monarch CSV import source.
- `money setup` guided onboarding with interactive Plaid Dashboard login.
- `money doctor` configuration diagnostics.
- Investments, liabilities, budgets, and rules support.
- E2E test suite with command coverage reporting.
- CI pipeline (Go vet, race-detected tests, multi-platform build).
- GoReleaser-based release automation with Homebrew cask.
- Astro-based project landing page.

[Unreleased]: https://github.com/thedavidweng/money/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/thedavidweng/money/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/thedavidweng/money/releases/tag/v0.1.0
