package codex

import (
	"testing"
	"time"
)

func TestWithSubscription(t *testing.T) {
	now := parseT(t, "2026-12-28T09:00:00Z")
	token, official := parseT(t, "2027-01-09T00:00:00Z"), parseT(t, "2027-01-17T02:00:00Z")
	past := now.Add(-time.Hour)
	for _, tc := range []struct {
		name    string
		tier    Tier
		reading *CachedSubscription
		want    time.Time
		isOff   bool
	}{
		{"no reading", TierPlus, nil, token, false},
		{"reading without a date", TierPlus, &CachedSubscription{CheckedAt: now}, token, false},
		{"official wins", TierPlus, &CachedSubscription{ExpiresAt: &official, CheckedAt: now}, official, true},
		{"passed since the reading", TierPlus, &CachedSubscription{ExpiresAt: &past, CheckedAt: past.Add(-time.Hour)}, token, false},
		{"already over when read", TierPlus, &CachedSubscription{ExpiresAt: &past, CheckedAt: now}, past, true},
		{"lapsed to free", TierFree, &CachedSubscription{ExpiresAt: &past, CheckedAt: past.Add(-time.Hour)}, past, true},
	} {
		d := AccountDisplay{Tier: tc.tier, SubscriptionExpiresAt: &token}.WithSubscription(tc.reading, now)
		if !d.SubscriptionExpiresAt.Equal(tc.want) || d.SubscriptionOfficial != tc.isOff {
			t.Errorf("%s: %v official=%v", tc.name, d.SubscriptionExpiresAt, d.SubscriptionOfficial)
		}
	}
}

func TestSubscriptionDue(t *testing.T) {
	now := parseT(t, "2026-12-28T09:00:00Z")
	soon := now.Add(time.Hour)
	c := &CachedSubscription{ExpiresAt: &soon, CheckedAt: now}
	if !(*CachedSubscription)(nil).Due(now) || c.Due(now.Add(time.Minute)) || !c.Due(now.Add(2*time.Hour)) {
		t.Fatal("a missing or passed reading is due, a fresh one is not")
	}
	c = &CachedSubscription{CheckedAt: now}
	if c.Due(now.Add(23*time.Hour)) || !c.Due(now.Add(24*time.Hour)) {
		t.Fatal("a reading lasts a day")
	}
}

func TestSubscriptionSurvivesStaleRowWrites(t *testing.T) {
	st := newEnv(t).store
	acc, err := st.Upsert(fixtureAuth(t, "a", false), UpsertOptions{Now: testNow})
	if err != nil {
		t.Fatal(err)
	}
	end := testNow.Add(20 * 24 * time.Hour)
	fresh := acc
	fresh.Subscription = &CachedSubscription{ExpiresAt: &end, CheckedAt: testNow}
	if err := st.UpdateMetadata(fresh); err != nil {
		t.Fatal(err)
	}
	// acc was loaded before the reading was stored.
	if err := st.UpdateMetadata(acc.WithIdentity(fixtureAuth(t, "a", false), "", testNow)); err != nil {
		t.Fatal(err)
	}
	idx, err := st.LoadIndex()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := idx.Account(acc.ID)
	if got.Subscription == nil || !got.Subscription.ExpiresAt.Equal(end) || !got.Subscription.CheckedAt.Equal(testNow) {
		t.Fatalf("reading lost: %+v", got.Subscription)
	}
}
