package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/thedavidweng/money/internal/linking"
	"github.com/thedavidweng/money/internal/providers"
)

func runBridgeLinkFlow(ctx context.Context, state *runtimeState, provider providers.Provider, callbackURL string, noOpen bool, stdout io.Writer) error {
	activeStore, err := requireStore(state)
	if err != nil {
		return err
	}
	linkState, err := linking.NewLinkState()
	if err != nil {
		return err
	}
	session, err := provider.CreateLinkSession(ctx, &providers.LinkRequest{
		RedirectURI: callbackURL,
		State:       linkState,
	})
	if err != nil {
		return err
	}
	if session.URL == "" {
		return fmt.Errorf("bridge connect session did not return a URL")
	}
	_, _ = fmt.Fprintf(stdout, "Bridge Connect URL: %s\n", session.URL)
	if !noOpen {
		if state.stdin == nil {
			return fmt.Errorf("stdin is required before opening a browser")
		}
		_, _ = fmt.Fprintln(stdout, "Press Enter to open the browser.")
		if _, err := bufio.NewReader(state.stdin).ReadString('\n'); err != nil {
			return err
		}
		if err := openBrowser(session.URL); err != nil {
			return err
		}
	}
	pollCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	result, err := linking.CompleteProviderLink(pollCtx, activeStore, provider, &session, &providers.LinkCallback{State: session.State})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "Linked %s Provider Item %s.\n", result.Provider, result.ProviderItemID)
	_, _ = fmt.Fprintln(stdout, "No sync was run. Run `money sync` after linking.")
	return nil
}
