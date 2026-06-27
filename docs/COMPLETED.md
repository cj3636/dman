# dman Improvement Roadmap

## General instructions for every task

Work only on the requested task.

Preserve existing commands, configuration compatibility, and simple default behavior unless the task explicitly changes them.

Do not introduce unnecessary abstractions, services, dependencies, or configuration requirements.

Add focused unit and integration tests for all new behavior.

Update the README and example configuration only where relevant to the task.

Run formatting, unit tests, race tests, and static analysis before completion.

---

# Phase 1 — Safety and operation planning

## Step 1 — Implement a shared operation planning system

Create a shared internal operation-plan model used by publish, install, prune, delete, restore, migration, and other mutating commands.

The plan must describe:

* Files to create
* Files to update
* Files to delete
* Files unchanged
* Conflicts or blocked operations
* Bytes transferred
* Total resulting size
* Backup actions
* Warnings
* Errors

Ensure the real operation executes from the same plan used by dry-run mode so dry-run cannot drift from actual behavior.

Do not change existing command behavior yet beyond routing operations through the new planning layer.

---

## Step 2 — Add dry-run and verbose planning output

Add `--dry-run` support to every command that can alter local or server data.

At minimum, support it for:

* `publish`
* `install`
* `upload`
* `download`
* `prune`
* `delete`
* `restore`
* Storage migrations
* Archive imports

Add two output levels:

* Default dry-run: concise summary
* `--verbose`: complete per-file and per-action details

Also support `--json` for machine-readable plans.

Dry-run must perform validation and comparison but must not modify files, metadata, backups, or storage.

---

## Step 3 — Implement abnormal-delta safety checks

Add a safety system that detects unexpectedly large changes during publish, install, prune, restore, and migrations.

The system should evaluate:

* Percentage of tracked files changing
* Percentage of tracked files being deleted
* Percentage of total bytes changing
* Sudden increase or decrease in stored data
* Unexpectedly large individual files
* Unexpectedly large total transfer size

Initial synchronization must be recognized separately and should not trigger normal delta warnings.

Provide configurable warning and refusal thresholds.

Default behavior should:

* Warn on suspicious changes
* Require explicit confirmation for extremely suspicious interactive operations
* Refuse dangerous non-interactive operations unless an override flag is supplied

Add an override such as:

```bash
--allow-large-delta
```

This safety system must remain active even when general size limits are disabled.

---

## Step 4 — Implement optional configurable resource limits

Add an optional global limits system.

All ordinary size and count limits must be globally disableable.

Support configuration for:

* Maximum individual file size
* Maximum transfer size
* Maximum extracted archive size
* Maximum number of files
* Maximum path length
* Maximum operation duration
* Maximum concurrent operations

Suggested configuration structure:

```yaml
limits:
  enabled: false
  max_file_size: 0
  max_transfer_size: 0
  max_extracted_size: 0
  max_file_count: 0
  max_path_length: 0
  max_operation_duration: 0
  max_concurrent_operations: 0
```

A zero value should mean unlimited unless documented otherwise.

Do not silently impose small hard-coded limits.

Keep abnormal-delta detection separate and always available.

---

# Phase 2 — Backups, restore, and verification

## Step 5 — Implement server-side backup creation and listing

Add first-class server-side backups.

Implement:

```bash
dman backup create
dman backup list
dman backup inspect <backup-id>
dman backup delete <backup-id>
dman backup prune
```

Each backup must include:

* Immutable backup ID
* Creation timestamp
* Source operation
* User or client identity
* File manifest
* File hashes
* Total files and bytes
* Storage backend
* Optional description

Backups must preserve enough information to restore the complete server state safely.

Implement configurable retention by count and age.

Never delete the final valid backup unless explicitly forced.

---

## Step 6 — Implement backup restore and rollback safety

Implement:

```bash
dman backup restore <backup-id>
```

Restoring must:

* Generate an operation plan
* Support `--dry-run`
* Support `--verbose`
* Verify the selected backup before use
* Create a pre-restore backup by default
* Apply files atomically where possible
* Verify restored hashes
* Report a complete result summary

Add flags to explicitly disable or force the pre-restore backup.

A failed restore must leave the previous state recoverable.

---

## Step 7 — Add configurable automatic pre-operation backups

Add configurable automatic backups before dangerous operations.

Support separate settings for:

