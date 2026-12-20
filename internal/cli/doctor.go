package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/thedavidweng/money/internal/config"
	"github.com/thedavidweng/money/internal/contracts"
	"github.com/thedavidweng/money/internal/plaidlogin"
	"github.com/thedavidweng/money/internal/store"
)

type Diagnostic struct {
	Section  string `json:"section"`
	Code     string `json:"code"`
	Status   string `json:"status"` // ok, warn, error
	Message  string `json:"message"`
	Category string `json:"category"`
}

func newDoctorCommand(_ context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	var fix, dryRun bool
	cmd := &cobra.Command{
		Use:     "doctor",
		Short:   "Check configuration and system health",
		Example: "  money doctor\n  money doctor --fix\n  money doctor --fix --dry-run",
		RunE: func(cmd *cobra.Command, args []string) error {
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			if f, ok := state.stderr.(*os.File); ok && isTerminal(f) {
				logger = slog.New(slog.NewTextHandler(state.stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
			}
			if fix {
				return runDoctorFix(state, stdout, logger, dryRun)
			}
			diagnostics := runDiagnostics(state.configPath, state.profile)
			logDiagnostics(logger, diagnostics)
			if state.json {
				env := contracts.NewSuccess("doctor", map[string]any{"diagnostics": diagnostics})
				return state.writeEnvelope(stdout, &env)
			}
			printDiagnostics(stdout, diagnostics)
			hasError := false
			for _, d := range diagnostics {
				if d.Status == "error" {
					hasError = true
					break
				}
			}
			if hasError {
				return cliExit{exitCode: 1}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&fix, "fix", false, "attempt to repair common issues")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show repair plan without writing")
	return cmd
}

func runDoctorFix(state *runtimeState, stdout io.Writer, logger *slog.Logger, dryRun bool) error {
	result, err := config.Setup(state.configPath, state.profile, false)
	if dryRun {
		if state.json {
			env := contracts.NewSuccess("doctor", map[string]any{
				"mode":   "fix-dry-run",
				"plan":   result,
				"errors": errString(err),
			})
			return state.writeEnvelope(stdout, &env)
		}
		_, _ = fmt.Fprintf(stdout, "Would create/verify:\n  Config:   %s\n  Secrets:  %s\n  Database: %s\n", result.ConfigPath, result.EnvPath, result.DatabasePath)
		return nil
	}
	if err != nil {
		return &cliError{
			command:  "doctor",
			code:     "CONFIG_WRITE_FAILED",
			message:  err.Error(),
			category: contracts.CategoryConfig,
			exitCode: 1,
		}
	}
	ctx := context.Background()
	cfg, loadErr := config.Load(config.Options{ConfigPath: result.ConfigPath, Profile: state.profile})
	if loadErr == nil {
		opened, openErr := store.OpenEncrypted(ctx, cfg.DatabasePath, cfg.DatabaseEncryptionKeyBytes)
		if openErr == nil {
			result.DBCreated = true
			linksFixed, _ := runDoctorFixLinks(ctx, opened)
			syncFixed, _ := runDoctorFixSync(ctx, opened)
			_ = opened.Close()
			result.LinksFixed = linksFixed
			result.SyncFixed = syncFixed
			if linksFixed > 0 {
				logFixResult(logger, "links", linksFixed)
			}
			if syncFixed > 0 {
				logFixResult(logger, "sync", syncFixed)
			}
		}
	}
	diagnostics := runDiagnostics(result.ConfigPath, state.profile)
	logDiagnostics(logger, diagnostics)
	if state.json {
		env := contracts.NewSuccess("doctor", map[string]any{
			"mode":        "fix",
			"result":      result,
			"diagnostics": diagnostics,
		})
		return state.writeEnvelope(stdout, &env)
	}
	_, _ = fmt.Fprintln(stdout, "Repairs applied.")
	printDiagnostics(stdout, diagnostics)
	return nil
}

func runDiagnostics(configPath, profile string) []Diagnostic {
	var diags []Diagnostic

	cfg, err := config.Load(config.Options{ConfigPath: configPath, Profile: profile})
	if err != nil {
		diags = append(diags, Diagnostic{
			Section: "Config", Code: "CONFIG_LOAD_FAILED", Status: "error",
			Message: err.Error(), Category: "config",
		})
		return diags
	}
	diags = append(diags, Diagnostic{
		Section: "Config", Code: "CONFIG_OK", Status: "ok",
		Message: "Config loaded from " + cfg.ConfigPath, Category: "config",
	})

	for _, w := range cfg.Warnings {
		diags = append(diags, Diagnostic{
			Section: "Warnings", Code: w.Code, Status: "warn",
			Message: w.Message, Category: string(w.Category),
		})
	}

	if runtime.GOOS != "windows" {
		if info, err := os.Stat(cfg.EnvPath); err == nil {
			perm := info.Mode().Perm()
			if perm&0o077 != 0 {
				diags = append(diags, Diagnostic{
					Section: "Warnings", Code: "ENV_FILE_PERMISSIONS",
					Status:   "warn",
					Message:  fmt.Sprintf("%s has permissions %o; recommend 600. Run `money doctor --fix` to repair.", cfg.EnvPath, perm),
					Category: "config",
				})
			}
		}
		authPath := plaidlogin.DashboardAuthPath(cfg.ConfigPath)
		if info, err := os.Stat(authPath); err == nil {
			perm := info.Mode().Perm()
			if perm&0o077 != 0 {
				diags = append(diags, Diagnostic{
					Section: "Warnings", Code: "PLAID_DASHBOARD_AUTH_PERMISSIONS",
					Status:   "warn",
					Message:  fmt.Sprintf("%s has permissions %o; recommend 600.", authPath, perm),
					Category: "config",
				})
			}
		}
	}

	ctx := context.Background()
	opened, openErr := store.OpenEncrypted(ctx, cfg.DatabasePath, cfg.DatabaseEncryptionKeyBytes)
	if openErr != nil {
		diags = append(diags, Diagnostic{
			Section: "Store", Code: "STORE_OPEN_FAILED", Status: "error",
			Message: openErr.Error(), Category: "internal",
		})
		return diags
	}
	defer func() { _ = opened.Close() }()
	diags = append(diags, Diagnostic{
		Section: "Store", Code: "STORE_OK", Status: "ok",
		Message: "Database opened at " + cfg.DatabasePath, Category: "internal",
	})

	items, itemsErr := opened.ListProviderItems(ctx, store.ProviderItemQuery{})
	diags = append(diags, appendLinksDiagnostics(items, itemsErr)...)
	diags = append(diags, appendSyncDiagnostics(ctx, opened, items, itemsErr)...)

	for _, name := range []string{"plaid", "bridge", "snaptrade"} {
		pc, ok := cfg.Providers[name]
		if !ok || len(pc.Fields) == 0 {
			var helpURL string
			if spec, ok := config.ProviderSpecByName(name); ok {
				helpURL = spec.HelpURL
			}
			msg := name + " is not configured. Run `money providers configure " + name + "` to add credentials."
			if helpURL != "" {
				msg += " Get credentials: " + helpURL
			}
			diags = append(diags, Diagnostic{
				Section: "Providers", Code: "PROVIDER_NOT_CONFIGURED", Status: "warn",
				Message:  msg,
				Category: "config",
			})
		} else {
			diags = append(diags, Diagnostic{
				Section: "Providers", Code: "PROVIDER_CONFIGURED", Status: "ok",
				Message: name + " credentials present.", Category: "config",
			})
		}
	}

	return diags
}

func appendLinksDiagnostics(items []store.LinkedItem, err error) []Diagnostic {
	var diags []Diagnostic
	if err != nil {
		diags = append(diags, Diagnostic{
			Section: "Links", Code: "LINKS_QUERY_FAILED", Status: "error",
			Message: err.Error(), Category: "internal",
		})
		return diags
	}
	if len(items) == 0 {
		diags = append(diags, Diagnostic{
			Section: "Links", Code: "LINKS_NONE", Status: "ok",
			Message: "No linked provider items.", Category: "internal",
		})
		return diags
	}
	counts := map[string]int{}
	for i := range items {
		counts[items[i].Provider]++
	}
	for provider, count := range counts {
		diags = append(diags, Diagnostic{
			Section: "Links", Code: "LINKS_OK", Status: "ok",
			Message: fmt.Sprintf("%s: %d linked item(s)", provider, count), Category: "internal",
		})
	}
	return diags
}

func appendSyncDiagnostics(ctx context.Context, db *store.SQLiteStore, items []store.LinkedItem, err error) []Diagnostic {
	var diags []Diagnostic
	if err != nil {
		diags = append(diags, Diagnostic{
			Section: "Sync", Code: "SYNC_QUERY_FAILED", Status: "error",
			Message: err.Error(), Category: "internal",
		})
		return diags
	}
	if len(items) == 0 {
		diags = append(diags, Diagnostic{
			Section: "Sync", Code: "SYNC_NO_ITEMS", Status: "ok",
			Message: "No provider items to sync.", Category: "internal",
		})
		return diags
	}

	runs, err := db.LatestSyncRuns(ctx)
	if err != nil {
		diags = append(diags, Diagnostic{
			Section: "Sync", Code: "SYNC_QUERY_FAILED", Status: "error",
			Message: err.Error(), Category: "internal",
		})
		return diags
	}

	latestByItem := map[string]store.SyncRunSummary{}
	for _, r := range runs {
		latestByItem[r.ProviderItemID] = r
	}

	for i := range items {
		item := &items[i]
		run, ok := latestByItem[item.ID]
		if !ok {
			diags = append(diags, Diagnostic{
				Section: "Sync", Code: "SYNC_NO_RUNS", Status: "warn",
				Message:  fmt.Sprintf("%s (%s): never synced", item.ID, item.Provider),
				Category: "internal",
			})
			continue
		}
		if run.Status == "error" {
			diags = append(diags, Diagnostic{
				Section: "Sync", Code: "SYNC_LAST_ERROR", Status: "error",
				Message:  fmt.Sprintf("%s (%s): last sync failed at %s — %s", item.ID, item.Provider, run.StartedAt, run.ErrorMessage),
				Category: "internal",
			})
		} else {
			diags = append(diags, Diagnostic{
				Section: "Sync", Code: "SYNC_OK", Status: "ok",
				Message:  fmt.Sprintf("%s (%s): last sync ok at %s", item.ID, item.Provider, run.StartedAt),
				Category: "internal",
			})
		}
	}
	return diags
}

func runDoctorFixLinks(ctx context.Context, db *store.SQLiteStore) (int, error) {
	items, err := db.ListProviderItems(ctx, store.ProviderItemQuery{})
	if err != nil {
		return 0, err
	}
	fixed := 0
	for i := range items {
		item := &items[i]
		if item.Status != "active" {
			if err := db.RemoveProviderItem(ctx, item.ID); err != nil {
				return fixed, err
			}
			fixed++
		}
	}
	return fixed, nil
}

func runDoctorFixSync(ctx context.Context, db *store.SQLiteStore) (int, error) {
	return db.MarkStuckSyncRunsInterrupted(ctx)
}

func logDiagnostics(logger *slog.Logger, diags []Diagnostic) {
	for _, d := range diags {
		level := slog.LevelInfo
		switch d.Status {
		case "warn":
			level = slog.LevelWarn
		case "error":
			level = slog.LevelError
		}
		logger.LogAttrs(context.Background(), level, "doctor diagnostic",
			slog.String("section", d.Section),
			slog.String("code", d.Code),
			slog.String("status", d.Status),
			slog.String("message", d.Message),
			slog.String("category", d.Category),
		)
	}
}

func logFixResult(logger *slog.Logger, target string, count int) {
	logger.Info("doctor fix",
		slog.String("target", target),
		slog.Int("fixed", count),
	)
}

func printDiagnostics(w io.Writer, diags []Diagnostic) {
	for _, d := range diags {
		icon := "✓"
		switch d.Status {
		case "warn":
			icon = "⚠"
		case "error":
			icon = "✗"
		}
		_, _ = fmt.Fprintf(w, "  %s [%s] %s\n", icon, d.Section, d.Message)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
