package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/thedavidweng/money/internal/config"
	"github.com/thedavidweng/money/internal/contracts"
	"github.com/thedavidweng/money/internal/prompt"
	"github.com/thedavidweng/money/internal/store"
)

func newSetupCommand(_ context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:     "setup",
		Short:   "Initialize money configuration and encrypted database",
		Example: "  money setup\n  money setup --force",
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := config.Setup(state.configPath, state.profile, force)
			if err != nil {
				return &cliError{
					command:  "setup",
					code:     "CONFIG_WRITE_FAILED",
					message:  err.Error(),
					category: contracts.CategoryConfig,
					exitCode: 1,
				}
			}

			cfg, loadErr := config.Load(config.Options{ConfigPath: result.ConfigPath, Profile: state.profile})
			if loadErr == nil {
				opened, openErr := store.OpenEncrypted(context.Background(), cfg.DatabasePath, cfg.DatabaseEncryptionKeyBytes)
				switch {
				case openErr == nil:
					_ = opened.Close()
					result.DBCreated = true
				case state.json:
					env := contracts.NewSuccess("setup", result)
					env.Meta.Warnings = append(env.Meta.Warnings, contracts.Warning{
						Code:     "DB_OPEN_FAILED",
						Message:  openErr.Error(),
						Category: contracts.CategoryInternal,
					})
					return state.writeEnvelope(stdout, &env)
				default:
					_, _ = fmt.Fprintf(stdout, "Config written. Database failed to open: %s\nRun `money doctor` to diagnose.\n", openErr)
					return nil
				}
			}

			diagnostics := runDiagnostics(result.ConfigPath, state.profile)

			if state.json {
				env := contracts.NewSuccess("setup", map[string]any{
					"config_path":    result.ConfigPath,
					"env_path":       result.EnvPath,
					"database_path":  result.DatabasePath,
					"secret_created": result.SecretCreated,
					"db_created":     result.DBCreated,
					"diagnostics":    diagnostics,
				})
				return state.writeEnvelope(stdout, &env)
			}

			_, _ = fmt.Fprintf(stdout, "Config:   %s\n", result.ConfigPath)
			_, _ = fmt.Fprintf(stdout, "Secrets:  %s\n", result.EnvPath)
			_, _ = fmt.Fprintf(stdout, "Database: %s\n", result.DatabasePath)
			if result.SecretCreated {
				_, _ = fmt.Fprintln(stdout, "Encryption key: created")
			} else {
				_, _ = fmt.Fprintln(stdout, "Encryption key: already exists")
			}
			if result.DBCreated {
				_, _ = fmt.Fprintln(stdout, "Database: ready")
			}
			printDiagnostics(stdout, diagnostics)

			if !state.json && state.stdin != nil {
				if err := runSetupWizard(cmd.Context(), state, stdout, diagnostics); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite existing encryption key")
	return cmd
}

func runSetupWizard(ctx context.Context, state *runtimeState, stdout io.Writer, diags []Diagnostic) error {
	unconfigured := unconfiguredProviders(diags)
	if len(unconfigured) == 0 {
		return nil
	}

	reader := bufio.NewReader(state.stdin)
	selector := state.prompter
	if selector == nil {
		selector = prompt.HuhSelector{Input: state.stdin, Output: stdout}
	}
	for {
		_, _ = fmt.Fprintln(stdout)
		_, _ = fmt.Fprintf(stdout, "No providers are configured yet. To link financial institutions, you need at least one provider.\n")
		_, _ = fmt.Fprintln(stdout)
		choices := make([]prompt.Choice, 0, len(unconfigured)+1)
		for _, name := range unconfigured {
			if spec, ok := config.ProviderSpecByName(name); ok {
				choices = append(choices, prompt.Choice{Label: name + " - " + spec.HelpURL, Value: name})
			}
		}
		choices = append(choices, prompt.Choice{Label: "Skip for now", Value: "skip"})
		choice, err := selector.Select("Choose a provider to configure", choices)
		if err != nil {
			return fmt.Errorf("failed to read selection: %w", err)
		}
		if choice != "skip" {
			providerName := choice
			if providerName == "plaid" {
				method, err := selector.Select("How do you want to configure Plaid?", []prompt.Choice{
					{Label: "Sign in with Plaid Dashboard and fetch API keys automatically", Value: "dashboard"},
					{Label: "Paste client ID and secret manually", Value: "manual"},
					{Label: "Skip Plaid for now", Value: "skip"},
				})
				if err != nil {
					return err
				}
				switch method {
				case "skip":
					_, _ = fmt.Fprintln(stdout)
					_, _ = fmt.Fprintf(stdout, "You can always run `money providers configure plaid` later.\n")
					return nil
				case "dashboard":
					stderr := state.stderr
					if stderr == nil {
						stderr = io.Discard
					}
					return runPlaidLoginCLI(ctx, state, stdout, stderr, &plaidLoginCLIOptions{
						CommandName: "plaid.login",
						Environment: "sandbox",
					})
				case "manual":
				default:
					return fmt.Errorf("unknown Plaid setup method %q", method)
				}
			}
			fakeCmd := &cobra.Command{}
			fakeCmd.Flags().Bool("force", false, "")
			selectedSpec, _ := config.ProviderSpecByName(providerName)
			for _, field := range selectedSpec.SecretFields {
				fakeCmd.Flags().String(strings.ReplaceAll(field, "_", "-"), "", "")
			}
			for field := range selectedSpec.OptionalFields {
				fakeCmd.Flags().String(strings.ReplaceAll(field, "_", "-"), "", "")
			}
			if err := runInteractiveProviderConfigure(state, stdout, providerName, fakeCmd, reader); err != nil {
				return err
			}
			_, loadErr := config.Load(config.Options{ConfigPath: state.configPath, Profile: state.profile})
			if loadErr == nil {
				diags = runDiagnostics(state.configPath, state.profile)
				unconfigured = unconfiguredProviders(diags)
			}
			if len(unconfigured) == 0 {
				_, _ = fmt.Fprintln(stdout)
				_, _ = fmt.Fprintf(stdout, "All providers configured. Run `money link <institution>` to connect an institution.\n")
				return nil
			}
			_, _ = fmt.Fprintln(stdout)
			_, _ = fmt.Fprintf(stdout, "Would you like to configure another provider? (y/n): ")
			resp, err := reader.ReadString('\n')
			if err != nil {
				return fmt.Errorf("failed to read response: %w", err)
			}
			if strings.ToLower(strings.TrimSpace(resp)) != "y" {
				_, _ = fmt.Fprintln(stdout)
				_, _ = fmt.Fprintf(stdout, "You can always run `money providers configure <provider>` later.\n")
				return nil
			}
		} else {
			_, _ = fmt.Fprintln(stdout)
			_, _ = fmt.Fprintf(stdout, "You can always run `money providers configure <provider>` later.\n")
			return nil
		}
	}
}

func unconfiguredProviders(diags []Diagnostic) []string {
	unconfigured := []string{}
	for _, d := range diags {
		if d.Section == "Providers" && d.Status == "warn" && strings.HasPrefix(d.Code, "PROVIDER_NOT_CONFIGURED") {
			for _, name := range []string{"plaid", "bridge"} {
				if strings.Contains(d.Message, name) {
					unconfigured = append(unconfigured, name)
					break
				}
			}
		}
	}
	return unconfigured
}
