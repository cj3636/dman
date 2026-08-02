// Package syncer plans and executes publish/install operations. A Plan is the
// sole authority passed from comparison through transfer and commit.
package syncer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"

	"git.tyss.io/cj3636/dman/internal/atomicfs"
	"git.tyss.io/cj3636/dman/internal/config"
	"git.tyss.io/cj3636/dman/internal/inventory"
	"git.tyss.io/cj3636/dman/internal/pathutil"
	"git.tyss.io/cj3636/dman/internal/plan"
	"git.tyss.io/cj3636/dman/internal/transfer"
)

type Remote interface {
	Inventory(context.Context, []transfer.Scope) ([]plan.Item, error)
	Publish(context.Context, io.Reader, int64) (transfer.Result, error)
	Install(context.Context, plan.Plan) (io.ReadCloser, error)
}

type Engine struct {
	cfg    *config.Config
	remote Remote
}

func New(cfg *config.Config, remote Remote) (*Engine, error) {
	if cfg == nil || remote == nil {
		return nil, errors.New("sync engine requires config and remote client")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Engine{cfg: cfg, remote: remote}, nil
}

func NewHTTP(cfg *config.Config, token string, httpClient *http.Client) (*Engine, error) {
	remote, err := transfer.NewClient(cfg.ServerURL, token, httpClient)
	if err != nil {
		return nil, err
	}
	return New(cfg, remote)
}

// Plan scans local state once, obtains one remote inventory, and constructs a
// deterministic direction-aware plan. It performs no mutations.
func (e *Engine) Plan(ctx context.Context, direction plan.Direction, prune bool) (plan.Plan, error) {
	users := e.inventoryUsers()
	local, err := inventory.Scan(ctx, users, inventory.Options{AllowMissingHomes: direction == plan.Install})
	if err != nil {
		return plan.Plan{}, fmt.Errorf("local inventory: %w", err)
	}
	remote, err := e.remote.Inventory(ctx, e.scopes())
	if err != nil {
		return plan.Plan{}, fmt.Errorf("remote inventory: %w", err)
	}
	operation, err := plan.Build(direction, prune, local, remote)
	if err != nil {
		return plan.Plan{}, err
	}
	if err := e.validatePlan(operation); err != nil {
		return plan.Plan{}, err
	}
	return operation, nil
}

// Execute consumes exactly operation. It never inventories or rebuilds the
// plan. Source and destination states are checked against plan preconditions.
func (e *Engine) Execute(ctx context.Context, operation plan.Plan, allowEmptyPrune bool) (transfer.Result, error) {
	if err := e.validatePlan(operation); err != nil {
		return transfer.Result{}, err
	}
	if err := ValidatePruneSafety(operation, allowEmptyPrune); err != nil {
		return transfer.Result{}, err
	}
	if err := e.verifyLocal(ctx, operation); err != nil {
		return transfer.Result{}, err
	}
	if len(operation.MutationActions()) == 0 {
		return resultFor(operation), nil
	}
	switch operation.Direction {
	case plan.Publish:
		return e.executePublish(ctx, operation)
	case plan.Install:
		return e.executeInstall(ctx, operation)
	default:
		return transfer.Result{}, fmt.Errorf("unsupported direction %q", operation.Direction)
	}
}

func ValidatePruneSafety(operation plan.Plan, allowEmpty bool) error {
	if !operation.Prune || allowEmpty || operation.Summary().Deletes == 0 {
		return nil
	}
	sourceFiles := 0
	for _, action := range operation.Actions {
		if _, ok := operation.SourceState(action); ok {
			sourceFiles++
		}
	}
	if sourceFiles == 0 {
		return errors.New("refusing to prune from an empty source inventory; inspect the plan and use --allow-empty-prune to approve it")
	}
	return nil
}

func (e *Engine) executePublish(ctx context.Context, operation plan.Plan) (transfer.Result, error) {
	temporary, err := os.CreateTemp("", ".dman-publish-*.tar")
	if err != nil {
		return transfer.Result{}, fmt.Errorf("create publish archive: %w", err)
	}
	name := temporary.Name()
	defer func() {
		if err := atomicfs.RemoveTemporaryFile(name); err != nil {
			slog.Warn("remove publish snapshot", "path", name, "error", err)
		}
	}()
	if err := transfer.WriteArchive(ctx, temporary, operation, e.cfg.MaxOperationSize,
		func(action plan.Action) (io.ReadCloser, error) {
			target, err := e.localPath(action.User, action.Path)
			if err != nil {
				return nil, err
			}
			return os.Open(target)
		}); err != nil {
		return transfer.Result{}, fmt.Errorf("prepare publish: %w", errors.Join(err, temporary.Close()))
	}
	// Snapshot creation verifies transferred bytes. Recheck every complete
	// source state afterward so a mode or non-transfer guard change during the
	// snapshot cannot be hidden by otherwise identical content.
	if err := e.verifyLocal(ctx, operation); err != nil {
		return transfer.Result{}, fmt.Errorf("verify publish snapshot preconditions: %w", errors.Join(err, temporary.Close()))
	}
	if err := temporary.Sync(); err != nil {
		return transfer.Result{}, fmt.Errorf("sync publish archive: %w", errors.Join(err, temporary.Close()))
	}
	info, err := temporary.Stat()
	if err != nil {
		return transfer.Result{}, fmt.Errorf("inspect publish archive: %w", errors.Join(err, temporary.Close()))
	}
	if _, err := temporary.Seek(0, io.SeekStart); err != nil {
		return transfer.Result{}, fmt.Errorf("rewind publish archive: %w", errors.Join(err, temporary.Close()))
	}
	// Remote accepts an io.Reader and does not own the archive file. Hiding
	// Close from net/http prevents its transport from closing the *os.File and
	// turning our subsequent ownership check into a false post-commit failure.
	result, err := e.remote.Publish(ctx, io.LimitReader(temporary, info.Size()), info.Size())
	closeErr := temporary.Close()
	if err != nil {
		return transfer.Result{}, errors.Join(err, closeErr)
	}
	if err := validateResult(operation, result); err != nil {
		return transfer.Result{}, err
	}
	if closeErr != nil {
		slog.Warn("publish committed with snapshot close warning", "plan_id", operation.ID, "path", name, "error", closeErr)
	}
	return result, nil
}

func (e *Engine) executeInstall(ctx context.Context, operation plan.Plan) (transfer.Result, error) {
	body, err := e.remote.Install(ctx, operation)
	if err != nil {
		return transfer.Result{}, err
	}
	batch := atomicfs.NewBatch()
	prepared := false
	_, readErr := transfer.ReadArchive(ctx, body, e.cfg.MaxOperationSize,
		func(candidate plan.Plan) error {
			if candidate.ID != operation.ID {
				return fmt.Errorf("install archive plan ID %q does not match %q", candidate.ID, operation.ID)
			}
			for _, action := range operation.Actions {
				target, err := e.localPath(action.User, action.Path)
				if err != nil {
					return err
				}
				switch action.Kind {
				case plan.Delete:
					if err := batch.Delete(target, action.Local); err != nil {
						return err
					}
				case plan.Unchanged, plan.Preserve:
					if err := batch.Guard(target, action.Local); err != nil {
						return err
					}
				}
			}
			prepared = true
			return nil
		},
		func(_ int, action plan.Action, content io.Reader) error {
			if action.Remote == nil {
				return errors.New("install transfer action has no remote state")
			}
			target, err := e.localPath(action.User, action.Path)
			if err != nil {
				return err
			}
			return batch.Write(ctx, target, action.Local, *action.Remote, content)
		})
	closeErr := body.Close()
	if readErr != nil {
		return transfer.Result{}, fmt.Errorf("read install archive: %w", errors.Join(readErr, batch.Close()))
	}
	if closeErr != nil {
		return transfer.Result{}, fmt.Errorf("close install response: %w", errors.Join(closeErr, batch.Close()))
	}
	if !prepared {
		return transfer.Result{}, errors.Join(errors.New("install archive did not prepare its plan"), batch.Close())
	}
	if err := batch.Commit(ctx); err != nil {
		return transfer.Result{}, fmt.Errorf("apply install plan: %w", errors.Join(err, batch.Close()))
	}
	cleanupErr := batch.CleanupError()
	closeErr = batch.Close()
	if cleanupErr != nil || closeErr != nil {
		slog.Warn("install committed with transaction artifact cleanup warning",
			"plan_id", operation.ID,
			"initial_error", cleanupErr,
			"retry_error", closeErr)
	}
	return resultFor(operation), nil
}

func (e *Engine) verifyLocal(ctx context.Context, operation plan.Plan) error {
	for _, action := range operation.Actions {
		target, err := e.localPath(action.User, action.Path)
		if err != nil {
			return err
		}
		if err := atomicfs.Verify(ctx, target, action.Local); err != nil {
			return fmt.Errorf("local precondition for %s:%s: %w", action.User, action.Path, err)
		}
	}
	return nil
}

func (e *Engine) validatePlan(operation plan.Plan) error {
	if err := operation.Validate(); err != nil {
		return fmt.Errorf("invalid plan: %w", err)
	}
	for _, action := range operation.Actions {
		user, ok := e.cfg.Users[action.User]
		if !ok {
			return fmt.Errorf("plan user %q is not configured", action.User)
		}
		matched, err := pathutil.MatchTracked(action.Path, user.Paths)
		if err != nil {
			return err
		}
		if !matched {
			return fmt.Errorf("plan path %s:%s is outside configured tracked paths", action.User, action.Path)
		}
		if source, ok := operation.SourceState(action); ok && source.Size > e.cfg.MaxFileSize {
			return fmt.Errorf("plan file %s:%s size %d exceeds max_file_size %d", action.User, action.Path, source.Size, e.cfg.MaxFileSize)
		}
	}
	if operation.Summary().Mutations > 0 {
		archiveSize, err := transfer.ArchiveSize(operation)
		if err != nil {
			return fmt.Errorf("calculate plan archive size: %w", err)
		}
		if archiveSize > e.cfg.MaxOperationSize {
			return fmt.Errorf("plan encoded archive size %d exceeds max_operation_size %d", archiveSize, e.cfg.MaxOperationSize)
		}
	}
	return nil
}

func (e *Engine) inventoryUsers() []inventory.User {
	configured := e.cfg.UserList()
	users := make([]inventory.User, 0, len(configured))
	for _, user := range configured {
		users = append(users, inventory.User{Name: user.Name, Home: user.Home, Paths: user.Paths})
	}
	return users
}

func (e *Engine) scopes() []transfer.Scope {
	configured := e.cfg.UserList()
	scopes := make([]transfer.Scope, 0, len(configured))
	for _, user := range configured {
		scopes = append(scopes, transfer.Scope{User: user.Name, Paths: user.Paths})
	}
	return scopes
}

func (e *Engine) localPath(user, rel string) (string, error) {
	configured, ok := e.cfg.Users[user]
	if !ok {
		return "", fmt.Errorf("unknown configured user %q", user)
	}
	return pathutil.JoinUnder(configured.Home, rel)
}

func resultFor(operation plan.Plan) transfer.Result {
	summary := operation.Summary()
	return transfer.Result{
		PlanID:    operation.ID,
		Created:   summary.Creates,
		Updated:   summary.Updates,
		Deleted:   summary.Deletes,
		Unchanged: summary.Unchanged,
		Preserved: summary.Preserved,
		Bytes:     summary.TransferBytes,
	}
}

func validateResult(operation plan.Plan, result transfer.Result) error {
	expected := resultFor(operation)
	if result != expected {
		return fmt.Errorf("server result does not match applied plan: got %+v, want %+v", result, expected)
	}
	return nil
}
