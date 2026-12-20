package cli

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/thedavidweng/money/internal/config"
	"github.com/thedavidweng/money/internal/contracts"
	"github.com/thedavidweng/money/internal/linking"
	"github.com/thedavidweng/money/internal/providers"
)

func newProviderLinkCommand(ctx context.Context, state *runtimeState, providerName string, stdout io.Writer) *cobra.Command {
	providerCmd := &cobra.Command{Use: providerName}
	var noOpen, importExisting bool
	var additionalConsentedProducts, requiredIfSupportedProducts, optionalProducts string
	linkCmd := &cobra.Command{
		Use:   "link",
		Short: "Link a " + providerName + " Provider Item",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(config.Options{ConfigPath: state.configPath, Profile: state.profile})
			if err != nil {
				return err
			}
			registry := providers.NewRegistry(&cfg)
			provider, ok := registry.Get(providerName)
			if !ok {
				return fmt.Errorf("%s provider is not registered", providerName)
			}
			diagnostics := provider.ValidateConfig(ctx)
			if len(diagnostics) > 0 {
				msg := diagnostics[0].Message
				if spec, ok := config.ProviderSpecByName(providerName); ok && spec.HelpURL != "" {
					msg += " Get credentials: " + spec.HelpURL
				}
				return &cliError{
					command:   "providers." + providerName + ".link",
					code:      diagnostics[0].Code,
					message:   msg,
					category:  contracts.CategoryAuth,
					retryable: false,
					exitCode:  3,
				}
			}
			if state.json {
				return &cliError{
					command:   "providers." + providerName + ".link",
					code:      "INTERACTIVE_LINK_REQUIRES_HUMAN_MODE",
					message:   providerName + " Link requires a local browser callback; omit --json for the live link flow.",
					category:  contracts.CategoryValidation,
					retryable: false,
					exitCode:  7,
				}
			}
			switch providerName {
			case "plaid":
				return runPlaidLinkFlow(ctx, state, provider, &plaidLinkFlowOptions{
					CommandName:                 "providers.plaid.link",
					RedirectURI:                 cfg.Providers["plaid"].Fields["redirect_uri"],
					NoOpen:                      noOpen,
					AdditionalConsentedProducts: additionalConsentedProducts,
					RequiredIfSupportedProducts: requiredIfSupportedProducts,
					OptionalProducts:            optionalProducts,
				}, stdout)
			case "bridge":
				return runBridgeLinkFlow(ctx, state, provider, cfg.Providers["bridge"].Fields["callback_url"], noOpen, stdout)
			case "snaptrade":
				return runSnapTradeLinkFlow(ctx, state, provider, cfg.Providers["snaptrade"].Fields["redirect_uri"], noOpen, importExisting, stdout)
			default:
				return &cliError{
					command:   "providers." + providerName + ".link",
					code:      "FEATURE_NOT_IMPLEMENTED",
					message:   providerName + " Link flow is not implemented yet.",
					category:  contracts.CategoryAPI,
					retryable: false,
					exitCode:  6,
				}
			}
		},
	}
	linkCmd.Flags().BoolVar(&noOpen, "no-open", false, "print the Link URL without opening a browser")
	if providerName == "plaid" {
		linkCmd.Flags().StringVar(&additionalConsentedProducts, "additional-consented-products", "", "comma-separated Plaid products to collect consent for without initializing")
		linkCmd.Flags().StringVar(&requiredIfSupportedProducts, "required-if-supported-products", "", "comma-separated Plaid products required when the institution supports them")
		linkCmd.Flags().StringVar(&optionalProducts, "optional-products", "", "comma-separated optional Plaid products")
	}
	if providerName == "snaptrade" {
		linkCmd.Flags().BoolVar(&importExisting, "import", false, "import already-connected SnapTrade brokerage authorizations without opening the Connection Portal")
	}
	providerCmd.AddCommand(linkCmd)
	return providerCmd
}

type linkSessionServer interface {
	LinkURL() string
	Wait(ctx context.Context) (providers.LinkCallback, error)
	Shutdown(ctx context.Context) error
}

type localLinkSessionServer struct {
	helper *linking.PlaidLinkHelper
	server *linking.LocalPlaidLinkServer
}

func (s localLinkSessionServer) LinkURL() string {
	return s.server.URL
}

func (s localLinkSessionServer) Wait(ctx context.Context) (providers.LinkCallback, error) {
	return s.helper.Wait(ctx)
}

func (s localLinkSessionServer) Shutdown(ctx context.Context) error {
	return s.server.Shutdown(ctx)
}

var startPlaidLinkSessionServer = func(linkToken, state string, timeout time.Duration) (linkSessionServer, error) {
	helper := linking.NewPlaidLinkHelper(linking.PlaidLinkHelperConfig{
		LinkToken: linkToken,
		State:     state,
		Timeout:   timeout,
	})
	server, err := helper.StartLocalServer()
	if err != nil {
		return nil, err
	}
	return localLinkSessionServer{helper: helper, server: server}, nil
}

var openBrowser = func(url string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", url).Run()
	case "linux":
		return exec.Command("xdg-open", url).Run()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Run()
	default:
		return fmt.Errorf("browser opening is not implemented on %s", runtime.GOOS)
	}
}

type plaidLinkFlowOptions struct {
	CommandName                 string
	Institution                 providers.Institution
	RedirectURI                 string
	NoOpen                      bool
	AdditionalConsentedProducts string
	RequiredIfSupportedProducts string
	OptionalProducts            string
}

func commaList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			values = append(values, trimmed)
		}
	}
	return values
}
