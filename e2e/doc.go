// Package e2e holds the FreeBSD end-to-end acceptance harness.
//
// The tests build only on FreeBSD and run only when HP_E2E=1 is set. They
// require root and an isolated FreeBSD guest or dedicated test host, never a
// production system. Each run creates a unique file-backed pool, dataset,
// image, state file and pf anchor, exercises real ZFS and jail operations, and
// tears everything down even when a test fails.
package e2e
