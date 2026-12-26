# Watchtower 2026 modernization and simplification plan

> **TL;DR:** Apply the verified 2026 modernization baseline with Go 1.27 as the settled minimum version, migrate to `robfig/cron/v3`, add Ubuntu PR CI gates for the AGENTS.md checks, remove the verified behavior-preserving duplication and dead code, fix the high-impact Docker, registry, lifecycle, API, metrics, and reporting defects, and retire legacy notifier paths while keeping the generic shoutrrr `--notification-url` path. All decisions are settled; no product questions remain.
> **Door:** One-way - Go 1.27 becomes the compatibility floor and legacy notifier removal drops those options; each slice remains independently revertible.
> **Task:** `watchtower-2026-modernization` on `feat/watchtower-2026-modernization`

## Goals

- G1: Establish a trustworthy Go 1.27+ build, test, and release baseline with current direct dependencies, Ubuntu PR CI gates for AGENTS.md checks, consistent Go 1.27 patch tooling, release-tagged action pins, and a v3 cron scheduler preserving six-field schedules.
- G2: Remove verified dead state, duplication, unreachable code, and redundant locals without changing observable behavior.
- G3: Make the Docker and registry update path correct, bounded, and observable: auth encoding, fixed request timeouts and context propagation, pull-stream errors, single-start exec with enforced timeout, reference parsing, and container edge safety.
- G4: Make process lifecycle, HTTP API, metrics, notifications, and lifecycle hooks safe under shutdown, concurrency, malformed input, and error conditions.
- G5: Make reports, filters, secret loading, flag precedence, and generic notification behavior truthful and explicit, and remove legacy notification notifier paths and TLS-skip options.
- G6: Lock the changes down with deterministic tests, race checks, goroutine-lifecycle verification, and the repository's documented local checks.

## Behavior, States & Edge Cases

| State / Case | Trigger / Condition | Expected Behavior |
|---|---|---|
| Process success shutdown | SIGINT or SIGTERM while scheduler/API is running | Stop accepting work, wait for active update, flush/close notifier, shut down HTTP server, exit 0 |
| Process hard failure | Startup/config error, Docker list failure, dependency-sort failure | Surface error, clean up managed resources, exit nonzero |
| Run-once completed scan | Scan completes and report is produced | Exit 0 even if some container updates failed; hard errors during the scan exit nonzero |
| Startup readiness | Docker socket starting slowly or unavailable | Bounded Docker ping/retry replaces the fixed sleep; `--health-check` performs a bounded Docker and enabled-API readiness probe |
| HTTP API request | Missing/bad token, oversize/broken body, update already running, request cancelled while waiting | 401 for auth failure, explicit 4xx on body failure, context-aware lock wait/skip behavior; fixed server timeouts and 1 MiB body limit; shutdown drains/closes cleanly |
| Metrics initialization / shutdown | Concurrent first `Default`/`RegisterScan` calls; application or test teardown | Exactly one handler created with no duplicate registration panic; handler terminates on close/cancel and is waited for |
| Registry auth | URL-safe base64 JSON auth config, malformed auth, identity-token-only config | Decode URL-safe payload correctly, convert valid credentials to HTTP Basic, return clear error for malformed input; never pass an opaque JSON blob as a credential |
| Registry request | Stalled token/digest endpoint, non-2xx bearer response, empty token, oversized body | Request bounded by fixed 30s overall timeout/context; non-2xx/empty token returns descriptive error; token body bounded to 1 MiB |
| Image pull decision | Digest-pinned ref, HEAD digest matches, HEAD fails, pull stream reports JSON error | Pinned refs skip unnecessary HEAD/pull work; matching digest skips pull; HEAD failure keeps existing pull fallback; JSON error in pull stream returns an error |
| Exec lifecycle | Pre/post-update hook succeeds, exits 75, exits nonzero, hangs past timeout | Exec starts exactly once, hijacked response closes on every path, existing per-container timeout bounds command and output read, exit 75 returns skip update, other nonzero returns failure |
| Container reconstruction | Nil image config, malformed/slash-less links, zero/negative stop timeout, image `STOPSIGNAL` | No panic; invalid inputs return bounded errors or safe skips; timeout distinguishes stopped/removed from expired; stop signal falls back to container/image configuration before default SIGTERM |
| Report classification | Fresh container, stale container, skipped stale container, failed linked restart | Skipped and Failed states are never overwritten by Fresh/Updated classification; errors remain visible; Fresh only means unchanged and not skipped/failed |
| Secret file loading | Missing flag definition, unreadable file, scanner error/overlong line, slice vs scalar secret | Return error, never panic, never silently truncate or replace a secret with empty input |
| Generic notification template | Template execution fails with no output or partial output, notifier closed without hook, double close | Surface error synchronously without sending partial output; no fatal exit from goroutine; close is safe and idempotent |
| Legacy notification option | Old email, Slack, MSTeams, Gotify, or TLS-skip flags/env used | Legacy paths and TLS-skip options are removed; startup/docs give clear migration guidance to generic `--notification-url`; generic shoutrrr `--notification-url` path and generic notification settings continue working |

