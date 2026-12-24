package gemini

import (
	"strings"

	"github.com/licoy/quosparr/internal/pricing"
	"github.com/licoy/quosparr/internal/usage/decimal"
)

// SessionPricingVersion names the price source of the session costs: the
// shared price snapshot only, without a bundled table.
const SessionPricingVersion = "gemini-snapshot"

var sessionPriceProviders = []string{"google", "anthropic"}

var sessionModelSuffixes = []string{"-minimal", "-low", "-medium", "-high", "-xhigh", "-max", "-thinking"}

// sessionModelAliases maps a recorded model to its catalog ID where the two
// differ beyond suffix and separator. Each is listed by name: a general rule
// could give an unknown model another one's price.
var sessionModelAliases = map[string]string{"gemini-4-helium": "gemini-helium"}

// sessionPriceProvider is the snapshot provider of a model: Anthropic for
// Claude models, Google for everything else.
func sessionPriceProvider(rec sessionRecord) string {
	model := strings.ToLower(rec.model)
	if strings.HasPrefix(model, "claude") || rec.claude && !strings.HasPrefix(model, "gemini") {
		return "anthropic"
	}
	return "google"
}

func sessionLookup(snapshot pricing.Snapshot, provider, model string) (pricing.Model, bool) {
	candidates := sessionModelCandidates(model)
	for _, candidate := range candidates {
		if m, ok := snapshot.Lookup(provider, candidate); ok {
			return m, true
		}
	}
	return pricing.Model{}, false
}

// sessionModelCandidates are the catalog IDs to try for a recorded model, the
// exact one first: without its reasoning suffix, with "." and "-" swapped
// between digits, then its alias.
func sessionModelCandidates(model string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(c string) {
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	lower := strings.ToLower(strings.TrimSpace(model))
	add(model)
	add(lower)
	stripped := lower
	for _, suffix := range sessionModelSuffixes {
		if trimmed, ok := strings.CutSuffix(lower, suffix); ok && trimmed != "" {
			stripped = trimmed
			add(trimmed)
			break
		}
	}
	for _, base := range []string{lower, stripped} {
		add(swapModelDigitSep(base, '.', '-'))
		add(swapModelDigitSep(base, '-', '.'))
		add(sessionModelAliases[base])
	}
	return out
}

func swapModelDigitSep(s string, from, to byte) string {
	b := []byte(s)
	changed := false
	for i := 1; i+1 < len(b); i++ {
		if b[i] == from && b[i-1] >= '0' && b[i-1] <= '9' && b[i+1] >= '0' && b[i+1] <= '9' {
			b[i] = to
			changed = true
		}
	}
	if !changed {
		return ""
	}
	return string(b)
}

// sessionCost prices one call with one complete rate group. Uncached input,
// cache reads, cache writes and output are priced separately; a call is
// unpriced when a used part has no rate, when its context tier is ambiguous
// (a legacy premium without a boundary, a non-context tier, or a prompt
// exactly at the boundary), and for Anthropic cache writes, whose duration
// the record does not say.
func sessionCost(snapshot pricing.Snapshot, rec sessionRecord) (decimal.Decimal, bool, string) {
	provider := sessionPriceProvider(rec)
	model, found := sessionLookup(snapshot, provider, rec.model)
	if !found {
		return decimal.Decimal{}, false, "unknown-model:" + rec.model
	}
	u := rec.usage
	prompt := u.input + u.cacheRead + u.cacheWrite
	special := model.LegacyLong != nil && len(model.Tiers) == 0 || provider == "anthropic" && u.cacheWrite > 0
	rate, chosen := model.Rate, int64(-1)
	for _, tier := range model.Tiers {
		switch {
		case tier.Type != "context" || prompt == tier.Size:
			special = true
		case prompt > tier.Size && tier.Size > chosen:
			rate, chosen = tier.Rate, tier.Size
		}
	}
	parts := []struct {
		tokens int64
		rate   *decimal.Decimal
	}{{u.input, rate.Input}, {u.cacheRead, rate.CacheRead}, {u.cacheWrite, rate.CacheWrite}, {u.output, rate.Output}}
	sum := decimal.Decimal{}
	for _, part := range parts {
		if part.tokens <= 0 {
			continue
		}
		if part.rate == nil {
			special = true
			break
		}
		sum = sum.Add(decimal.FromInt64(part.tokens).Mul(*part.rate))
	}
	if special {
		return decimal.Decimal{}, false, "missing-price-rule:" + rec.model
	}
	return sum.Div(decimal.FromInt(1_000_000)), true, ""
}

func sessionPricingVersion(snapshot pricing.Snapshot) string {
	version := SessionPricingVersion
	for _, provider := range sessionPriceProviders {
		if v := snapshot.ProviderVersion(provider); v != "" {
			version += "+" + provider + ":" + v
		}
	}
	return version
}
