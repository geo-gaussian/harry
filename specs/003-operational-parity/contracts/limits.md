# ⚖️ Resource-Limit Contract: Phase 3 — Operational Parity

**Feature**: `003-operational-parity` | **Spec**: `../spec.md` | **Plan**: `../plan.md` | **Data model**: `../data-model.md`

## 🎯 Supported Limits

Phase 3 supports validated CPU count (`--cpus`), CPU set (`--cpuset-cpus`),
memory (`-m/--memory`), swap (`--memory-swap`) and process count
(`--pids-limit`) through `rctl(8)` and/or jail parameters where the host
provides the capability. Values use Docker-compatible forms: positive decimal
CPU count, CPU-set list/ranges accepted by the host, memory/swap quantities
with binary/decimal suffix forms (`b`, `k`, `m`, `g`, etc.), and positive
integer process counts. Zero and negative values are rejected before mutation.

## 🔎 Validation and Normalization

Validation is pure and runs before clone creation/start/update mutation:

- malformed units, overflow, negative values, invalid CPU sets, conflicting
  values and unsupported host controls return explicit errors naming the field;
- accepted values are normalized to canonical decimal/quantity strings and
  stored as requested values;
- unsupported host controls fail explicitly; no limit is silently ignored or
  approximated without reporting;
- all supplied fields of an invocation are validated before any change; a
  failure leaves previously applied limits untouched.

## 🛠️ Applying and Updating

- `create`/`run` apply validated limits while creating/starting the jail; if
  application fails, the jail is left in a failed/cleaned state with no
  unrecorded host limit rules and an event records the failure.
- `update [OPTIONS] JAIL...` validates every supplied value for each target
  first, then updates running/eligible jails through the controller adapter.
  On a per-jail failure, previously applied limits are restored where possible
  and the error reports the failed field/target; successful fields/targets are
  reported. `--restart` is validated and persisted as a restart policy under the
  same validation contract; it does not create an automatic restart process in
  Phase 3.
- `restart`/`start` preserve configured limits and reapply them when a jail is
  recreated/started from persisted state; host reconciliation compares applied
  versus requested state and reports/fixes drift without fabricating success.
- `rm`/`prune` clear every limit record and host controller rule owned by the
  removed jail; cleanup failures are joined with the removal error.

## 📊 Inspection and Output

Inspection and listing include requested limit fields (`cpus`, `cpuset_cpus`,
`memory`, `memory_swap`, `pids_limit`) and applied limit values/availability.
Structured output uses the shared record field names and redaction rules.
Unavailable statistics/controller data are explicit; a stopped jail may show
requested values with applied status unavailable.

## 🧪 Test Obligations

Pure validation tables cover every suffix, boundary, invalid/unsupported value,
CPU-set parsing and conflicting fields. Fake controller tests cover apply,
partial-failure rollback, update all-or-nothing validation, clear/idempotence
and error joining. E2E covers running-jail `update`, limit observation,
invalid update preservation, removal cleanup and host controller failure on a
supported FreeBSD guest.
