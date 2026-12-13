# 🧾 Jail Fixtures

**Release:** 14.5-RELEASE
**Architecture:** amd64
**Captured:** 2026-12-13T09:44:00Z
**Source:** vmactions FreeBSD guest

## 📄 Files

| File | Records |
| :--- | :--- |
| `jls.json` | `jls --libxo=json` with a minimal persistent jail |
| `jail-exists.txt` | `jail -c` reusing the running jail name |
| `jail-exists.exit` | exit status of the duplicate-name create |
| `jls-missing.txt` | `jls --libxo=json -j hp-missing` stderr |
| `jls-missing.exit` | exit status of the missing-JID lookup |
| `jail-remove-missing.txt` | `jail -r hp-missing` stderr |
| `jail-remove-missing.exit` | exit status of the missing-jail removal |
| `jexec-missing.txt` | `jexec hp-missing /bin/sh -c "exit 0"` stderr |
| `jexec-missing.exit` | exit status of the missing-jail exec |
