// Package plan builds immutable, deterministic descriptions of synchronization
// operations. Execution code is expected to validate a plan immediately before
// consuming it and to enforce the recorded source and target preconditions.
package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"git.tyss.io/cj3636/dman/internal/pathutil"
)

const (
	CurrentVersion = 1
	// MaxActions bounds memory, manifest, and validation work for every plan.
	MaxActions = 100_000
)

type Direction string

const (
	Publish Direction = "publish"
	Install Direction = "install"
)

type ActionKind string

const (
	Create    ActionKind = "create"
	Update    ActionKind = "update"
	Delete    ActionKind = "delete"
	Unchanged ActionKind = "unchanged"
	Preserve  ActionKind = "preserve"
)

// FileState records content plus observed permission bits for preconditions.
// Classification compares Size and SHA256; a mode-only difference is
// unchanged. Execution preserves destination permissions on updates and uses
// an owner-only mode on creates instead of copying source permissions.
type FileState struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Mode   uint32 `json:"mode"`
}

type Item struct {
	User  string    `json:"user"`
	Path  string    `json:"path"`
	State FileState `json:"state"`
}

type Action struct {
	Kind   ActionKind `json:"kind"`
	User   string     `json:"user"`
	Path   string     `json:"path"`
	Local  *FileState `json:"local"`
	Remote *FileState `json:"remote"`
}

type Plan struct {
	Version   int       `json:"version"`
	ID        string    `json:"id"`
	Direction Direction `json:"direction"`
	Prune     bool      `json:"prune"`
	Actions   []Action  `json:"actions"`
}

type Summary struct {
	Creates       int   `json:"creates"`
	Updates       int   `json:"updates"`
	Deletes       int   `json:"deletes"`
	Unchanged     int   `json:"unchanged"`
	Preserved     int   `json:"preserved"`
	Mutations     int   `json:"mutations"`
	TransferFiles int   `json:"transfer_files"`
	TransferBytes int64 `json:"transfer_bytes"`
}

type itemKey struct {
	user string
	path string
}

// Build creates a canonical plan from complete local and remote inventories.
// Input order never affects action order or the plan ID.
func Build(direction Direction, prune bool, local, remote []Item) (Plan, error) {
	if !direction.valid() {
		return Plan{}, fmt.Errorf("invalid direction %q", direction)
	}
	localByKey, err := indexItems("local", local)
	if err != nil {
		return Plan{}, err
	}
	remoteByKey, err := indexItems("remote", remote)
	if err != nil {
		return Plan{}, err
	}

	keys := make([]itemKey, 0, len(localByKey)+len(remoteByKey))
	seen := make(map[itemKey]struct{}, len(localByKey)+len(remoteByKey))
	for key := range localByKey {
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	for key := range remoteByKey {
		if _, ok := seen[key]; ok {
			continue
		}
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return lessKey(keys[i], keys[j]) })
	if err := rejectCaseCollisions(keys); err != nil {
		return Plan{}, err
	}

	actions := make([]Action, 0, len(keys))
	for _, key := range keys {
		localItem, hasLocal := localByKey[key]
		remoteItem, hasRemote := remoteByKey[key]
		var localState, remoteState *FileState
		if hasLocal {
			localState = cloneState(&localItem.State)
		}
		if hasRemote {
			remoteState = cloneState(&remoteItem.State)
		}
		kind, err := classify(direction, prune, localState, remoteState)
		if err != nil {
			return Plan{}, fmt.Errorf("classify %s:%s: %w", key.user, key.path, err)
		}
		actions = append(actions, Action{
			Kind:   kind,
			User:   key.user,
			Path:   key.path,
			Local:  localState,
			Remote: remoteState,
		})
	}

	p := Plan{
		Version:   CurrentVersion,
		Direction: direction,
		Prune:     prune,
		Actions:   actions,
	}
	p.ID, err = p.expectedID()
	if err != nil {
		return Plan{}, err
	}
	if err := p.Validate(); err != nil {
		return Plan{}, err
	}
	return p, nil
}

