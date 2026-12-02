package app

import (
	"context"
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

func TestHiddenGeminiQuotaOnlyRefreshesFromAccountActions(t *testing.T) {
	p := quietLivePreferences()
	p.GeminiQuotaCredentialFallback = true
	p.PanelProviders = []store.Provider{store.ProviderCodex}
	p.SelectedProvider = store.ProviderCodex
	p.SetStatusBarGroups([][]store.Provider{{store.ProviderCodex}})
	now := time.Now()
	var elapsed atomic.Int64
	rt := newGeminiQuotaRuntime(t, p, func(o *runway.Options) {
		o.Now = func() time.Time { return now.Add(time.Duration(elapsed.Load())) }
	})
	id := registerGeminiFixture(t, rt.geminiMod, "hidden", true)
	rt.svc.Start(context.Background())
	geminiRuntimeIdle(t, rt)
	elapsed.Store(int64(time.Duration(p.RefreshIntervalSeconds) * time.Second))
	rt.svc.Tick(rt.geminiMod.Now())
	geminiRuntimeIdle(t, rt)
	<-rt.svc.Refresh(usage.RefreshForce)
	geminiRuntimeIdle(t, rt)

	var reads atomic.Int32
	rt.geminiMod.Quota = func(context.Context, string) (gemini.QuotaSnapshot, error) {
		reads.Add(1)
		return gemini.QuotaSnapshot{}, nil
	}
	l := l10n.New("en")
	if msg := rt.geminiRefresh(l, gemini.RefreshTarget{Kind: gemini.RefreshAccount, ID: id}); msg != "" {
		t.Fatal(msg)
	}
	if msg := rt.geminiRefresh(l, gemini.RefreshTarget{Kind: gemini.RefreshAll}); msg != "" {
		t.Fatal(msg)
	}
	if reads.Load() != 2 {
		t.Fatalf("explicit account reads = %d", reads.Load())
	}
}

func TestDisablingGeminiCancelsQueuedAutomaticQuota(t *testing.T) {
	p := quietLivePreferences()
	p.GeminiQuotaCredentialFallback = true
	p.SelectedProvider = store.ProviderGemini
	rt := newGeminiQuotaRuntime(t, p, nil)
	registerGeminiFixture(t, rt.geminiMod, "current", true)
	func() {
		rt.geminiB.refreshMu.Lock()
		defer rt.geminiB.refreshMu.Unlock()
		rt.svc.Start(context.Background())
		waitFor(t, func() bool { return rt.svc.Snapshot().Gemini.Refreshing })
		p.GeminiQuotaEnabled = false
		rt.applyPreferences(p)
	}()
	geminiRuntimeIdle(t, rt)
}

func TestGeminiScheduledQuotaUsesGlobalInterval(t *testing.T) {
	p := quietLivePreferences()
	p.GeminiQuotaCredentialFallback = true
	p.SelectedProvider = store.ProviderGemini
	p.RefreshIntervalSeconds, p.WidgetRefreshIntervalSeconds = 180, 60
	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	var elapsed, widgets, reads, codexLoads atomic.Int32
	rt := newGeminiQuotaRuntime(t, p, func(o *runway.Options) {
		o.Now = func() time.Time { return base.Add(time.Duration(elapsed.Load()) * time.Second) }
		o.WidgetSink = func(export.Snapshot) error { widgets.Add(1); return nil }
		o.Sources.LoadValidAuth = func(context.Context, bool, *codex.Auth) (codex.Auth, error) {
			codexLoads.Add(1)
			return codex.Auth{}, &runway.AuthLoadError{Kind: runway.AuthFileInvalid}
		}
	})
	current := registerGeminiFixture(t, rt.geminiMod, "current", true)
	registerGeminiFixture(t, rt.geminiMod, "other", false)
	rt.geminiMod.Quota = func(_ context.Context, accessToken string) (gemini.QuotaSnapshot, error) {
		if accessToken != "current" {
			t.Error("scheduled read used a different account")
		}
		if reads.Add(1) == 5 {
			return gemini.QuotaSnapshot{}, &gemini.RateLimitedError{RetryAfter: time.Hour, HasRetryAfter: true}
		}
		return gemini.QuotaSnapshot{UpdatedAt: rt.geminiMod.Now()}, nil
	}
	rt.svc.Start(context.Background())
	tick := func(seconds, want int32) {
		t.Helper()
		elapsed.Store(seconds)
		rt.svc.Tick(rt.geminiMod.Now())
		geminiRuntimeIdle(t, rt)
		if got := reads.Load(); got != want {
			t.Fatalf("at %d seconds, reads = %d, want %d", seconds, got, want)
		}
	}
	geminiRuntimeIdle(t, rt)
	if reads.Load() != 1 || rt.svc.Snapshot().Gemini.Accounts.ActiveID != current {
		t.Fatal("startup did not read the official current account")
	}
	rt.svc.SetWidgetRequirements(export.RequireProviderQuota)
	geminiRuntimeIdle(t, rt)
	tick(60, 1)
	tick(120, 1)
	tick(179, 1)
	tick(180, 2)
	if widgets.Load() < 2 {
		t.Fatal("the widget schedule did not run within the global interval")
	}
	p.RefreshIntervalSeconds = 300
	rt.applyPreferences(p)
	tick(360, 2)
	tick(479, 2)
	beforeGeminiOnly := codexLoads.Load()
	tick(480, 3)
	if codexLoads.Load() != beforeGeminiOnly {
		t.Fatal("the Gemini deadline forced a Codex refresh")
	}
	tick(540, 3)
	p.RefreshIntervalSeconds = 90
	rt.applyPreferences(p)
	geminiRuntimeIdle(t, rt)
	if reads.Load() != 3 {
		t.Fatal("changing preferences read quota immediately")
	}
	tick(569, 3)
	tick(570, 4)
	p.GeminiQuotaEnabled = false
	rt.applyPreferences(p)
	tick(660, 4)
	tick(720, 4)
	p.GeminiQuotaEnabled = true
	rt.applyPreferences(p)
	geminiRuntimeIdle(t, rt)
	if reads.Load() != 4 {
		t.Fatal("enabling automatic reads fetched outside the tick")
	}
	tick(721, 5)
	tick(811, 5)
	rt.panelActions(nil).RefreshSection(runway.SectionQuota)
	geminiRuntimeIdle(t, rt)
	if reads.Load() != 6 {
		t.Fatal("the scheduled 429 backoff blocked a manual quota refresh")
	}
}
