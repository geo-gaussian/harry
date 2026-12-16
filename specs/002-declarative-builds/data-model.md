# 🗃️ Data Model: Phase 2 — Declarative Builds and Layer Caching

**Feature**: `002-declarative-builds` |
**Spec**: [spec.md](./spec.md) |
**Plan**: [plan.md](./plan.md) |
**Contracts**: [contracts/state.md](./contracts/state.md)

## 🎯 Purpose

This document fixes the durable shape of Phase 2: the Go domain types, versioned
JSON state, ZFS dataset and snapshot layout, build transaction records, build
file metadata, validation rules, state transitions, migration from Phase 1 and
reconciliation rules. Host-side artefacts that are not JSON (ZFS datasets,
working clones, jail configuration files and managed host blocks) are described
where state refers to them.

The canonical format is JSON. YAML remains configuration-only. `images.json`
moves to `schema_version: 2`, the new `builds.json` starts at
`schema_version: 1`, and `jails.json`, `ports.json`, `events.jsonl` remain at
schema version 1. Dataset-name encoding remains `encoding_version: 1` from the
Phase 1 contract.

## 📂 Storage Layout

Everything below `data_dir` (default `/var/db/harry-potter`, mode `0700`):

```text
/var/db/harry-potter/
├── jails.json          # schema_version: 1, atomic replacement
├── images.json         # schema_version: 2, atomic replacement (images + layers)
├── builds.json         # schema_version: 1, atomic replacement (active builds)
├── ports.json          # schema_version: 1, atomic replacement
├── events.jsonl        # schema_version: 1, append-only and fsync'ed
├── state.lock          # schema_version: N/A, flock target
├── jails/
│   └── <jail-id>.conf  # mode 0600, user jail configuration
└── build/
    └── <build-id>.conf # mode 0600, ephemeral build jail configuration
```

ZFS datasets use derived names beneath `<zfs.dataset>`:

```text
<zfs.dataset>/                          # zroot/azkaban
├── potions/
│   └── <encoded-image>@base            # pulled base image snapshot
├── layers/
│   └── <layer-id>@layer                # immutable build layer dataset@snapshot
├── build/
│   └── <working-id>                    # ephemeral working clone during a step
└── jails/
    └── <jail-id>                       # writable user jail clone
```

`host-setup` creates `potions`, `jails`, `layers` and `build` beneath the
configured root. `<layer-id>` is the 64 lowercase hexadecimal digits of the
layer SHA256; `<encoded-image>` uses the Phase 1 encoding contract. The dataset
path is never an identity key. Layer datasets carry `harry-potter:layer`,
`harry-potter:parent` and `harry-potter:mode` user properties for recovery;
pulled image datasets retain `harry-potter:identity` and
`harry-potter:encoding`.

## 🧩 Go Domain Types

The long-term types in `internal/jail/types.go` are extended, not duplicated.
Phase 1 records remain valid with new fields defaulted.