## Design & Key Decisions

| Area / Decision | Choice | Why (Trade-off) |
|---|---|---|
| Go minimum version | Settled: Go 1.27 minimum (`go 1.27.0` directive); pin current 1.27 patch toolchain (1.27.5) for local/CI/Docker reproducibility | Keeps the agreed language floor while avoiding security/bug drift between CI and shipped images; `stdversion` vet prevents accidental newer stdlib use |
| Direct dependencies and cron | Update `ginkgo` and `gomega` through `go get`/`go mod tidy`; migrate to `github.com/robfig/cron/v3` now with `cron.WithSeconds()` to preserve six-field schedules; keep shoutrrr for generic notification URLs | Fixes stale direct test dependencies and the old cron major; schedule compatibility tests and docs updates are required |
| CI gates | Add Ubuntu PR-triggered workflow running gofmt, `go fix -diff`, vet, golangci-lint, race/shuffle tests, tidy diff, and build; pin actions to tagged release SHAs; no CodeQL and no CI `govulncheck` gate | Matches the AGENTS.md checks and the agreed Ubuntu-only scope; `govulncheck` stays a local check and CodeQL is not restored |
| Simplification ordering | Land G2 as behavior-preserving commits before behavior-changing fixes | Makes regressions attributable and keeps review small; candidate 7 (`HijackedResponse.Close`) stays refuted because the method returns no error |
| Legacy notifier retirement | Remove legacy notifier implementations, flags/env, TLS-skip options, `ConvertibleNotifier`/legacy conversion, `notify-upgrade`, and legacy docs; keep generic shoutrrr `--notification-url` path and generic notification settings | Removes ignored/unsafe/deprecated options without discarding the working generic notifier; users can migrate old configs to shoutrrr URLs |
| Public API changes | Allowed in one consolidated commit: remove unused `GetURL` command parameter, return errors from constructors/API, expose API shutdown | The fork can adopt the AGENTS.md error contract cleanly instead of carrying compatibility shims; keep the API breakage isolated for review |
| Error and exit ownership | Library/command functions return errors; only `main` maps failures to process exit; command lifecycle accepts context/signal input for testing | Satisfies AGENTS.md, makes exit codes testable, and enables clean cancellation |
| Timeout and network defaults | Fixed, non-configurable defaults: registry HTTP 30s overall (token body 1 MiB, dial/TLS/header bounds within); Docker control/metadata 30s per call; image pull stream 15m; HTTP API `ReadHeaderTimeout` 10s, `ReadTimeout` 30s, `IdleTimeout` 60s, update body 1 MiB; lifecycle hooks use existing per-container timeout labels across execution and output read | Bounds stalled outbound and inbound paths without adding new flag surface; long image pulls receive a separate generous stream bound; no user-configurable timeout flags are added |
| Auth and credential resolution | Decode URL-safe base64 in auth transformation, propagate decode/JSON errors, validate bearer status/token/body size, use docker/cli's server-aware credential lookup | Fixes silent mis-encoded Basic auth and helper failures; aligns with Docker CLI credential behavior |
| Pull and exec contracts | Consume image-pull stream via `Wait`/`JSONMessages`; start exec once through attach, close immediately, create timeout context before attach/read using the lifecycle label timeout, and keep exit-code mapping | Moby's client starts exec inside attach and reports pull failures inside JSON messages; source confirms daemon rejects double start |
| Server, metrics, notifier lifecycle | Keep `:8080` and harden with own mux, explicit HTTP server timeouts/shutdown, and bounded update requests; `sync.Once` metrics with close/wait; generic notifier close is idempotent and template errors are synchronous | Removes global mux collisions, Slowloris exposure, goroutine leaks, and process exit from goroutines without adding listen-address configuration now |
| Readiness and health check | Replace fixed sleep with bounded Docker ping/retry; `--health-check` performs a bounded Docker and enabled-API readiness probe | Detects an unavailable Docker socket or failed API listener instead of a one-second startup delay or config-only check |
| Reporting contract | Skipped/Failed states take precedence over Fresh/Updated; mark for update only eligible containers | Makes notifications and porcelain output match what actually happened |
| Error-contract cleanup | Convert non-main fatal exits and bare assertions in touched production/test code to returned errors/checked assertions | Matches repository standards and makes failure paths testable while using the approved consolidated API changes |
| Filter performance | Leave `FilterByNames` regex behavior unchanged for now | No current performance issue; avoids unrelated behavioral/timing work |