// Validate verifies canonical ordering, action classification, file states,
// and the content-derived plan ID.
func (p Plan) Validate() error {
	if p.Version != CurrentVersion {
		return fmt.Errorf("unsupported plan version %d", p.Version)
	}
	if !p.Direction.valid() {
		return fmt.Errorf("invalid direction %q", p.Direction)
	}
	if p.Actions == nil {
		return errors.New("actions must be a canonical empty array, not null")
	}
	if len(p.Actions) > MaxActions {
		return fmt.Errorf("plan has %d actions; maximum is %d", len(p.Actions), MaxActions)
	}

	var previous itemKey
	foldedKeys := make(map[string]itemKey, len(p.Actions))
	seenPaths := make(map[itemKey]struct{}, len(p.Actions))
	var transferBytes int64
	for i, action := range p.Actions {
		if err := pathutil.ValidateUser(action.User); err != nil {
			return fmt.Errorf("action %d: %w", i, err)
		}
		if err := pathutil.ValidateRelativePath(action.Path); err != nil {
			return fmt.Errorf("action %d: %w", i, err)
		}
		key := itemKey{user: action.User, path: action.Path}
		folded := foldedKey(key)
		if existing, ok := foldedKeys[folded]; ok && existing != key {
			return fmt.Errorf("actions %s:%s and %s:%s differ only by case", existing.user, existing.path, key.user, key.path)
		}
		foldedKeys[folded] = key
		for parent := logicalParent(action.Path); parent != ""; parent = logicalParent(parent) {
			if _, ok := seenPaths[itemKey{user: action.User, path: parent}]; ok {
				return fmt.Errorf("file/directory topology transition between %s:%s and %s:%s is not supported in one plan", action.User, parent, action.User, action.Path)
			}
		}
		seenPaths[key] = struct{}{}
		if i > 0 && !lessKey(previous, key) {
			if previous == key {
				return fmt.Errorf("duplicate action for %s:%s", action.User, action.Path)
			}
			return fmt.Errorf("actions are not sorted at %s:%s", action.User, action.Path)
		}
		previous = key

		if action.Local != nil {
			if err := ValidateFileState(*action.Local); err != nil {
				return fmt.Errorf("action %d local state: %w", i, err)
			}
		}
		if action.Remote != nil {
			if err := ValidateFileState(*action.Remote); err != nil {
				return fmt.Errorf("action %d remote state: %w", i, err)
			}
		}
		expected, err := classify(p.Direction, p.Prune, action.Local, action.Remote)
		if err != nil {
			return fmt.Errorf("action %d: %w", i, err)
		}
		if action.Kind != expected {
			return fmt.Errorf("action %d kind %q is misclassified; expected %q", i, action.Kind, expected)
		}
		if action.Kind.IsTransfer() {
			source, ok := p.SourceState(action)
			if !ok {
				return fmt.Errorf("action %d transfer has no source state", i)
			}
			if source.Size > math.MaxInt64-transferBytes {
				return errors.New("total transfer size overflows int64")
			}
			transferBytes += source.Size
		}
	}

	if !validHash(p.ID) {
		return errors.New("plan ID must be a lowercase SHA-256 digest")
	}
	expectedID, err := p.expectedID()
	if err != nil {
		return err
	}
	if p.ID != expectedID {
		return fmt.Errorf("plan ID mismatch: got %s, expected %s", p.ID, expectedID)
	}
	return nil
}

// ValidateFileState validates a portable file state independently of a plan.
func ValidateFileState(state FileState) error {
	if state.Size < 0 {
		return errors.New("size must not be negative")
	}
	if !validHash(state.SHA256) {
		return errors.New("sha256 must be a lowercase SHA-256 digest")
	}
	if state.Mode&^uint32(0o777) != 0 {
		return fmt.Errorf("mode %#o contains non-permission bits", state.Mode)
	}
	return nil
}

func (p Plan) Summary() Summary {
	var summary Summary
	for _, action := range p.Actions {
		switch action.Kind {
		case Create:
			summary.Creates++
		case Update:
			summary.Updates++
		case Delete:
			summary.Deletes++
		case Unchanged:
			summary.Unchanged++
		case Preserve:
			summary.Preserved++
		}
		if action.Kind.IsMutation() {
			summary.Mutations++
		}
		if action.Kind.IsTransfer() {
			summary.TransferFiles++
			if source, ok := p.SourceState(action); ok {
				if source.Size > math.MaxInt64-summary.TransferBytes {
					summary.TransferBytes = math.MaxInt64
				} else {
					summary.TransferBytes += source.Size
				}
			}
		}
	}
	return summary
}

func (kind ActionKind) IsTransfer() bool { return kind == Create || kind == Update }

func (kind ActionKind) IsMutation() bool { return kind.IsTransfer() || kind == Delete }

// TransferActions returns a detached copy of create and update actions.
func (p Plan) TransferActions() []Action { return p.actionsMatching(ActionKind.IsTransfer) }

// MutationActions returns a detached copy of create, update, and delete actions.
func (p Plan) MutationActions() []Action { return p.actionsMatching(ActionKind.IsMutation) }

