# 🧾 Synthetic Fixture Provenance

**Condition:** crafted `pfctl -sA` and `netstat -rn` output for the network
adapter tests
**Architecture:** not applicable
**Source:** crafted by hand from the documented FreeBSD output shapes
**Captured:** 2026-12-13

## 📄 Files

| File | Records |
| :--- | :--- |
| `anchor-present.txt` | `pfctl -sA` with the base anchor and one child |
| `anchor-child.txt` | `pfctl -sA` with only a child anchor |
| `anchor-absent.txt` | `pfctl -sA` without the configured anchor |
| `pf-disabled.txt` | `pfctl -sA` with `/dev/pf` missing |
| `pf-not-enabled.txt` | `pfctl -sA` with pf disabled |
| `pf-failure.txt` | `pfctl -sA` failing for an unrelated reason (device not configured) |
| `netstat-routes.txt` | `netstat -rn -f inet -n` with a default, loopback, LAN and block route |

The pinned-release set under `testdata/network/14.5-RELEASE/` records the
normal host through `scripts/capture-fixtures.sh`; these synthetic files cover
the missing and disabled cases a healthy host cannot produce.
