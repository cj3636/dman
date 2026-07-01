# dman

dman is a Go CLI for publishing dotfiles to a small HTTP API and installing those files on another machine.

The core workflow is intentionally small:

```bash
dman publish
dman install
```

## Quick Start

Create a config:

```bash
dman init
```

Start a server:

```bash
dman serve --addr :7099
```

Publish local tracked files:

```bash
dman publish --dry-run --verbose
dman publish
```

Install files from the server:

```bash
dman install --dry-run --verbose
dman install
```

## Configuration

dman reads `dman.yaml` from the current directory when present, otherwise from the user's home directory. Use `--config <path>` to choose a file explicitly.

Current schema:

```yaml
server_url: http://localhost:7099
credential: env:DMAN_AUTH_TOKEN

storage:
  mode: flatfile

track:
  - .bashrc
  - .gitconfig
  - .ssh/config

users:
  alice:
    home: /home/alice/
```

`track` entries are glob patterns relative to each configured user's home directory. Prefix an entry with `!` to exclude it.

Valid storage modes are:

| Mode | Use |
| --- | --- |
| `flatfile` | Default local server storage under `./data` |
| `mariadb` | MariaDB/MySQL-backed server storage |
| `redis` | Redis-backed server storage |

The active schema uses `storage.mode`. Unknown config keys are rejected instead of migrated silently.

See [docs/config.yaml](docs/config.yaml) for a complete commented example. The same content is available from the CLI:

```bash
dman config example
```

## Auth

Clients send a bearer token. The token is resolved in this order:

1. `--token <value>`
2. `DMAN_AUTH_TOKEN`
3. `credential` from config

Credential references:

| Reference | Description |
| --- | --- |
| `env:DMAN_AUTH_TOKEN` | Read from an environment variable |
| `$DMAN_AUTH_TOKEN` | Short form for an environment variable |
| `file:/path/to/token` | Read from a local file |
| `literal:token` | Store a literal token in config, useful for local development |
| `gpg-agent:name` | Read via `gpg-connect-agent` |
| `keyring:name` | Read via `secret-tool` |

Server configs can also hold scoped named client tokens:

```bash
dman token create laptop --scopes read,publish,install
dman token list
dman token revoke <token-id>
```

## Commands

Primary commands:

| Command | Description |
| --- | --- |
| `dman publish` | Upload changed tracked files to the server |
| `dman install` | Download server changes into configured homes |

Helpers:

| Command | Description |
| --- | --- |
| `dman init` | Write a new config |
| `dman serve` | Run the HTTP API server |
| `dman compare` | Compare local tracked files to server state |
| `dman status` | Check server health/status |
| `dman upload <user> <path>` | Upload one file |
| `dman download <user> <path>` | Download one file |
| `dman config lint` | Validate config and summarize effective tracking |
| `dman config explain` | Show host/tag tracking resolution |
| `dman config example` | Print a complete commented example config |
| `dman token ...` | Manage scoped server tokens |
| `dman storage ...` | Inspect or migrate server storage |
| `dman backup ...` | Manage server backups |
| `dman archive ...` | Export/import local tracked files as a tar archive |
| `dman verify` | Verify server-side stored data |

Global flags:

| Flag | Description |
| --- | --- |
| `--config <path>` | Config file path |
| `--token <value>` | Temporary bearer token override |
| `--dry-run` | Plan mutating operations without executing |
| `--verbose` | Show detailed operation output |
| `--log-level info|debug` | Server log level |

## Development

```bash
go test ./...
go build -o bin/dman ./cmd/dman
```

The codebase is in active cleanup. New code should use the current strict config schema and avoid legacy aliases or unused command flags.
