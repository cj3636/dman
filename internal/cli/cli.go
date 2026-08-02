// Package cli defines the deliberately small dman command-line surface.
package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"git.tyss.io/cj3636/dman/internal/buildinfo"
	"git.tyss.io/cj3636/dman/internal/config"
	"git.tyss.io/cj3636/dman/internal/plan"
	"git.tyss.io/cj3636/dman/internal/server"
	"git.tyss.io/cj3636/dman/internal/storage"
	"git.tyss.io/cj3636/dman/internal/syncer"
	"git.tyss.io/cj3636/dman/internal/transfer"
)

const defaultConfigPath = "dman.yaml"

// ExitCode maps command failures to stable process exit codes.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	var usage *usageError
	if errors.As(err, &usage) {
		return 2
	}
	return 1
}

type usageError struct{ err error }

func (e *usageError) Error() string { return e.err.Error() }
func (e *usageError) Unwrap() error { return e.err }

type application struct {
	configPath string
	in         io.Reader
	out        io.Writer
	errOut     io.Writer
}

type syncOptions struct {
	dryRun          bool
	prune           bool
	yes             bool
	verbose         bool
	allowEmptyPrune bool
}

// Execute runs the CLI with explicit process dependencies, which keeps command
// behavior deterministic and testable.
func Execute(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	app := &application{in: in, out: out, errOut: errOut}
	root := app.rootCommand()
	root.SetArgs(args)
	root.SetIn(in)
	root.SetOut(out)
	root.SetErr(errOut)
	root.SetContext(ctx)
	if err := root.Execute(); err != nil {
		return err
	}
	return nil
}

func (app *application) rootCommand() *cobra.Command {
	command := &cobra.Command{
		Use:           "dman",
		Short:         "Synchronize explicitly configured files between machines",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
	}
	command.CompletionOptions.DisableDefaultCmd = true
	command.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &usageError{err: err}
	})
	command.PersistentFlags().StringVar(&app.configPath, "config", defaultConfigPath, "path to the canonical YAML configuration")
	command.AddCommand(
		app.syncCommand(plan.Publish),
		app.syncCommand(plan.Install),
		app.serveCommand(),
		app.configCommand(),
		app.versionCommand(),
	)
	return command
}

func (app *application) syncCommand(direction plan.Direction) *cobra.Command {
	options := &syncOptions{}
	command := &cobra.Command{
		Use:   string(direction),
		Short: syncDescription(direction),
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return app.runSync(command.Context(), direction, *options)
		},
	}
	command.Flags().BoolVar(&options.dryRun, "dry-run", false, "build and display the exact plan without changing files")
	command.Flags().BoolVar(&options.prune, "prune", false, "delete destination files that are absent from the source")
	command.Flags().BoolVarP(&options.yes, "yes", "y", false, "apply the displayed plan without prompting")
	command.Flags().BoolVarP(&options.verbose, "verbose", "v", false, "list every classified file")
	command.Flags().BoolVar(&options.allowEmptyPrune, "allow-empty-prune", false, "allow an explicitly reviewed prune whose source inventory is empty")
	return command
}

func syncDescription(direction plan.Direction) string {
	if direction == plan.Publish {
		return "Publish local files to the remote store"
	}
	return "Install remote files into local homes"
}

func (app *application) runSync(parent context.Context, direction plan.Direction, options syncOptions) error {
	cfg, token, err := app.loadConfigAndToken()
	if err != nil {
		return err
	}
	httpClient := &http.Client{Timeout: cfg.Timeout.Duration()}
	engine, err := syncer.NewHTTP(cfg, token, httpClient)
	if err != nil {
		return fmt.Errorf("initialize synchronization: %w", err)
	}
	planContext, cancelPlan := context.WithTimeout(parent, cfg.Timeout.Duration())
	operation, err := engine.Plan(planContext, direction, options.prune)
	cancelPlan()
	if err != nil {
		return fmt.Errorf("build %s plan: %w", direction, err)
	}
	if err := renderPlan(app.out, operation, options.verbose); err != nil {
		return err
	}
	if err := syncer.ValidatePruneSafety(operation, options.allowEmptyPrune); err != nil {
		return err
	}
	if options.dryRun {
		_, err := fmt.Fprintln(app.out, "Dry run: no changes applied.")
		return err
	}
	if operation.Summary().Mutations == 0 {
		_, err := fmt.Fprintln(app.out, "No changes required.")
		return err
	}
	if !options.yes {
		approved, err := app.confirm(parent, operation.ID)
		if err != nil {
			return err
		}
		if !approved {
			return errors.New("operation cancelled; no changes applied")
		}
	}
	executionContext, cancelExecution := context.WithTimeout(parent, cfg.Timeout.Duration())
	defer cancelExecution()
	result, err := engine.Execute(executionContext, operation, options.allowEmptyPrune)
	if err != nil {
		return fmt.Errorf("execute plan %s: %w", operation.ID, err)
	}
	return renderResult(app.out, result)
}