```go
type CommandForm string

const (
  CommandExec  CommandForm = "exec"
  CommandShell CommandForm = "shell"
)

// CommandSpec keeps the Docker form as well as the payload so shell-form
// ENTRYPOINT/CMD can be composed and executed correctly.
type CommandSpec struct {
  Form    CommandForm `json:"form"`              // exec or shell
  Args    []string    `json:"args,omitempty"`    // exec form: argv, never joined
  Command string      `json:"command,omitempty"` // shell form: script string
}

type ImageConfig struct {
  Env        map[string]string `json:"env,omitempty"`
  Expose     []string          `json:"expose,omitempty"`     // port/protocol pairs
  WorkDir    string            `json:"workdir,omitempty"`
  User       string            `json:"user,omitempty"`       // raw user[:group]
  UserID     *int              `json:"user_id,omitempty"`    // resolved at build
  GroupID    *int              `json:"group_id,omitempty"`   // resolved at build
  Shell      []string          `json:"shell,omitempty"`      // default sh -c
  Entrypoint *CommandSpec      `json:"entrypoint,omitempty"`
  Cmd        *CommandSpec      `json:"cmd,omitempty"`
  Labels     map[string]string `json:"labels,omitempty"`
  Maintainer string            `json:"maintainer,omitempty"`
}

type ImageKind string

const (
  ImagePulled ImageKind = "pulled"
  ImageBuilt  ImageKind = "built"
)

// Added to jail.Image. Existing fields keep their meanings; Identity stays
// repository:tag@sha256:<digest> and is the unique tag record identity.
type ImageExtension struct {
  Kind       ImageKind    `json:"kind"`                  // pulled for migrated v1
  BaseImage  string       `json:"base_image,omitempty"`  // FROM parent identity
  Layers     []string     `json:"layers,omitempty"`      // ordered layer identities
  Config     ImageConfig  `json:"config,omitempty"`      // runtime/build metadata
}

type Layer struct {
  Identity    string    `json:"identity"`    // sha256:<64 lowercase hex>
  Parent      string    `json:"parent"`      // base digest or prior layer identity
  Mode        string    `json:"mode"`        // "docker" or "bsd"
  Instruction string    `json:"instruction"` // safe summary; never ENV values
  Dataset     string    `json:"dataset"`     // <root>/layers/<layer-id>
  Snapshot    string    `json:"snapshot"`    // "layer"
  SizeBytes   int64     `json:"size_bytes"`
  CreatedAt   time.Time `json:"created_at"`
  Skipped     bool      `json:"skipped,omitempty"`
  SkipPhase   string    `json:"skip_phase,omitempty"` // 3 or 6 when skipped
}

type BuildRecord struct {
  ID              string    `json:"id"`               // 10 lowercase hex chars
  SourcePath      string    `json:"source_path"`      // selected path, not content
  Mode            string    `json:"mode"`             // "docker" or "bsd"
  Step            int       `json:"step"`             // active instruction index
  Parent          string    `json:"parent"`           // current parent identity
  WorkingDataset  string    `json:"working_dataset"`  // <root>/build/<id>
  StagingSnapshot string    `json:"staging_snapshot"` // "layer" when staged
  JailName        string    `json:"jail_name,omitempty"`
  JailConfigPath  string    `json:"jail_config,omitempty"`
  Address         string    `json:"address,omitempty"` // ephemeral build lease
  StartedAt       time.Time `json:"started_at"`
  UpdatedAt       time.Time `json:"updated_at"`
}
```

`Image` also keeps the existing `Labels` map field for Phase 1 compatibility;
`ImageConfig.Labels` is the canonical Phase 2 metadata and migration copies any
existing labels into it. Runtime effective commands are resolved from
`ImageConfig` rather than storing flattened argv alone. `BuildRecord` never holds
build-context contents, ENV values, secrets or command output.

## 📄 State Files

### 🖼️ `images.json` (schema_version: 2)

```json
{
  "schema_version": 2,
  "images": [
    {
      "identity": "freebsd:14.5-RELEASE@sha256:0000",
      "repository": "freebsd",
      "tag": "14.5-RELEASE",
      "digest": "sha256:0000",
      "source_url": "https://download.freebsd.org/.../base.txz",
      "checksum": "sha256:0000",
      "size_bytes": 123456789,
      "architecture": "amd64",
      "release": "14.5-RELEASE-p5",
      "dataset": "zroot/azkaban/potions/freebsd_3A14.5-RELEASE_40sha256_3A0000",
      "snapshot": "base",
      "encoding_version": 1,
      "kind": "pulled",
      "config": {},
      "created_at": "2026-12-08T03:00:00Z"
    },
    {
      "identity": "demo:latest@sha256:aaaa",
      "repository": "demo",
      "tag": "latest",
      "digest": "sha256:aaaa",
      "size_bytes": 234567890,
      "architecture": "amd64",
      "release": "14.5-RELEASE-p5",
      "dataset": "zroot/azkaban/layers/aaaa...",
      "snapshot": "layer",
      "encoding_version": 1,
      "kind": "built",
      "base_image": "freebsd:14.5-RELEASE@sha256:0000",
      "layers": ["sha256:bbbb", "sha256:aaaa"],
      "config": {
        "workdir": "/app",
        "user": "app:app",
        "user_id": 1001,
        "group_id": 1001,
        "labels": {"org.example.role": "web"},
        "entrypoint": {"form": "exec", "args": ["/app/server"]},
        "cmd": {"form": "exec", "args": ["--port", "8080"]}
      },
      "created_at": "2026-12-08T03:10:00Z"
    }
  ],
  "layers": [
    {
      "identity": "sha256:bbbb",
      "parent": "freebsd:14.5-RELEASE@sha256:0000",
      "mode": "docker",
      "instruction": "COPY app /app",
      "dataset": "zroot/azkaban/layers/bbbb...",
      "snapshot": "layer",
      "size_bytes": 1000,
      "created_at": "2026-12-08T03:09:00Z"
    }
  ]
}
```

Rules:

