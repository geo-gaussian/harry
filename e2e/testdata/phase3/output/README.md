<!-- cspell:ignore tailfail chatter -->

# 🧪 Live Build RUN Output Fixtures

`run/entrypoint.sh` drives deterministic timed stdout/stderr, redaction,
sanitisation, bounds, failure, terminal-tail and interruption E2E scenarios
through the unprivileged helper workflow. The script uses only FreeBSD base
utilities and never fetches packages. `live/` keeps the earlier phase-three
progress fixture.

On a dedicated isolated FreeBSD 14.5 guest, run the full E2E suite with
`HP_E2E=1` as root; the test harness starts the root helper and runs this
fixture as an unprivileged operator. Record the guest version, command and
result with the pull request evidence. Standard CI uses the same fixture and
does not require network package downloads.
