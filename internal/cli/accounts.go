package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/thedavidweng/money/internal/core"
)

func newAccountsCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	var verbose bool
	cmd := &cobra.Command{
		Use:     "accounts",
		Short:   "Manage accounts",
		Example: "  money accounts list\n  money accounts list --verbose --json\n  money accounts create-manual --name Savings --type depository --balance 1000.00 --currency USD --confirm",
	}
	listCmd := &cobra.Command{
		Use:     "list",
		Short:   "List accounts",
		Example: "  money accounts list\n  money accounts list --verbose\n  money accounts list --json",
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			accounts, err := activeStore.ListAccounts(ctx)
			if err != nil {
				return err
			}
			return render(stdout, state, "accounts.list", map[string]any{"accounts": accounts}, func() {
				useColor := supportsColor(stdout)
				headers := []string{"NAME", "TYPE", "BALANCE", "CURRENCY", "SOURCE"}
				if verbose {
					headers = []string{"ID", "NAME", "TYPE", "BALANCE", "AVAILABLE", "AVAILABLE CREDIT", "CURRENCY", "SOURCE", "PROVIDER", "PROVIDER ACCOUNT ID", "UPDATED"}
				}
				colCount := len(headers)
				rows, cells := newTableRows(len(accounts), colCount)
				for i := range accounts {
					a := &accounts[i]
					row := cells[i*colCount : (i+1)*colCount]
					if verbose {
						row[0] = a.ID
						row[1] = a.DisplayName
						row[2] = a.Type
						row[3] = colorAmountIf(useColor, a.CurrentBalance)
						row[4] = colorAmountIf(useColor, dashOr(a.AvailableBalance))
						row[5] = colorAmountIf(useColor, dashOr(a.AvailableCredit))
						row[6] = a.Currency
						row[7] = a.Source.Kind
						row[8] = dashOr(a.Source.Provider)
						row[9] = dashOr(a.Source.ProviderAccountID)
						row[10] = a.UpdatedAt
					} else {
						row[0] = a.DisplayName
						row[1] = a.Type
						row[2] = colorAmountIf(useColor, a.CurrentBalance)
						row[3] = a.Currency
						row[4] = a.Source.Kind
					}
				}
				renderTable(stdout, headers, rows)
			})
		},
	}
	listCmd.Flags().BoolVar(&verbose, "verbose", false, "show local IDs, provider provenance, and available balances")
	cmd.AddCommand(listCmd)
	cmd.AddCommand(newCreateManualCommand(ctx, state, stdout))
	return cmd
}

func newCreateManualCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	var name, accountType, subtype, balance, currency, alias string
	var dryRun, confirm bool
	cmd := &cobra.Command{
		Use:     "create-manual",
		Short:   "Create a local manual account",
		Example: "  money accounts create-manual --name Savings --type depository --balance 5000.00 --currency USD --confirm\n  money accounts create-manual --name \"Credit Card\" --type credit --balance 500.00 --dry-run",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireWriteConfirmation(state, dryRun, confirm, "accounts.create_manual", "manual account"); err != nil {
				return err
			}
			if strings.TrimSpace(name) == "" || strings.TrimSpace(accountType) == "" || strings.TrimSpace(balance) == "" || strings.TrimSpace(currency) == "" {
				return fmt.Errorf("manual account requires --name, --type, --balance, and --currency")
			}
			unsignedMinorUnits, err := core.ParseUnsignedDecimalMinorUnits(balance)
			if err != nil {
				return err
			}
			signedMinorUnits, position, err := core.SignedManualBalance(accountType, unsignedMinorUnits)
			if err != nil {
				return err
			}
			plan := manualAccountPlan{
				WillWrite:         confirm,
				AccountName:       name,
				AccountType:       accountType,
				SignedBalance:     core.FormatMinorUnits(signedMinorUnits, currency),
				Currency:          currency,
				FinancialPosition: position,
			}
			if dryRun {
				plan.WillWrite = false
				return writeManualPlan(stdout, state, &plan)
			}
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			account, err := activeStore.CreateManualAccount(ctx, &core.Account{
				Name:                     name,
				Alias:                    alias,
				Type:                     accountType,
				Subtype:                  subtype,
				CurrentBalanceMinorUnits: signedMinorUnits,
				Currency:                 currency,
				Source:                   core.Source{Kind: "manual"},
			})
			if err != nil {
				return err
			}
			return render(stdout, state, "accounts.create_manual", map[string]any{"account": account, "plan": plan}, func() {
				_, _ = fmt.Fprintf(stdout, "Created %s with balance %s %s\n", account.DisplayName, colorAmount(stdout, account.CurrentBalance), account.Currency)
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "account name")
	cmd.Flags().StringVar(&accountType, "type", "", "account type")
	registerStaticFlagCompletion(cmd, "type", "depository", "credit", "investment", "loan", "property", "vehicle", "other_asset", "other_liability")
	cmd.Flags().StringVar(&subtype, "subtype", "", "account subtype")
	cmd.Flags().StringVar(&balance, "balance", "", "unsigned balance")
	cmd.Flags().StringVar(&currency, "currency", "USD", "currency")
	cmd.Flags().StringVar(&alias, "alias", "", "local account alias")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show write plan without saving")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "save the manual account")
	return cmd
}

type manualAccountPlan struct {
	WillWrite         bool   `json:"will_write"`
	AccountName       string `json:"account_name"`
	AccountType       string `json:"account_type"`
	SignedBalance     string `json:"signed_balance"`
	Currency          string `json:"currency"`
	FinancialPosition string `json:"financial_position"`
}
