package gemini

import (
	"context"
	"errors"
	"time"
)

// Refresh follows the official login and reads quota through agy.
func (m *Module) Refresh(ctx context.Context, target RefreshTarget) RefreshReport {
	return m.RefreshWithCredentialFallback(ctx, target, nil)
}

// RefreshWithCredentialFallback reads quota through agy when installed. If
// agy is absent, allowed must explicitly permit direct credential requests.
// Only scheduled direct requests honor rate-limit backoff. Per-account
// failures are in the outcomes.
func (m *Module) RefreshWithCredentialFallback(ctx context.Context, target RefreshTarget, allowed func() bool) RefreshReport {
	started := m.now()
	if err := m.acquire(ctx); err != nil {
		return RefreshReport{Target: target, StartedAt: started, FinishedAt: m.now()}
	}
	defer m.release()
	refresh := quotaRefresh{agyPath: m.AGYQuotaPath(), allowed: allowed, scheduled: target.Kind == RefreshScheduled}
	identify := m.identifyLocally
	if refresh.directAllowed() {
		identify = m.identify
	}
	state, err := m.reconcileOfficialIdentityWith(ctx, false, identify)
	refresh.state = state
	var outcomes []RefreshOutcome
	if err != nil {
		outcomes = []RefreshOutcome{{AccountID: refreshFailureAccountID(target), Err: err}}
	} else {
		ids := refreshAccountIDs(target, state)
		if len(ids) == 0 && (target.Kind == RefreshCurrent || target.Kind == RefreshScheduled) {
			if err := refresh.missingCurrentError(); err != nil {
				outcomes = append(outcomes, RefreshOutcome{AccountID: "current", Err: err})
			}
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				break
			}
			outcomes = append(outcomes, m.refreshAccount(ctx, id, refresh))
		}
	}
	return RefreshReport{Target: target, Outcomes: outcomes, StartedAt: started, FinishedAt: m.now()}
}

type quotaRefresh struct {
	agyPath   string
	allowed   func() bool
	scheduled bool
	state     AccountState
}

func (r quotaRefresh) directAllowed() bool {
	return r.agyPath == "" && r.allowed != nil && r.allowed()
}

func (r quotaRefresh) missingCurrentError() error {
	if r.agyPath == "" {
		if !r.directAllowed() {
			return ErrQuotaCredentialFallbackDisabled
		}
		return nil
	}
	switch r.state.Official.Kind {
	case OfficialMissing:
		return ErrOfficialCredentialMissing
	case OfficialMalformed:
		return ErrOfficialCredentialMalformed
	default:
		return ErrAGYIdentityUnverified
	}
}

// Sync follows the official login without reading any quota.
func (m *Module) Sync(ctx context.Context) error {
	if err := m.acquire(ctx); err != nil {
		return err
	}
	defer m.release()
	_, err := m.reconcileOfficialIdentity(ctx, false)
	return err
}

func refreshAccountIDs(target RefreshTarget, state AccountState) []string {
	switch target.Kind {
	case RefreshCurrent, RefreshScheduled:
		if state.CurrentAccountID != "" {
			return []string{state.CurrentAccountID}
		}
		return nil
	case RefreshAccount:
		return []string{target.ID}
	case RefreshAll:
		ids := make([]string, 0, len(state.Accounts))
		for _, account := range state.Accounts {
			ids = append(ids, account.ID)
		}
		return ids
	}
	return nil
}

func refreshFailureAccountID(target RefreshTarget) string {
	switch target.Kind {
	case RefreshCurrent, RefreshScheduled:
		return "current"
	case RefreshAccount:
		return target.ID
	}
	return "all"
}

func (m *Module) quota() QuotaFunc {
	if m.Quota != nil {
		return m.Quota
	}
	client := &QuotaClient{Now: m.Now}
	return client.Fetch
}

