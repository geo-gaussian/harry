# 🗃️ Golden-Fixture Test Data

`testdata/` holds read-only golden fixtures replayed by adapter tests. Fixtures
are captured from a real FreeBSD host, never generated during `go test`.

## 📂 Layout

```text
testdata/
├── host/
│   ├── 14.5-RELEASE/         # version-probe output from the pinned release
│   └── synthetic/            # crafted version-probe cases
├── image/
│   └── 14.5-RELEASE/
│       ├── amd64/MANIFEST    # official release index and base.txz checksum
│       ├── amd64/base-subset.tar  # real entries replayed by the extractor
│       └── arm64/MANIFEST
├── zfs/
│   └── 14.5-RELEASE/         # zfs -H -p list and a not-found error
├── jail/
│   ├── 14.5-RELEASE/         # jls output and jail error messages
│   └── synthetic/            # crafted privilege error
└── network/
    └── 14.5-RELEASE/         # pfctl listings, error messages and exit statuses
```

Each adapter owns one directory. The pinned-release directory is named after the
exact `freebsd-version` output, for example `14.5-RELEASE`. Synthetic cases
live under `<adapter>/synthetic/` and record the condition they simulate, such as
a pending reboot or an unsupported release.

Name each file after the command and the output shape, for example
`zfs-list.txt`, `jls.json` or `pfctl-sa.txt`. Keep one file per recorded output
so a changed command produces a reviewable diff. An error capture pairs the
stderr file (`pfctl-syntax-error.txt`, `jls-missing.txt`) with an `.exit` file
recording the command's status.

## 🧾 Provenance

Every fixture set carries a `PROVENANCE.md` beside the fixtures. It must state:

| Field | Contents |
| :--- | :--- |
| **Release** | The exact `freebsd-version` output, including the patch level |
| **Architecture** | The `uname -m` output |
| **Captured** | The UTC date and time of capture |
| **Source** | `vmactions` guest, bhyve guest or direct host run |
| **Commands** | The exact commands that produced each fixture file |
| **Files** | One line per fixture naming the command and the output it records |

Synthetic sets replace **Release**, **Architecture** and **Source** with the
condition being simulated and how the fixture was crafted.

## 🔄 Refreshing

1. Confirm the host or guest runs the pinned release, `14.5-RELEASE` with its
   current patch level (`14.5-RELEASE-p5` on the reference host).
2. Run the recorded commands on the test host or in the isolated guest.
3. Replace the fixture files and update the same set's `PROVENANCE.md` in one
   reviewed change.
4. Run `make test` and the E2E suite. E2E is the source of truth: a unit test
   that passes while E2E fails is a defect in the unit test.

A fixture refresh is never mixed with a behaviour change. Reviewers compare the
new output with the old to see exactly which host interface moved.

## 🔒 Read-Only Rule

Tests only read `testdata/`. A test that writes a fixture, regenerates it or
depends on the order of another test is a defect. Use `t.TempDir()` for any
scratch output.