* Publish
* Publish with prune
* Install
* Delete
* Restore
* Storage migration
* Archive import

Provide a simple configuration such as:

```yaml
backups:
  enabled: true
  before_publish: true
  before_install: false
  before_prune: true
  before_delete: true
  before_restore: true
  before_migration: true
  before_import: true
```

Commands must support explicit overrides:

```bash
--backup
--no-backup
```

Default behavior should favor safety without forcing backups for every harmless operation.

Document the expected workflow for a master server publishing files and synchronized clients performing destructive installs.

---

## Step 8 — Implement local archive export and import

Add portable local archive commands:

```bash
dman archive export
dman archive inspect <file>
dman archive verify <file>
dman archive import <file>
```

Archives should contain:

* File data
* Manifest
* SHA-256 hashes
* User mappings
* Tracking metadata
* Creation timestamp
* dman version
* Archive format version

Import must support:

* Dry-run
* Verbose output
* Pre-import backup
* Hash validation
* Safe path extraction
* Atomic installation where possible

Preserve exact file bytes by default.

Do not normalize line endings unless a future explicit transformation rule requests it.

---

## Step 9 — Implement a comprehensive verify command

Implement:

```bash
dman verify
```

The command should verify server-side stored data against its metadata and hashes.

Support verification of:

* All stored files
* A specific user
* A specific path
* A backup
* A local installation against the server
* MariaDB records
* Flat-file storage

Add:

```bash
--quick
--full
--repair
--dry-run
--verbose
--json
```

`--repair` must never make changes without first generating a plan and, where applicable, creating a backup.

The normal workflow should support:

```bash
dman publish
dman verify
```

---

# Phase 3 — Hosts, aliases, and tags

## Step 10 — Add client identity and host aliases

Add a stable client identity without making host configuration mandatory.

By default, all hosts must continue using the same shared files for the same configured users.

Allow multiple physical hostnames to map to one logical host identity.

Example:

```yaml
client:
  hostname: auto

hosts:
  server-fleet:
    aliases:
      - server1
      - server2
      - server3
      - server4
      - server5
```

All listed aliases should resolve to the same logical host and receive the same files.

The current simple per-user configuration must continue working without any `hosts` section.

Add a command that displays the resolved physical hostname, logical host, users, and tags.

---

## Step 11 — Add optional host and client tags

Add optional tags for selectively applying tracked files.

Example:

```yaml
hosts:
  server-fleet:
    aliases:
      - server1
      - server2
      - server3
    tags:
      - linux
      - server
      - production
```

Allow tracked entries to optionally include tag conditions.

Example:

```yaml
users:
  root:
    track:
      - path: ".bashrc"
      - path: ".config/server/**"
        tags:
          any:
            - server
      - path: ".config/production/**"
        tags:
          all:
            - server
            - production
```

Requirements:

* Existing string-based track entries must remain valid.
* Entries without conditions apply everywhere.
* Tags must be optional.
* Host aliases sharing one logical host should normally share tags.
* Configuration linting must show why each path is included or excluded.
* Keep the default configuration as simple as it is now.

---

## Step 12 — Add configuration explanation and linting improvements

Expand `dman config lint` and add an explanation mode.

It should report:

* Resolved logical host
* Physical hostname
* Active tags
* Effective users
* Included paths
* Excluded paths
* Paths inherited from global configuration
* Tag conditions that matched
* Tag conditions that failed
* Invalid or overlapping patterns
* Missing source paths
* Potentially dangerous broad paths

Add a command such as:

```bash
dman config explain
```

The output should make advanced configuration understandable without making it mandatory.

---

# Phase 4 — Credentials and authentication

## Step 13 — Implement pluggable secret storage

Implemented runtime credential references so production YAML can avoid embedded bearer tokens while preserving backward compatibility.

Supported references:

* `env:NAME`
* `$NAME`
* `file:/path/to/token`
* `keyring:name`
* `ssh-keyring:name`
* `gpg-agent:name`
* `literal:value` for development and testing

Added a global `--token` override for temporary use and wired CLI commands through runtime token resolution.

Added `docs/dman.service` showing systemd usage with `EnvironmentFile=`.

Updated README and `docs/config.yaml` to prefer `credential: env:DMAN_AUTH_TOKEN`.

## Step 14 — Implement named clients and scoped tokens

Implemented hashed server-side token entries under `auth.tokens`.

Added token metadata:

