package runway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/licoy/quosparr/internal/codex"
	"github.com/licoy/quosparr/internal/codexapi"
	"github.com/licoy/quosparr/internal/store"
	"github.com/licoy/quosparr/internal/usage"
)

// hungGrok ignores cancellation until its gate opens.
type hungGrok struct {
	fakeGrok
	gate *gate
}

func (g *hungGrok) Refresh(context.Context) error { g.gate.wait(); return nil }

// slowGemini reads manual quota until its gate opens or ctx ends.
type slowGemini struct{ gate *gate }

func (g *slowGemini) State(time.Time) GeminiState { return GeminiState{} }
func (g *slowGemini) Refresh(ctx context.Context, mode GeminiRefreshMode) error {
	if mode == GeminiManual {
		g.gate.waitCtx(ctx)
	}
	return ctx.Err()
}
func (g *slowGemini) RefreshLocal(context.Context) error { return nil }
func (g *slowGemini) SetOnChange(func())                 {}

func switchWithin(t *testing.T, s *Service, limit time.Duration) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.SwitchAccount(context.Background(), "b") }()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("the switch did not finish within %v", limit)
		return nil
	}
}

func waitQuotaPlan(t *testing.T, s *Service, plan string) {
	t.Helper()
	for range 500 {
		if q := s.Snapshot().Codex.Quota; q != nil && q.Plan == plan {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("quota never showed %q", plan)
}

func TestSwitchDoesNotWaitForHungProvider(t *testing.T) {
	f := newFake(t)
	g := &hungGrok{gate: newGate()}
	authB := testAuth(t, "acct-b", "b@example.com", "refresh-b")
	s, _ := newService(t, f, func(o *Options) {
		o.Grok = g
		o.Preferences.SelectedProvider = store.ProviderGrok
		o.Sources.SwitchAccount = switchTo(f, authB)
	})
	s.joinLimit = time.Minute // the switch must not depend on the limit here
	full := s.Refresh(usage.RefreshIfChanged)
	g.gate.waitStarted(t)
	if err := switchWithin(t, s, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	wait(t, full)
	// Grok still hangs, and the new account's data arrives regardless.
	waitQuotaPlan(t, s, "plan-acct-b")
	g.gate.open()
	settle(t, s)
}

func TestSwitchDoesNotWaitForManualGeminiRead(t *testing.T) {
	f := newFake(t)
	g := &slowGemini{gate: newGate()}
	authB := testAuth(t, "acct-b", "b@example.com", "refresh-b")
	s, _ := newService(t, f, func(o *Options) {
		o.Gemini = g
		o.Preferences.SelectedProvider = store.ProviderGemini
		o.Sources.SwitchAccount = switchTo(f, authB)
	})
	s.joinLimit = time.Minute
	s.Refresh(usage.RefreshForce)
	g.gate.waitStarted(t)
	if err := switchWithin(t, s, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	waitQuotaPlan(t, s, "plan-acct-b")
	g.gate.open()
	settle(t, s)
}

func TestSwitchStopsJoiningUncancellableRefresh(t *testing.T) {
	f := newFake(t)
	gate := newGate()
	authB := testAuth(t, "acct-b", "b@example.com", "refresh-b")
	f.quotaFn = func(_ context.Context, a codexapi.Auth) (codexapi.QuotaSnapshot, error) {
		if a.AccountID == "acct-a" {
			gate.wait()
		}
		return f.quota("plan-"+a.AccountID, 20), nil
	}
	s, _ := newService(t, f, func(o *Options) { o.Sources.SwitchAccount = switchTo(f, authB) })
	s.joinLimit = 50 * time.Millisecond
	full := s.Refresh(usage.RefreshForce)
	gate.waitStarted(t)
	if err := switchWithin(t, s, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	waitQuotaPlan(t, s, "plan-acct-b")
	gate.open()
	wait(t, full)
	settle(t, s)
	snap := s.Snapshot()
	if snap.Codex.Quota == nil || snap.Codex.Quota.Plan != "plan-acct-b" || snap.Refresh.Refreshing() {
		t.Fatal("the late refresh of the old account changed the new one")
	}
}

func TestFailedSwitchAfterAbandonedRefreshKeepsSchedule(t *testing.T) {
	f := newFake(t)
	gate := newGate()
	f.quotaFn = func(context.Context, codexapi.Auth) (codexapi.QuotaSnapshot, error) {
		gate.wait()
		return f.quota("late", 20), nil
	}
	failed := errors.New("synthetic switch failure")
	s, _ := newService(t, f, func(o *Options) {
		o.Sources.SwitchAccount = func(context.Context, string) (codex.SwitchResult, error) {
			return codex.SwitchResult{}, failed
		}
	})
	s.joinLimit = 50 * time.Millisecond
	s.Refresh(usage.RefreshForce)
	gate.waitStarted(t)
	if err := switchWithin(t, s, 5*time.Second); !errors.Is(err, failed) {
		t.Fatalf("switch error = %v", err)
	}
	s.mu.Lock()
	busy, armed := s.allBusy, !s.schedule.InFlight()
	s.mu.Unlock()
	if busy || !armed {
		t.Fatalf("automatic refresh is stuck: busy=%v armed=%v", busy, armed)
	}
	gate.open()
	settle(t, s)
}

func TestSwitchStopsJoiningUncancellableHeatmap(t *testing.T) {
	f := newFake(t)
	gate := newGate()
	authB := testAuth(t, "acct-b", "b@example.com", "refresh-b")
	scan := f.scanFn
	f.scanFn = func(ctx context.Context, q []usage.Query) (map[string]usage.Summary, error) {
		gate.wait()
		return scan(ctx, q)
	}
	s, _ := newService(t, f, func(o *Options) {
		o.Preferences.ShowsTokenUsageHeatmap = true
		o.Sources.SwitchAccount = switchTo(f, authB)
	})
	s.joinLimit = 50 * time.Millisecond
	heat := s.RefreshTokenHeatmap(usage.RefreshForce)
	gate.waitStarted(t)
	if err := switchWithin(t, s, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	gate.open()
	wait(t, heat)
	settle(t, s)
	if s.IsRefreshing(SectionTokenHeatmap) {
		t.Fatal("the abandoned heatmap refresh left the section busy")
	}
}