// SourceState returns the state on the authoritative side of the operation.
// It is absent for delete/preserve actions because the source does not exist.
func (p Plan) SourceState(action Action) (*FileState, bool) {
	var state *FileState
	switch p.Direction {
	case Publish:
		state = action.Local
	case Install:
		state = action.Remote
	default:
		return nil, false
	}
	if state == nil {
		return nil, false
	}
	return cloneState(state), true
}

// TargetState returns the state observed on the side that execution will
// mutate. It is absent for creates.
func (p Plan) TargetState(action Action) (*FileState, bool) {
	var state *FileState
	switch p.Direction {
	case Publish:
		state = action.Remote
	case Install:
		state = action.Local
	default:
		return nil, false
	}
	if state == nil {
		return nil, false
	}
	return cloneState(state), true
}

// SourceItem returns an inventory item for the authoritative source state.
func (p Plan) SourceItem(action Action) (Item, bool) {
	state, ok := p.SourceState(action)
	if !ok {
		return Item{}, false
	}
	return Item{User: action.User, Path: action.Path, State: *state}, true
}

func (p Plan) actionsMatching(match func(ActionKind) bool) []Action {
	actions := make([]Action, 0, len(p.Actions))
	for _, action := range p.Actions {
		if match(action.Kind) {
			actions = append(actions, cloneAction(action))
		}
	}
	return actions
}

func indexItems(label string, items []Item) (map[itemKey]Item, error) {
	indexed := make(map[itemKey]Item, len(items))
	for i, item := range items {
		if err := pathutil.ValidateUser(item.User); err != nil {
			return nil, fmt.Errorf("%s item %d: %w", label, i, err)
		}
		if err := pathutil.ValidateRelativePath(item.Path); err != nil {
			return nil, fmt.Errorf("%s item %d: %w", label, i, err)
		}
		if err := ValidateFileState(item.State); err != nil {
			return nil, fmt.Errorf("%s item %d state: %w", label, i, err)
		}
		key := itemKey{user: item.User, path: item.Path}
		if _, exists := indexed[key]; exists {
			return nil, fmt.Errorf("duplicate %s item for %s:%s", label, item.User, item.Path)
		}
		indexed[key] = item
	}
	return indexed, nil
}

func classify(direction Direction, prune bool, local, remote *FileState) (ActionKind, error) {
	if !direction.valid() {
		return "", fmt.Errorf("invalid direction %q", direction)
	}
	switch {
	case local != nil && remote != nil:
		if sameContent(*local, *remote) {
			return Unchanged, nil
		}
		return Update, nil
	case local == nil && remote == nil:
		return "", errors.New("both local and remote state are absent")
	case direction == Publish && local != nil:
		return Create, nil
	case direction == Install && remote != nil:
		return Create, nil
	case prune:
		return Delete, nil
	default:
		return Preserve, nil
	}
}

func sameContent(a, b FileState) bool {
	return a.Size == b.Size && a.SHA256 == b.SHA256
}

func (direction Direction) valid() bool { return direction == Publish || direction == Install }

func lessKey(a, b itemKey) bool {
	if a.user != b.user {
		return a.user < b.user
	}
	return a.path < b.path
}

func rejectCaseCollisions(keys []itemKey) error {
	seen := make(map[string]itemKey, len(keys))
	for _, key := range keys {
		folded := foldedKey(key)
		if existing, ok := seen[folded]; ok && existing != key {
			return fmt.Errorf("paths %s:%s and %s:%s differ only by case", existing.user, existing.path, key.user, key.path)
		}
		seen[folded] = key
	}
	return nil
}

func foldedKey(key itemKey) string {
	return strings.ToLower(key.user) + "\x00" + strings.ToLower(key.path)
}

func logicalParent(rel string) string {
	if separator := strings.LastIndexByte(rel, '/'); separator >= 0 {
		return rel[:separator]
	}
	return ""
}

func (p Plan) expectedID() (string, error) {
	canonical := struct {
		Version   int       `json:"version"`
		Direction Direction `json:"direction"`
		Prune     bool      `json:"prune"`
		Actions   []Action  `json:"actions"`
	}{
		Version:   p.Version,
		Direction: p.Direction,
		Prune:     p.Prune,
		Actions:   p.Actions,
	}
	b, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("encode canonical plan: %w", err)
	}
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:]), nil
}

func validHash(hash string) bool {
	if len(hash) != sha256.Size*2 || hash != strings.ToLower(hash) {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil
}

func cloneState(state *FileState) *FileState {
	if state == nil {
		return nil
	}
	copy := *state
	return &copy
}

func cloneAction(action Action) Action {
	action.Local = cloneState(action.Local)
	action.Remote = cloneState(action.Remote)
	return action
}
