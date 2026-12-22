# 🧩 Internal Contracts: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: [../spec.md](../spec.md) | **Plan**: [../plan.md](../plan.md)

## 🧱 Package Boundaries
- `internal/format`: typed record rendering for table, JSON and Go-template output; no host I/O; `Render(records, mode, output)` returns explicit invalid-format/write errors before mutation.
- `internal/observe`: log capture/reader, event reader, stats/system df/info host-query services behind `CommandRunner`; no background goroutine/daemon; returns explicit unavailable fields and cancellation errors.
- `internal/volume`: volume records, ZFS dataset/mountpoint adapter and nullfs mount/unmount; validates paths/references, resolves explicit/inherited/image mounts, protects references and returns cleanup joins.
- `internal/limits`: pure parsing/validation and an adapter over `rctl`/jail-parameter commands; `Apply/Update/Clear` returns applied values and rolls back/reports partial failures.
- `internal/jailimage`: `Commit`, `Diff`, `Export`, `Import` services using existing state/ZFS/layer publication and safe archive validation; `--change` accepts only validated metadata directives; no partial tag publication.
- `internal/lifecycle`: extended lifecycle operations (`Create`, `Start`, `Restart`, `Rename`, `Pause`, `Unpause`, `Kill`, `CP`, `Wait`, `Attach`, `Top`, `Prune`, `Stop`) using existing lock/state/seams; all host interactions go through `runner`/jail/ZFS/network adapters.
- `internal/build`: progress event types emitted through `Options.Progress` before/after each plan, cache decision, warning and step; progress emission cannot alter build success/failure; redacted `SafeSummary` reused.
- `internal/jailfile`, `internal/state`, `internal/jail`, `internal/image`: extend existing types/parser/schema/adapter functions without duplicating Phase 1/2 contracts.

## 🔌 Required Seams
- Extend `zfs.Manager`/repository adapters with volume dataset create/destroy/mountpoint lookup and snapshot/rename helpers; all command arguments passed as slices, never shell strings.
- Extend `jail` adapter for create/start/pause/unpause/rename/attach/top/cp/commit snapshots and signal delivery; keep `osExecRunner` the only real command executor.
- Add state `LoadVolumes`/`SaveVolumes` and public validation helpers; update fake stores in package tests.
- Define narrow interfaces in new packages for unit tests; no new third-party dependencies, daemon, database or cgo.
- `internal/build` progress writer must be concurrency-safe for current serial steps and handle nil/closed writer errors without masking build errors.