- One `jail.Image` record exists per tag identity; multiple tags for one built
  digest share `digest`, `layers`, metadata and dataset references. A tag move
  changes only the target record; it never copies layers.
- A built image digest is its top layer identity (`sha256:<hex>`). Its `dataset`
  and `snapshot` point at the top layer dataset/`@layer` so `hp run` can clone
  it. Built images with no post-`FROM` instructions are represented with the
  base image as top snapshot and the base digest as digest.
- `layers` is an ordered base-to-top list of built layer identities; it excludes
  the base snapshot itself, which is identified by `base_image`.
- Every `layers[]` record has a unique identity, valid `parent` (base image or
  existing layer), valid mode, dataset under `<root>/layers/`, snapshot name
  `layer`, non-negative size and safe instruction summary with no ENV values.
- A layer record may have no image/tag referencing it because completed cached
  layers survive failed or interrupted builds; it remains reusable and may be
  removed only by explicit unreachable-layer cleanup rules.
- An `images` record's built digest/layers must be consistent with its layer
  records; `pulled` records have no layer chain and retain Phase 1 dataset
  validation.
- Unknown newer schema versions are refused; duplicates/conflicting records are
  corruption, never silently overwritten.

### 🛠️ `builds.json` (schema_version: 1)

```json
{
  "schema_version": 1,
  "builds": [
    {
      "id": "a1b2c3d4e5",
      "source_path": "/work/app/Jailfile",
      "mode": "bsd",
      "step": 2,
      "parent": "sha256:bbbb",
      "working_dataset": "zroot/azkaban/build/a1b2c3d4e5",
      "staging_snapshot": "",
      "jail_name": "hp-build-a1b2c3d4e5",
      "jail_config": "/var/db/harry-potter/build/a1b2c3d4e5.conf",
      "address": "10.0.0.9",
      "started_at": "2026-12-08T03:09:30Z",
      "updated_at": "2026-12-08T03:09:40Z"
    }
  ]
}
```

Rules:

- At most one active build exists on a single host; its record is written under
  the held state lock before creating host resources and updated as the step
  advances.
- IDs are 10 lowercase hex characters, working datasets are under
  `<root>/build/`, jail names are `hp-build-<id>` and config paths are under
  `<data_dir>/build/<id>.conf`. Address leases must be inside the configured
  loopback subnet and not overlap `ports.json` allocations.
- A successful or failed step removes its working clone, staging snapshot, build
  jail/config and ephemeral address; a completed build removes the record before
  returning. Any record found by reconciliation after acquiring the lock is
  stale (a live build cannot hold the lock simultaneously), so its resources are
  cleaned while completed layers and image records remain.
- Build records never store build-context file bytes, ENV values, command output
  or secrets; only paths and identities needed for cleanup.

### 🔌 `ports.json`, `jails.json`, `events.jsonl`

`ports.json`, `jails.json` and `events.jsonl` keep their Phase 1 schemas and
rules. Ephemeral build addresses are recorded in `builds.json`, not as user
jail allocations; reconcile removes them through the loopback seam. Event
actions added in Phase 2 include `build.start`, `build.step`, `build.cache.hit`,
`build.cache.skip`, `build.fail`, `build.warn`, `build.complete`, `image.tag`,
`image.tag.move`, `image.rmi`, `state.migrate` and `build.reconcile`; event
detail never contains ENV values, context contents or secrets.

## 🔄 State Machine

### 🧱 Build transaction

```text
(none)
  └─ lock + parse/validate ──▶ active BuildRecord
       ├─ cache hit/miss per step ──▶ record updated (step/parent)
       ├─ success all steps ──▶ layer/image/tag state saved ──▶ record removed
       └─ failure/interrupt ──▶ cleanup resources ──▶ record removed + failure event
```

- Parsing/validation failure happens before any BuildRecord or host mutation.
- A cache hit creates no working clone/jail; metadata is recomputed from the
  parsed plan/layer metadata.
- A cache miss writes/updates the BuildRecord, creates the working clone, applies
  the instruction, snapshots `@layer`, renames to `layers/<layer-id>` and
  updates layer state before continuing.
- A failed step removes its working clone, staging snapshot, ephemeral jail,
  config and address; completed layer records/datasets remain reusable; no new
  image/tag is registered; a failure event is appended.
- Crash recovery uses `builds.json` plus dataset/jail name prefixes to clean
  partial working resources; completed layer snapshots stay intact.

### 🏷️ Tag and image lifecycle

