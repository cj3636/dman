# dman

`dman` synchronizes an explicit set of regular files between machines. A
server owns one flat-file remote store; clients publish local files to it and
install remote files from it.

The application is intentionally narrow. It has one configuration format, one
storage engine, one authentication path, and one operation planner shared by
`publish` and `install`.

## Build

Go 1.24 or newer is required.

```sh
go build -o dman ./cmd/dman
```

Create a configuration from the generated example:

```sh
./dman config example > dman.yaml
chmod 600 dman.yaml # Unix; protects config integrity and plaintext secrets
./dman --config dman.yaml config lint
```

The checked-in [configuration example](docs/config.yaml) is generated from the
same definitions and defaults as the program.

## Configuration

This is the complete schema. Unknown fields, duplicate keys, malformed values,
and extra YAML documents are rejected.

```yaml
server_url: http://127.0.0.1:7099
listen: 127.0.0.1:7099
data_dir: data
token: env:DMAN_TOKEN
timeout: 2m
max_file_size: 268435456
max_operation_size: 1073741824
users:
  alice:
    home: /home/alice
    paths:
      - .bashrc
      - .gitconfig
      - .config/nvim/**
```

Fields:

- `server_url`: client HTTP(S) endpoint. It may not contain credentials, a
  query, fragment, or non-root path.
- `listen`: server `host:port` address.
- `data_dir`: server storage directory. Relative values resolve beside the
  configuration file.
- `token`: either a literal bearer token or exactly `env:NAME`.
- `timeout`: positive timeout applied separately to the planning and execution
  phases.
- `max_file_size`: maximum bytes in one synchronized file; it cannot exceed
  the canonical USTAR ceiling of 8,589,934,591 bytes.
- `max_operation_size`: maximum encoded transfer size; it must be at least
  2,560 bytes for the smallest canonical envelope and less than the maximum
  signed 64-bit value.
- `users`: logical user names shared by every machine. Each `home` may be
  absolute, relative to the configuration, `~`, or beneath `~/`. `paths` are
  portable slash-separated paths or `doublestar` glob patterns. Prefix a
  pattern with `!` to exclude matches; at least one inclusion is required.

Defaults are applied only by `internal/config`. The CLI, server, and transfer
packages do not carry their own copies.

### Authentication

For an environment-based token, set the same value for the server and clients:

```yaml
token: env:DMAN_TOKEN
```

```sh
export DMAN_TOKEN='replace-with-a-long-random-secret'
```

A plaintext token is also supported:

```yaml
token: replace-with-a-long-random-secret
```

Environment references are preferred. On Unix, every configuration must be
owned by the effective account (or root) and must not be group- or
other-writable; an environment-token configuration may therefore be `0644`.
A plaintext token additionally requires `0600` or stricter permissions. On
Windows, restrict the file ACL to trusted administrators and the account
running dman. Configuration files must be stable regular files, not symbolic
links.

The resolved token is used as an HTTP bearer token. Use HTTPS whenever traffic
leaves a trusted host or private network; dman does not provide transport
encryption itself.

## Server

Use the same user names and tracked path lists on the server and clients.

```sh
./dman --config dman.yaml serve
```

Remote files are stored below `data_dir/files/<user>/`. There are no database,
Redis, MariaDB, archive, backup, or alternate-storage modes.

## Publish

`publish` treats local state as authoritative:

```sh
./dman --config dman.yaml publish
./dman --config dman.yaml publish --dry-run --verbose
./dman --config dman.yaml publish --yes
```

Without `--yes`, dman displays the plan ID and summary and asks before applying
it. Execution consumes that exact in-memory plan; it does not rescan or
reclassify files after approval. Every transferred source is reread against its
planned size and SHA-256 digest, then the complete local preconditions are
checked again before the server is contacted.

## Install

`install` treats remote state as authoritative:

```sh
./dman --config dman.yaml install
./dman --config dman.yaml install --dry-run --verbose
./dman --config dman.yaml install --yes
```

A missing local home is an empty destination for install, allowing first-time
setup. A missing home is an error for publish so an unavailable mount cannot be
mistaken for an intentional empty source.

## File state and pruning

The planner hashes every matched regular file and sorts by logical user and
relative path. Classification is direction-aware:

| Source | Destination | Result |
|---|---|---|
| present | absent | create |
| present, different hash | present | update |
| present, same hash | present | unchanged |
| absent | present, without `--prune` | preserve |
| absent | present, with `--prune` | delete |

