# Branch audit and consolidation decision

This report records the pre-consolidation audit of `master`, `codex`, and
`codex-fix`. The audit compared the actual trees and executed their available
tests; commit age was not used as a quality signal.

## Decision

The replacement branch starts from `master` at
`0072ed306b042d9b53ecb2d474d34bc547bd81d8`.

`master` is not production-ready, but it is the smallest common substrate.
Both other branches retain its unsafe scanner, transfer, and storage behavior
while adding incompatible planning and configuration systems. A broad merge
would preserve defects and create multiple sources of truth. The replacement
therefore reimplements the useful ideas and removes the old implementations.

## Branch relationship

| Ref | Audited commit | Commits after `master` | Assessment |
| --- | --- | ---: | --- |
| `master` | `0072ed3` | 0 | Smallest architecture, but unsafe core workflows and permissive legacy configuration. |
| `codex` | `ab40328` | 8 | Adds `internal/opplan` and dry-run UI, but its install plan has reversed semantics and execution is not plan-driven. |
| `codex-fix` | `27487e4` | 15 | Adds strict YAML and useful hardening ideas, but also about 5,400 lines of secondary features and a second, conflicting planner. |

`codex` and `codex-fix` diverge directly from `master`. Neither branch fixes
the inherited scanner or atomic-write implementation.

## Architecture before consolidation

All branches use one Cobra binary as both client and server:

```text
CLI -> configuration -> local scanner -> HTTP client
                                      -> HTTP server -> comparator -> storage
```

That broad separation is reasonable. The problem is that comparison,
planning, and execution are separate representations, and bulk and individual
transfers are independent implementations with different safety behavior.

### `master`

Useful foundations:

- separate CLI, config, scan, transfer, server, and storage packages;
- SHA-256 inventories;
- explicit `publish`, `install`, and `--prune` concepts;
- a flat-file store that attempts temporary-file replacement;
- a small shared bearer-token middleware.

Critical defects:

- scanner errors from stat, walking, opening, reading, and hashing are
  suppressed; an incomplete scan can be mistaken for deletion input;
- `publish --prune` can therefore delete the only good remote copy;
- local and server inventories and diffs are assembled from unsorted maps;
- scanned files are reopened later without checking the planned hash;
- downloads are not checked against the compared remote hash;
- the disk store validates the relative path but not the user segment, so an
  authenticated `user=..` request can escape the data directory;
- bulk install joins untrusted tar names to home directories and writes with
  `os.Create`, allowing traversal and partial truncation;
- bulk archive builders and prune handlers swallow errors and report success;
- individual and bulk transfers have different atomicity and permission
  semantics;
- `os.Rename` does not reliably replace an existing file on Windows;
- there is no dry-run or authoritative operation plan.

The configuration loader accepts unknown YAML fields, keeps the legacy
`include` migration, accepts several storage aliases, and spreads defaults
across Go, the init wizard, README, Docker files, and example YAML. It expands
an empty home before validation, turning it into a filesystem root on common
platforms.

### `codex`

`codex` adds `internal/opplan`, plan rendering, dry-run flags, and percentage
safety thresholds. Those additions are not safe to retain:

- the shared comparator calls a server-only file `delete`; the generic planner
  preserves that label for install, while install execution downloads it and
  creates the local file;
- an empty initial install is consequently represented as deletion and can be
  refused by the default safety thresholds;
- publish plans contain remote-only deletions even when `--prune` is absent;
- plan actions contain no source or expected-target hashes;
- individual execution converts plan actions back into the old change model
  and reopens current files;
- bulk install bypasses the plan and asks the server to recompute changes;
- the inherited scanner, tar, traversal, prune, and backend defects remain.

The result is a useful presentation concept attached to execution it does not
describe. The implementation is removed rather than merged.

### `codex-fix`

Useful changes worth reimplementing:

- `yaml.Decoder.KnownFields(true)`;
- a generated, commented configuration example with a checked-in drift test;
- clearer create/update/delete fields in a direction-aware plan builder;
- URL encoding and propagation of HTTP error bodies;
- stronger relative-path tests;
- canonical backend naming and removal of tracked IDE metadata.

Reasons not to use the branch as a base:

