package codexapi

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// errNoSubscriptionEntry means the response does not cover the selected
// workspace.
var errNoSubscriptionEntry = errors.New("no subscription entry for the account")

// FetchSubscriptionExpiry reads when the entitlement of the selected workspace
// ends. A zero time without an error means the account has no end date. The
// endpoint is undocumented: callers must not let a failure (a 401 included)
// affect a quota refresh or the login state.
func (c QuotaClient) FetchSubscriptionExpiry(ctx context.Context, auth Auth) (time.Time, error) {
	accountID := auth.OAuthAccountID()
	if accountID == "" {
		return time.Time{}, errNoSubscriptionEntry
	}
	data, err := c.get(ctx, c.baseURL()+"/accounts/check/v4-2023-04-27", auth, workspaceTimeout)
	if err != nil {
		return time.Time{}, err
	}
	return DecodeSubscriptionExpiry(data, accountID)
}

// DecodeSubscriptionExpiry reads entitlement.expires_at of exactly accountID.
// renews_at, the start of the next billing period, is not the end of the
// entitlement and is ignored.
func DecodeSubscriptionExpiry(data []byte, accountID string) (time.Time, error) {
	var resp struct {
		Accounts map[string]struct {
			Account struct {
				AccountID string `json:"account_id"`
			} `json:"account"`
			Entitlement *struct {
				ExpiresAt any `json:"expires_at"`
			} `json:"entitlement"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return time.Time{}, decodeErrorf("accounts check: %v", err)
	}
	entry, ok := resp.Accounts[accountID]
	if !ok || entry.Entitlement == nil || entry.Account.AccountID != "" && entry.Account.AccountID != accountID {
		return time.Time{}, errNoSubscriptionEntry
	}
	if entry.Entitlement.ExpiresAt == nil {
		return time.Time{}, nil
	}
	expiry := parseClaimDate(entry.Entitlement.ExpiresAt)
	if expiry.IsZero() {
		return time.Time{}, decodeErrorf("accounts check: invalid expires_at")
	}
	return expiry, nil
}
