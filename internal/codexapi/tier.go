package codexapi

import "strings"

// SubscriptionTier is the plan shown for an account.
type SubscriptionTier string

// Subscription tiers. Official wire values stay prolite / pro / promax; the
// display names are Pro 100 / 200 / 500.
const (
	TierFree     SubscriptionTier = "free"
	TierPlus     SubscriptionTier = "plus"
	TierPro100   SubscriptionTier = "pro100"
	TierPro200   SubscriptionTier = "pro200"
	TierPro500   SubscriptionTier = "pro500"
	TierBusiness SubscriptionTier = "business"
	// TierBusinessPremium is the self-serve Business plan with Pro 100
	// limits (self_serve_business_prolite).
	TierBusinessPremium SubscriptionTier = "business_premium"
	TierTeam            SubscriptionTier = "team"
	TierEnterprise      SubscriptionTier = "enterprise"
	TierEdu             SubscriptionTier = "edu"
	TierAPI             SubscriptionTier = "api"
	TierUnknown         SubscriptionTier = "unknown"
)

var (
	pro500PlanTypes = setOf("promax", "pro-max", "pro-500", "pro500", "codex-pro-500")
	pro100PlanTypes = setOf("prolite", "pro-lite", "pro-5x", "codex-pro-5x", "pro-100", "pro100")
	pro200PlanTypes = setOf("pro", "pro-20x", "codex-pro-20x", "pro-200", "pro200")
)

func setOf(values ...string) map[string]bool {
	m := make(map[string]bool, len(values))
	for _, v := range values {
		m[v] = true
	}
	return m
}

// ResolveTier maps a plan type string to a tier. The first non-blank of
// planType and fallback is used; more specific Pro tiers are matched before
// the generic "pro" fallback.
func ResolveTier(planType, fallback string) SubscriptionTier {
	raw := firstNonEmpty(planType, fallback)
	if raw == "" {
		return TierUnknown
	}
	raw = strings.ToLower(raw)
	raw = strings.NewReplacer("_", "-", " ", "-").Replace(raw)
	switch {
	case pro500PlanTypes[raw]:
		return TierPro500
	case pro100PlanTypes[raw]:
		return TierPro100
	case pro200PlanTypes[raw]:
		return TierPro200
	case strings.Contains(raw, "business") && (strings.Contains(raw, "prolite") || strings.Contains(raw, "pro-lite") || strings.Contains(raw, "premium")):
		return TierBusinessPremium
	case strings.Contains(raw, "enterprise"):
		return TierEnterprise
	case strings.Contains(raw, "business"):
		return TierBusiness
	case strings.Contains(raw, "team"):
		return TierTeam
	case strings.Contains(raw, "edu"):
		return TierEdu
	case strings.Contains(raw, "api"):
		return TierAPI
	case strings.Contains(raw, "plus"):
		return TierPlus
	case strings.Contains(raw, "pro"):
		return TierPro200
	case strings.Contains(raw, "free"):
		return TierFree
	}
	return TierUnknown
}
