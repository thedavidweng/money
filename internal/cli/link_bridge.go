package cli

import (
	"context"
	"io"

	"github.com/thedavidweng/money/internal/providers"
)

func runBridgeLinkFlow(ctx context.Context, state *runtimeState, provider providers.Provider, callbackURL string, noOpen bool, stdout io.Writer) error {
	return runBrowserPollLinkFlow(ctx, state, provider, browserPollLinkFlowOptions{
		RedirectURI: callbackURL,
		NoOpen:      noOpen,
		URLLabel:    "Bridge Connect URL",
		NoURLError:  "bridge connect session did not return a URL",
	}, stdout)
}
