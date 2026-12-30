package runway

import (
	"context"
	"testing"
	"time"

	"github.com/licoy/quosparr/internal/codex"
	"github.com/licoy/quosparr/internal/codexapi"
	"github.com/licoy/quosparr/internal/usage"
)

// subscriptionFixture is a Service on a paid plan whose billing reads are
// answered by *fetch.
func subscriptionFixture(t *testing.T, fetch *func(codexapi.Auth) (time.Time, error)) (*fake, *accountFixture, *Service) {
	f := newFake(t)
	f.quotaFn = func(context.Context, codexapi.Auth) (codexapi.QuotaSnapshot, error) { return f.quota("plus", 20), nil }
	af := newAccountFixture(t, f)
	s, _ := newService(t, f, func(o *Options) {
		af.apply(f)(o)
		o.Sources.FetchSubscriptionExpiry = func(_ context.Context, a codexapi.Auth) (time.Time, error) {
			f.hit("subscription")
			return (*fetch)(a)
		}
	})
	return f, af, s
}

func refreshWith(t *testing.T, s *Service, policy usage.RefreshPolicy) {
	t.Helper()
	wait(t, s.Refresh(policy))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSubscriptionIsReadDailyAndShown(t *testing.T) {
	end := t0.Add(40 * time.Hour)
	fetch := func(codexapi.Auth) (time.Time, error) { return end, nil }
	f, af, s := subscriptionFixture(t, &fetch)
	refreshWith(t, s, usage.RefreshIfChanged)
	if d := s.Snapshot().Accounts.Display; d.SubscriptionExpiresAt == nil || !d.SubscriptionExpiresAt.Equal(end) || !d.SubscriptionOfficial {
		t.Fatalf("billing date not shown: %+v", d)
	}
	if af.account(t, s, af.b.ID).Subscription != nil {
		t.Fatal("reading crossed accounts")
	}
	for _, step := range []struct {
		advance time.Duration
		policy  usage.RefreshPolicy
		want    int
	}{
		{time.Hour, usage.RefreshIfChanged, 1},      // cached
		{time.Minute, usage.RefreshForce, 2},        // manual
		{24 * time.Hour, usage.RefreshIfChanged, 3}, // a day old
		{15 * time.Hour, usage.RefreshIfChanged, 4}, // the end passed
	} {
		f.clk.Advance(step.advance)
		refreshWith(t, s, step.policy)
		if got := f.count("subscription"); got != step.want {
			t.Fatalf("after %v: %d reads, want %d", step.advance, got, step.want)
		}
	}
}

func TestSubscriptionFailureOnlyDelaysTheNextRead(t *testing.T) {
	fetch := func(codexapi.Auth) (time.Time, error) { return time.Time{}, codexapi.ErrAuthenticationRequired }
	f, _, s := subscriptionFixture(t, &fetch)
	refreshWith(t, s, usage.RefreshIfChanged)
	snap := s.Snapshot()
	if snap.Codex.Quota == nil || !snap.Accounts.Display.Authenticated || snap.Codex.LastError != "" || snap.Accounts.Display.SubscriptionExpiresAt != nil {
		t.Fatalf("failed billing read leaked into the state: %+v", snap.Accounts.Display)
	}
	refreshWith(t, s, usage.RefreshIfChanged)
	if got := f.count("subscription"); got != 1 {
		t.Fatalf("retried at once: %d reads", got)
	}
	f.clk.Advance(subscriptionRetryDelay)
	refreshWith(t, s, usage.RefreshIfChanged)
	if got := f.count("subscription"); got != 2 {
		t.Fatalf("not retried later: %d reads", got)
	}
}

func TestLateSubscriptionIsDroppedAfterSwitch(t *testing.T) {
	g := newGate()
	fetch := func(codexapi.Auth) (time.Time, error) {
		g.wait()
		return t0.Add(time.Hour), nil
	}
	_, af, s := subscriptionFixture(t, &fetch)
	auth, gen, err := s.loadValidAuth(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	done := s.run(func() { s.refreshSubscription(context.Background(), auth, gen, false) })
	g.waitStarted(t)
	next := testAuth(t, "acct-b", "b@example.com", "refresh-b")
	s.mu.Lock()
	s.clearAccountScopedLocked(&next)
	s.mu.Unlock()
	g.open()
	wait(t, done)
	idx, err := af.st.LoadIndex()
	if err != nil {
		t.Fatal(err)
	}
	for _, acc := range idx.Accounts {
		if acc.Subscription != nil {
			t.Fatalf("late reading stored on %s", acc.ID)
		}
	}
}

func TestSubscriptionIsNotReadForAPIKeys(t *testing.T) {
	fetch := func(codexapi.Auth) (time.Time, error) { return t0, nil }
	f, _, s := subscriptionFixture(t, &fetch)
	f.setAuth(codex.APIKeyAuth("sk-test-key-for-subscription-0001"), nil)
	refreshWith(t, s, usage.RefreshForce)
	if got := f.count("subscription"); got != 0 {
		t.Fatalf("%d reads with an API key", got)
	}
}
