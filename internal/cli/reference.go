package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/thedavidweng/money/internal/store"
)

func newCategoriesCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	var verbose bool
	cmd := &cobra.Command{
		Use:     "categories",
		Short:   "Manage transaction categories",
		Example: "  money categories list\n  money categories list --verbose --json",
	}
	listCmd := &cobra.Command{
		Use:     "list",
		Short:   "List categories",
		Example: "  money categories list\n  money categories list --verbose",
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			categories, err := activeStore.ListCategories(ctx)
			if err != nil {
				return err
			}
			return render(stdout, state, "categories.list", map[string]any{"categories": categories}, func() {
				headers := []string{"NAME", "GROUP", "HIDDEN"}
				if verbose {
					headers = []string{"ID", "NAME", "GROUP", "HIDDEN"}
				}
				colCount := len(headers)
				rows, cells := newTableRows(len(categories), colCount)
				for i := range categories {
					c := &categories[i]
					row := cells[i*colCount : (i+1)*colCount]
					hidden := ""
					if c.Hidden {
						hidden = "yes"
					}
					if verbose {
						row[0] = c.ID
						row[1] = c.Name
						row[2] = dashOr(c.GroupName)
						row[3] = hidden
					} else {
						row[0] = c.Name
						row[1] = dashOr(c.GroupName)
						row[2] = hidden
					}
				}
				renderTable(stdout, headers, rows)
			})
		},
	}
	listCmd.Flags().BoolVar(&verbose, "verbose", false, "show local IDs")
	cmd.AddCommand(listCmd)
	return cmd
}

func newTagsCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	var verbose bool
	cmd := &cobra.Command{
		Use:     "tags",
		Short:   "Manage transaction tags",
		Example: "  money tags list\n  money tags list --verbose",
	}
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List tags",
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			tags, err := activeStore.ListTags(ctx)
			if err != nil {
				return err
			}
			return render(stdout, state, "tags.list", map[string]any{"tags": tags}, func() {
				headers := []string{"NAME"}
				if verbose {
					headers = []string{"ID", "NAME"}
				}
				colCount := len(headers)
				rows, cells := newTableRows(len(tags), colCount)
				for i := range tags {
					t := &tags[i]
					row := cells[i*colCount : (i+1)*colCount]
					if verbose {
						row[0] = t.ID
						row[1] = t.Name
					} else {
						row[0] = t.Name
					}
				}
				renderTable(stdout, headers, rows)
			})
		},
	}
	listCmd.Flags().BoolVar(&verbose, "verbose", false, "show local IDs")
	cmd.AddCommand(listCmd)
	return cmd
}

func newItemsCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "items",
		Short:   "Manage linked provider items",
		Example: "  money items list\n  money items get <id>\n  money items rename <id> \"My Bank\"\n  money items remove <id>",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List linked provider items",
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			items, err := activeStore.ListProviderItems(ctx, store.ProviderItemQuery{})
			if err != nil {
				return err
			}
			return render(stdout, state, "items.list", map[string]any{"items": items}, func() {
				rows, cells := newTableRows(len(items), 6)
				for i := range items {
					item := &items[i]
					row := cells[i*6 : (i+1)*6]
					row[0] = item.ID
					row[1] = item.Provider
					row[2] = item.InstitutionID
					row[3] = dashOrString(item.Alias)
					row[4] = item.Status
					row[5] = strings.Join(item.Products, ",")
				}
				renderTable(stdout, []string{"ID", "PROVIDER", "INSTITUTION", "ALIAS", "STATUS", "PRODUCTS"}, rows)
			})
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:               "get <id>",
		Short:             "Get a linked provider item",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: providerItemIDCompletion(ctx, state),
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			item, err := activeStore.GetProviderItem(ctx, args[0])
			if err != nil {
				return err
			}
			return render(stdout, state, "items.get", map[string]any{"item": item}, func() {
				rows, cells := newTableRows(1, 6)
				cells[0] = item.ID
				cells[1] = item.Provider
				cells[2] = item.InstitutionID
				cells[3] = dashOrString(item.Alias)
				cells[4] = item.Status
				cells[5] = strings.Join(item.Products, ",")
				renderTable(stdout, []string{"ID", "PROVIDER", "INSTITUTION", "ALIAS", "STATUS", "PRODUCTS"}, rows)
			})
		},
	})
	renameCmd := &cobra.Command{
		Use:   "rename <id> <name>",
		Short: "Rename a linked provider item alias",
		Args:  cobra.ExactArgs(2),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if len(args) == 0 {
				return providerItemIDCompletion(ctx, state)(cmd, args, toComplete)
			}
			return nil, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			if err := activeStore.UpdateProviderItemName(ctx, args[0], args[1]); err != nil {
				return err
			}
			return render(stdout, state, "items.rename", map[string]string{"id": args[0], "alias": args[1]}, func() {
				_, _ = fmt.Fprintf(stdout, "Renamed %s to %s\n", args[0], args[1])
			})
		},
	}
	cmd.AddCommand(renameCmd)
	cmd.AddCommand(&cobra.Command{
		Use:               "remove <id>",
		Short:             "Remove a linked provider item",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: providerItemIDCompletion(ctx, state),
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			if err := activeStore.RemoveProviderItem(ctx, args[0]); err != nil {
				return err
			}
			return render(stdout, state, "items.remove", map[string]string{"id": args[0]}, func() {
				_, _ = fmt.Fprintf(stdout, "Removed %s\n", args[0])
			})
		},
	})
	return cmd
}

func newRecurringCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	var verbose bool
	cmd := &cobra.Command{
		Use:     "recurring",
		Short:   "Manage recurring transactions",
		Example: "  money recurring list\n  money recurring list --verbose --json",
	}
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List recurring transactions",
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			recurringItems, err := activeStore.ListRecurring(ctx)
			if err != nil {
				return err
			}
			return render(stdout, state, "recurring.list", map[string]any{"recurring": recurringItems}, func() {
				useColor := supportsColor(stdout)
				headers := []string{"MERCHANT", "AMOUNT", "FREQUENCY", "NEXT DATE"}
				if verbose {
					headers = []string{"ID", "ACCOUNT", "MERCHANT", "AMOUNT", "FREQUENCY", "NEXT DATE"}
				}
				colCount := len(headers)
				rows, cells := newTableRows(len(recurringItems), colCount)
				for i := range recurringItems {
					r := &recurringItems[i]
					row := cells[i*colCount : (i+1)*colCount]
					if verbose {
						row[0] = r.ID
						row[1] = r.AccountID
						row[2] = r.MerchantName
						row[3] = colorAmountIf(useColor, r.AverageAmount)
						row[4] = r.Frequency
						row[5] = dashOr(r.NextDate)
					} else {
						row[0] = r.MerchantName
						row[1] = colorAmountIf(useColor, r.AverageAmount)
						row[2] = r.Frequency
						row[3] = dashOr(r.NextDate)
					}
				}
				renderTable(stdout, headers, rows)
			})
		},
	}
	listCmd.Flags().BoolVar(&verbose, "verbose", false, "show local IDs and account IDs")
	cmd.AddCommand(listCmd)
	return cmd
}