- it adds a competing `internal/plan` plus plan types in `pkg/model`, rather
  than reconciling `codex/internal/opplan`;
- `publish --prune` calls its operation `publish+prune`, but the builder adds
  uploads only for the exact string `publish`; dry-run omits uploads that
  execution performs;
- execution still consumes the old change slice, not the plan;
- bulk install still recomputes server state;
- publish passes zero server totals to safety evaluation, causing its early
  initial-sync return to disable intended checks;
- strictness does not propagate into custom track-entry decoding and trailing
  YAML documents are not rejected;
- credential precedence includes a flag, ambient environment override,
  configured references, file/GPG/keyring aliases, and scoped token hashes;
- backups, restore, archive import/export, verification, host tags, storage
  migration, mirrors, Redis, and MariaDB substantially expand the failure
  surface before publish/install are correct;
- several of those secondary paths contain comments or behavior acknowledging
  incomplete semantics.

## Cross-branch correctness and integrity findings

### Comparison and planning

The old `add`, `modify`, and `delete` values are client-relative, but commands
interpret them differently by direction. Generic planners therefore produce
incorrect install plans. Map iteration makes all three branches
nondeterministic. No branch has a stable plan identifier derived from the
planned state.

The replacement uses one sorted, direction-aware plan. Every action carries
the local state and remote state, including size, SHA-256, and permissions.
Execution consumes that exact plan and treats any state drift as an error.

### Publish

All audited branches hash during scanning and read again during execution.
They do not prove that uploaded bytes match the compared bytes. Bulk publish
commits entries incrementally and can leave partial remote state. Prune has no
expected-hash condition and reports deletions even when backend deletion
failed.

The replacement stages and verifies every planned source before committing,
checks expected remote hashes immediately before mutation, and applies prune
only when it is present in the immutable plan.

### Install

Individual install has a temporary-file helper, but no downloaded hash check,
no expected local precondition, inconsistent permission handling, and
platform-dependent replacement. Bulk install writes directly to final paths
and trusts tar names. Neither path rolls back a multi-file failure.

The replacement stages the complete response, validates it against the plan,
checks current local preconditions, and uses one rollback-capable batch for
single-file and multi-file operations.

### Paths and users

Existing relative-path checks are inconsistent across disk, Redis, MariaDB,
CLI joins, query parameters, and tar entries. User names are generally not
validated. Absolute tracking patterns and parent components can leave a home
directory. Parent symlinks are not contained.

The replacement has one path policy for configuration, inventories, archives,
local destinations, and server storage. Logical users are safe single
segments; protocol paths are canonical slash-relative names; symlinks and
special files are rejected.

### Authentication

The simple shared bearer token is sufficient for this application. Empty
tokens, claimed-but-unimplemented environment overrides, mutable login files,
credential-provider aliases, and scoped-token state create ambiguity.

The replacement has one `token` field. `env:NAME` resolves an environment
variable; any other non-empty value is the plaintext token. Resolution occurs
once at command startup and constant-time comparison is used by the server.

### Storage

The backend abstraction hides materially different and incomplete semantics:

- Redis overwrites/deletes chunks before a replacement manifest is safely
  committed and scans an unnamespaced database;
- MariaDB buffers full files and uses prefix indexes that can collide for long
  names;
- database reads create temporary files whose lifecycle is unclear;
- scaffold modes silently substitute disk behavior;
- mirror mode can commit the primary and fail the mirror.

Only flat-file storage is retained. It is rebuilt around canonical paths,
verified staging, expected-state guards, atomic per-file replacement, batch
rollback, and deterministic inventory.

## Removed surface

The consolidation removes:

- Redis, Redis-memory, MariaDB/MySQL, mirror storage, migrations, and their
  dependencies and tests;
- storage-driver aliases and fallback scaffolds;
- legacy `include` fields and migration;
- both old planning systems and the ambiguous diff model;
- separate individual upload/download commands and separate bulk/gzip logic;
- login/logout and the interactive init wizard;
- standalone compare/status commands and metrics metadata;
- backup, restore, archive, verify, and VCS abstractions;
- no-op/comment-only adapters and wrappers;
- tracked IDE files and misleading roadmap/deployment documentation.

