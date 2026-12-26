package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/thedavidweng/money/internal/providers"
)

func runSnapTradeLinkFlow(ctx context.Context, state *runtimeState, provider providers.Provider, redirectURI string, noOpen, importExisting bool, stdout io.Writer) error {
	if importExisting {
		activeStore, err := requireStore(state)
		if err != nil {
			return err
		}
		lister, ok := provider.(providers.ExistingItemLister)
		if !ok {
			return fmt.Errorf("snaptrade provider does not support importing existing connections")
		}
		items, err := lister.ListExistingItems(ctx)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			_, _ = fmt.Fprintln(stdout, "No active SnapTrade brokerage authorizations found.")
			return nil
		}
		for i := range items {
			linked := &items[i]
			if err := activeStore.StoreLinkedProviderItem(ctx, linkedProviderItemForStore(linked)); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(stdout, "Linked %s Provider Item %s (%s).\n", linked.ProviderItem.Provider, linked.ProviderItem.ID, linked.Institution.Name)
		}
		_, _ = fmt.Fprintln(stdout, "No sync was run. Run `money sync` after linking.")
		return nil
	}

	return runBrowserPollLinkFlow(ctx, state, provider, browserPollLinkFlowOptions{
		RedirectURI: redirectURI,
		NoOpen:      noOpen,
		URLLabel:    "SnapTrade Connection Portal URL",
		NoURLError:  "snaptrade connection portal did not return a URL",
	}, stdout)
}
