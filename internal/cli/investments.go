package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

func newInvestmentsCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "investments",
		Short:   "Manage investment accounts",
		Example: "  money investments holdings\n  money investments securities --json",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "holdings",
		Short: "List investment holdings",
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			holdings, err := activeStore.ListHoldings(ctx)
			if err != nil {
				return err
			}
			return render(stdout, state, "investments.holdings", map[string]any{"holdings": holdings}, func() {
				useColor := supportsColor(stdout)
				rows, cells := newTableRows(len(holdings), 6)
				for i := range holdings {
					h := &holdings[i]
					row := cells[i*6 : (i+1)*6]
					row[0] = h.AccountID
					row[1] = h.SecurityID
					row[2] = fmt.Sprintf("%.4f", h.Quantity)
					row[3] = colorAmountFloatIf(useColor, h.InstitutionPrice)
					row[4] = colorAmountFloatIf(useColor, h.InstitutionValue)
					row[5] = h.Currency
				}
				renderTable(stdout, []string{"ACCOUNT", "SECURITY", "QUANTITY", "PRICE", "VALUE", "CURRENCY"}, rows)
			})
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "securities",
		Short: "List investment securities",
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			securities, err := activeStore.ListSecurities(ctx)
			if err != nil {
				return err
			}
			return render(stdout, state, "investments.securities", map[string]any{"securities": securities}, func() {
				useColor := supportsColor(stdout)
				rows, cells := newTableRows(len(securities), 6)
				for i := range securities {
					sec := &securities[i]
					row := cells[i*6 : (i+1)*6]
					row[0] = sec.SecurityID
					row[1] = sec.Name
					row[2] = dashOr(sec.TickerSymbol)
					row[3] = sec.Type
					row[4] = colorAmountFloatIf(useColor, sec.ClosePrice)
					row[5] = sec.Currency
				}
				renderTable(stdout, []string{"SECURITY ID", "NAME", "TICKER", "TYPE", "CLOSE PRICE", "CURRENCY"}, rows)
			})
		},
	})
	return cmd
}

func newLiabilitiesCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "liabilities",
		Short:   "Manage liabilities",
		Example: "  money liabilities list\n  money liabilities list --json",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List liabilities",
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			liabilities, err := activeStore.ListLiabilities(ctx)
			if err != nil {
				return err
			}
			return render(stdout, state, "liabilities.list", map[string]any{"liabilities": liabilities}, func() {
				useColor := supportsColor(stdout)
				rows, cells := newTableRows(len(liabilities), 5)
				for i := range liabilities {
					l := &liabilities[i]
					row := cells[i*5 : (i+1)*5]
					row[0] = l.AccountID
					row[1] = l.Type
					row[2] = l.Name
					row[3] = colorAmountFloatIf(useColor, l.CurrentBalance)
					row[4] = l.Currency
				}
				renderTable(stdout, []string{"ACCOUNT", "TYPE", "NAME", "BALANCE", "CURRENCY"}, rows)
			})
		},
	})
	return cmd
}
