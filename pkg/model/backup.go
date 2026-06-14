package model

import "time"

type BackupFile struct {
	User string `json:"user"`
	Path string `json:"path"`
	Hash string `json:"hash"`
	Size int64  `json:"size"`
}

type Backup struct {
	ID             string       `json:"id"`
	CreatedAt      time.Time    `json:"created_at"`
	SourceOp       string       `json:"source_operation"` // e.g., "publish", "manual"
	ClientIdentity string       `json:"client_identity"`
	Manifest       []BackupFile `json:"manifest"`
	TotalFiles     int          `json:"total_files"`
	TotalBytes     int64        `json:"total_bytes"`
	StorageBackend string       `json:"storage_backend"`
	Description    string       `json:"description,omitempty"`
}

type BackupList struct {
	Backups []Backup `json:"backups"`
}
