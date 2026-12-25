package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/thedavidweng/money/internal/store"
)

func newFeedbackCommand(state *runtimeState, stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:     "feedback",
		Short:   "Open the project's GitHub issues page in a browser",
		Example: "  money feedback",
		RunE: func(cmd *cobra.Command, args []string) error {
			url := "https://github.com/thedavidweng/money/issues"
			return render(stdout, state, "feedback", map[string]string{"url": url}, func() {
				_, _ = fmt.Fprintf(stdout, "Opening %s\n", url)
				if err := openBrowser(url); err != nil {
					_, _ = fmt.Fprintf(stdout, "Could not open browser automatically. Visit %s\n", url)
				}
			})
		},
	}
}

func newDemoCommand(ctx context.Context, state *runtimeState, stdout io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "demo <command...>",
		Short: "Run a command against bundled non-persistent sample data",
		Example: `  money demo accounts list
  money demo transactions list --verbose
  money demo net-worth
  money demo categories list`,
		Long: `demo runs money commands against bundled non-persistent sample data.

This is a safe sandbox to explore the CLI without linking real institutions.
All data is stored in memory and discarded when the command exits.
`,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			demoStore, err := store.OpenDemo(ctx)
			if err != nil {
				return err
			}
			state.store = demoStore
			state.demo = true
			return nil
		},
		PersistentPostRun: func(cmd *cobra.Command, args []string) {
			if closer, ok := state.store.(interface{ Close() error }); ok {
				_ = closer.Close()
			}
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}

	cmd.AddGroup(&cobra.Group{ID: "data", Title: "Data"})

	registerDataCommands(ctx, state, stdout, cmd, false)
	return cmd
}
