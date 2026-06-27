# dman

[![pipeline status](https://git.tyss.io/cj3636/dman/badges/main/pipeline.svg?style=for-the-badge)](https://git.tyss.io/cj3636/dman/-/commits/main)
[![coverage report](https://git.tyss.io/cj3636/dman/badges/main/coverage.svg?style=for-the-badge)](https://git.tyss.io/cj3636/dman/-/commits/main)
[![Latest Release](https://git.tyss.io/cj3636/dman/-/badges/release.svg)](https://git.tyss.io/cj3636/dman/-/releases)

[![Go Report Card](https://goreportcard.com/badge/git.tyss.io/cj3636/dman?style=for-the-badge)](https://goreportcard.com/report/git.tyss.io/cj3636/dman)
[![Go Version](https://img.shields.io/github/go-mod/go-version/cj3636/dman?style=for-the-badge&logo=go)](https://golang.org/)
[![License](https://img.shields.io/badge/License-MIT-blue.svg?style=for-the-badge)](LICENSE)

**A high-performance, secure dotfile synchronization tool for LAN environments**

dman provides enterprise-grade dotfile management with a modern client-server architecture, supporting multiple storage backends, compression, atomic operations, and comprehensive observability.

---

## Table of Contents

- [Features](#features)
- [Quick Start](#quick-start)
  - [End Users](#end-users)
  - [Developers](#developers)
- [Installation](#installation)
- [Usage](#usage)
- [Configuration](#configuration)
- [Storage Backends](#storage-backends)
- [API Documentation](#api-documentation)
- [Docker Deployment](#docker-deployment)
- [Development](#development)
- [CI/CD Pipeline](#cicd-pipeline)
- [Contributing](#contributing)
- [Security](#security)
- [License](#license)

---

## Features

### Core Functionality
- **Client-Server Architecture** - Centralized dotfile storage with multi-client access
- **Atomic Operations** - Safe, transactional file operations with rollback capability
- **Bulk Operations** - Efficient tar-based bulk publish/install with streaming
- **Compression Support** - Optional gzip compression for bandwidth optimization
- **Multi-Platform** - Native support for Linux, macOS, and Windows

### Storage & Backends
- **Multiple Storage Backends** - Disk, Redis, MariaDB/MySQL support
- **Configurable Persistence** - Flexible storage configuration per environment
- **Path Safety** - Built-in traversal protection and sanitization
- **Metadata Tracking** - Comprehensive operation tracking and metrics

### Security & Authentication
- **Token-Based Authentication** - Secure Bearer token authentication
- **Path Validation** - Robust input validation and sanitization
- **Non-Root Containers** - Security-first Docker deployment
- **Audit Logging** - Comprehensive operation logging

### Operations & Monitoring
- **Health & Status Endpoints** - Built-in monitoring and observability
- **Metrics Collection** - In-memory metrics with persistence
- **Structured Logging** - Configurable log levels and formatting
- **Version Injection** - Build-time version and commit information

### Advanced Features
- **Delete Propagation** - Optional server-side file pruning
- **Change Detection** - Smart diff algorithm with optional same-file reporting
- **JSON Output** - Machine-readable output for automation
- **Race Condition Safety** - Comprehensive concurrency protection

---

## Quick Start

### End Users

#### 1. Installation

**Download Binary:**
```bash
# Linux/macOS
curl -L https://github.com/cj3636/dman/releases/latest/download/dman-linux-amd64.tar.gz | tar xz
sudo mv dman /usr/local/bin/

# Windows (PowerShell)
Invoke-WebRequest -Uri "https://github.com/cj3636/dman/releases/latest/download/dman-windows-amd64.zip" -OutFile "dman.zip"
```

**Docker:**
```bash
docker pull cj3636/dman:latest
```

#### 2. Server Setup

**Initialize Configuration:**
```bash
dman init
```

**Edit Configuration (`dman.yaml`):**
```yaml
server_url: "http://localhost:3626"
credential: "env:DMAN_AUTH_TOKEN"
storage:
  mode: "flatfile"
auth:
  tokens: []
users:
  alice:
    home: "/home/alice/"
    track:
      - ".bashrc"
      - ".vimrc"
      - ".gitconfig"
      - ".ssh/config"
  bob:
    home: "/home/bob/"
    track:
      - ".zshrc"
      - ".tmux.conf"
```

**Start Server:**
```bash
export DMAN_AUTH_TOKEN="your-secure-token-here"
dman serve --addr :3626
```

#### 3. Client Operations

**Compare Files:**
```bash
dman compare --show-same
```

**Publish Changes:**
```bash
dman publish --bulk --gzip
```

**Install Updates:**
```bash
dman install --bulk --gzip
```

**Check Status:**
```bash
dman status --json
```

### Developers

#### 1. Environment Setup

**Clone Repository:**
```bash
git clone https://git.tyss.io/cj3636/dman.git
cd dman
```

**Install Dependencies:**
```bash
go mod download
```

**Run Tests:**
```bash
make test-race coverage
```

#### 2. Development Workflow

**Local Development:**
```bash
# Start development environment
docker compose up -d

# Run local CI checks
./scripts/ci-local.sh

# Build and test
make build
./bin/dman version
```

**Code Quality:**
```bash
make fmt vet
go install honnef.co/go/tools/cmd/staticcheck@latest
staticcheck ./...
```

---

## Installation

### Binary Releases

Download pre-built binaries from [GitHub Releases](https://github.com/cj3636/dman/releases):

| Platform | Architecture | Download |
|----------|-------------|----------|
| Linux | AMD64 | `dman-linux-amd64.tar.gz` |
| Linux | ARM64 | `dman-linux-arm64.tar.gz` |
| macOS | AMD64 | `dman-darwin-amd64.tar.gz` |
| macOS | ARM64 | `dman-darwin-arm64.tar.gz` |
| Windows | AMD64 | `dman-windows-amd64.zip` |
| Windows | ARM64 | `dman-windows-arm64.zip` |

### Docker Images

```bash
docker pull cj3636/dman:latest          # Latest stable
docker pull cj3636/dman:v0.4.0          # Specific version
docker pull cj3636/dman:main            # Development
```

### Build from Source

**Prerequisites:**
- Go 1.24 or later
- Make

**Build:**
```bash
git clone https://git.tyss.io/cj3636/dman.git
cd dman
make build
```

---

## Usage

### Commands

| Command | Description | Example |
|---------|-------------|---------|
| `init` | Initialize configuration | `dman init` |
| `config lint` | Validate configuration and summarize tracking | `dman config lint --config docs/config.yaml` |
| `serve` | Start server | `dman serve --addr :3626` |
| `compare` | Compare local vs server | `dman compare --show-same --json` |
| `publish` | Upload changes | `dman publish --bulk --gzip --prune` |
| `install` | Download updates | `dman install --bulk --gzip` |
| `upload` | Upload single file | `dman upload --user alice --path .vimrc` |
| `download` | Download single file | `dman download --user alice --path .vimrc` |
| `status` | Server status | `dman status --json` |
| `token` | Manage named client tokens | `dman token create server1 --scopes read,publish,install` |
| `storage` | Manage storage modes and migrations | `dman storage status` |
| `login` | Store a legacy token in config interactively | `dman login` |
| `logout` | Clear authentication | `dman logout` |
| `version` | Show version info | `dman version` |

### Global Flags

| Flag | Description | Default |
|------|-------------|---------|
| `--config` | Configuration file path | `./dman.yaml` or `~/dman.yaml` |
| `--log-level` | Log level (info/debug) | `info` |
| `--token` | Temporary bearer token override | unset |
| `--verbose` | Enable verbose logging | `false` |

---

## Configuration

### Complete Configuration Example

```yaml
# Authentication
server_url: "http://localhost:3626"
credential: "env:DMAN_AUTH_TOKEN"
auth:
  tokens: []

# Storage configuration
storage:
  mode: "flatfile" # flatfile, mariadb-primary, flatfile-with-mariadb-backup
# storage_driver remains supported for legacy configs.
storage_driver: "flatfile"

# Global file patterns (fallback for users without specific user tracks)
track:
  - ".bashrc"
  - ".profile"
  - ".gitconfig"
  - "docs/"
  - "!docs/config.yaml"

# User-specific configurations
users:
  alice:
    home: "/home/alice/"
    track:
      - ".bashrc"
      - ".vimrc"
      - ".gitconfig"
      - ".ssh/config"
      - ".tmux.conf"
  
  bob:
    home: "/home/bob/"
    track:
      - ".zshrc"
      - ".oh-my-zsh/plugins/**/*.zsh"
      - ".config/nvim/"

# Redis configuration (when storage_driver: redis)
redis:
  addr: "127.0.0.1:6379"
  password: ""
  db: 0
  tls: false

# MariaDB configuration (when storage.mode uses MariaDB)
db:
  addr: "127.0.0.1:3306"
  db: "dman"
  user: "dman"
  credential: "env:DMAN_DB_PASSWORD"
  password: ""
  tls: false
```

**Notes on tracking and migration**

- `track` entries support common shell globbing, including `**` for recursive directories, `?`, character classes, and brace
  expansions (e.g., `configs/{dev,prod}.yaml`). Prefix an entry with `!` to exclude files or directories from tracking.
- Each user inherits the global `track` list when their personal list is empty; the built-in defaults mirror `docs/config.yaml`.
- Legacy configurations that used `include` are automatically migrated into `track` on load, but you should rename the key to
  `track` for clarity and future compatibility.
- Validate your configuration and view each user's effective include/exclude sets with `dman config lint --config <path>`.

### Environment Variables

- `DMAN_VERIFY_WRITE=1` - Enable post-write hash verification
- `DMAN_AUTH_TOKEN` - Bearer token used by `credential: env:DMAN_AUTH_TOKEN` or as a runtime override
- `DMAN_DB_PASSWORD` - MariaDB password when using `db.credential: env:DMAN_DB_PASSWORD`
- `DMAN_SERVER_URL` - Override server URL

### Credentials and Tokens

Keep production secrets out of YAML. Use `credential` to point at a runtime source:

```yaml
server_url: "https://dman.example.com"
credential: "env:DMAN_AUTH_TOKEN"
```

Supported credential references:

| Reference | Description |
|-----------|-------------|
| `$DMAN_AUTH_TOKEN` or `env:DMAN_AUTH_TOKEN` | Read from an environment variable |
| `file:/etc/dman/token` | Read a token from a local file |
| `keyring:dman-production` | Read from the desktop/libsecret keyring via `secret-tool` |
| `ssh-keyring:dman-production` | Alias for keyring lookup on Linux desktops |
| `gpg-agent:dman-production` | Read cached secret material through `gpg-connect-agent` |
| `literal:token` or legacy `auth_token` | Development/testing only |

For named clients, store only token hashes in the server config:

```bash
dman --config /etc/dman/dman.yaml token create server1 --scopes read,publish,install
dman --config /etc/dman/dman.yaml token list
dman --config /etc/dman/dman.yaml token revoke tok-20260627120000
dman --config /etc/dman/dman.yaml token rotate tok-20260627120000
```

Available scopes are `read`, `publish`, `install`, `delete`, `backup`, `restore`, `migration`, and `admin`. Existing `auth_token` configurations remain compatible and are treated as all-scope legacy tokens.

---

## Storage Backends

### Disk Storage (Default)
- **Use Case:** Single-server deployments, development
- **Configuration:** `storage.mode: "flatfile"`
- **Data Location:** `./data/` directory
- **Status:** Stable

### Redis Storage
- **Use Case:** High-performance, distributed deployments
- **Configuration:** `storage_driver: "redis"`
- **Features:** In-memory performance, persistence, clustering
- **Status:** Experimental - Real Redis backend with chunked storage

### MariaDB/MySQL Primary Storage
- **Use Case:** Server deployments that need database-managed durable storage
- **Configuration:** `storage.mode: "mariadb-primary"`
- **Features:** InnoDB tables, schema migration tracking, transactional replacement, chunked file content, SHA-256 metadata, and clear startup failure when MariaDB is unavailable
- **Status:** Implemented; optional integration tests require `DMAN_TEST_MARIA_*` variables

### Flat-file With MariaDB Backup
- **Use Case:** Keep flat files authoritative while maintaining a verified MariaDB copy
- **Configuration:** `storage.mode: "flatfile-with-mariadb-backup"`
- **Behavior:** Writes flat-file storage first, then writes MariaDB. If the MariaDB backup write fails, the operation reports an error instead of silently claiming full success.
- **Status:** Implemented

### Redis In-Memory (Testing)
- **Use Case:** Testing and development
- **Configuration:** `storage_driver: "redis-mem"`
- **Features:** No persistence, fast testing
- **Status:** Scaffold for development

### Storage Commands

```bash
dman storage status
dman storage verify
dman storage migrate flatfile mariadb-primary --dry-run
dman storage migrate flatfile mariadb-primary
dman storage migrate mariadb-primary flatfile
dman storage enable-mariadb-backup
dman storage disable-mariadb-backup
dman storage export-flatfile ./exported-data
```

Migrations copy data without deleting the source, verify hashes before switching `storage.mode`, and create a pre-migration flat-file export under `data/storage-backups/` unless `--no-backup` is supplied. `export-flatfile` writes inspectable files plus `_dman/manifest.json`.

MariaDB file content is stored in 512 KiB chunks so normal dman publishes do not require changing an existing server's `max_allowed_packet`. If MariaDB still reports `Got a packet bigger than 'max_allowed_packet'`, confirm the server is running the updated dman binary, restart it so schema migrations run, and then retry the publish. Raising `max_allowed_packet` is only a fallback for unusually constrained database installations.

---

## API Documentation

### Endpoints

| Method | Endpoint | Auth | Description |
|--------|----------|------|-------------|
| GET | `/health` | No | Server health check |
| GET | `/status` | Yes | Detailed server status |
| POST | `/compare` | Yes | Compare file inventories |
| POST | `/publish` | Yes | Bulk file upload (tar) |
| POST | `/install` | Yes | Bulk file download (tar) |
| POST | `/prune` | Yes | Delete server files |
| PUT | `/upload` | Yes | Upload single file |
| GET | `/download` | Yes | Download single file |

### Response Examples

**Health Check:**
```json
{
  "ok": true,
  "version": "v0.4.0",
  "build_time": "2025-10-11T20:30:00Z",
  "commit": "89f140f",
  "server_time": "2025-10-11T20:35:00Z"
}
```

**Status:**
```json
{
  "files_total": 42,
  "bytes_total": 123456,
  "users": [
    {
      "user": "alice",
      "files": 30,
      "bytes": 90000
    }
  ],
  "last_publish": "2025-10-11T20:30:00Z",
  "last_install": "2025-10-11T20:32:00Z",
  "metrics": {
    "uptime": 1225877,
    "publish_requests": 10,
    "install_requests": 8
  }
}
```

---

## Docker Deployment

### Single Container

```bash
docker run -d \
  --name dman-server \
  -p 3626:3626 \
  -v dman_data:/app/data \
  -v ./dman.yaml:/app/dman.yaml:ro \
  cj3636/dman:latest serve --addr :3626
```

### Docker Compose

```yaml
services:
  dman:
    image: cj3636/dman:latest
    ports:
      - "3626:3626"
    volumes:
      - dman_data:/app/data
      - ./dman.yaml:/app/dman.yaml:ro
    environment:
      - DMAN_VERIFY_WRITE=1
    secrets:
      - dman_auth_token
    restart: unless-stopped

volumes:
  dman_data:

secrets:
  dman_auth_token:
    file: ./secrets/dman_auth_token
```

For Docker secrets, set `credential: file:/run/secrets/dman_auth_token` in `dman.yaml`. For systemd, see [docs/dman.service](docs/dman.service) and place `DMAN_AUTH_TOKEN=...` in `/etc/dman/dman.env` with `0600` permissions.

---

## Development

### Prerequisites

- Go 1.24+
- Docker & Docker Compose
- Make

### Getting Started

```bash
# Clone repository
git clone https://git.tyss.io/cj3636/dman.git
cd dman

# Install dependencies
go mod download

# Run tests
make test test-race coverage

# Build
make build

# Local development
docker compose up -d
./scripts/ci-local.sh
```

### Testing

```bash
# Unit tests
make test

# Race condition tests
make test-race

# Coverage analysis
make coverage

# Coverage threshold check
make coverage-threshold

# Local CI simulation
./scripts/ci-local.sh

# Benchmark tests
go test -bench=. ./internal/storage/
```

---

## CI/CD Pipeline

The project uses GitLab CI/CD with comprehensive testing and deployment:

### Stages

1. **Validate** - Format, lint, and module verification
2. **Test** - Unit tests, race conditions, coverage analysis
3. **Build** - Multi-architecture binary compilation
4. **Security** - Security scanning and vulnerability detection
5. **Package** - Docker images and release artifacts
6. **Deploy** - Staging and production deployment

### Coverage Requirements

- Minimum 70% test coverage
- Race condition testing
- Property-based testing for core algorithms

See [CI/CD Documentation](docs/CI-CD.md) for detailed pipeline information.

---

## Contributing

### Development Workflow

1. Fork the repository
2. Create a feature branch (`git checkout -b feature/amazing-feature`)
3. Make your changes
4. Add tests for new functionality
5. Run the test suite (`make test test-race coverage`)
6. Commit your changes (`git commit -m 'Add amazing feature'`)
7. Push to the branch (`git push origin feature/amazing-feature`)
8. Open a Pull Request

### Code Standards

- Follow Go best practices and idioms
- Maintain test coverage above 70%
- Include comprehensive documentation
- Use structured logging
- Handle errors gracefully

---

## Security

### Reporting Vulnerabilities

Please report security vulnerabilities to [security@tyss.io](mailto:security@tyss.io).

### Security Features

- Bearer token authentication
- Credential references for environment, file, keyring, and gpg-agent sources
- Named client tokens stored as SHA-256 hashes with scopes, expiration, rotation, and revocation
- Path traversal protection
- Input validation and sanitization
- Non-root container execution
- Security scanning in CI/CD

---

## License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

---

**For questions, issues, or contributions, visit [git.tyss.io/cj3636/dman](https://git.tyss.io/cj3636/dman)**
