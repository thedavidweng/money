package cli

import "github.com/thedavidweng/money/internal/contracts"

func requireWriteConfirmation(state *runtimeState, dryRun, confirm bool, command, noun string) error {
	if state.json && !dryRun && !confirm {
		return &cliError{
			command:   command,
			code:      "CONFIRMATION_REQUIRED",
			message:   "JSON " + noun + " writes require --dry-run or --confirm",
			category:  contracts.CategoryValidation,
			retryable: false,
			exitCode:  7,
		}
	}
	return nil
}
