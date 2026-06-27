# Phase 4 — Credentials and authentication

## Step 13 — Implement pluggable secret storage

Keep configuration files unencrypted.

Move authentication secrets out of normal YAML configuration by supporting multiple credential sources.

Implement support for:

* Environment variable
* Explicit token file
* Linux Secret Service when available
* Windows Credential Manager or DPAPI-backed storage
* macOS Keychain
* Encrypted local credential file as a fallback
* Direct command-line token override for temporary use

Use a credential reference in configuration instead of embedding the secret.

Example:

```yaml
server:
  url: "https://dman.example.com"
  credential: "env:DMAN_AUTH_TOKEN"
```

Also support references such as:

```text
file:/etc/dman/token
keyring:dman-production
```

Environment variables should work naturally in shells, containers, and systemd services without requiring users to source a `.env` file manually.

Document systemd usage through `EnvironmentFile=` and container usage through secrets or environment injection.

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

# Phase 5 — MariaDB storage

## Step 15 — Define and test the storage backend contract

Before implementing MariaDB, formalize the storage interface and backend conformance tests.

The contract must cover:

* Read
* Write
* Atomic replacement
* Delete
* List
* Metadata
* Hashes
* Transactions
* Backups
* Restore
* Verification
* Concurrent access
* Failure recovery

Create a reusable backend test suite that every storage backend must pass.

Ensure flat-file storage passes the complete suite before adding MariaDB.

Remove or clearly reject any backend option that silently falls back to another backend.

---

## Step 16 — Implement MariaDB primary storage mode

Implement a production-ready MariaDB/MySQL-compatible primary backend.

In primary mode, MariaDB should be the authoritative storage system.

Store:

* File content or chunked file content
* Paths
* Users
* Logical hosts
* Tags
* Hashes
* Revisions
* Backup metadata
* Audit events
* Operation metadata

Requirements:

* Schema migrations
* Transactions
* Streaming or chunked handling for large files
* No low hard-coded upload limits
* Atomic publish behavior
* Full verification
* Backend conformance tests
* Integration tests against a real MariaDB container
* Clear startup failure when the database is unavailable

Configuration example:

```yaml
storage:
  mode: mariadb-primary
  mariadb:
    address: "127.0.0.1:3306"
    database: "dman"
    username: "dman"
    credential: "env:DMAN_DB_PASSWORD"
```

---

## Step 17 — Implement MariaDB backup storage mode

Implement a hybrid backup mode where flat-file storage remains authoritative and MariaDB stores a redundant backup copy.

Configuration example:

```yaml
storage:
  mode: flatfile-with-mariadb-backup
```

Requirements:

* Flat-file writes complete first or use a clearly documented safe transaction strategy.
* MariaDB receives a verified redundant copy.
* Backup synchronization state is tracked.
* Failed MariaDB replication does not silently report complete success.
* Operators can see pending, failed, and verified backup records.
* A retry command resynchronizes missing or failed records.
* Verification compares flat-file and MariaDB content hashes.
* Recovery from MariaDB back to flat-file is supported.

Add status output showing whether both copies are synchronized.

---

## Step 18 — Implement storage migration and conversion commands

Add safe commands for converting between storage modes.

Support:

```bash
dman storage migrate flatfile mariadb-primary
dman storage migrate mariadb-primary flatfile
dman storage enable-mariadb-backup
dman storage disable-mariadb-backup
dman storage status
dman storage verify
```

Every migration must:

* Generate a plan
* Support dry-run
* Create a backup by default
* Copy data without deleting the source
* Verify every object and hash
* Switch authority only after complete verification
* Preserve a rollback path
* Resume safely after interruption
* Produce a final migration report

Do not automatically destroy the old backend after migration.

---

## Step 19 — Implement MariaDB-to-flat-file inspection export

Add an export command that writes MariaDB contents into a human-inspectable flat-file structure.

Example:

```bash
dman storage export-flatfile ./exported-data
```

The export should include:

* Original directory structure
* File content
* JSON or YAML manifests
* Hashes
* Users
* Logical hosts
* Tags
* Revisions
* Backup metadata
* Audit metadata

Support export of:

* Current state
* Specific revision
* Specific backup
* Specific user
* Entire database

Add verification that the exported files match database hashes.

The output must be usable for inspection and suitable as an input for flat-file restoration.

---

# Phase 6 — Revisions, conflicts, and rollback

## Step 20 — Implement immutable publish revisions

Make each successful publish create an immutable revision.

A revision should contain:

* Revision ID
* Parent revision
* Manifest
* File hashes
* Added files
* Changed files
* Deleted files
* Publishing client
* Timestamp
* Optional message
* Storage backend

Add:

```bash
dman history
dman history show <revision>
dman history diff <revision-a> <revision-b>
```