func (m *Module) refreshAccount(ctx context.Context, id string, refresh quotaRefresh) RefreshOutcome {
	account, err := m.requireAccount(id)
	if err != nil {
		return RefreshOutcome{AccountID: id, Err: err}
	}
	out := RefreshOutcome{AccountID: id, RetainedStaleSnapshot: len(account.CachedQuota) > 0}
	isCurrent := id == refresh.state.CurrentAccountID
	var snapshot QuotaSnapshot
	switch {
	case refresh.agyPath != "":
		if !isCurrent {
			out.Err = ErrQuotaInactiveAccount
			return out
		}
		if refresh.state.Official.Identity == nil {
			out.Err = ErrAGYIdentityUnverified
			return out
		}
		snapshot, err = m.readVerifiedAGYQuota(ctx, id, refresh.agyPath, refresh.scheduled)
	case !refresh.directAllowed():
		out.Err = ErrQuotaCredentialFallbackDisabled
		return out
	default:
		if refresh.scheduled {
			if wait := m.throttle.Wait(id, m.now()); wait > 0 {
				out.Err = &RateLimitedError{RetryAfter: wait, HasRetryAfter: true}
				return out
			}
		}
		snapshot, err = m.readCredentialQuota(ctx, id, refresh)
	}
	if err != nil {
		out.Err = err
		if errors.Is(err, ErrQuotaCredentialFallbackDisabled) || errors.Is(err, ErrAGYIdentityUnverified) {
			return out
		}
		return m.refreshFailure(ctx, out, refresh.agyPath == "")
	}
	out.Snapshot, out.Err = m.cacheQuota(id, snapshot)
	if out.Err == nil {
		out.RetainedStaleSnapshot = false
		if refresh.agyPath == "" {
			m.throttle.Succeeded(id)
		}
	}
	return out
}

func (m *Module) cacheQuota(id string, snapshot QuotaSnapshot) ([]byte, error) {
	raw, err := MarshalQuotaSnapshot(snapshot)
	if err != nil {
		return nil, err
	}
	account, err := m.requireAccount(id)
	if err != nil {
		return nil, err
	}
	if err := m.Store.UpdateMetadata(account.ApplyQuota(raw, takenAt(snapshot, m.now()))); err != nil {
		return nil, err
	}
	return raw, nil
}

// The CLI does not return an account identifier with its quota. Bind the
// result, plan included, to the official login checked before and after.
func (m *Module) readVerifiedAGYQuota(ctx context.Context, id, path string, scheduled bool) (QuotaSnapshot, error) {
	_, official, err := m.officialFor(ctx, id)
	if err != nil {
		return QuotaSnapshot{}, errors.Join(ErrAGYIdentityUnverified, err)
	}
	read := m.AGYQuota
	if read == nil {
		read = ReadAGYQuota
	}
	snapshot, err := read(ctx, path, m.now())
	if ctx.Err() != nil {
		return QuotaSnapshot{}, ctx.Err()
	}
	if err != nil {
		return QuotaSnapshot{}, err
	}
	if snapshot.Tier.Kind == "" || snapshot.Tier.Kind == TierUnknown {
		snapshot.Tier = m.agyTier(ctx, id, path, official.AuthMethod, scheduled)
		if ctx.Err() != nil {
			return QuotaSnapshot{}, ctx.Err()
		}
	}
	if _, _, verifyErr := m.officialFor(ctx, id); verifyErr != nil {
		return QuotaSnapshot{}, errors.Join(ErrAGYIdentityUnverified, verifyErr)
	}
	return snapshot, nil
}

// agyTier is the plan of an agy quota reading, which itself has none.
// Scheduled reads reuse a known cached plan; other reads ask the CLI's ACP
// server and keep the cached plan when it has no answer.
func (m *Module) agyTier(ctx context.Context, id, path, authMethod string, scheduled bool) Tier {
	cached := Tier{Kind: TierUnknown}
	if account, err := m.requireAccount(id); err == nil && len(account.CachedQuota) > 0 {
		if s, err := ParseQuotaSnapshot(account.CachedQuota); err == nil {
			cached = s.Tier
		}
	}
	if scheduled && cached.Kind != TierUnknown {
		return cached
	}
	method := agyACPMethod(m.Store.GeminiHome(), authMethod)
	if method == "" {
		return cached
	}
	read := m.AGYTier
	if read == nil {
		read = ReadAGYTier
	}
	tier, err := read(ctx, path, method)
	if err != nil || tier.Kind == "" || tier.Kind == TierUnknown {
		return cached
	}
	return tier
}

