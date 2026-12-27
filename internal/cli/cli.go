package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/thedavidweng/money/internal/config"
	"github.com/thedavidweng/money/internal/contracts"
	"github.com/thedavidweng/money/internal/prompt"
	"github.com/thedavidweng/money/internal/store"
)

// Set via -ldflags at build time.
var (
	Version = "dev"
	Commit  = "dev"
)

type runtimeState struct {
	store      store.Store
	demo       bool
	json       bool
	pretty     bool
	configPath string
	profile    string
	requestID  string
	started    time.Time
	stdin      io.Reader
	stderr     io.Writer
	prompter   prompt.Selector
}

// writeEnvelope stamps the request-scoped meta fields (profile, request id,
// elapsed time) and encodes the envelope, honoring the --pretty flag.
func (s *runtimeState) writeEnvelope(w io.Writer, env *contracts.Envelope) error {
	env.Meta.Profile = s.profile
	env.Meta.RequestID = s.requestID
	env.Meta.DurationMs = time.Since(s.started).Milliseconds()
	return contracts.WriteJSON(w, env, s.pretty)
}

func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	state := &runtimeState{stdin: stdin, stderr: stderr, started: time.Now(), requestID: uuid.NewString()}
	defer func() {
		if closer, ok := state.store.(interface{ Close() error }); ok {
			_ = closer.Close()
		}
	}()
	root := newRootCommand(ctx, state, stdout, stderr)
	root.SetArgs(args)
	root.SetIn(stdin)
	root.SetOut(stderr)
	root.SetErr(stderr)

	if err := root.ExecuteContext(ctx); err != nil {
		if exitErr, ok := errors.AsType[cliExit](err); ok {
			return exitErr.exitCode
		}
		if cliErr, ok := err.(*cliError); ok {
			if state.json {
				env := contracts.NewError(cliErr.command, cliErr.code, cliErr.message, cliErr.category, cliErr.retryable)
				if writeErr := state.writeEnvelope(stdout, &env); writeErr != nil {
					_, _ = fmt.Fprintln(stderr, writeErr)
				}
			} else {
				_, _ = fmt.Fprintln(stderr, cliErr.message)
			}
			return cliErr.exitCode
		}
		if state.json {
			env := contracts.NewError(commandName(root), "COMMAND_FAILED", err.Error(), contracts.CategoryInternal, false)
			if writeErr := state.writeEnvelope(stdout, &env); writeErr != nil {
				_, _ = fmt.Fprintln(stderr, writeErr)
			}
		} else {
			_, _ = fmt.Fprintln(stderr, err)
		}
		return 1
	}
	return 0
}

func newRootCommand(ctx context.Context, state *runtimeState, stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:   "money",
		Short: "A local-first finance backend for external AI agents",
		Long: `money is a local-first finance CLI.

If this is your first time, run:

  money setup

This creates your config, encryption key, and database. After setup, you can
link financial institutions and sync transactions locally.
`,
		Version: fmt.Sprintf("%s (commit %s)", Version, Commit),
		Example: `  money setup
  money link "Chase"
  money sync
  money transactions list --category groceries
  money accounts list --json
  money demo transactions list`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.PersistentFlags().BoolVarP(&state.json, "json", "j", false, "write a JSON envelope to stdout")
	root.PersistentFlags().BoolVar(&state.pretty, "pretty", false, "indent JSON output")
	root.PersistentFlags().StringVar(&state.configPath, "config", "", "config file path")
	root.PersistentFlags().StringVar(&state.profile, "profile", "default", "configuration profile")

	root.AddGroup(&cobra.Group{ID: "start", Title: "Getting Started"})
	root.AddGroup(&cobra.Group{ID: "data", Title: "Data"})
	root.AddGroup(&cobra.Group{ID: "config", Title: "Configuration"})
	root.AddGroup(&cobra.Group{ID: "utils", Title: "Utilities"})

	completionCmd := newCompletionCommand(stdout)
	completionCmd.GroupID = "utils"
	root.AddCommand(completionCmd)

	versionCmd := &cobra.Command{
		Use:     "version",
		Short:   "Print version",
		Example: "  money version\n  money version --json",
		GroupID: "utils",
		RunE: func(cmd *cobra.Command, args []string) error {
			return render(stdout, state, "version", map[string]string{"version": Version, "commit": Commit}, func() {
				_, _ = fmt.Fprintf(stdout, "money %s (commit %s)\n", Version, Commit)
			})
		},
	}
	root.AddCommand(versionCmd)

	setupCmd := newSetupCommand(ctx, state, stdout)
	setupCmd.GroupID = "start"
	root.AddCommand(setupCmd)

	doctorCmd := newDoctorCommand(ctx, state, stdout)
	doctorCmd.GroupID = "start"
	root.AddCommand(doctorCmd)

	demoCmd := newDemoCommand(ctx, state, stdout)
	demoCmd.GroupID = "start"
	root.AddCommand(demoCmd)

	registerDataCommands(ctx, state, stdout, root, true)

	linkCmd := newLinkCommand(ctx, state, stdout)
	linkCmd.GroupID = "config"
	root.AddCommand(linkCmd)

	providersCmd := newProvidersCommand(ctx, state, stdout, stderr)
	providersCmd.GroupID = "config"
	root.AddCommand(providersCmd)

	plaidCmd := newPlaidCommand(ctx, state, stdout, stderr)
	plaidCmd.GroupID = "config"
	root.AddCommand(plaidCmd)

	feedbackCmd := newFeedbackCommand(state, stdout)
	feedbackCmd.GroupID = "utils"
	root.AddCommand(feedbackCmd)

	return root
}