Current-state reads should resolve through the active revision.

Do not duplicate unchanged file content unnecessarily when the backend can safely deduplicate it.

---

## Step 21 — Implement revision rollback

Add:

```bash
dman rollback <revision>
```

Rollback must:

* Generate a plan
* Support dry-run
* Create a backup or recovery revision by default
* Restore atomically
* Verify all resulting hashes
* Produce a new revision representing the rollback
* Never alter or delete historical revisions

Add clear warnings for large rollback deltas.

---

## Step 22 — Implement synchronization conflict detection

Track the last installed or published server revision on each client.

Use the base revision to distinguish:

* Local-only changes
* Server-only changes
* Identical changes
* True conflicts
* Local deletions
* Server deletions

For the intended master-server workflow, provide an explicit force mode that completely overwrites local files:

```bash
dman install --force
```

The force mode must:

* Clearly report what will be replaced
* Support dry-run
* Trigger abnormal-delta checks
* Respect backup settings
* Never prompt when explicitly configured for non-interactive deployment

Normal install behavior should detect and report conflicts instead of silently overwriting them.

---

# Phase 7 — Redis cleanup and operational hardening

## Step 23 — Remove Redis as a primary content backend

Remove or deprecate Redis as a primary durable file-content backend unless it is already fully implemented and has a demonstrated requirement.

Do not advertise Redis as production storage.

Preserve compatibility long enough to migrate any existing Redis-backed data.

Provide a migration path from Redis to flat-file or MariaDB if required.

Redis may remain as an optional future component for:

* Distributed locks
* Short-lived caching
* Rate limiting
* Job coordination

The default installation must not require Redis.

---

## Step 24 — Add health, readiness, and storage diagnostics

Implement separate endpoints and CLI diagnostics for:

```text
/healthz
/readyz
```

Health should indicate that the process is alive.

Readiness should verify:

* Configuration loaded
* Primary storage reachable
* Required schema current
* No incomplete blocking migration
* Backup mode state acceptable
* Service not shutting down
* Required filesystem paths writable
* Required credentials available

Add:

```bash
dman diagnostics
```

The diagnostics command should provide useful local and server checks without exposing secrets.

---

## Step 25 — Implement structured audit logging

Add durable structured audit events for all important operations.

Record:

* Client identity
* Token ID
* Command or API action
* Logical host
* User
* Paths affected
* Revision
* Backup ID
* Storage backend
* Start and completion timestamps
* Success or failure
* Warning count
* Error summary

Never log tokens or secret values.

Support JSON output and storage in both flat-file and MariaDB modes.

Add commands for filtering and viewing audit history.

---

# Phase 8 — Final integration and release hardening

## Step 26 — Add complete end-to-end workflow tests

Create automated end-to-end tests for the primary intended workflow:

1. Start a dman server on the master system.
2. Publish files for `root` and `cjserver`.
3. Verify server contents.
4. Install onto several clients with different physical hostnames mapped to the same logical host.
5. Confirm all clients receive identical files.
6. Test tag-specific exceptions.
7. Modify and republish files.
8. Detect abnormal deltas.
9. Perform forced install with backup enabled.
10. Restore a client or server from backup.
11. Migrate flat-file storage to MariaDB.
12. Export MariaDB back to inspectable flat files.
13. Verify all hashes throughout the workflow.

Run tests against both flat-file and MariaDB primary modes.

---

## Step 27 — Final configuration and compatibility cleanup

Review the completed project and simplify configuration.

Requirements:

* Existing basic configurations continue to work.
* A simple two-user synchronized setup remains easy to understand.
* Advanced hosts, aliases, tags, backups, limits, and storage options are optional.
* Deprecated fields produce actionable warnings.
* Automatic migrations are safe and documented.
* `dman config lint` validates the final complete schema.
* Example configurations include:

  * Minimal synchronized setup
  * Host aliases with shared tags
  * Flat-file with MariaDB backup
  * MariaDB primary
  * systemd credential environment
  * Automatic backups and forced client installs

Avoid requiring users to configure advanced features they do not use.

---

## Step 28 — Documentation and release validation

Update all documentation to match implemented behavior.

Document:

* Master-server publish and verify workflow
* Blind synchronized client installation with `--force`
* Backup defaults and overrides
* Dry-run and verbose behavior
* Abnormal-delta protection
* Host aliases and tags
* Credential options
* Flat-file storage
* MariaDB backup mode
* MariaDB primary mode
* Migration and inspection exports
* Revisions and rollback
* Recovery procedures

Remove claims about incomplete or scaffolded features.

Run:

* Unit tests
* Integration tests
* Race tests
* End-to-end tests
* MariaDB tests
* Migration tests
* Backup and restore tests
* Static analysis
* Vulnerability scanning

Prepare a release only after all documented commands have verified tests.