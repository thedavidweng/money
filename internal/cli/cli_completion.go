package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/thedavidweng/money/internal/store"
)

func newCompletionCommand(stdout io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "completion [bash|zsh|fish|powershell]",
		Short: "Generate shell completion scripts",
		Long: `Generate shell completion scripts for money.

To load completions:

Bash:

  $ source <(money completion bash)

  # To load completions for each session, execute once:
  # Linux:
  $ money completion bash > /etc/bash_completion.d/money
  # macOS:
  $ money completion bash > $(brew --prefix)/etc/bash_completion.d/money

Zsh:

  # If shell completion is not already enabled in your environment,
  # you will need to enable it.  You can execute the following once:

  $ echo "autoload -U compinit; compinit" >> ~/.zshrc

  # To load completions for each session, execute once:
  $ money completion zsh > "${fpath[1]}/_money"

  # You will need to start a new shell for this setup to take effect.

Fish:

  $ money completion fish | source

  # To load completions for each session, execute once:
  $ money completion fish > ~/.config/fish/completions/money.fish

PowerShell:

  PS> money completion powershell | Out-String | Invoke-Expression

  # To load completions for every new session, run:
  PS> money completion powershell > money.ps1
  # and source this file from your PowerShell profile.
`,
		DisableFlagsInUseLine: true,
		ValidArgs:             []string{"bash", "zsh", "fish", "powershell"},
		Args:                  cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch args[0] {
			case "bash":
				return cmd.Root().GenBashCompletionV2(stdout, true)
			case "zsh":
				return cmd.Root().GenZshCompletion(stdout)
			case "fish":
				return cmd.Root().GenFishCompletion(stdout, true)
			case "powershell":
				return cmd.Root().GenPowerShellCompletionWithDesc(stdout)
			default:
				return fmt.Errorf("unsupported shell: %q", args[0])
			}
		},
	}
	return cmd
}

type idCompletionFunc func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective)

func budgetIDCompletion(ctx context.Context, state *runtimeState) idCompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		activeStore, err := requireStore(state)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		budgets, err := activeStore.ListBudgets(ctx)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var ids []string
		for i := range budgets {
			b := &budgets[i]
			ids = append(ids, b.ID+"\t"+b.Name)
		}
		return ids, cobra.ShellCompDirectiveNoFileComp
	}
}

func budgetCategoryIDCompletion(ctx context.Context, state *runtimeState) idCompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		activeStore, err := requireStore(state)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		budgets, err := activeStore.ListBudgets(ctx)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var ids []string
		for i := range budgets {
			b := &budgets[i]
			for j := range b.Categories {
				bc := &b.Categories[j]
				ids = append(ids, bc.ID+"\t"+bc.Name+" ("+b.Name+")")
			}
		}
		return ids, cobra.ShellCompDirectiveNoFileComp
	}
}

func ruleIDCompletion(ctx context.Context, state *runtimeState) idCompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		activeStore, err := requireStore(state)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		rules, err := activeStore.ListRules(ctx)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var ids []string
		for i := range rules {
			ids = append(ids, rules[i].ID+"\t"+rules[i].Name)
		}
		return ids, cobra.ShellCompDirectiveNoFileComp
	}
}

func providerItemIDCompletion(ctx context.Context, state *runtimeState) idCompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		activeStore, err := requireStore(state)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		items, err := activeStore.ListProviderItems(ctx, store.ProviderItemQuery{})
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var ids []string
		for i := range items {
			ids = append(ids, items[i].ID+"\t"+items[i].Provider+": "+items[i].InstitutionID)
		}
		return ids, cobra.ShellCompDirectiveNoFileComp
	}
}