## Build Sequence

1. **Baseline and CI slice (G1):** Keep `go 1.27.0` as the minimum, pin Go 1.27.5 toolchain/Docker builder, update direct test dependencies through Go tooling, add Ubuntu PR CI gates and release-tagged action pins. Verify all gates locally and in the workflow.
2. **Cron v3 migration slice (G1):** Migrate to `github.com/robfig/cron/v3` with `WithSeconds()`, adapt scheduler stop/entry handling, update schedule docs, and verify six-field and `@every` compatibility.
3. **Behavior-preserving simplify slice (G2):** Apply the confirmed candidates only (dead state, timeout helper, cleanup helper, dead branch, unreachable return, hex formatting, redundant local, update-handler lock consolidation, mock lookup, email dead field). Add focused preservation tests; only the approved consolidated API changes may alter exported signatures.
4. **Registry, pull, and Docker correctness slice (G3):** Fix auth transformation/credential lookup, fixed timeouts/context, pull-stream errors, single-start exec with timeout/close, reference parsing, container reconstruction/shutdown safety, readiness ping/health check, API negotiation ordering, sorter correctness, and cgroup matching.
5. **Runtime, API, metrics, and generic notification hardening slice (G4):** Establish command error/exit contract, graceful shutdown and notifier flush, own-mux HTTP server with fixed timeouts/shutdown/body limits, race-safe metrics lifecycle, generic notifier template/close safety, startup ordering, and lifecycle/rename error propagation.
6. **Reporting, filters, secrets, flags, and legacy notifier removal slice (G5):** Fix report state precedence and Progress safety, Slack-less legacy removal, filter edge cases, secret loading errors, flag/env override semantics, template JSON error propagation, and remove legacy notifier/TLS-skip/`notify-upgrade` code and docs.
7. **Final verification and docs (G6):** Update all user docs for removed/changed flags and behavior, run full verification including race and goroutine-leak checks, and confirm the repository checks pass.

## Test Seams

