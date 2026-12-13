# 🧾 Synthetic Fixture Provenance

**Condition:** crafted jail(8) permission error for the classification table
**Architecture:** not applicable
**Source:** crafted by hand from the documented `jail_set(2)` and
`jail_attach(2)` privilege errors
**Captured:** 2026-12-13

## 📄 Files

| File | Records |
| :--- | :--- |
| `permission-denied.txt` | `jail -c` without super-user privilege: `jail_set: Operation not permitted` |

The pinned-release set under `testdata/jail/14.5-RELEASE/` records the real
duplicate-name, missing-jail and `jls`/`jexec` messages through
`scripts/capture-fixtures.sh`; this synthetic file covers the privilege case a
root capture cannot produce.