Publish compares local source to remote destination. Install reverses those
roles. Deletion never occurs unless `--prune` is present. A prune that would
delete files from a completely empty source is refused unless the displayed
plan is explicitly approved with `--allow-empty-prune`.

Permissions are deliberately not synchronized. Updates preserve the
destination file's existing mode. Creates use owner-only `0600`, or `0400`
when the source is read-only. This prevents a Windows store from turning a Unix
`0600` secret into a world-readable `0666` file. Permission-only changes do not
trigger a transfer.

## Safety model

- Logical users and relative paths are validated before joining filesystem
  paths. Absolute paths, traversal, volume names, NULs, symlinks, and special
  files are rejected.
- Plans are canonical, deterministically ordered, and identified by a SHA-256
  digest of their complete content.
- Both source and destination states are preconditions. A change after planning
  aborts the operation instead of overwriting unreviewed state.
- Transfers carry the canonical plan and only its create/update bytes. Headers,
  ordering, lengths, hashes, extra entries, trailing data, and size limits are
  validated.
- Writes stage in the destination directory, verify content, and commit through
  atomic replacement. A failed in-process multi-file commit rolls back completed
  mutations. If rollback cannot safely overwrite a concurrent edit, dman keeps
  both that edit and a named recovery backup and returns an error.
- Cancellation and malformed or interrupted transfers are errors. Staged files
  are cleaned without reporting partial success; server snapshot remnants are
  cleaned during startup.

`--dry-run` performs the same inventory and planning work as an execution and
prints the same authoritative plan. It intentionally performs no transfer. A
later command invocation creates a new plan because either machine may have
changed in the meantime.

## Architecture

- `internal/config`: the sole YAML schema, defaults, validation, generated
  example, and token resolution.
- `internal/inventory` and `internal/pathutil`: strict local inventory and safe
  path/pattern handling.
- `internal/plan`: deterministic direction-aware classifications and plan IDs.
- `internal/syncer`: client-side plan creation and exact-plan execution.
- `internal/transfer`: authenticated HTTP client and canonical verified archive
  envelope.
- `internal/server` and `internal/storage`: minimal API and one flat-file store.
- `internal/atomicfs`: guarded staging, atomic replacement, and rollback.

The API is private to matching dman versions; backwards compatibility and
protocol migrations are deliberately not provided.

## Development

```sh
go fmt ./...
go test ./...
go test -race ./...
go vet ./...
staticcheck ./...
go build ./cmd/dman
```

Or run the repository checks:

```sh
make check
```

The race build requires a working C compiler because Go's race detector uses
CGO. The pinned Debian CI image includes that prerequisite.

## Known limits

- Only regular files are synchronized; missing directories created by dman use
- Path components beginning `.dman-stage-` or `.dman-backup-` are reserved for
  transaction recovery and are never synchronized as user data.
- A file-to-directory-tree transition such as `foo` to `foo/bar` is rejected as
  one unsupported plan. Resolve that topology explicitly before synchronizing.
- Ownership, executable bits, ACLs, extended attributes, and alternate data
  streams are not synchronized. Atomic replacement may inherit ownership or ACL
  metadata from the destination directory; use dman only with ordinary files
  owned by the account running it.
- One dman server process must own a `data_dir`. Operations are serialized in
  that process, but there is no cross-process or distributed lock.
- Multi-file commits are process-atomic for returned errors, not journaled or
  guaranteed power-loss durable. A hard process or machine crash during the
  commit window can leave a partially applied set and `.dman-backup-*`
  recovery artifacts; they are excluded from inventories, but must be inspected
  and recovered or removed manually.
- A hard client crash can leave a mode-`0600` `.dman-publish-*` snapshot in the
  operating-system temporary directory. Normal returns remove it; old remnants
  may be deleted after confirming no dman client still uses them.
- If the connection is lost after a publish commit but before its success
  response arrives, the client cannot know whether the server committed. Build
  a fresh plan to inspect remote state instead of blindly retrying the old plan.
- Path components and complete file states are checked repeatedly, but portable
  Go path APIs cannot eliminate every check/use race with another local writer.
  Protect home and data-directory ancestors with operating-system permissions,
  and do not run concurrent dman operations or other writers over scoped paths.
- There is no built-in history or restore system. Source control or an external
  backup remains the recovery mechanism for user mistakes in an approved prune.
