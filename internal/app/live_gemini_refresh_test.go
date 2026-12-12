package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/licoy/quosparr/internal/codex"
	"github.com/licoy/quosparr/internal/export"
	"github.com/licoy/quosparr/internal/gemini"
	"github.com/licoy/quosparr/internal/l10n"
	"github.com/licoy/quosparr/internal/runway"
	"github.com/licoy/quosparr/internal/store"
	"github.com/licoy/quosparr/internal/usage"
)

type geminiFixtureKeychain struct {
	data []byte
}

func (k *geminiFixtureKeychain) Load(context.Context) ([]byte, error) {
	if k.data == nil {
		return nil, gemini.ErrOfficialCredentialMissing
	}
	return bytes.Clone(k.data), nil
}

func (k *geminiFixtureKeychain) Save(_ context.Context, data []byte) error {
	k.data = bytes.Clone(data)
	return nil
}

func (k *geminiFixtureKeychain) Remove(context.Context) error {
	k.data = nil
	return nil
}

func newGeminiQuotaRuntime(t *testing.T, p store.Preferences, configure func(*runway.Options)) *liveApp {
	t.Helper()
	mod := geminiTestModule(t)
	keychain := &geminiFixtureKeychain{}
	mod.Store.Official.Keychain = func(string) gemini.Keychain { return keychain }
	mod.OAuth.HTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected OAuth request")
		return nil, errors.New("unexpected OAuth request")
	})}
	mod.RunningProcessIDs = func(context.Context) ([]int, error) {
		t.Error("quota path inspected running processes")
		return nil, nil
	}
	mod.Quota = func(context.Context, string) (gemini.QuotaSnapshot, error) {
		t.Error("unexpected quota read")
		return gemini.QuotaSnapshot{}, errors.New("unexpected quota read")
	}
	b := newGeminiBridge(mod, filepath.Dir(mod.Store.Root()), p, nil)
	o := runway.Options{Preferences: p, Gemini: b, TickInterval: time.Hour,
		Sources: runway.Sources{LoadValidAuth: func(context.Context, bool, *codex.Auth) (codex.Auth, error) {
			return codex.Auth{}, &runway.AuthLoadError{Kind: runway.AuthFileInvalid}
		}},
	}
	if configure != nil {
		configure(&o)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	mod.Now = o.Now
	rt := &liveApp{svc: runway.New(o), geminiB: b, geminiMod: mod, grok: newGrokBridge(nil, p, nil), reset: newResetBridge(nil, p, nil)}
	t.Cleanup(func() {
		rt.closePreferences()
		rt.svc.Close()
	})
	return rt
}