- **Actions/report seam:** `actions.Update` with the existing mock container/progress seam. Catches report-state precedence, cleanup bookkeeping/order, rename errors, and lifecycle error propagation; misses real Docker daemon behavior. Prior art: existing Ginkgo actions tests and mocks.
- **Docker client HTTP seam:** Extend existing `ghttp`/`httptest` tests around `dockerClient` with a hijack-capable test server for attach success/timeout and streamed pull responses. Catches duplicate exec start, hijack close leaks, timeout enforcement, pull JSON errors, API negotiation order, stop-timeout/stop-signal behavior, and readiness ping; misses real daemon-specific exec termination and image-store differences. Prior art: existing `pkg/container` client tests.
- **Registry HTTP seam:** `httptest.Server` with TLS, slow/hanging handlers, malformed auth payloads, and bearer error responses. Catches URL-safe auth decoding, status/token validation, timeout/context cancellation, and digest request behavior; misses third-party registry quirks. Prior art: existing registry auth/digest/trust suites.
- **Command/runtime seam:** Refactor command execution to accept context/signal input and return errors/exit codes, then test scheduler shutdown, run-once errors, API shutdown, health-check readiness, and generic notifier flushing with injected fakes/listeners. Catches exit-code mapping, resource cleanup, and signal-path behavior; misses real OS signal delivery unless supplemented by a subprocess test. Prior art: command package has no tests; use Go `testing` plus existing fakes/mock clients.
- **API and metrics lifecycle seam:** Exercise `API` on an ephemeral listener with real `httptest` requests and concurrent `metrics.Default`/`RegisterScan`/`Close` calls under `-race`. Catches duplicate mux registration, timeout configuration, body limits, graceful shutdown, and goroutine lifecycle; misses network-level Slowloris timing unless explicitly asserted through server configuration.
- **Notifier/template seam:** Existing generic notifier/template tests with fake router and template errors, plus concurrent log-fire/close tests under `-race`; add removal checks that legacy flags/env/commands no longer exist while `--notification-url` still works. Catches fatal-in-goroutine, partial sends, close deadlock/idempotence, entry races, and accidental legacy wiring; misses delivery behavior of each external notification service.
- **Pure unit seams:** Existing table/Ginkgo tests for filters, sorter, container helpers, session report/progress, cgroup ID, flag secret loading, and Slack removal/retirement checks where applicable. Catch boundary and malformed-input behavior quickly; miss integration transport behavior.
- **CI/workflow check:** Run the same gate commands in CI and locally; catches drift between documented checks and automation; misses external service outage behavior unless job retries/timeouts are configured.

## Rules and Scaling Limits

- Minimum Go version is 1.27: no stdlib or language features newer than the `go` directive; current patch 1.27.5 toolchain is used for building/testing/publishing.
- Edit dependencies only through `go get`, `go mod tidy`, and `go mod verify`; no hand-edited module files and no new third-party libraries without an explicit decision.
- Handle every error explicitly; no `_` error discard, no bare type assertion, no `panic`, `log.Fatal`, or `os.Exit` outside `main`; every goroutine has a cancellation/close condition and a waiter.
- Propagate context and deadlines through Docker, registry, HTTP, and lifecycle operations; use the fixed timeout defaults; bound all external response bodies and HTTP request bodies; never log credentials or tokens.
- Preserve existing container stop/restart ordering and `stoppedImages`/cleanup eligibility semantics while extracting helpers.
- Keep behavior-preserving simplification changes separate from behavior-changing fixes; exported API breaks are consolidated into one approved change.
- Update user docs whenever a command, flag, exit code, schedule format, or notification behavior changes; keep startup/notification output truthful for metrics-only APIs.
- Local `govulncheck` may be run as an optional repository check; CodeQL and CI `govulncheck` gating are intentionally not part of this plan.
- `FilterByNames` regex compilation remains unchanged unless a future performance need is demonstrated.

## Checks

