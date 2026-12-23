# 🧾 Synthetic Fixture Provenance

**Condition:** crafted zfs(8) error messages for the classification table
**Architecture:** not applicable
**Source:** crafted by hand from the messages documented in `zfs(8)` and the
FreeBSD base system
**Captured:** 2026-12-11

## 📄 Files

| File | Records |
| :--- | :--- |
| `not-found.txt` | `zfs list` on a missing dataset: `dataset does not exist` |
| `no-such-dataset.txt` | `zfs list` on a missing dataset: `no such dataset` |
| `busy.txt` | `zfs destroy` on a busy dataset |
| `exists.txt` | `zfs create` on an existing dataset |
| `permission.txt` | `zfs list` without permission |
| `unexpected.txt` | an error outside the classification table |
| `zfs-snapshots.txt` | `zfs list -H -p -o name -t snapshot -d 1` on a dataset with one snapshot |
| `zfs-diff.txt` | `zfs diff -H` add, remove, modify, rename, link-change and escaped paths |

These fixtures are synthetic. The pinned-release set under
`testdata/zfs/14.5-RELEASE/` records the real `dataset does not exist` message
through `scripts/capture-fixtures.sh`; the other classes remain crafted until a
capture proves them.