func renderPlan(output io.Writer, operation plan.Plan, verbose bool) error {
	summary := operation.Summary()
	if _, err := fmt.Fprintf(output,
		"Plan %s\nDirection: %s  Prune: %t\nCreate: %d  Update: %d  Delete: %d  Unchanged: %d  Preserved: %d\nTransfer: %d files, %d bytes\n",
		operation.ID, operation.Direction, operation.Prune, summary.Creates, summary.Updates,
		summary.Deletes, summary.Unchanged, summary.Preserved,
		summary.TransferFiles, summary.TransferBytes); err != nil {
		return err
	}
	if !verbose {
		return nil
	}
	for _, action := range operation.Actions {
		if _, err := fmt.Fprintf(output, "%s\t%s:%s\n", action.Kind, action.User, action.Path); err != nil {
			return err
		}
	}
	return nil
}

func renderResult(output io.Writer, result transfer.Result) error {
	_, err := fmt.Fprintf(output,
		"Applied plan %s: created %d, updated %d, deleted %d, unchanged %d, preserved %d; verified %d bytes.\n",
		result.PlanID, result.Created, result.Updated, result.Deleted,
		result.Unchanged, result.Preserved, result.Bytes)
	return err
}

func (app *application) confirm(ctx context.Context, planID string) (bool, error) {
	if _, err := fmt.Fprintf(app.out, "Apply plan %s? [y/N] ", planID); err != nil {
		return false, err
	}
	type response struct {
		line string
		err  error
	}
	responses := make(chan response, 1)
	go func() {
		line, err := bufio.NewReader(app.in).ReadString('\n')
		responses <- response{line: line, err: err}
	}()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case result := <-responses:
		if result.err != nil && !errors.Is(result.err, io.EOF) {
			return false, fmt.Errorf("read confirmation: %w", result.err)
		}
		answer := strings.ToLower(strings.TrimSpace(result.line))
		return answer == "y" || answer == "yes", nil
	}
}

func (app *application) serveCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Serve the authenticated remote file store",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return app.runServer(command.Context())
		},
	}
}

func (app *application) runServer(ctx context.Context) error {
	cfg, token, err := app.loadConfigAndToken()
	if err != nil {
		return err
	}
	store, err := storage.New(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("initialize storage: %w", err)
	}
	logger := slog.New(slog.NewTextHandler(app.errOut, nil))
	handler, err := server.NewHandler(cfg, store, token, logger)
	if err != nil {
		return fmt.Errorf("initialize server: %w", err)
	}
	httpServer := server.NewHTTPServer(cfg, handler)
	serveError := make(chan error, 1)
	go func() { serveError <- httpServer.ListenAndServe() }()
	if _, err := fmt.Fprintf(app.out, "Listening on %s; storage %s\n", cfg.Listen, store.Root()); err != nil {
		return err
	}

	select {
	case err := <-serveError:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
		// Atomic commit preparation deliberately ignores cancellation so it can
		// finish or roll back. Wait for active handlers rather than imposing a
		// deadline that could hard-exit in the middle of that protected window.
		if err := httpServer.Shutdown(context.Background()); err != nil {
			return fmt.Errorf("shutdown server: %w", err)
		}
		if err := <-serveError; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("stop server: %w", err)
		}
		return nil
	}
}

func (app *application) configCommand() *cobra.Command {
	command := &cobra.Command{Use: "config", Short: "Inspect the canonical configuration", Args: cobra.NoArgs}
	command.AddCommand(
		&cobra.Command{
			Use:   "example",
			Short: "Print a generated complete configuration example",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				example, err := config.ExampleYAML()
				if err != nil {
					return fmt.Errorf("generate config example: %w", err)
				}
				_, err = app.out.Write(example)
				return err
			},
		},
		&cobra.Command{
			Use:   "lint",
			Short: "Strictly parse, resolve, and validate the configuration and credential",
			Args:  cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				cfg, _, err := app.loadConfigAndToken()
				if err != nil {
					return err
				}
				_, err = fmt.Fprintf(app.out, "Configuration valid: %d users.\n", len(cfg.Users))
				return err
			},
		},
	)
	return command
}

func (app *application) versionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print build version information",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			_, err := fmt.Fprintf(app.out, "dman %s", buildinfo.Version)
			if err != nil {
				return err
			}
			if buildinfo.Commit != "" {
				if _, err := fmt.Fprintf(app.out, " (%s)", buildinfo.Commit); err != nil {
					return err
				}
			}
			if buildinfo.BuildTime != "" {
				if _, err := fmt.Fprintf(app.out, " built %s", buildinfo.BuildTime); err != nil {
					return err
				}
			}
			_, err = fmt.Fprintln(app.out)
			return err
		},
	}
}

func (app *application) loadConfigAndToken() (*config.Config, string, error) {
	cfg, err := config.Load(app.configPath)
	if err != nil {
		return nil, "", &usageError{err: err}
	}
	token, err := config.ResolveToken(cfg.Token)
	if err != nil {
		return nil, "", &usageError{err: fmt.Errorf("resolve token: %w", err)}
	}
	return cfg, token, nil
}
