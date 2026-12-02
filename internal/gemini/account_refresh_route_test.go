package gemini

import (
	"context"
	"errors"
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