- [ ] C1 (G1) Minimum Go version is 1.27 (`go 1.27.0`) and local/CI/Docker toolchains resolve to current Go 1.27.5; `go test` passes the standard-version vet check without using newer stdlib APIs.
- [ ] C2 (G1) A PR-triggered Ubuntu workflow runs and passes gofmt check, `go fix -diff`, vet, golangci-lint (current version), race/shuffle tests, tidy diff, and build; no CodeQL or CI `govulncheck` gate is added.
- [ ] C3 (G1) Direct test dependencies are updated through Go tooling to current compatible releases; `go mod verify` passes and `robfig/cron` is migrated to v3 with `WithSeconds()` preserving six-field and `@every` schedules in tests and docs.
- [ ] C4 (G1) Docker builder/runtime bases are current and consistent with Go 1.27.5; all workflow action pins resolve to tagged releases, not post-release master commits.
- [ ] C5 (G2) Dead state, dead branch, unreachable return, redundant locals, hex formatting, mock map lookup, and update-lock duplication are removed; the existing suite remains unchanged and passes.
- [ ] C6 (G2) Shared timeout parsing preserves behavior for empty, invalid, numeric, zero, and negative label values.
- [ ] C7 (G2) Shared stale-image cleanup bookkeeping preserves rolling reverse order, non-rolling stop-all/restart-sorted order, `stoppedImages` guard, stale-only eligibility, and `Cleanup` gating.
- [ ] C8 (G2) Consolidated update-handler lock path preserves blocking-with-images, nonblocking-without-images busy skip, and single run behavior; refactored mock filtering returns the same container set.
- [ ] C9 (G3) URL-safe auth configs decode correctly, malformed auth returns an error, valid credentials with `-`/`_` produce correct Basic auth, and `CompareDigest` propagates auth errors instead of passing opaque JSON credentials.
- [ ] C10 (G3) Token challenge, bearer token, digest HEAD, and pull comparison requests honor the fixed timeout and context cancellation; a stalled/slow registry returns an error within the bound without a goroutine or connection leak, and token bodies are bounded.
- [ ] C11 (G3) Image pull consumes the stream for completion/errors; a daemon JSON error message surfaces as an error, while successful pulls close the response and preserve the digest-match skip path; pull stream uses the fixed 15m bound.
- [ ] C12 (G3) Exec command starts exactly once through the chosen start path, closes the hijacked response on every outcome, enforces the existing per-container timeout across command/output read, and maps exit 0, 75, nonzero, and timeout correctly.
- [ ] C13 (G3) Docker client operations propagate bounded contexts (fixed 30s control/metadata bound), and version-gated network logic ensures API negotiation before branching; existing negotiation tests plus an old-daemon first-call test pass.
- [ ] C14 (G3) Image name resolution adds `:latest` only for untagged refs and handles registry ports, IPv6/registry authorities, and digest refs; digest-pinned images are rejected as pinned without noisy HEAD warnings.
- [ ] C15 (G3) Container config/link/timeout edge cases do not panic; nil image config is guarded, malformed links are rejected/skipped, stop timeout distinguishes expiration from stop/removal and handles zero/negative values, and stop signal falls back to container/image configuration.
- [ ] C16 (G3) Timestamp sorter parses both operands independently with deterministic invalid-time fallback, and dependency sorter lookup misses no longer remove index 0; tests cover mixed/invalid timestamps and lookup misses.
- [ ] C17 (G3) Registry bearer handling rejects non-2xx/empty token and bounds body reads, registry address helper errors are propagated, and credential lookup propagates helper errors and honors per-registry `credHelpers`/`DOCKER_AUTH_CONFIG`.
- [ ] C18 (G3) Cgroup ID matching accepts only hex characters and recognizes systemd scope paths (`docker-<id>.scope`) while rejecting non-matching paths.
- [ ] C19 (G4) Clean SIGINT/SIGTERM exits 0 after scheduler stop, update wait, notifier close, and API shutdown; startup/list/update hard errors exit nonzero; Docker readiness uses bounded ping/retry and `--health-check` performs a bounded Docker and enabled-API readiness probe.
- [ ] C20 (G4) Generic notifier close is safe without `AddLogHook`, idempotent, waits for pending sends, and template errors are synchronous without partial sends or fatal exits from goroutines; concurrent fire/close is race-free.
- [ ] C21 (G4) HTTP API keeps `:8080`, uses its own mux and fixed server timeouts (read-header 10s, read 30s, idle 60s), returns listen errors, shuts down gracefully, bounds/drains request bodies with explicit statuses at 1 MiB, honors request context while waiting for update lock, and preserves busy-skip behavior.
- [ ] C22 (G4) Metrics initialization is race-free with exactly one registration; `Close` stops and waits for the handler goroutine; concurrent `RegisterScan` and API initialization pass under `-race`.
- [ ] C23 (G4) Startup API and startup notification ordering cannot race or drop the startup message when periodic polls are enabled.
- [ ] C24 (G4) Lifecycle pre/post check container-list failures are surfaced/logged, and watchtower container rename failure is returned as a failed update instead of success.
- [ ] C25 (G5) Skipped and failed containers remain Skipped/Failed even when image IDs match or containers are marked for update; Fresh is only unchanged successful scans; Progress unknown IDs do not panic; existing tests encoding old misclassification are updated.
- [ ] C27 (G5) Filters handle empty names, digest image refs, nil/empty image semantics, and scope "none" descriptions safely; `FilterByNames` regex compilation behavior remains unchanged.
- [ ] C28 (G5) Secret-file loading returns errors for missing flags, unreadable files, scanner errors/overlong lines, and close failures without panic or truncated secrets.
- [ ] C29 (G5) Explicit false/empty Docker flags override truthy/non-empty environment values as intended, with flag/env precedence tests.
- [ ] C30 (G5) Legacy notifier removal is complete: old email/Slack/MSTeams/Gotify flags/env, TLS-skip options, legacy conversion code, `notify-upgrade`, and legacy docs/tests are removed with migration guidance; generic shoutrrr `--notification-url`, templates, levels, reporting, stdout, hostname, and delay settings still work with tests.
- [ ] C31 (G5) Template JSON errors propagate rather than becoming ordinary notification text, and generic notification templates/tests remain compatible after legacy removal.
- [ ] C32 (G6) Touched production packages contain no non-main fatal/exit/panic paths, bare assertions, or unchecked goroutine spawns; test mock helper formatting/JSON/assertion defects are fixed.
- [ ] C33 (G6) Final full verification passes: gofmt, `go fix -diff`, vet, golangci-lint, tidy diff, build, full tests, race/shuffle tests, goroutine-leak checks, and docs updated for all changed behavior; optional local `govulncheck` behavior is documented.

## Out of Scope

- Migrating existing JSON handling to `encoding/json/v2`, adopting generic methods, stdlib UUID, SIMD, or other Go 1.27 features not required by a defect.
- Changing the supported Docker Engine compatibility floor, removing the pre-1.44 network flow, or targeting Engine 30/API 1.58.
- Replacing shoutrrr, logrus, viper, or cobra; adding notification service integrations; restoring legacy notification notifiers or TLS-skip options; rebuilding template preview/docs tooling.
- New HTTP API functionality beyond hardening and the chosen fixed settings; configurable listen address/port is deferred.
- Making timeout/body-limit values configurable through CLI or environment flags.
- Precompiling `FilterByNames` regexes or other performance rewrites without a demonstrated need.
- Restoring removed docs site tooling, preview command tooling, or release publishing infrastructure beyond the PR CI gates listed above.
- Restoring CodeQL or adding `govulncheck` as a blocking CI gate; broad coverage-service changes and unrelated code style sweeps outside touched areas.
