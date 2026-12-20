package cli

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/thedavidweng/money/internal/config"
	"github.com/thedavidweng/money/internal/contracts"
	"github.com/thedavidweng/money/internal/prompt"
)

func promptForProviderCredentials(stdout io.Writer, reader *bufio.Reader, spec config.ProviderSpec, secrets map[string]string) error {
	allFilled := true
	for _, field := range spec.SecretFields {
		if secrets[field] == "" {
			allFilled = false
			break
		}
	}
	if allFilled {
		return nil
	}

	if spec.HelpURL != "" {
		_, _ = fmt.Fprintf(stdout, "\n! %s credentials are required.\n", spec.Name)
		_, _ = fmt.Fprintf(stdout, "\n  1. Open %s in your browser\n", spec.HelpURL)
		_, _ = fmt.Fprintf(stdout, "     (or copy the URL and open it manually)\n")
		if err := openBrowser(spec.HelpURL); err != nil {
			_, _ = fmt.Fprintf(stdout, "     ! Could not open browser automatically.\n")
		}
		_, _ = fmt.Fprintln(stdout)
		_, _ = fmt.Fprintf(stdout, "  2. Copy the following fields from your %s dashboard:\n", spec.Name)
		for i, field := range spec.SecretFields {
			_, _ = fmt.Fprintf(stdout, "     %d. %s\n", i+1, strings.ReplaceAll(field, "_", "-"))
		}
		_, _ = fmt.Fprintln(stdout)
		_, _ = fmt.Fprintf(stdout, "  Press Enter once you have copied them.")
		if _, err := reader.ReadString('\n'); err != nil {
			return fmt.Errorf("failed to read ready signal: %w", err)
		}
	}

	_, _ = fmt.Fprintln(stdout)
	for _, field := range spec.SecretFields {
		if secrets[field] != "" {
			continue
		}
		for {
			_, _ = fmt.Fprintf(stdout, "%s: ", strings.ReplaceAll(field, "_", "-"))
			input, err := reader.ReadString('\n')
			if err != nil {
				return fmt.Errorf("failed to read %s: %w", field, err)
			}
			secrets[field] = strings.TrimSpace(input)
			if secrets[field] != "" {
				break
			}
			_, _ = fmt.Fprintf(stdout, "  ! %s is required. Please provide a value.\n", strings.ReplaceAll(field, "_", "-"))
		}
	}
	_, _ = fmt.Fprintln(stdout)
	return nil
}

func runInteractiveProviderConfigure(state *runtimeState, stdout io.Writer, providerName string, cmd *cobra.Command, reader *bufio.Reader) error {
	spec, ok := config.ProviderSpecByName(providerName)
	if !ok {
		return &cliError{
			command:  "providers.configure",
			code:     "UNKNOWN_PROVIDER",
			message:  fmt.Sprintf("unknown provider: %s", providerName),
			category: contracts.CategoryValidation,
			exitCode: 7,
		}
	}

	force, _ := cmd.Flags().GetBool("force")
	secrets := map[string]string{}
	options := map[string]string{}
	for _, field := range spec.AllSecretFields() {
		val, _ := cmd.Flags().GetString(strings.ReplaceAll(field, "_", "-"))
		secrets[field] = val
	}
	for field := range spec.OptionalFields {
		val, _ := cmd.Flags().GetString(strings.ReplaceAll(field, "_", "-"))
		options[field] = val
	}

	if !state.json && state.stdin != nil {
		needsPrompt := false
		for _, field := range spec.SecretFields {
			if secrets[field] == "" {
				needsPrompt = true
				break
			}
		}
		if needsPrompt {
			if reader == nil {
				reader = bufio.NewReader(state.stdin)
			}
			if err := promptForProviderCredentials(stdout, reader, spec, secrets); err != nil {
				return err
			}
		}
	}

	var missing []string
	for _, field := range spec.SecretFields {
		if secrets[field] == "" {
			missing = append(missing, strings.ReplaceAll(field, "_", "-"))
		}
	}
	if len(missing) > 0 {
		return &cliError{
			command:  "providers.configure",
			code:     "MISSING_CREDENTIALS",
			message:  fmt.Sprintf("%s is missing required credentials: %s. Run interactively or pass them as flags.", providerName, strings.Join(missing, ", ")),
			category: contracts.CategoryValidation,
			exitCode: 7,
		}
	}
	if err := confirmProviderCredentialOverwrite(state, stdout, spec, &force); err != nil {
		return err
	}

	result, err := config.ConfigureProvider(state.configPath, state.profile, spec, secrets, options, force)
	if err != nil {
		return &cliError{
			command:  "providers.configure",
			code:     "CONFIG_WRITE_FAILED",
			message:  err.Error(),
			category: contracts.CategoryConfig,
			exitCode: 1,
		}
	}

	diagnostics := runDiagnostics(result.ConfigPath, state.profile)
	providerDiags := []Diagnostic{}
	for _, d := range diagnostics {
		if d.Section == "Config" || d.Section == "Providers" {
			providerDiags = append(providerDiags, d)
		}
	}

	if state.json {
		env := contracts.NewSuccess("providers.configure", map[string]any{
			"provider":     result.Provider,
			"keys_written": result.KeysWritten,
			"diagnostics":  providerDiags,
		})
		return state.writeEnvelope(stdout, &env)
	}

	if result.KeysWritten > 0 {
		_, _ = fmt.Fprintf(stdout, "%s configured (%d credentials written).\n", providerName, result.KeysWritten)
	} else {
		_, _ = fmt.Fprintf(stdout, "%s credentials already present (use --force to overwrite).\n", providerName)
	}
	printDiagnostics(stdout, providerDiags)
	return nil
}

