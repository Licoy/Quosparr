package codex

import "time"

// subscriptionMaxAge is how long a billing reading is used before it is read
// again: the period changes monthly.
const subscriptionMaxAge = 24 * time.Hour

// CachedSubscription is the last subscription end read from the billing
// endpoint. A nil ExpiresAt means the account had no end date.
type CachedSubscription struct {
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	CheckedAt time.Time  `json:"checkedAt"`
}

// passedSinceCheck reports an end date that was still ahead when it was read.
func (c CachedSubscription) passedSinceCheck(now time.Time) bool {
	return c.ExpiresAt != nil && c.ExpiresAt.Before(now) && c.CheckedAt.Before(*c.ExpiresAt)
}

// Due reports whether the reading should be refreshed; nil is always due.
func (c *CachedSubscription) Due(now time.Time) bool {
	return c == nil || now.Sub(c.CheckedAt) >= subscriptionMaxAge || c.passedSinceCheck(now)
}

// WithSubscription prefers the billing reading over the token's date. A paid
// plan has probably renewed when the end passed after the reading, so that
// date is not used until it is read again.
func (d AccountDisplay) WithSubscription(c *CachedSubscription, now time.Time) AccountDisplay {
	if c == nil || c.ExpiresAt == nil || d.Tier.paid() && c.passedSinceCheck(now) {
		return d
	}
	d.SubscriptionExpiresAt, d.SubscriptionOfficial = c.ExpiresAt, true
	return d
}