func registerDataCommands(ctx context.Context, state *runtimeState, stdout io.Writer, parent *cobra.Command, includeLiveCommands bool) {
	commands := []*cobra.Command{
		newAccountsCommand(ctx, state, stdout),
		newTransactionsCommand(ctx, state, stdout),
		newCategoriesCommand(ctx, state, stdout),
		newTagsCommand(ctx, state, stdout),
		newRecurringCommand(ctx, state, stdout),
		newItemsCommand(ctx, state, stdout),
		newInvestmentsCommand(ctx, state, stdout),
		newLiabilitiesCommand(ctx, state, stdout),
	}
	if includeLiveCommands {
		commands = append(commands,
			newImportCommand(ctx, state, stdout),
			newCashflowCommand(ctx, state, stdout),
			newNetWorthCommand(ctx, state, stdout),
		)
	}
	commands = append(commands,
		newBudgetsCommand(ctx, state, stdout),
		newRulesCommand(ctx, state, stdout),
	)
	if includeLiveCommands {
		commands = append(commands, newSyncCommand(ctx, state, stdout))
	}
	for _, cmd := range commands {
		cmd.GroupID = "data"
		parent.AddCommand(cmd)
	}

	txAlias := newTransactionsCommand(ctx, state, stdout)
	txAlias.Use = "tx"
	txAlias.Aliases = nil
	txAlias.GroupID = "data"
	parent.AddCommand(txAlias)
}

type cliError struct {
	command   string
	code      string
	message   string
	category  contracts.Category
	retryable bool
	exitCode  int
}

func (e *cliError) Error() string {
	return e.message
}

type cliExit struct {
	exitCode int
}

func (e cliExit) Error() string {
	return fmt.Sprintf("exit %d", e.exitCode)
}

func optionalBoolFlag(name, value string) (*bool, error) {
	if value == "" {
		return nil, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return nil, fmt.Errorf("--%s must be true or false", name)
	}
	return &parsed, nil
}

func requireStore(state *runtimeState) (store.Store, error) {
	if state.store == nil {
		cfg, err := config.Load(config.Options{ConfigPath: state.configPath, Profile: state.profile})
		if err != nil {
			return nil, err
		}
		opened, err := store.OpenEncrypted(context.Background(), cfg.DatabasePath, cfg.DatabaseEncryptionKeyBytes)
		if err != nil {
			return nil, err
		}
		state.store = opened
	}
	return state.store, nil
}

func commandName(cmd *cobra.Command) string {
	if cmd == nil {
		return "unknown"
	}
	return strings.ReplaceAll(cmd.CommandPath(), "money ", ".")
}

var noColorForced = os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb"

func isTerminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}

var colorCapByWriter sync.Map

func supportsColor(w io.Writer) bool {
	if noColorForced {
		return false
	}
	if cached, ok := colorCapByWriter.Load(w); ok {
		if supported, isBool := cached.(bool); isBool {
			return supported
		}
	}
	supported := false
	if f, ok := w.(*os.File); ok {
		supported = term.IsTerminal(int(f.Fd()))
	}
	colorCapByWriter.Store(w, supported)
	return supported
}

func colorAmountIf(useColor bool, amount string) string {
	if !useColor {
		return amount
	}
	if amount == "" || amount == "-" || amount == "0" || amount == "0.00" || amount == "-0.00" {
		return amount
	}
	if strings.HasPrefix(amount, "-") {
		return "\033[31m" + amount + "\033[0m"
	}
	return "\033[32m" + amount + "\033[0m"
}

func colorAmount(w io.Writer, amount string) string {
	return colorAmountIf(supportsColor(w), amount)
}

func colorAmountFloatIf(useColor bool, amount float64) string {
	return colorAmountIf(useColor, fmt.Sprintf("%.2f", amount))
}