func registerGeminiFixture(t *testing.T, mod *gemini.Module, name string, current bool) string {
	t.Helper()
	data, err := gemini.NewCredential(name, name+"-refresh", "", mod.Now().Add(time.Hour)).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	account, err := mod.Store.Upsert(data, gemini.Identity{Subject: name, Email: name + "@example.test"}, gemini.UpsertOptions{Now: mod.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if current {
		if err := mod.Store.Official.Install(context.Background(), data); err != nil {
			t.Fatal(err)
		}
	}
	return account.ID
}

func geminiRuntimeIdle(t *testing.T, rt *liveApp) {
	t.Helper()
	rt.preferenceWork.idle.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rt.svc.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestGeminiQuotaRuntimeUsesPreferredSourceAndKeepsCache(t *testing.T) {
	p := quietLivePreferences()
	p.Language = store.LanguageEnglish
	p.SelectedProvider, p.GeminiQuotaEnabled = store.ProviderGemini, false
	rt := newGeminiQuotaRuntime(t, p, nil)
	current := registerGeminiFixture(t, rt.geminiMod, "current", true)
	inactive := registerGeminiFixture(t, rt.geminiMod, "other", false)
	l := l10n.New("en")
	const cli = "/test/bin/agy"
	var installed atomic.Bool
	rt.geminiMod.DiscoverAGY = func() string {
		if installed.Load() {
			return cli
		}
		return ""
	}
	quota := gemini.QuotaSnapshot{
		UpdatedAt: time.Now(),
		Buckets: []gemini.QuotaBucket{{ID: "g5", Family: gemini.FamilyGemini,
			Window: gemini.WindowFiveHour, RemainingFraction: 0.5}},
	}
	var directReads, cliReads atomic.Int32
	var cliUnsupported atomic.Bool
	rt.geminiMod.Quota = func(context.Context, string) (gemini.QuotaSnapshot, error) {
		directReads.Add(1)
		return quota, nil
	}
	rt.geminiMod.AGYQuota = func(_ context.Context, path string, _ time.Time) (gemini.QuotaSnapshot, error) {
		if path != cli {
			t.Errorf("CLI path = %q, want %q", path, cli)
		}
		cliReads.Add(1)
		if cliUnsupported.Load() {
			return gemini.QuotaSnapshot{}, gemini.ErrAGYUnavailable
		}
		return quota, nil
	}
	rt.svc.Start(context.Background())
	rt.panelActions(nil).RefreshSection(runway.SectionQuota)
	geminiRuntimeIdle(t, rt)
	blocked := l.Text(l10n.KeyGeminiQuotaCredentialFallbackDisabled)
	if st := rt.svc.Snapshot().Gemini; st.Availability != runway.GeminiQuotaUnavailable || st.LastError != blocked {
		t.Fatalf("unavailable state = %v, %q", st.Availability, st.LastError)
	}
	all := gemini.RefreshTarget{Kind: gemini.RefreshAll}
	if msg := rt.geminiRefresh(l, all); !strings.Contains(msg, blocked) || directReads.Load() != 0 || cliReads.Load() != 0 {
		t.Fatalf("unauthorized refresh = %q, reads %d/%d", msg, directReads.Load(), cliReads.Load())
	}
	p.GeminiQuotaCredentialFallback = true
	rt.applyPreferences(p)
	if msg := rt.geminiRefresh(l, all); msg != "" || directReads.Load() != 2 {
		t.Fatalf("authorized refresh = %q, direct reads %d", msg, directReads.Load())
	}
	installed.Store(true)
	onlyCurrent := l.Text(l10n.KeyGeminiQuotaInactiveAccount)
	if msg := rt.geminiRefresh(l, all); !strings.Contains(msg, onlyCurrent) || cliReads.Load() != 1 || directReads.Load() != 2 {
		t.Fatalf("CLI refresh = %q, reads %d/%d", msg, directReads.Load(), cliReads.Load())
	}
	st := rt.svc.Snapshot().Gemini
	if q := st.AccountQuotas[inactive]; len(q.Meters) != 1 || q.Notice != onlyCurrent || st.Accounts.ActiveID != current {
		t.Fatalf("inactive account quota = %+v, active = %q", q, st.Accounts.ActiveID)
	}
	cliUnsupported.Store(true)
	rt.panelActions(nil).RefreshSection(runway.SectionQuota)
	geminiRuntimeIdle(t, rt)
	st = rt.svc.Snapshot().Gemini
	if st.LastError != l.Text(l10n.KeyGeminiQuotaAGYUnsupported) || len(st.Meters) != 1 || cliReads.Load() != 2 || directReads.Load() != 2 {
		t.Fatalf("CLI failure hid cache or triggered direct reads: error %q, reads %d/%d", st.LastError, directReads.Load(), cliReads.Load())
	}
	installed.Store(false)
	p.GeminiQuotaCredentialFallback = false
	rt.applyPreferences(p)
	st = rt.svc.Snapshot().Gemini
	if st.LastError != blocked || len(st.Meters) != 1 || !st.UpdatedAt.Equal(quota.UpdatedAt) || st.Widget.Availability != export.Available {
		t.Fatalf("disabled authorization lost cache: state %v, reading %v, meters %d", st.Availability, st.UpdatedAt, len(st.Meters))
	}
}

func TestGeminiAGYUnverifiedLoginShowsQuotaError(t *testing.T) {
	p := quietLivePreferences()
	p.Language = store.LanguageEnglish
	rt := newGeminiQuotaRuntime(t, p, nil)
	data, err := gemini.NewCredential("unrecognized", "fixture", "", time.Now().Add(time.Hour)).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.geminiMod.Store.Official.Install(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	rt.geminiMod.DiscoverAGY = func() string { return "/test/bin/agy" }
	rt.geminiMod.AGYQuota = func(context.Context, string, time.Time) (gemini.QuotaSnapshot, error) {
		t.Error("agy ran without a verified account")
		return gemini.QuotaSnapshot{}, gemini.ErrAGYQuota
	}
	want := l10n.New("en").Text(l10n.KeyGeminiQuotaAGYIdentityUnverified)
	if err := rt.geminiB.Refresh(context.Background(), runway.GeminiManual); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
	st := rt.geminiB.State(time.Now())
	if st.Availability != runway.GeminiFailed || st.LastError != want {
		t.Fatalf("state = %v, error %q", st.Availability, st.LastError)
	}
}

func TestGeminiAutomaticOffSyncFollowsOfficialLoginWithoutQuota(t *testing.T) {
	p := quietLivePreferences()
	p.GeminiQuotaCredentialFallback = true
	p.SelectedProvider, p.GeminiQuotaEnabled = store.ProviderGemini, false
	rt := newGeminiQuotaRuntime(t, p, nil)
	known := registerGeminiFixture(t, rt.geminiMod, "known", true)
	rt.svc.Start(context.Background())
	geminiRuntimeIdle(t, rt)
	if id := rt.svc.Snapshot().Gemini.Accounts.ActiveID; id != known {
		t.Fatal("account sync did not recognize the known local login")
	}
	var identityReads atomic.Int32
	rt.geminiMod.OAuth.UserInfoURL = "https://oauth.example.test/userinfo"
	rt.geminiMod.OAuth.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.String() != rt.geminiMod.OAuth.UserInfoURL {
			t.Errorf("unexpected identity request: %s %s", req.Method, req.URL)
		}
		identityReads.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"new","email":"new@example.test"}`))}, nil
	})
	data, err := gemini.NewCredential("unknown", "unknown-refresh", "", time.Now().Add(time.Hour)).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.geminiMod.Store.Official.Install(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	<-rt.svc.RefreshAfterAccountChange()
	geminiRuntimeIdle(t, rt)
	st := rt.svc.Snapshot().Gemini
	if st.Accounts.ActiveID == known || st.Accounts.Display.Email != "new@example.test" ||
		st.Availability != runway.GeminiQuotaOff || identityReads.Load() != 1 {
		t.Fatalf("official login was not followed: %v, identity reads %d", st.Availability, identityReads.Load())
	}
}

func TestGeminiManualQuotaRefreshWorksWhileAutomaticIsOff(t *testing.T) {
	p := quietLivePreferences()
	p.GeminiQuotaCredentialFallback = true
	p.SelectedProvider, p.GeminiQuotaEnabled = store.ProviderGemini, false
	rt := newGeminiQuotaRuntime(t, p, nil)
	current := registerGeminiFixture(t, rt.geminiMod, "first", true)
	second := registerGeminiFixture(t, rt.geminiMod, "second", false)
	var calls []string
	rt.geminiMod.Quota = func(_ context.Context, token string) (gemini.QuotaSnapshot, error) {
		calls = append(calls, token)
		if len(calls) == 2 || len(calls) == 8 {
			return gemini.QuotaSnapshot{}, &gemini.RateLimitedError{RetryAfter: time.Hour, HasRetryAfter: true}
		}
		return gemini.QuotaSnapshot{UpdatedAt: rt.geminiMod.Now(),
			Buckets: []gemini.QuotaBucket{{ID: "g5", Family: gemini.FamilyGemini, Window: gemini.WindowFiveHour, RemainingFraction: 0.5}},
		}, nil
	}
	rt.svc.Start(context.Background())
	geminiRuntimeIdle(t, rt)
	if st := rt.svc.Snapshot().Gemini; st.Accounts.ActiveID != current || st.Availability != runway.GeminiQuotaOff || len(calls) != 0 {
		t.Fatalf("background state while off = %v, reads = %d", st.Availability, len(calls))
	}
	actions := rt.panelActions(nil)
	actions.RefreshSection(runway.SectionQuota)
	geminiRuntimeIdle(t, rt)
	first := rt.svc.Snapshot().Gemini
	actions.RefreshSection(runway.SectionQuota)
	geminiRuntimeIdle(t, rt)
	failed := rt.svc.Snapshot().Gemini
	if failed.Availability != runway.GeminiRateLimited || failed.LastError == "" || len(failed.Meters) != 1 ||
		!failed.UpdatedAt.Equal(first.UpdatedAt) || failed.Widget.Availability != export.Available {
		t.Fatalf("429 state = %v, cache time = %v, meters = %d", failed.Availability, failed.UpdatedAt, len(failed.Meters))
	}
	<-rt.svc.RefreshAfterAccountChange()
	if st := rt.svc.Snapshot().Gemini; st.LastError != failed.LastError {
		t.Fatal("account sync cleared the last quota failure")
	}
	l := l10n.New("en")
	var accountActions AccountActions
	installGeminiAccountActions(rt, func() l10n.Localizer { return l }, &accountActions)
	if msg := accountActions.GeminiRefresh(current); msg != "" {
		t.Fatal(msg)
	}
	if st := rt.svc.Snapshot().Gemini; st.Availability != runway.GeminiReady || st.LastError != "" {
		t.Fatalf("account-list retry did not clear the failure: %v, %q", st.Availability, st.LastError)
	}
	actions.Refresh()
	geminiRuntimeIdle(t, rt)
	if msg := accountActions.GeminiRefreshAll(); msg != "" {
		t.Fatal(msg)
	}
	if msg := accountActions.GeminiRefresh(second); msg != "" {
		t.Fatal(msg)
	}
	p.AccountPrivacyModeEnabled = true
	rt.applyPreferences(p)
	<-rt.svc.RefreshAfterAccountChange()
	geminiRuntimeIdle(t, rt)
	if len(calls) != 7 {
		t.Fatalf("reads = %v, want seven", calls)
	}
	if got, want := calls[:4], []string{"first", "first", "first", "first"}; !slices.Equal(got, want) {
		t.Fatalf("panel read order = %v", got)
	}
	if calls[4] == calls[5] || calls[6] != "second" {
		t.Fatalf("account and background read order = %v", calls)
	}
	actions.RefreshSection(runway.SectionQuota)
	geminiRuntimeIdle(t, rt)
	if st := rt.svc.Snapshot().Gemini; st.Availability != runway.GeminiRateLimited {
		t.Fatalf("state before switch = %v", st.Availability)
	}
	var processChecks int
	rt.geminiMod.RunningProcessIDs = func(context.Context) ([]int, error) { processChecks++; return nil, nil }
	if running, msg, switched := rt.switchGemini(l, second, false, false); running || msg != "" || !switched {
		t.Fatalf("switch: %t, %q, %t", running, msg, switched)
	}
	if processChecks == 0 || len(calls) != 8 {
		t.Fatalf("switch inspected processes %d times and reads = %d", processChecks, len(calls))
	}
	if st := rt.svc.Snapshot().Gemini; st.Accounts.ActiveID != second || st.LastError != "" || len(st.Meters) != 1 {
		t.Fatalf("switch did not retain the second account's successful reading: %v, %q", st.Availability, st.LastError)
	}
}

func TestGeminiManualRefreshDuringBackgroundFullRefresh(t *testing.T) {
	p := quietLivePreferences()
	p.GeminiQuotaCredentialFallback = true
	p.SelectedProvider, p.GeminiQuotaEnabled = store.ProviderGemini, false
	backgroundStarted, releaseBackground := make(chan struct{}), make(chan struct{})
	rt := newGeminiQuotaRuntime(t, p, func(o *runway.Options) {
		o.Sources.LoadValidAuth = func(ctx context.Context, _ bool, _ *codex.Auth) (codex.Auth, error) {
			close(backgroundStarted)
			select {
			case <-releaseBackground:
			case <-ctx.Done():
			}
			return codex.Auth{}, &runway.AuthLoadError{Kind: runway.AuthFileInvalid}
		}
	})
	registerGeminiFixture(t, rt.geminiMod, "current", true)
	read, releaseRead := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	rt.geminiMod.Quota = func(ctx context.Context, _ string) (gemini.QuotaSnapshot, error) {
		if reads.Add(1) == 1 {
			close(read)
		}
		select {
		case <-releaseRead:
		case <-ctx.Done():
		}
		return gemini.QuotaSnapshot{}, nil
	}
	rt.svc.Start(context.Background())
	select {
	case <-backgroundStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("background full refresh did not start")
	}
	if snap := rt.svc.Snapshot(); !snap.Refresh.All || panelBusy(snap, false) || snap.Gemini.QuotaRefreshing {
		t.Fatal("background sync made Gemini refresh controls busy")
	}
	rt.panelActions(nil).Refresh()
	select {
	case <-read:
	case <-time.After(5 * time.Second):
		t.Fatal("manual Gemini read was lost behind a full refresh")
	}
	if !panelBusy(rt.svc.Snapshot(), false) {
		t.Fatal("manual quota read did not make the Gemini header busy")
	}
	full := rt.svc.Refresh(usage.RefreshIfChanged)
	manual := rt.svc.RefreshQuota()
	for range 4 {
		if rt.svc.Refresh(usage.RefreshForce) != full || rt.svc.RefreshQuota() != manual {
			t.Fatal("repeated requests did not join the running refresh")
		}
	}
	close(releaseRead)
	close(releaseBackground)
	geminiRuntimeIdle(t, rt)
	if reads.Load() != 1 {
		t.Fatal("repeated refreshes dispatched more than one quota read")
	}
}
