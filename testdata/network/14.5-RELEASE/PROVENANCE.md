# 🧾 Network Fixtures

**Release:** 14.5-RELEASE
**Architecture:** amd64
**Captured:** 2026-12-13T08:20:42Z
**Source:** vmactions FreeBSD guest

## 📄 Files

| File | Records |
| :--- | :--- |
| `pfctl-sa.txt` | `pfctl -sA` with the test anchor loaded |
| `pfctl-sr.txt` | `pfctl -a harry-potter/fixture -sr` |
| `pfctl-sn.txt` | `pfctl -P -a harry-potter/fixture/redirects -sn` |
| `pfctl-anchor-missing.txt` | `pfctl -a harry-potter/fixture/missing -sA` stderr |
| `pfctl-anchor-missing.exit` | exit status of the missing-anchor `-sA` call |
| `pfctl-missing-sn.txt` | `pfctl -P -a harry-potter/fixture/missing -sn` stderr |
| `pfctl-missing-sn.exit` | exit status of the missing-anchor `-sn` call |
| `pfctl-missing-flush.txt` | `pfctl -a harry-potter/fixture/missing -F all` stderr |
| `pfctl-missing-flush.exit` | exit status of the missing-anchor `-F all` call |
| `pfctl-syntax-error.txt` | `pfctl -a harry-potter/fixture/syntax -f -` stderr for an invalid rule |
| `pfctl-syntax-error.exit` | exit status of the invalid-rule load |
