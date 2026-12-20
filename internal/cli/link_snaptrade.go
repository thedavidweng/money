package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/thedavidweng/money/internal/linking"
	"github.com/thedavidweng/money/internal/providers"
	"github.com/thedavidweng/money/internal/store"
)

func runSnapTradeLinkFlow(ctx context.Context, state *runtimeState, provider providers.Provider, redirectURI string, noOpen, importExisting bool, stdout io.Writer) error {
	activeStore, err := requireStore(state)
	if err != nil {
		return err
	}
	if importExisting {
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
			if err := activeStore.StoreLinkedProviderItem(ctx, &store.LinkedProviderItem{
				Institution: store.LinkedInstitution{
					ID:                    linked.Institution.ID,
					Name:                  linked.Institution.Name,
					Provider:              linked.Institution.Provider,
					ProviderInstitutionID: linked.Institution.ProviderInstitutionID,
				},
				Item: store.LinkedItem{
					ID:                     linked.ProviderItem.ID,
					Provider:               linked.ProviderItem.Provider,
					InstitutionID:          linked.ProviderItem.InstitutionID,
					ProviderExternalItemID: linked.ProviderItem.ProviderExternalItemID,
					EncryptedAccessToken:   linked.ProviderItem.EncryptedAccessToken,
					Status:                 linked.ProviderItem.Status,
					TransactionCursor:      linked.ProviderItem.TransactionCursor,
					ExternalUserID:         linked.ProviderItem.ExternalUserID,
					Products:               linked.ProviderItem.Products,
				},
			}); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(stdout, "Linked %s Provider Item %s (%s).\n", linked.ProviderItem.Provider, linked.ProviderItem.ID, linked.Institution.Name)
		}
		_, _ = fmt.Fprintln(stdout, "No sync was run. Run `money sync` after linking.")
		return nil
	}

	linkState, err := linking.NewLinkState()
	if err != nil {
		return err
	}
	session, err := provider.CreateLinkSession(ctx, &providers.LinkRequest{
		RedirectURI: redirectURI,
		State:       linkState,
	})
	if err != nil {
		return err
	}
	if session.URL == "" {
		return fmt.Errorf("snaptrade connection portal did not return a URL")
	}
	_, _ = fmt.Fprintf(stdout, "SnapTrade Connection Portal URL: %s\n", session.URL)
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
