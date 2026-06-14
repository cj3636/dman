package model

import "time"

// OperationPlan describes a detailed plan of a mutating operation (publish, install, prune, etc.)
type OperationPlan struct {
	ID                 string       `json:"id"`
	Operation          string       `json:"operation"` // e.g., "publish", "install", "delete"
	CreatedAt          time.Time    `json:"created_at"`
	FilesToCreate      []FileAction `json:"files_to_create"`
	FilesToUpdate      []FileAction `json:"files_to_update"`
	FilesToDelete      []FileAction `json:"files_to_delete"`
	FilesUnchanged     []FileAction `json:"files_unchanged"`
	Conflicts          []Conflict   `json:"conflicts,omitempty"`
	BytesTransferred   int64        `json:"bytes_transferred"`
	TotalResultingSize int64        `json:"total_resulting_size"`
	BackupActions      []string     `json:"backup_actions,omitempty"`
	Warnings           []string     `json:"warnings,omitempty"`
	Errors             []string     `json:"errors,omitempty"`
}

// FileAction describes a single file action within an operation plan
type FileAction struct {
	User string `json:"user"`
	Path string `json:"path"`
	Size int64  `json:"size"`
	Hash string `json:"hash"`
}

// Conflict describes a blocked operation or file conflict
type Conflict struct {
	User   string `json:"user"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// AddWarning adds a warning to the plan
func (p *OperationPlan) AddWarning(msg string) {
	p.Warnings = append(p.Warnings, msg)
}

// AddError adds an error to the plan
func (p *OperationPlan) AddError(msg string) {
	p.Errors = append(p.Errors, msg)
}