// readCredentialQuota reads with a fresh access token. A 401 forces one
// token refresh and retry while permission is still current.
func (m *Module) readCredentialQuota(ctx context.Context, id string, refresh quotaRefresh) (QuotaSnapshot, error) {
	fetch := func(force bool) (QuotaSnapshot, error) {
		if !refresh.directAllowed() {
			return QuotaSnapshot{}, ErrQuotaCredentialFallbackDisabled
		}
		cred, err := m.freshCredential(ctx, id, id == refresh.state.CurrentAccountID, force)
		if err != nil {
			return QuotaSnapshot{}, err
		}
		if !refresh.directAllowed() {
			return QuotaSnapshot{}, ErrQuotaCredentialFallbackDisabled
		}
		return m.quota()(ctx, cred.AccessToken)
	}
	snapshot, err := fetch(false)
	if !errors.Is(err, ErrUnauthorized) {
		return snapshot, err
	}
	snapshot, err = fetch(true)
	if errors.Is(err, ErrUnauthorized) {
		return QuotaSnapshot{}, errors.Join(ErrAuthenticationRequired, err)
	}
	return snapshot, err
}

// freshCredential returns the account's credential with a valid access
// token. The current account reads and refreshes the official login and
// mirrors it into the managed copy; any other account refreshes its managed
// copy only and never touches the official login.
func (m *Module) freshCredential(ctx context.Context, id string, isCurrent, force bool) (Credential, error) {
	var data []byte
	var cred Credential
	var err error
	if isCurrent {
		data, cred, err = m.officialFor(ctx, id)
	} else if data, err = m.Store.LoadCredentialData(id); err == nil {
		cred, err = ParseCredential(data)
	}
	if err != nil {
		return Credential{}, err
	}
	if !force && !cred.NeedsRefresh(m.now(), RefreshSkew) {
		return cred, nil
	}
	refreshed, err := m.OAuth.Refresh(ctx, cred, m.now())
	if err != nil {
		return Credential{}, err
	}
	out, err := refreshed.Marshal()
	if err != nil {
		return Credential{}, err
	}
	if err := m.Store.SaveCredentialData(id, out); err != nil {
		return Credential{}, err
	}
	if isCurrent {
		if err := m.syncOfficial(ctx, id, data, out); err != nil {
			return Credential{}, err
		}
	}
	return refreshed, nil
}

// refreshFailure persists the error code (and, for a validation request,
// the link in the cached snapshot) and builds the outcome.
func (m *Module) refreshFailure(ctx context.Context, outcome RefreshOutcome, direct bool) RefreshOutcome {
	var (
		limited    *RateLimitedError
		validation *ValidationRequiredError
		partial    *PartialWriteError
	)
	id, err := outcome.AccountID, outcome.Err
	if errors.As(err, &partial) || errors.Is(err, context.Canceled) && ctx.Err() != nil {
		return outcome
	}
	if direct && errors.As(err, &limited) {
		m.throttle.ObserveRateLimit(id, m.now(), limited)
	}
	result := outcome
	account, lookupErr := m.requireAccount(id)
	if lookupErr != nil {
		result.Err = errors.Join(err, lookupErr)
		return result
	}
	updated := account.ApplyError(ErrorCode(err), requiresReauth(err))
	if errors.As(err, &validation) {
		if raw, mErr := withValidation(account.CachedQuota, Validation{Reason: validation.Reason, URL: validation.URL}, m.now()); mErr == nil {
			updated.CachedQuota = raw
		} else {
			result.Err = errors.Join(err, mErr)
		}
	}
	if saveErr := m.Store.UpdateMetadata(updated); saveErr != nil {
		result.Err = errors.Join(result.Err, saveErr)
		return result
	}
	result.RetainedStaleSnapshot = len(updated.CachedQuota) > 0
	return result
}

func takenAt(s QuotaSnapshot, now time.Time) time.Time {
	if s.UpdatedAt.IsZero() {
		return now
	}
	return s.UpdatedAt
}