* Client ID
* Token ID
* SHA-256 token hash
* Scopes
* Creation timestamp
* Last-used timestamp
* Optional expiration
* Revocation flag

Added local administrative commands:

```bash
dman token create <client-id>
dman token list
dman token revoke <token-id>
dman token rotate <token-id>
```

Added scoped server authorization for:

* Read
* Publish
* Install
* Delete
* Backup
* Restore
* Admin wildcard behavior

Legacy `auth_token` remains compatible and is treated as an all-scope token.

---

# Phase 5 — MariaDB storage

## Step 15 — Define and test the storage backend contract

Added a reusable storage backend contract test suite covering:

* Read
* Write
* Observable atomic replacement
* Delete
* List
* Content hash verification
* Copy-based backup/restore behavior
* Concurrent writes
* Failed invalid writes preserving existing data

The suite runs locally against flat-file, redis-mem, and the legacy MariaDB scaffold. It also runs against real MariaDB when `DMAN_TEST_MARIA_*` environment variables are configured.

## Step 16 — Implement MariaDB primary storage mode

Implemented `storage.mode: mariadb-primary`.

MariaDB storage now includes:

* Clear startup failure when MariaDB is unavailable or misconfigured
* Schema migration tracking
* InnoDB tables
* Transactional replacement
* Chunked file content to avoid normal `max_allowed_packet` failures
* User and path metadata
* SHA-256 hashes
* Size metadata
* Update timestamps
* Optional password credential references through `db.credential`

The old factory behavior that silently fell back to disk for incomplete MariaDB settings was removed.

## Step 17 — Implement MariaDB backup storage mode

Implemented `storage.mode: flatfile-with-mariadb-backup`.

Flat-file storage remains authoritative. Writes complete against flat-file first, then MariaDB receives the backup copy. MariaDB backup failures are returned as errors instead of being silently ignored.

Status output now reports storage mode and MariaDB backup synchronization state when backup mode is active.

## Step 18 — Implement storage migration and conversion commands

Added:

```bash
dman storage migrate flatfile mariadb-primary
dman storage migrate mariadb-primary flatfile
dman storage enable-mariadb-backup
dman storage disable-mariadb-backup
dman storage status
dman storage verify
```

Migration commands:

* Generate a dry-run summary with `--dry-run`
* Copy data without deleting the source
* Create a pre-migration flat-file export by default
* Verify hashes before switching `storage.mode`
* Preserve the old backend as a rollback source

## Step 19 — Implement MariaDB-to-flat-file inspection export

Added:

```bash
dman storage export-flatfile ./exported-data
```

The export writes:

* Original user/path directory structure
* Original file bytes
* `_dman/manifest.json`
* User names
* Paths
* Sizes
* SHA-256 hashes
* Export timestamp

Supports `--user` and `--from` filters for focused inspection exports.

# Phase 4 — Credentials and authentication

## Step 13 — Implement pluggable secret storage

Keep configuration files unencrypted.

Move authentication secrets out of normal YAML configuration by supporting multiple credential sources.

Implement support for:

* Environment variable
* Direct command-line token override for temporary use
* GPG Agent
* SSH Keyring

Use a credential reference in configuration instead of embedding the secret.
Allow embedded secrets only for development and testing, with clear warnings. (build with version dev, not production)

Example:

```yaml
server:
  url: "https://dman.example.com"
  credential: "$DMAN_AUTH_TOKEN"
```

Also support references such as:

```text
file:/etc/dman/token
keyring:dman-production
```

Environment variables should work naturally in shells, containers, and systemd services without requiring users to source a `.env` file manually.

Document systemd usage through `EnvironmentFile=` and container usage through secrets or environment injection.
Implement a full example service file in docs/ and reference it in the readme.
Never print secrets in logs, verbose output, status output, or errors.

---

## Step 14 — Implement named clients and scoped tokens

Replace the assumption of one shared anonymous token with named client credentials while preserving backward compatibility.

Add:

* Client ID
* Token ID
* Hashed server-side token storage
* Token creation
* Token rotation
* Token revocation
* Last-used timestamp
* Optional expiration
* Audit attribution

Support scopes such as:

* Read
* Publish
* Install
* Delete
* Backup
* Restore
* Migration
* Admin

Add administrative commands for managing clients and tokens.

Do not allow authentication through URL query parameters.

Continue using the standard Authorization bearer header.

---
