package providers

import "testing"

func TestPlaidLinkRequestsFullHistoryWhenInitializingTransactions(t *testing.T) {
	for _, tc := range []struct {
		name     string
		products []string
		required []string
		optional []string
		consent  []string
		wantDays int32
	}{
		{name: "required", products: []string{"transactions"}, wantDays: 730},
		{name: "required if supported", products: []string{"auth"}, required: []string{"transactions"}, wantDays: 730},
		{name: "optional", products: []string{"auth"}, optional: []string{"transactions"}, wantDays: 730},
		{name: "investments only", products: []string{"investments"}},
		{name: "consent only", products: []string{"auth"}, consent: []string{"transactions"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, err := BuildPlaidLinkTokenCreateRequest(&PlaidLinkTokenRequestConfig{
				ClientName:                  "money",
				Language:                    "en",
				ClientUserID:                "test-user",
				CountryCodes:                []string{"US"},
				Products:                    tc.products,
				RequiredIfSupportedProducts: tc.required,
				OptionalProducts:            tc.optional,
				AdditionalConsentedProducts: tc.consent,
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantDays == 0 {
				if request.HasTransactions() {
					t.Fatal("request configures Transactions without initializing the product")
				}
				return
			}
			if got := request.Transactions.GetDaysRequested(); got != tc.wantDays {
				t.Fatalf("requested %d days of transaction history, want %d", got, tc.wantDays)
			}
		})
	}
}