The remaining commands are `publish`, `install`, `serve`, `config example`,
`config lint`, and `version`.

## Pre-consolidation verification

The existing tests passed on all three branches, but did not exercise the
unsafe paths above.

| Check | `master` | `codex` | `codex-fix` |
| --- | --- | --- | --- |
| `go test ./...` | pass | pass | pass |
| `go vet ./...` | pass | pass | pass |
| formatting | pass | pass | pass |
| measured coverage | 40.7% | 44.8% | 34.4% |
| race test | unavailable: no CGO/GCC | unavailable: no CGO/GCC | unavailable: no CGO/GCC |

The CI configuration simultaneously disabled CGO and requested race tests,
declared a 70% coverage threshold the branches did not meet, and contained
placeholder deployment stages. It is replaced with checks that correspond to
the final repository.

## Consolidated replacement

The new branch is `replacement/publish-install`. It was deliberately rebuilt
on the `master` commit named above; neither feature branch was merged.

What was retained or manually reimplemented from each source:

| Source | Final contribution |
| --- | --- |
| `master` | The single Cobra client/server binary, the `publish`/`install` vocabulary, SHA-256 inventory concept, bearer-token model, and flat-file storage direction. The unsafe implementations were replaced. |
| `codex` | Reviewed plan rendering, dry-run, confirmation, and operation summaries as concepts only. The reversed/non-authoritative `opplan` implementation was removed. |
| `codex-fix` | Strict YAML decoding, generated commented example with drift testing, direction-aware classifications, HTTP error propagation, and stronger path tests. These were manually reimplemented without its compatibility, credential, backend, backup, or administration layers. |

The final dependency graph has three direct libraries: Cobra, Doublestar, and
YAML v3. Configuration has one Go structure and one `token` field. The only
remote storage layout is `data_dir/files/<user>/<relative-path>`. The only data
protocol is a canonical, size-bounded USTAR envelope carrying the exact
validated plan and its required bytes.

The runtime pipeline is:

```text
strict config -> local + remote inventories -> immutable deterministic plan
              -> reviewed plan -> verified snapshot -> exact-plan execution
              -> guarded atomic batch commit -> verified result summary
```

Both directions classify create, update, delete, unchanged, and preserved
files from explicit local and remote states. Pruning is opt-in and an empty
source prune needs a second explicit override. Snapshot hashes, full source
states, destination preconditions, canonical archive structure, and returned
plan IDs are verified. Writes stage beside their destinations; failures roll
back completed mutations when it is still safe to do so, and preserve a named
recovery backup rather than overwriting a concurrent edit.

## Final verification

The final tree was checked on Windows and cross-compiled for Linux:

| Check | Result |
| --- | --- |
| `go test -count=1 ./...` | pass |
| high-risk packages with `-count=5` | pass |
| `go vet ./...` | pass |
| `staticcheck ./...` | pass |
| recursive `gofmt` check | pass |
| `go mod tidy` and `go mod verify` | pass |
| Windows build | pass |
| Linux amd64 build | pass |
| Linux atomicfs/config test compilation | pass |
| aggregate statement coverage (`-coverpkg=./...`) | 71.8% |
| `go test -race -count=1 ./...` | unavailable locally: no C compiler/GCC |

The replacement CI uses a pinned GCC-equipped Debian Go image and runs the
race job with CGO enabled. That CI race result must pass before merging to
`master`.

## Deliberate limitations

Only regular file contents are synchronized. Updates retain destination
permissions; creates use owner-only safe modes. Ownership, ACLs, executable
bits, extended attributes, and alternate streams are outside the protocol.
File-to-directory topology transitions must be resolved explicitly. The
portable path checks require home and data-directory ancestors to be protected
and scoped paths to have no concurrent local writer. Multi-file rollback covers
reported process failures, but it is not a power-loss journal; crash-left
recovery artifacts are excluded from inventories and require operator
inspection. A lost publish response can make the server commit outcome
ambiguous; recovery is a fresh inventory and plan, not replay of the old plan.

Subject to the required CI race pass, this branch is the recommended
replacement for `master`. It has no remaining legacy implementation to keep in
parallel with the authoritative publish/install pipeline.
