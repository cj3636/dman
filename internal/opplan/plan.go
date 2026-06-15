package opplan

import (
	"encoding/json"

	"git.tyss.io/cj3636/dman/pkg/model"
)

type ActionType string

const (
	ActionCreate    ActionType = "create"
	ActionUpdate    ActionType = "update"
	ActionDelete    ActionType = "delete"
	ActionUnchanged ActionType = "unchanged"
)

type FileAction struct {
	User  string     `json:"user"`
	Path  string     `json:"path"`
	Type  ActionType `json:"type"`
	Bytes int64      `json:"bytes,omitempty"`
}

type BackupAction struct {
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

type Plan struct {
	Operation          string         `json:"operation"`
	Creates            []FileAction   `json:"creates,omitempty"`
	Updates            []FileAction   `json:"updates,omitempty"`
	Deletes            []FileAction   `json:"deletes,omitempty"`
	Unchanged          []FileAction   `json:"unchanged,omitempty"`
	Conflicts          []FileAction   `json:"conflicts,omitempty"`
	Blocked            []FileAction   `json:"blocked,omitempty"`
	BytesTransferred   int64          `json:"bytes_transferred"`
	TotalResultingSize int64          `json:"total_resulting_size"`
	Backups            []BackupAction `json:"backups,omitempty"`
	Warnings           []string       `json:"warnings,omitempty"`
	Errors             []string       `json:"errors,omitempty"`
}

func New(operation string) *Plan { return &Plan{Operation: operation} }

func (p *Plan) Add(action FileAction) {
	switch action.Type {
	case ActionCreate:
		p.Creates = append(p.Creates, action)
		p.BytesTransferred += action.Bytes
		p.TotalResultingSize += action.Bytes
	case ActionUpdate:
		p.Updates = append(p.Updates, action)
		p.BytesTransferred += action.Bytes
		p.TotalResultingSize += action.Bytes
	case ActionDelete:
		p.Deletes = append(p.Deletes, action)
	case ActionUnchanged:
		p.Unchanged = append(p.Unchanged, action)
		p.TotalResultingSize += action.Bytes
	}
}

func (p *Plan) MutatingActions() []FileAction {
	actions := make([]FileAction, 0, len(p.Creates)+len(p.Updates)+len(p.Deletes))
	actions = append(actions, p.Creates...)
	actions = append(actions, p.Updates...)
	actions = append(actions, p.Deletes...)
	return actions
}

func (p *Plan) Summary() map[string]any {
	return map[string]any{
		"operation":            p.Operation,
		"creates":              len(p.Creates),
		"updates":              len(p.Updates),
		"deletes":              len(p.Deletes),
		"unchanged":            len(p.Unchanged),
		"conflicts":            len(p.Conflicts),
		"blocked":              len(p.Blocked),
		"bytes_transferred":    p.BytesTransferred,
		"total_resulting_size": p.TotalResultingSize,
		"warnings":             len(p.Warnings),
		"errors":               len(p.Errors),
	}
}

func (p *Plan) JSON() ([]byte, error) { return json.Marshal(p) }

func FromChanges(operation string, changes []model.Change, sizes map[string]int64) *Plan {
	p := New(operation)
	for _, ch := range changes {
		key := ch.User + "/" + ch.Path
		action := FileAction{User: ch.User, Path: ch.Path, Bytes: sizes[key]}
		switch ch.Type {
		case model.ChangeAdd:
			action.Type = ActionCreate
		case model.ChangeModify:
			action.Type = ActionUpdate
		case model.ChangeDelete:
			action.Type = ActionDelete
		case model.ChangeSame:
			action.Type = ActionUnchanged
		default:
			p.Warnings = append(p.Warnings, "unknown change type: "+string(ch.Type))
			continue
		}
		p.Add(action)
	}
	return p
}