func confirmProviderCredentialOverwrite(state *runtimeState, output io.Writer, spec config.ProviderSpec, force *bool) error {
	if *force {
		return nil
	}
	conflicts, envPath, err := config.ProviderCredentialConflicts(state.configPath, state.profile, spec)
	if err != nil {
		return err
	}
	if len(conflicts) == 0 {
		return nil
	}
	message := fmt.Sprintf("%s credentials already exist in %s; rerun with --force to overwrite %s.", spec.Name, envPath, strings.Join(conflicts, ", "))
	if err := requireOverwriteConfirmation(state, output, "providers.configure", "Overwrite existing "+spec.Name+" credentials?", message); err != nil {
		return err
	}
	*force = true
	return nil
}

func requireOverwriteConfirmation(state *runtimeState, output io.Writer, command, question, message string) error {
	if state.json || state.stdin == nil {
		return &cliError{
			command:   command,
			code:      "CONFIRMATION_REQUIRED",
			message:   message,
			category:  contracts.CategorySafety,
			retryable: false,
			exitCode:  10,
		}
	}
	selector := state.prompter
	if selector == nil {
		selector = prompt.HuhSelector{Input: state.stdin, Output: output}
	}
	choice, err := selector.Select(question, []prompt.Choice{
		{Label: "No, keep existing credentials", Value: "no"},
		{Label: "Yes, overwrite credentials", Value: "yes"},
	})
	if err != nil {
		return err
	}
	if choice != "yes" {
		return &cliError{
			command:   command,
			code:      "CONFIRMATION_REQUIRED",
			message:   message,
			category:  contracts.CategorySafety,
			retryable: false,
			exitCode:  10,
		}
	}
	return nil
}

func newConfigureCommand(state *runtimeState, stdout io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "configure <provider>",
		Short:   "Configure provider credentials",
		Example: "  money providers configure plaid\n  money providers configure bridge --force",
		Args:    cobra.ExactArgs(1),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			return []string{"plaid", "bridge", "snaptrade"}, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			var reader *bufio.Reader
			if state.stdin != nil {
				reader = bufio.NewReader(state.stdin)
			}
			return runInteractiveProviderConfigure(state, stdout, args[0], cmd, reader)
		},
	}

	cmd.Flags().String("client-id", "", "provider client ID")
	cmd.Flags().String("secret", "", "provider secret")
	cmd.Flags().String("client-secret", "", "provider client secret")
	cmd.Flags().String("consumer-key", "", "snaptrade consumer key")
	cmd.Flags().String("user-id", "", "snaptrade user ID (optional for personal keys)")
	cmd.Flags().String("user-secret", "", "snaptrade user secret (optional for personal keys)")
	cmd.Flags().String("environment", "", "provider environment (e.g. sandbox)")
	_ = cmd.RegisterFlagCompletionFunc("environment", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return []string{"sandbox", "production"}, cobra.ShellCompDirectiveNoFileComp
	})
	cmd.Flags().String("products", "", "comma-separated products")
	cmd.Flags().String("country-codes", "", "comma-separated country codes")
	cmd.Flags().String("redirect-uri", "", "redirect URI")
	cmd.Flags().String("user-email", "", "bridge user email")
	cmd.Flags().Bool("force", false, "overwrite existing credentials")
	return cmd
}
