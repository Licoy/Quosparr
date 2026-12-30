package runway

import (
	"context"
	"time"

	"github.com/licoy/quosparr/internal/codex"
)

// subscriptionRetryDelay spaces out reads that got no answer.
const subscriptionRetryDelay = time.Hour

// refreshSubscription reads the subscription end of the shown account when the
// cached one is due, or always with force (a manual refresh). It is best
// effort: a failure keeps the last reading, is retried later and never touches
// the quota, the error line or the login state.
func (s *Service) refreshSubscription(ctx context.Context, auth codex.Auth, gen uint64, force bool) {
	if s.src.FetchSubscriptionExpiry == nil {
		return
	}
	key := codex.MatchKey(auth)
	s.mu.Lock()
	now := s.now()
	acc, ok := oauthRow(s.index, auth)
	if !ok || !s.isCurrentLocked(auth, gen) || !force && (!acc.Subscription.Due(now) || now.Before(s.subscriptionRetry[key])) {
		s.mu.Unlock()
		return
	}
	s.subscriptionRetry[key] = now.Add(subscriptionRetryDelay)
	s.mu.Unlock()

	expiry, err := s.src.FetchSubscriptionExpiry(ctx, apiAuth(auth))
	if err != nil {
		return
	}
	reading := &codex.CachedSubscription{CheckedAt: now}
	if !expiry.IsZero() {
		reading.ExpiresAt = &expiry
	}
	s.apply(auth, gen, func() {
		delete(s.subscriptionRetry, key)
		if err := s.updateCurrentRowLocked(auth, func(acc codex.ManagedAccount) codex.ManagedAccount {
			acc.Subscription = reading
			return acc
		}); err != nil {
			s.lastErr = err.Error()
		}
	})
}
