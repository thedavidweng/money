package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/thedavidweng/money/internal/core"
)

func newBudgetsCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "budgets",
		Short:   "Manage budgets",
		Example: "  money budgets list\n  money budgets create --name Groceries --period monthly --start-date 2024-01-01 --end-date 2024-12-31 --confirm\n  money budgets get <id>\n  money budgets delete <id>",
	}
	cmd.AddCommand(newBudgetsListCommand(ctx, state, stdout))
	cmd.AddCommand(newBudgetsCreateCommand(ctx, state, stdout))
	cmd.AddCommand(newBudgetsGetCommand(ctx, state, stdout))
	cmd.AddCommand(newBudgetsDeleteCommand(ctx, state, stdout))
	cmd.AddCommand(newBudgetCategoriesCommand(ctx, state, stdout))
	return cmd
}

func newBudgetsListCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	var verbose bool
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List budgets",
		Example: "  money budgets list\n  money budgets list --verbose --json",
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			budgets, err := activeStore.ListBudgets(ctx)
			if err != nil {
				return err
			}
			return render(stdout, state, "budgets.list", map[string]any{"budgets": budgets}, func() {
				headers := []string{"NAME", "PERIOD", "START", "END", "CURRENCY"}
				if verbose {
					headers = []string{"ID", "NAME", "PERIOD", "START", "END", "CURRENCY", "CATEGORIES"}
				}
				colCount := len(headers)
				rows, cells := newTableRows(len(budgets), colCount)
				for i := range budgets {
					b := &budgets[i]
					row := cells[i*colCount : (i+1)*colCount]
					if verbose {
						row[0] = b.ID
						row[1] = b.Name
						row[2] = b.Period
						row[3] = b.StartDate
						row[4] = b.EndDate
						row[5] = b.Currency
						row[6] = strconv.Itoa(len(b.Categories))
					} else {
						row[0] = b.Name
						row[1] = b.Period
						row[2] = b.StartDate
						row[3] = b.EndDate
						row[4] = b.Currency
					}
				}
				renderTable(stdout, headers, rows)
			})
		},
	}
	cmd.Flags().BoolVar(&verbose, "verbose", false, "show local IDs and category counts")
	return cmd
}

func newBudgetsCreateCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	var name, currency, period, startDate, endDate string
	var dryRun, confirm bool
	cmd := &cobra.Command{
		Use:     "create",
		Short:   "Create a budget",
		Example: "  money budgets create --name Groceries --period monthly --start-date 2024-01-01 --end-date 2024-12-31 --confirm\n  money budgets create --name Rent --period yearly --start-date 2024-01-01 --end-date 2024-12-31 --dry-run",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireWriteConfirmation(state, dryRun, confirm, "budgets.create", "budget"); err != nil {
				return err
			}
			if name == "" || startDate == "" || endDate == "" {
				return fmt.Errorf("budget requires --name, --start-date, and --end-date")
			}
			if period != "monthly" && period != "yearly" {
				return fmt.Errorf("--period must be monthly or yearly")
			}
			budget := core.Budget{
				Name:      name,
				Currency:  currency,
				Period:    period,
				StartDate: startDate,
				EndDate:   endDate,
			}
			if dryRun {
				return render(stdout, state, "budgets.create", map[string]any{"dry_run": true, "budget": budget}, func() {
					_, _ = fmt.Fprintf(stdout, "Would create budget %q (%s, %s to %s)\n", budget.Name, budget.Period, budget.StartDate, budget.EndDate)
				})
			}
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			created, err := activeStore.CreateBudget(ctx, &budget)
			if err != nil {
				return err
			}
			return render(stdout, state, "budgets.create", map[string]any{"budget": created}, func() {
				_, _ = fmt.Fprintf(stdout, "Created budget %s (%s)\n", created.Name, created.ID)
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "budget name")
	cmd.Flags().StringVar(&currency, "currency", "USD", "budget currency")
	cmd.Flags().StringVar(&period, "period", "monthly", "budget period: monthly or yearly")
	registerStaticFlagCompletion(cmd, "period", "monthly", "yearly")
	cmd.Flags().StringVar(&startDate, "start-date", "", "budget start date (YYYY-MM-DD)")
	cmd.Flags().StringVar(&endDate, "end-date", "", "budget end date (YYYY-MM-DD)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show write plan without saving")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "save the budget")
	return cmd
}

func newBudgetsGetCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:               "get <id>",
		Short:             "Get a budget with its categories",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: budgetIDCompletion(ctx, state),
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			budget, err := activeStore.GetBudget(ctx, args[0])
			if err != nil {
				return err
			}
			return render(stdout, state, "budgets.get", map[string]any{"budget": budget}, func() {
				_, _ = fmt.Fprintf(stdout, "Budget: %s (%s)\n", budget.Name, budget.ID)
				_, _ = fmt.Fprintf(stdout, "Period: %s\n", budget.Period)
				_, _ = fmt.Fprintf(stdout, "Range: %s to %s\n", budget.StartDate, budget.EndDate)
				_, _ = fmt.Fprintf(stdout, "Currency: %s\n", budget.Currency)
				if len(budget.Categories) > 0 {
					_, _ = fmt.Fprintln(stdout, "Categories:")
					useColor := supportsColor(stdout)
					rows, cells := newTableRows(len(budget.Categories), 3)
					for i := range budget.Categories {
						bc := &budget.Categories[i]
						row := cells[i*3 : (i+1)*3]
						row[0] = bc.Name
						row[1] = colorAmountIf(useColor, bc.Limit)
						row[2] = dashOr(bc.CategoryID)
					}
					renderTable(stdout, []string{"NAME", "LIMIT", "CATEGORY ID"}, rows)
				}
			})
		},
	}
}

func newBudgetsDeleteCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:               "delete <id>",
		Short:             "Delete a budget",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: budgetIDCompletion(ctx, state),
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			if err := activeStore.DeleteBudget(ctx, args[0]); err != nil {
				return err
			}
			return render(stdout, state, "budgets.delete", map[string]string{"id": args[0]}, func() {
				_, _ = fmt.Fprintf(stdout, "Deleted budget %s\n", args[0])
			})
		},
	}
}

func newBudgetCategoriesCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "categories",
		Short:   "Manage budget categories",
		Example: "  money budgets categories create --budget-id <id> --name Groceries --limit 50000 --confirm\n  money budgets categories delete <id>",
	}
	cmd.AddCommand(newBudgetCategoriesCreateCommand(ctx, state, stdout))
	cmd.AddCommand(newBudgetCategoriesDeleteCommand(ctx, state, stdout))
	return cmd
}

func newBudgetCategoriesCreateCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	var budgetID, name, categoryID, currency string
	var limitMinor int64
	var dryRun, confirm bool
	cmd := &cobra.Command{
		Use:     "create",
		Short:   "Create a budget category",
		Example: "  money budgets categories create --budget-id <id> --name Groceries --limit 50000 --confirm\n  money budgets categories create --budget-id <id> --name Dining --limit 30000 --currency USD --dry-run",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireWriteConfirmation(state, dryRun, confirm, "budgets.categories.create", "budget category"); err != nil {
				return err
			}
			if budgetID == "" || name == "" || limitMinor <= 0 {
				return fmt.Errorf("budget category requires --budget-id, --name, and --limit")
			}
			bc := core.BudgetCategory{
				BudgetID:        budgetID,
				CategoryID:      nil,
				Name:            name,
				LimitMinorUnits: limitMinor,
				Currency:        currency,
			}
			if categoryID != "" {
				bc.CategoryID = &categoryID
			}
			if dryRun {
				return render(stdout, state, "budgets.categories.create", map[string]any{"dry_run": true, "budget_category": bc}, func() {
					_, _ = fmt.Fprintf(stdout, "Would create budget category %q with limit %s %s\n", bc.Name, core.FormatMinorUnits(bc.LimitMinorUnits, bc.Currency), bc.Currency)
				})
			}
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			created, err := activeStore.CreateBudgetCategory(ctx, &bc)
			if err != nil {
				return err
			}
			return render(stdout, state, "budgets.categories.create", map[string]any{"budget_category": created}, func() {
				_, _ = fmt.Fprintf(stdout, "Created budget category %s (%s)\n", created.Name, created.ID)
			})
		},
	}
	cmd.Flags().StringVar(&budgetID, "budget-id", "", "parent budget ID")
	cmd.Flags().StringVar(&name, "name", "", "category name")
	cmd.Flags().StringVar(&categoryID, "category-id", "", "linked local category ID")
	cmd.Flags().Int64Var(&limitMinor, "limit", 0, "spending limit in minor units (e.g. 50000 for $500.00)")
	cmd.Flags().StringVar(&currency, "currency", "USD", "currency")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show write plan without saving")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "save the budget category")
	return cmd
}

func newBudgetCategoriesDeleteCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:               "delete <id>",
		Short:             "Delete a budget category",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: budgetCategoryIDCompletion(ctx, state),
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			if err := activeStore.DeleteBudgetCategory(ctx, args[0]); err != nil {
				return err
			}
			return render(stdout, state, "budgets.categories.delete", map[string]string{"id": args[0]}, func() {
				_, _ = fmt.Fprintf(stdout, "Deleted budget category %s\n", args[0])
			})
		},
	}
}
