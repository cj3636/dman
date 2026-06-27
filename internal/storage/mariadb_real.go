package storage

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"time"

	"git.tyss.io/cj3636/dman/internal/config"
	"github.com/go-sql-driver/mysql"
)

const (
	mariaMaxRetries    = 3
	mariaSchemaVersion = 1
	mariaChunkSize     = 512 * 1024
)

type mariaRealBackend struct{ db *sql.DB }

func NewMariaBackend(cfgRoot string) (Backend, error) {
	return nil, errors.New("use NewMariaRealBackend for configured instance")
}

func (m *mariaRealBackend) BackendName() string { return "mariadb-primary" }

func (m *mariaRealBackend) retry(ctx context.Context, op string, fn func() error) error {
	var err error
	backoff := 50 * time.Millisecond
	for attempt := 0; attempt < mariaMaxRetries; attempt++ {
		err = fn()
		if err == nil {
			return nil
		}
		if !retryableStorageError(err) {
			return fmt.Errorf("%s failed: %w", op, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff *= 2
	}
	return fmt.Errorf("%s failed after retries: %w", op, err)
}

func NewMariaRealBackend(cfg *config.Config) (Backend, error) {
	m := cfg.Maria
	password := m.Password
	if m.Credential != "" {
		value, err := config.ResolveCredential(m.Credential)
		if err != nil {
			return nil, fmt.Errorf("resolve MariaDB credential: %w", err)
		}
		password = value
	}

	tlsName, err := registerMariaTLS(m)
	if err != nil {
		return nil, err
	}

	netName := "tcp"
	addr := m.Addr
	if m.Socket != "" {
		netName = "unix"
		addr = m.Socket
	}
	mysqlCfg := mysql.NewConfig()
	mysqlCfg.User = m.User
	mysqlCfg.Passwd = password
	mysqlCfg.Net = netName
	mysqlCfg.Addr = addr
	mysqlCfg.DBName = m.DB
	mysqlCfg.ParseTime = true
	mysqlCfg.Loc = time.UTC
	mysqlCfg.Params = map[string]string{"charset": "utf8mb4"}
	if tlsName != "" {
		mysqlCfg.TLSConfig = tlsName
	} else if m.TLS {
		mysqlCfg.TLSConfig = "true"
	}

	db, err := sql.Open("mysql", mysqlCfg.FormatDSN())
	if err != nil {
		return nil, err
	}
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetMaxIdleConns(5)
	db.SetMaxOpenConns(25)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect MariaDB: %w", err)
	}
	b := &mariaRealBackend{db: db}
	if err := b.ensureSchema(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return b, nil
}

func registerMariaTLS(m config.Maria) (string, error) {
	if !m.TLS || (m.TLSCA == "" && m.TLSCert == "" && m.TLSKey == "" && m.TLSServerName == "" && !m.TLSInsecureSkip) {
		return "", nil
	}
	conf := &tls.Config{InsecureSkipVerify: m.TLSInsecureSkip}
	if m.TLSServerName != "" {
		conf.ServerName = m.TLSServerName
	}
	if m.TLSCA != "" {
		pem, err := os.ReadFile(m.TLSCA)
		if err != nil {
			return "", err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return "", errors.New("failed to append MariaDB CA")
		}
		conf.RootCAs = pool
	}
	if m.TLSCert != "" && m.TLSKey != "" {
		cert, err := tls.LoadX509KeyPair(m.TLSCert, m.TLSKey)
		if err != nil {
			return "", err
		}
		conf.Certificates = []tls.Certificate{cert}
	}
	name := "dman_mariadb_custom"
	_ = mysql.RegisterTLSConfig(name, conf)
	return name, nil
}

func (m *mariaRealBackend) ensureSchema(ctx context.Context) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS dman_schema_migrations (
		version INT NOT NULL PRIMARY KEY,
		applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS dman_files (
		user_name VARCHAR(128) NOT NULL,
		rel_hash BINARY(32) NOT NULL,
		rel_path TEXT NOT NULL,
		size_bytes BIGINT NOT NULL,
		sha256 CHAR(64) NOT NULL,
		data LONGBLOB NULL,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
		PRIMARY KEY (user_name, rel_hash),
		KEY idx_dman_files_user (user_name)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE dman_files MODIFY COLUMN data LONGBLOB NULL`); err != nil {
		return fmt.Errorf("migrate dman_files data column: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS dman_file_chunks (
		user_name VARCHAR(128) NOT NULL,
		rel_hash BINARY(32) NOT NULL,
		chunk_index INT NOT NULL,
		data MEDIUMBLOB NOT NULL,
		PRIMARY KEY (user_name, rel_hash, chunk_index),
		CONSTRAINT fk_dman_file_chunks_file
			FOREIGN KEY (user_name, rel_hash)
			REFERENCES dman_files (user_name, rel_hash)
			ON DELETE CASCADE
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS dman_audit_events (
		id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
		event_time TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		event_type VARCHAR(64) NOT NULL,
		details JSON NULL
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT IGNORE INTO dman_schema_migrations (version) VALUES (?)`, mariaSchemaVersion); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *mariaRealBackend) sanitize(user, rel string) (string, string, []byte, error) {
	if user == "" {
		return "", "", nil, errors.New("empty user")
	}
	rel, err := sanitizeRelPath(rel)
	if err != nil {
		return "", "", nil, err
	}
	key := sha256.Sum256([]byte(rel))
	return user, rel, key[:], nil
}

func (m *mariaRealBackend) Save(user, rel string, r io.Reader) error {
	u, p, relHash, err := m.sanitize(user, rel)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("save failed: %w", err)
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO dman_files
			(user_name, rel_hash, rel_path, size_bytes, sha256, data)
			VALUES (?, ?, ?, ?, ?, ?)
			ON DUPLICATE KEY UPDATE
				rel_path=VALUES(rel_path),
				size_bytes=VALUES(size_bytes),
				sha256=VALUES(sha256),
				data=VALUES(data),
				updated_at=CURRENT_TIMESTAMP`,
		u, relHash, p, 0, "", nil)
	if err != nil {
		return fmt.Errorf("save failed: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM dman_file_chunks WHERE user_name=? AND rel_hash=?`, u, relHash); err != nil {
		return fmt.Errorf("save failed: %w", err)
	}
	size, hashHex, err := m.saveChunks(ctx, tx, u, relHash, r)
	if err != nil {
		return fmt.Errorf("save failed: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE dman_files SET size_bytes=?, sha256=?, updated_at=CURRENT_TIMESTAMP WHERE user_name=? AND rel_hash=?`, size, hashHex, u, relHash); err != nil {
		return fmt.Errorf("save failed: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("save failed: %w", err)
	}
	return nil
}

func (m *mariaRealBackend) saveChunks(ctx context.Context, tx *sql.Tx, user string, relHash []byte, r io.Reader) (int64, string, error) {
	buf := make([]byte, mariaChunkSize)
	h := sha256.New()
	var size int64
	idx := 0
	for {
		n, readErr := io.ReadFull(r, buf)
		if readErr == io.ErrUnexpectedEOF || readErr == io.EOF {
			if n > 0 {
				if err := insertMariaChunk(ctx, tx, h, user, relHash, idx, buf[:n]); err != nil {
					return size, "", err
				}
				size += int64(n)
			}
			break
		}
		if readErr != nil {
			return size, "", readErr
		}
		if err := insertMariaChunk(ctx, tx, h, user, relHash, idx, buf[:n]); err != nil {
			return size, "", err
		}
		size += int64(n)
		idx++
	}
	return size, hex.EncodeToString(h.Sum(nil)), nil
}

func insertMariaChunk(ctx context.Context, tx *sql.Tx, h hash.Hash, user string, relHash []byte, idx int, chunk []byte) error {
	if _, err := h.Write(chunk); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO dman_file_chunks (user_name, rel_hash, chunk_index, data) VALUES (?, ?, ?, ?)`, user, relHash, idx, chunk)
	return err
}

func (m *mariaRealBackend) Open(user, rel string) (*os.File, error) {
	u, _, relHash, err := m.sanitize(user, rel)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var hasInline bool
	var data []byte
	err = m.retry(ctx, "open", func() error {
		row := m.db.QueryRowContext(ctx, `SELECT data IS NOT NULL, COALESCE(data, '') FROM dman_files WHERE user_name=? AND rel_hash=?`, u, relHash)
		return row.Scan(&hasInline, &data)
	})
	if err != nil {
		return nil, err
	}
	if hasInline {
		return tempMariaFile(data)
	}

	f, err := os.CreateTemp("", ".dman-maria-*.")
	if err != nil {
		return nil, err
	}
	rows, err := m.db.QueryContext(ctx, `SELECT data FROM dman_file_chunks WHERE user_name=? AND rel_hash=? ORDER BY chunk_index`, u, relHash)
	if err != nil {
		f.Close()
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var chunk []byte
		if err := rows.Scan(&chunk); err != nil {
			f.Close()
			return nil, err
		}
		if _, err := f.Write(chunk); err != nil {
			f.Close()
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		f.Close()
		return nil, err
	}
	if _, err := f.Seek(0, 0); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func tempMariaFile(data []byte) (*os.File, error) {
	f, err := os.CreateTemp("", ".dman-maria-*.")
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return nil, err
	}
	if _, err := f.Seek(0, 0); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (m *mariaRealBackend) List() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var out []string
	err := m.retry(ctx, "list", func() error {
		rows, err := m.db.QueryContext(ctx, `SELECT user_name, rel_path FROM dman_files ORDER BY user_name, rel_path`)
		if err != nil {
			return err
		}
		defer rows.Close()
		out = out[:0]
		for rows.Next() {
			var u, r string
			if err := rows.Scan(&u, &r); err != nil {
				return err
			}
			out = append(out, u+"/"+r)
		}
		return rows.Err()
	})
	return out, err
}

func (m *mariaRealBackend) Delete(user, rel string) error {
	u, _, relHash, err := m.sanitize(user, rel)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return m.retry(ctx, "delete", func() error {
		tx, err := m.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `DELETE FROM dman_files WHERE user_name=? AND rel_hash=?`, u, relHash); err != nil {
			return err
		}
		return tx.Commit()
	})
}
