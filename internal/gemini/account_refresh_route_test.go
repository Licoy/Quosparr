package gemini

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

const quotaTestAGYPath = "/test/agy"

func cacheRouteTestQuota(t *testing.T, e moduleEnv, account ManagedAccount) ManagedAccount {
	t.Helper()
	stamp := testNow.Add(-time.Hour)
	raw, err := MarshalQuotaSnapshot(QuotaSnapshot{Tier: Tier{Kind: TierPro}, UpdatedAt: stamp})
	if err != nil {
		t.Fatal(err)
	}
	cached := account.ApplyQuota(raw, stamp).ApplyError(ErrorCodeRateLimited, false)
	if err := e.store.UpdateMetadata(cached); err != nil {
		t.Fatal(err)
	}
	stored, err := e.module.requireAccount(account.ID)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

func assertRouteTestCache(t *testing.T, e moduleEnv, cached ManagedAccount) {
	t.Helper()
	actual, err := e.module.requireAccount(cached.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual.CachedQuota, cached.CachedQuota) ||
		!reflect.DeepEqual(actual.LastQuotaAt, cached.LastQuotaAt) ||
		actual.LastError != cached.LastError || actual.RequiresReauth != cached.RequiresReauth {
		t.Fatalf("quota metadata changed from %+v to %+v", cached, actual)
	}
}

func TestQuotaRoutingAGYReadsOnlyCurrentAccount(t *testing.T) {
	ctx := context.Background()
	e := newModuleEnv(t)
	current := e.login(t, "current", "current@example.com", "r-current")
	inactive := cacheRouteTestQuota(t, e, e.login(t, "inactive", "inactive@example.com", "r-inactive"))
	saves := e.keychain.saves
	runs := 0
	e.module.DiscoverAGY = func() string { return quotaTestAGYPath }
	e.module.AGYQuota = func(_ context.Context, path string, now time.Time) (QuotaSnapshot, error) {
		if path != quotaTestAGYPath || !now.Equal(testNow) {
			t.Fatalf("agy invoked with %s at %s", path, now)
		}
		runs++
		return QuotaSnapshot{Source: SourceAGY, UpdatedAt: now}, nil
	}
	e.module.throttle.ObserveRateLimit(current.ID, testNow, &RateLimitedError{})
	for _, target := range []RefreshTarget{
		{Kind: RefreshCurrent}, {Kind: RefreshScheduled}, {Kind: RefreshAccount, ID: current.ID}, {Kind: RefreshAll},
	} {
		report := e.module.RefreshWithCredentialFallback(ctx, target, func() bool {
			t.Fatal("the CLI route inspected the credential opt-in")
			return true
		})
		wantCount := 1
		if target.Kind == RefreshAll {
			wantCount = 2
		}
		if len(report.Outcomes) != wantCount || report.Outcomes[0].AccountID != current.ID || report.Outcomes[0].Err != nil {
			t.Fatalf("target %v: %+v", target, report.Outcomes)
		}
		if snapshot, err := ParseQuotaSnapshot(report.Outcomes[0].Snapshot); err != nil || snapshot.Source != SourceAGY {
			t.Fatalf("source snapshot: %v, %v", snapshot, err)
		}
		if wantCount == 2 {
			skipped := report.Outcomes[1]
			if skipped.AccountID != inactive.ID || !errors.Is(skipped.Err, ErrQuotaInactiveAccount) || !skipped.RetainedStaleSnapshot {
				t.Fatalf("inactive account outcome = %+v", skipped)
			}
		}
	}
	report := e.module.Refresh(ctx, RefreshTarget{Kind: RefreshAccount, ID: inactive.ID})
	if len(report.Outcomes) != 1 || !errors.Is(report.Outcomes[0].Err, ErrQuotaInactiveAccount) || !report.Outcomes[0].RetainedStaleSnapshot {
		t.Fatalf("inactive refresh = %+v", report.Outcomes)
	}
	assertRouteTestCache(t, e, inactive)
	if runs != 4 || e.oauth.refreshCalls != 0 || len(e.quota.tokens) != 0 || e.keychain.saves != saves {
		t.Fatalf("CLI runs %d, OAuth refreshes %d, direct quota reads %d, official writes %d", runs, e.oauth.refreshCalls, len(e.quota.tokens), e.keychain.saves-saves)
	}
	if wait := e.module.throttle.Wait(current.ID, testNow); wait != RateLimitBackoffStart {
		t.Fatalf("CLI success cleared direct rate-limit backoff: %s", wait)
	}
}

func TestQuotaRoutingAGYVerifiesOfficialEmail(t *testing.T) {
	e := newModuleEnv(t)
	marker := filepath.Join(e.home, ".gemini", "antigravity-unified-session")
	writeFile(t, marker, nil)
	e.unified.data, e.unified.has = []byte(`{"token":{"access_token":"a"},"id_token_email":" User@example.com "}`), true
	e.setOfficial([]byte(`{"token":{"access_token":"c"},"id_token_email":"other@example.com"}`))
	e.module.DiscoverAGY = func() string { return quotaTestAGYPath }
	runs := 0
	e.module.AGYQuota = func(context.Context, string, time.Time) (QuotaSnapshot, error) {
		runs++
		if runs == 1 {
			e.unified.data = []byte(`{"token":{"access_token":"b"},"id_token_email":"user@EXAMPLE.COM"}`)
		} else if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
		return QuotaSnapshot{Source: SourceAGY, UpdatedAt: testNow}, nil
	}
	ctx := context.Background()
	target := RefreshTarget{Kind: RefreshCurrent}
	report := e.module.Refresh(ctx, target)
	id := (Identity{Email: "user@example.com"}).StableID()
	if len(report.Outcomes) != 1 || report.Outcomes[0].AccountID != id || report.Outcomes[0].Err != nil || len(report.Outcomes[0].Snapshot) == 0 {
		t.Fatalf("CLI refresh with official email = %+v", report.Outcomes)
	}
	current, err := e.module.requireAccount(id)
	if err != nil {
		t.Fatal(err)
	}
	cached := cacheRouteTestQuota(t, e, current)
	report = e.module.Refresh(ctx, target)
	if runs != 2 || len(report.Outcomes) != 1 || !errors.Is(report.Outcomes[0].Err, ErrAGYIdentityUnverified) {
		t.Fatalf("account changed during CLI refresh = %+v", report.Outcomes)
	}
	assertRouteTestCache(t, e, cached)
	if e.oauth.refreshCalls != 0 || len(e.quota.tokens) != 0 {
		t.Fatal("the CLI refresh used direct credentials")
	}
}

func TestQuotaRoutingAGYAddsPlanFromACP(t *testing.T) {
	ctx := context.Background()
	e := newModuleEnv(t)
	e.store.geminiHome = filepath.Join(e.home, officialDirName)
	current := e.login(t, "current", "current@example.com", "r-current")
	e.module.DiscoverAGY = func() string { return quotaTestAGYPath }
	e.module.AGYQuota = func(_ context.Context, _ string, now time.Time) (QuotaSnapshot, error) {
		return QuotaSnapshot{Tier: Tier{Kind: TierUnknown}, Source: SourceAGY, UpdatedAt: now}, nil
	}
	calls := 0
	reply := func() (Tier, error) { return Tier{Kind: TierUltra, ID: "g1-ultra-tier", Name: "Google AI Ultra"}, nil }
	e.module.AGYTier = func(_ context.Context, path, method string) (Tier, error) {
		if path != quotaTestAGYPath || method != acpMethodPersonal {
			t.Fatalf("ACP plan read with %s, %s", path, method)
		}
		calls++
		return reply()
	}
	refresh := func(kind RefreshTargetKind) RefreshOutcome {
		t.Helper()
		report := e.module.Refresh(ctx, RefreshTarget{Kind: kind})
		if len(report.Outcomes) != 1 {
			t.Fatalf("outcomes = %+v", report.Outcomes)
		}
		return report.Outcomes[0]
	}
	tierOf := func(out RefreshOutcome) TierKind {
		t.Helper()
		snapshot, err := ParseQuotaSnapshot(out.Snapshot)
		if out.Err != nil || err != nil {
			t.Fatalf("outcome = %+v, %v", out, err)
		}
		return snapshot.Tier.Kind
	}

	// Without a known plan even a scheduled read asks.
	if kind := tierOf(refresh(RefreshScheduled)); kind != TierUltra || calls != 1 {
		t.Fatalf("first scheduled read: tier %s, ACP reads %d", kind, calls)
	}
	// A known plan is reused by scheduled reads only.
	if kind := tierOf(refresh(RefreshScheduled)); kind != TierUltra || calls != 1 {
		t.Fatalf("second scheduled read: tier %s, ACP reads %d", kind, calls)
	}
	reply = func() (Tier, error) { return Tier{Kind: TierPro, ID: "g1-pro-tier"}, nil }
	if kind := tierOf(refresh(RefreshCurrent)); kind != TierPro || calls != 2 {
		t.Fatalf("manual read: tier %s, ACP reads %d", kind, calls)
	}
	// A failed or empty answer keeps the cached plan.
	for _, failure := range []func() (Tier, error){
		func() (Tier, error) { return Tier{}, ErrAGYTierUnsupported },
		func() (Tier, error) { return Tier{Kind: TierUnknown}, nil },
	} {
		reply = failure
		if kind := tierOf(refresh(RefreshCurrent)); kind != TierPro {
			t.Fatalf("failed ACP read replaced the cached plan with %s", kind)
		}
	}
	if calls != 4 {
		t.Fatalf("ACP reads = %d", calls)
	}
	// A saved non-Google ACP method is left alone and the plan is not asked.
	writeFile(t, filepath.Join(e.store.geminiHome, "antigravity-cli", "cache", "acp-auth-state.json"), []byte(`{"methodId":"gemini-api-key"}`))
	if kind := tierOf(refresh(RefreshCurrent)); kind != TierPro || calls != 4 {
		t.Fatalf("saved API key method: tier %s, ACP reads %d", kind, calls)
	}
	if err := os.Remove(filepath.Join(e.store.geminiHome, "antigravity-cli", "cache", "acp-auth-state.json")); err != nil {
		t.Fatal(err)
	}

	// The plan is bound to the same login check as the quota.
	cached, err := e.module.requireAccount(current.ID)
	if err != nil {
		t.Fatal(err)
	}
	reply = func() (Tier, error) {
		e.setOfficial(credJSON(t, "another", "r-another", "", testNow.Add(-time.Hour)))
		return Tier{Kind: TierFree, ID: "free-tier"}, nil
	}
	if out := refresh(RefreshCurrent); !errors.Is(out.Err, ErrAGYIdentityUnverified) {
		t.Fatalf("login change during the ACP read: %+v", out)
	}
	assertRouteTestCache(t, e, cached)
}

func TestQuotaRoutingAGYErrorKeepsCacheWithoutDirectRequests(t *testing.T) {
	ctx := context.Background()
	e := newModuleEnv(t)
	current := cacheRouteTestQuota(t, e, e.login(t, "current", "current@example.com", "r-current"))
	e.module.DiscoverAGY = func() string { return quotaTestAGYPath }
	for _, tc := range []struct {
		err  error
		code string
	}{
		{ErrAGYUnavailable, ErrorCodeAGYUnavailable},
		{ErrAGYQuota, ErrorCodeAGYQuotaFailed},
		{&RateLimitedError{}, ErrorCodeRateLimited},
	} {
		e.module.AGYQuota = func(context.Context, string, time.Time) (QuotaSnapshot, error) {
			return QuotaSnapshot{}, tc.err
		}
		report := e.refreshDirect(ctx, RefreshTarget{Kind: RefreshCurrent})
		if len(report.Outcomes) != 1 || !errors.Is(report.Outcomes[0].Err, tc.err) || !report.Outcomes[0].RetainedStaleSnapshot {
			t.Fatalf("CLI failure %v: %+v", tc.err, report.Outcomes)
		}
		assertRouteTestCache(t, e, current.ApplyError(tc.code, false))
	}
	if len(e.quota.tokens) != 0 || e.oauth.refreshCalls != 0 || e.module.throttle.Wait(current.ID, testNow) != 0 {
		t.Fatal("CLI failure used credentials or triggered direct request backoff")
	}
}

func TestQuotaRoutingRequiresOptInWithoutAGY(t *testing.T) {
	ctx := context.Background()
	e := newModuleEnv(t)
	current := cacheRouteTestQuota(t, e, e.login(t, "current", "current@example.com", "r-current"))
	e.setOfficial(credJSON(t, "another", "r-another", "", testNow.Add(-time.Hour)))
	for _, kind := range []RefreshTargetKind{RefreshCurrent, RefreshScheduled, RefreshAccount, RefreshAll} {
		report := e.module.Refresh(ctx, RefreshTarget{Kind: kind, ID: current.ID})
		if len(report.Outcomes) != 1 || !errors.Is(report.Outcomes[0].Err, ErrQuotaCredentialFallbackDisabled) || !report.Outcomes[0].RetainedStaleSnapshot {
			t.Fatalf("target %v: %+v", kind, report.Outcomes)
		}
	}
	assertRouteTestCache(t, e, current)
	if len(e.quota.tokens) != 0 || e.oauth.refreshCalls != 0 {
		t.Fatal("direct quota or OAuth was called while opted out")
	}
	if err := e.module.Sync(ctx); err != nil || e.oauth.refreshCalls != 1 || len(e.quota.tokens) != 0 {
		t.Fatalf("sync failed to resolve official identity independently of quota: %v", err)
	}
}

func TestQuotaRoutingRejectsUnverifiedOrChangedOfficialLogin(t *testing.T) {
	for _, tc := range []struct {
		name             string
		changesDuringCLI bool
	}{{"unverified login", false}, {"changed during CLI", true}} {
		t.Run(tc.name, func(t *testing.T) {
			e := newModuleEnv(t)
			current := cacheRouteTestQuota(t, e, e.login(t, "current", "current@example.com", "r-current"))
			unknown := credJSON(t, "another", "r-another", "", testNow.Add(-time.Hour))
			e.module.DiscoverAGY = func() string { return quotaTestAGYPath }
			runs := 0
			e.module.AGYQuota = func(context.Context, string, time.Time) (QuotaSnapshot, error) {
				runs++
				e.setOfficial(unknown)
				return QuotaSnapshot{Source: SourceAGY, UpdatedAt: testNow}, nil
			}
			wantRuns := 1
			if !tc.changesDuringCLI {
				e.setOfficial(unknown)
				wantRuns = 0
			}
			report := e.refreshDirect(context.Background(), RefreshTarget{Kind: RefreshCurrent})
			if len(report.Outcomes) != 1 || !errors.Is(report.Outcomes[0].Err, ErrAGYIdentityUnverified) ||
				!errors.Is(report.Outcomes[0].Err, ErrIdentityUnknown) || !report.Outcomes[0].RetainedStaleSnapshot {
				t.Fatalf("unverified account outcome = %+v", report.Outcomes)
			}
			assertRouteTestCache(t, e, current)
			if runs != wantRuns || len(e.quota.tokens) != 0 || e.oauth.refreshCalls != 0 {
				t.Fatalf("CLI runs %d, direct quota reads %d, OAuth refreshes %d", runs, len(e.quota.tokens), e.oauth.refreshCalls)
			}
		})
	}
}

func TestQuotaRoutingRechecksOptInBeforeRetryAndNextAccount(t *testing.T) {
	e := newModuleEnv(t)
	current := cacheRouteTestQuota(t, e, e.login(t, "current", "current@example.com", "r-current"))
	inactive := cacheRouteTestQuota(t, e, e.login(t, "inactive", "inactive@example.com", "r-inactive"))
	allowed := true
	directReads := 0
	e.module.Quota = func(context.Context, string) (QuotaSnapshot, error) {
		directReads++
		allowed = false
		return QuotaSnapshot{}, ErrUnauthorized
	}
	report := e.module.RefreshWithCredentialFallback(context.Background(), RefreshTarget{Kind: RefreshAll}, func() bool { return allowed })
	if len(report.Outcomes) != 2 || directReads != 1 || e.oauth.refreshCalls != 0 {
		t.Fatalf("outcomes %v, direct reads %d, OAuth refreshes %d", report.Outcomes, directReads, e.oauth.refreshCalls)
	}
	for _, out := range report.Outcomes {
		if !errors.Is(out.Err, ErrQuotaCredentialFallbackDisabled) || !out.RetainedStaleSnapshot {
			t.Fatalf("refresh after disabling credential use: %+v", out)
		}
	}
	assertRouteTestCache(t, e, current)
	assertRouteTestCache(t, e, inactive)
}
