# 🧩 Contract: Typed Jail Capabilities and SysV IPC

**Feature**: `004-rootless-virtual-networking` |
**Spec**: [spec.md](../spec.md) |
**Plan**: [plan.md](../plan.md)

## 🔐 Closed Capability Allowlist

Phase 4 exposes only canonical, lowercase granular jail capabilities. Each maps
to one FreeBSD 14.5 `jail(8)` parameter rendered with the private `new`
namespace value so a jail cannot see host or other-jail System V IPC keys:

| Canonical capability | Rendered helper jail configuration | Effect |
| :--- | :--- | :--- |
| `sysvshm` | `sysvshm = "new";` | Private System V shared-memory namespace |
| `sysvsem` | `sysvsem = "new";` | Private System V semaphore namespace |
| `sysvmsg` | `sysvmsg = "new";` | Private System V message-queue namespace |

`sysvipc` is a CLI aggregate alias that expands to
`{sysvshm, sysvsem, sysvmsg}` before set operations. It is never persisted,
rendered or sent to the helper as a capability value.

The following are always rejected before mutation and never rendered:
`allow.sysvipc` or any raw `allow.*` parameter, `inherit`, `disable` as a
user-requested value, Linux capability names, arbitrary jail parameters or
key/value strings, wildcard tokens such as `ALL`, mixed-case or blank tokens
and substituting one capability for another. Absent capabilities leave the
FreeBSD jail default (disabled); `--privileged` remains unsupported.

## 🎛️ CLI Semantics

- `--cap-add` and `--cap-drop` are accepted only by `run` and `create` and
  their grouped/shorthand command forms (`jail run`, `jail create`, and the
  shared shorthand commands). `update` and all other commands reject them
  before mutation.
- Flags are repeatable and accept comma-separated tokens. Surrounding ASCII
  whitespace is trimmed; an empty token is invalid.
- Tokens use the exact lowercase vocabulary `sysvshm`, `sysvsem`, `sysvmsg`
  and `sysvipc`; aliases expand to canonical granular capabilities.
- The default capability set is empty. Duplicate tokens are idempotent after
  alias expansion. `--cap-drop` removes resolved capabilities from the set and
  wins over `--cap-add` for the same canonical capability regardless of flag
  order. Dropping a known capability that is absent is accepted with no effect.
- Any invalid, unknown, unsupported, mixed-case, blank, wildcard or
  raw-parameter token fails before creating state, datasets, leases or jail
  configuration.
- Capabilities are immutable after creation. `start` and `restart` reuse the
  persisted canonical set; changing capabilities requires removing and
  recreating the jail.

## 🗃️ State, Migration and Inspection

- T027 establishes the baseline `jails.json` v3 schema. T040 extends that v3
  schema additively with an optional `capabilities` field: a sorted, unique
  array of canonical granular names, omitted or empty when none are enabled.
- Validation rejects aliases (`sysvipc`), duplicates, non-canonical ordering,
  unknown values, `inherit`, raw parameters and control characters. Existing
  v3 records without the field and v2 records migrated to v3 default to empty.
- Start/restart validate and reapply persisted capabilities; failed validation
  or rendering fails before host mutation and preserves prior state. Removal
  discards capability state with the jail record and helper-owned config.
- Structured jail inspection exposes `capabilities` as a sorted canonical
  array in JSON and template output, with deterministic ordering and an empty
  array when none are enabled.

## 🛡️ Helper Policy, Protocol and Audit

Root-owned `potter.yaml` adds `policy.allowed_capabilities`, a list of
canonical granular capability names defaulting to `sysvshm`, `sysvsem` and
`sysvmsg`. An explicit empty list denies all capabilities; aggregate
`sysvipc`, duplicates and unknown values fail policy loading at helper
startup. Root administrators may remove entries to deny a capability on the
host; user configuration cannot override the policy.

The existing typed `jail.start` helper operation accepts only the closed
canonical capability fields; no new raw-parameter operation is added.
Malformed or non-canonical fields map to `invalid_argument`; a canonical
capability excluded by policy maps to `unauthorized`; both fail before host
mutation. The helper renders the canonical `new` parameters itself and never
accepts caller-supplied parameter names or values. Audit records include the
canonical capability names and outcome in bounded detail, without raw
parameters or secrets. Internal allowances such as `reserved_ports` remain
separate from the user-requested capability surface.

## 🔒 Security Guidance and Verification

FreeBSD 14.5 marks `allow.sysvipc` deprecated because it is equivalent to
setting `sysvmsg`, `sysvsem` and `sysvshm` all to `inherit`; `inherit` makes
all host System V IPC objects visible to the jail. Phase 4 never offers
`inherit` to ordinary operators and never renders `allow.sysvipc`. With
`new`, each jail has its own key namespace and cannot see host or other-jail
keys; the host/parent administrator can still observe or manage the jail's
objects and must monitor kernel IPC resource use.

Verification uses a deterministic in-repo System V shared-memory/semaphore
fixture in FreeBSD 14.5 E2E: a default jail fails with `Function not
implemented`/`ENOSYS`, approved capabilities succeed, host and other-jail keys
remain invisible, policy denial and invalid input fail before mutation, state
and inspect output survive stop/start/restart, and teardown leaves no jail,
mount, volume, address, config or process residue. PostgreSQL 16 initialisation
and PostGIS availability are recorded as clean-host or pinned-package evidence
rather than a network-dependent CI prerequisite.
