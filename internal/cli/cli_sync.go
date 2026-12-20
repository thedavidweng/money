package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/thedavidweng/money/internal/config"
	"github.com/thedavidweng/money/internal/contracts"
	"github.com/thedavidweng/money/internal/providers"
	"github.com/thedavidweng/money/internal/syncer"
)

func newSyncCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	var providerName, providerItemID, startDate, endDate string
	var verbose bool
	cmd := &cobra.Command{
		Use:     "sync",
		Short:   "Sync linked Provider Items",
		Example: "  money sync\n  money sync --provider plaid\n  money sync --provider-item item_123 --verbose",
		RunE: func(cmd *cobra.Command, args []string) error {
			activeStore, err := requireStore(state)
			if err != nil {
				return err
			}
			cfg, err := config.Load(config.Options{ConfigPath: state.configPath, Profile: state.profile})
			if err != nil {
				return err
			}
			result, err := syncer.Sync(ctx, activeStore, providers.NewRegistry(&cfg), syncer.Options{
				Provider:       providerName,
				ProviderItemID: providerItemID,
				StartDate:      startDate,
				EndDate:        endDate,
			})
			if state.json {
				return writeSyncJSON(state, stdout, result, err)
			}
			writeSyncHuman(stdout, result, verbose)
			return err
		},
	}
	cmd.Flags().StringVar(&providerName, "provider", "", "sync only one provider")
	_ = cmd.RegisterFlagCompletionFunc("provider", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return []string{"plaid", "bridge", "snaptrade"}, cobra.ShellCompDirectiveNoFileComp
	})
	cmd.Flags().StringVar(&providerItemID, "provider-item", "", "sync only one provider item")
	cmd.Flags().StringVar(&startDate, "start-date", "", "backfill transactions from this date (YYYY-MM-DD); requires --end-date")
	cmd.Flags().StringVar(&endDate, "end-date", "", "backfill transactions until this date (YYYY-MM-DD); requires --start-date")
	cmd.Flags().BoolVar(&verbose, "verbose", false, "show per-provider-item sync details")
	return cmd
}

func writeSyncJSON(state *runtimeState, stdout io.Writer, result syncer.Result, err error) error {
	if err == nil {
		env := contracts.NewSuccess("sync", result)
		return state.writeEnvelope(stdout, &env)
	}
	if _, ok := errors.AsType[syncer.PartialFailure](err); ok {
		env := contracts.NewError("sync", "SYNC_PARTIAL_FAILURE", err.Error(), contracts.CategoryAPI, true)
		env.Data = result
		if writeErr := state.writeEnvelope(stdout, &env); writeErr != nil {
			return writeErr
		}
		return cliExit{exitCode: 6}
	}
	return err
}

func writeSyncHuman(stdout io.Writer, result syncer.Result, verbose bool) {
	for _, warning := range result.Warnings {
		_, _ = fmt.Fprintf(stdout, "warning\t%s\t%s\n", warning.Code, warning.Message)
	}
	if len(result.Items) == 0 {
		return
	}
	var okCount, errorCount int
	for i := range result.Items {
		item := &result.Items[i]
		if item.Status == "ok" {
			okCount++
		} else {
			errorCount++
		}
		if verbose {
			_, _ = fmt.Fprintf(stdout, "%s\t%s\t%s\taccounts=%d\tadded=%d\tmodified=%d\tremoved=%d\n",
				item.Provider, item.ProviderItemID, item.Status, item.AccountsSeen,
				item.TransactionsAdded, item.TransactionsModified, item.TransactionsRemoved)
		}
	}
	if !verbose {
		_, _ = fmt.Fprintf(stdout, "synced\tok=%d\terrors=%d\n", okCount, errorCount)
	}
}