```text
pulled base image ──▶ built image digest/tag record(s) ──▶ tag alias add/move
                                                    └──▶ rmi tag/last reference
```

- `tag` adds/moves a tag alias record to an existing digest without copying
  layers; repeating an identical tag is idempotent.
- `rmi REPO:TAG` removes only the tag when other references exist; when the last
  reference would be removed it refuses while any jail or dependent built image
  uses the digest/layer; otherwise it removes now-unreachable layers in reverse
  dependency order and destroys their datasets/snapshots.
- A failed build never creates an image/tag; cached layer records may remain
  unreferenced and reusable.

## ✅ Validation Rules

| Area | Rule |
| :--- | :--- |
| Image reference | `repository:tag` or `repository:tag@sha256:<64hex>`; canonical identity stays unique; missing tag normalises to `latest` for built-image commands per OD-13/CLI rules. |
| Built consistency | `digest` equals top layer identity; `layers` ordered; each layer exists; top `dataset`/`snapshot` resolve; `base_image` exists; tags share identical chain/metadata. |
| Layer | Identity `sha256:<64hex>`, parent non-empty, mode `docker`/`bsd`, dataset under layers root, snapshot `layer`, no ENV/secrets in instruction summary. |
| Build record | 10-hex ID, mode, dataset under build root, safe jail name/config path, valid address, sibling uniqueness for IDs/datasets/jails/addresses, timestamps. |
| Image config | Shell is non-empty array; CommandSpec form/args/command exclusivity; no host path/secret leakage in history summary; resolved IDs are valid integers when present. |
| State files | Schema versions supported; unknown newer refused; corrupt/duplicate/conflicting records return typed error and are never overwritten. |
| Permissions | `data_dir` 0700; state/config files 0600; atomic write/fsync/rename; lock held for mutations. |
| Encoding | Pulled image dataset encoding version continues to follow contracts/encoding.md; built layer dataset components are the 64-hex layer ID and do not use image-identity escaping. |

## 🔁 Reconciliation Rules

Reconciliation runs inside the state lock before reporting/acting and appends an
event for each correction:

1. Migrate/validate `images.json` (v1 read compatibility → v2 on first write) and
   refuse unknown newer versions or corrupt files without writing.
2. Load `builds.json`; every stale active record is cleaned: stop/remove any
   `hp-build-<id>` jail through the jail manager, remove its config file,
   destroy its working build dataset/staging snapshot (with bounded busy
   retries), remove its loopback address, and remove the record; layer datasets
   already published under `layers/` are preserved.
3. Remove orphan `build/*.conf` files with no active record; scan build dataset
   prefixes and report/clean working datasets with no record using safe prefix
   checks; never destroy `layers/` datasets through prefix scanning unless
   their layer record is explicitly identified as unreachable and no reference
   exists.
4. Validate image records and layer records against ZFS/datasets; a record whose
   dataset/snapshot is unexpectedly absent is reported as error/corruption for
   the command rather than silently rewritten; unknown/unreferenced layer
   datasets are reported for explicit cleanup, not auto-deleted while reusable.
5. Check `ports.json` allocations as in Phase 1; build address leases remain in
   `builds.json` cleanup only.
6. Save corrected state atomically and emit `reconcile`/`build.reconcile` events
   with safe detail; repairs preserve completed cached layers and existing
   Phase 1 images/jails.

## 🔁 Versioning and Migration

| Document | Phase 1 | Phase 2 | Migration |
| :--- | :--- | :--- | :--- |
| `images.json` | v1 image records | v2 images + layers + metadata fields | Readers accept v1/v2; v1 is converted in memory to v2 defaults (`kind: pulled`, empty layers/config, legacy labels copied). First write rewrites atomically as v2 and appends `state.migrate`; no read mutates files; corrupt or newer versions refuse. |
| `builds.json` | absent | v1 | New file created on first active build; missing file is empty; v1 schema validation applies. |
| `jails.json`, `ports.json`, `events.jsonl` | v1 | v1 | Unchanged; Phase 2 cleanup respects existing records and reconciliation conventions. |
| ZFS encoding | `encoding_version: 1` | `encoding_version: 1` | Existing `MigrateImages` remains authoritative for pulled image dataset names; built layer datasets use their own 64-hex name and carry `harry-potter:layer`. |

Migration is atomic and crash-safe through the existing temp/fsync/rename
protocol; a crash before rename leaves v1 untouched, a crash after rename leaves
v2, and a later write appends the migration event at most according to recorded
state. No Phase 1 pulled image, jail clone or snapshot is destroyed by the
migration.
