package gemini

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/licoy/quosparr/internal/pricing"
	"github.com/licoy/quosparr/internal/sessions"
	"github.com/licoy/quosparr/internal/usage"
	"github.com/licoy/quosparr/internal/usage/decimal"
)

var sessionT0 = time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)

// sessionAppConversation has two answered calls: a Gemini one on Nov 10 and
// a Claude one on Nov 11, plus a failed call without token counters.
func sessionAppConversation() sessionTestConversation {
	return sessionTestConversation{
		steps: []sessionTestStep{
			{kind: 14, at: sessionT0},
			{kind: 15, at: sessionT0.Add(5 * time.Second), usage: &sessionTestUsage{input: 1000, cacheRead: 200, thinking: 100, response: 50}},
			{kind: 14, at: sessionT0.Add(23 * time.Hour)},
			{kind: 15, at: sessionT0.Add(23 * time.Hour).Add(4 * time.Second), usage: &sessionTestUsage{input: 2000, response: 300}},
		},
		gens: []sessionTestGen{
			{model: "gemini-3.8-flash", lastStep: 0, usage: &sessionTestUsage{input: 1000, cacheRead: 200, thinking: 100, response: 50}, ttft: 2 * time.Second, stream: 500 * time.Millisecond},
			{model: "claude-sonnet-5", lastStep: 2, claude: true, usage: &sessionTestUsage{input: 2000, response: 300}, ttft: time.Second, stream: time.Second},
			{lastStep: 7},
		},
	}
}

// sessionCLIConversation has no step usage, so its model calls count: an
// unpriced model and a long-context call priced at its tier.
func sessionCLIConversation() sessionTestConversation {
	return sessionTestConversation{
		steps: []sessionTestStep{{kind: 14, at: sessionT0.Add(46 * time.Hour)}, {kind: 15, at: sessionT0.Add(46 * time.Hour)}},
		gens: []sessionTestGen{
			{model: "gemini-9-unknown", lastStep: 0, usage: &sessionTestUsage{input: 500, response: 20}},
			{model: "gemini-3.8-pro-high", lastStep: 5, usage: &sessionTestUsage{input: 250_000, response: 1000}},
		},
		raw: [][]byte{{0xff, 0xff}},
	}
}

func sessionWriteFixture(t *testing.T, h sessionTestHome) {
	t.Helper()
	sessionWriteConversation(t, h.app, "conv-a", sessionAppConversation(), false)
	sessionWriteConversation(t, h.cli, "conv-c", sessionCLIConversation(), false)
	sessionWriteSummaries(t, h.app, sessionTestSummary{id: "conv-a", title: "Alpha", workspace: "/work/alpha", steps: 4, modified: "2026-11-11 09:00:10.5+00:00"})
	sessionWriteSummaries(t, h.cli,
		sessionTestSummary{id: "conv-c", preview: "First line\nsecond", steps: 2, modified: "2026-11-12 08:00:00+00:00"},
		sessionTestSummary{id: "conv-a", title: "Alpha seen by the CLI", modified: "2026-11-11 09:00:10.5+00:00"},
	)
	sessionMust(t, os.WriteFile(filepath.Join(h.cli, "conversations", "old.pb"), []byte{1}, 0o600))
}

func TestSessionScanSummaryDailyAndPricing(t *testing.T) {
	h := sessionNewTestHome(t)
	sessionWriteFixture(t, h)
	now := time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)
	got, err := h.scanner(t).Scan(context.Background(), SessionScanOptions{RecentLimit: 5, SessionLimit: 10, Now: now,
		CostWindow: usage.Window{Start: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), End: now}})
	sessionMust(t, err)
	if got.SessionCount != 2 || got.Unreadable != 1 {
		t.Fatalf("count = %d, unreadable = %d", got.SessionCount, got.Unreadable)
	}
	if got.Totals.TotalTokens != 255_170 || got.Totals.ModelCalls != 4 || got.Totals.ReasoningTokens != 100 || got.Totals.CachedReadTokens != 200 {
		t.Fatalf("totals = %+v", got.Totals)
	}
	if got.Totals.EstimatedUSD == nil || got.Totals.EstimatedUSD.String() != "1.02946" || got.Totals.UnpricedTokens != 520 {
		t.Fatalf("usd = %v, unpriced = %d", got.Totals.EstimatedUSD, got.Totals.UnpricedTokens)
	}
	cost := got.CostSummary
	if cost.Confidence != usage.ConfidencePartiallyPriced || cost.Source != usage.SourceLocalSessions || !slices.Contains(cost.Warnings, "unknown-model:gemini-9-unknown") {
		t.Fatalf("cost = %+v", cost)
	}
	if cost.PricingVersion == "" || cost.Totals.UncachedInputTokens != 253_500 || cost.Totals.CachedInputTokens != 200 || cost.Totals.OutputTokens != 1470 {
		t.Fatalf("cost totals = %+v (%s)", cost.Totals, cost.PricingVersion)
	}
	wantDaily := map[string]int64{"2026-11-10": 1350, "2026-11-11": 2300, "2026-11-12": 251_520}
	if len(got.DailyTokens) != len(wantDaily) {
		t.Fatalf("daily = %v", got.DailyTokens)
	}
	for day, tokens := range wantDaily {
		if got.DailyTokens[day] != tokens {
			t.Fatalf("daily = %v", got.DailyTokens)
		}
	}
	if len(cost.ClientRows) != 2 || cost.ClientRows[0].Name != SessionClientCLI || cost.ClientRows[1].Name != SessionClientApp || cost.ClientRows[1].Totals.TotalTokens != 3650 {
		t.Fatalf("clients = %+v", cost.ClientRows)
	}
	models := map[string]string{}
	for _, row := range cost.ModelRows {
		usd := "<nil>"
		if row.EstimatedUSD != nil {
			usd = row.EstimatedUSD.String()
		}
		models[row.Name] = usd
	}
	if models["gemini-3.8-flash"] != "0.00096" || models["claude-sonnet-5"] != "0.0105" || models["gemini-3.8-pro-high"] != "1.018" || models["gemini-9-unknown"] != "<nil>" {
		t.Fatalf("models = %v", models)
	}
	if len(got.RecentItems) != 2 {
		t.Fatalf("items = %+v", got.RecentItems)
	}
	cli, app := got.RecentItems[0], got.RecentItems[1]
	if cli.ID != "conv-c" || cli.Title != "First line" || cli.ProjectName != sessions.UnknownProject || cli.CWD != nil || cli.Client != SessionClientCLI ||
		cli.Model == nil || *cli.Model != "gemini-3.8-pro-high" || cli.MessageCount != 2 || !cli.UpdatedAt.Equal(time.Date(2026, 11, 12, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("cli item = %+v", cli)
	}
	if app.ID != "conv-a" || app.Title != "Alpha" || app.ProjectName != "alpha" || app.CWD == nil || *app.CWD != filepath.FromSlash("/work/alpha") || app.Client != SessionClientApp ||
		app.Model == nil || *app.Model != "claude-sonnet-5" || app.Totals.TotalTokens != 3650 || app.Totals.EstimatedUSD.String() != "0.01146" {
		t.Fatalf("app item = %+v", app)
	}

	window := usage.Window{Start: time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC)}
	day, err := h.scanner(t).ScanCost(context.Background(), window, now)
	sessionMust(t, err)
	if day.Totals.TotalTokens != 2300 || day.EstimatedUSD.String() != "0.0105" || day.Confidence != usage.ConfidencePriced || len(day.DailyRows) != 1 {
		t.Fatalf("window cost = %+v", day)
	}
}

func TestSessionScanMissingHomeIsEmpty(t *testing.T) {
	for _, home := range []string{"", filepath.Join(t.TempDir(), "absent")} {
		got, err := SessionScanner{GeminiHome: home}.Scan(context.Background(), DefaultSessionScanOptions(time.Now()))
		if err != nil || got.SessionCount != 0 || got.CostSummary.Confidence != usage.ConfidenceUnavailable {
			t.Fatalf("scan = %+v, %v", got, err)
		}
	}
}

func TestSessionCostRules(t *testing.T) {
	snapshot := sessionTestSnapshot(t)
	legacy, err := pricing.NewSnapshot([]pricing.Model{{ProviderID: "google", ID: "gemini-old", Rate: pricing.Rate{Input: sessionDec("1"), Output: sessionDec("2")}, LegacyLong: &pricing.Rate{Input: sessionDec("2"), Output: sessionDec("4")}}})
	sessionMust(t, err)
	cases := []struct {
		name     string
		snapshot pricing.Snapshot
		rec      sessionRecord
		want     string // "" when unpriced
	}{
		{"suffix and case", snapshot, sessionRecord{model: "Gemini-3.8-Flash-High", usage: sessionUsage{input: 1_000_000}}, "0.5"},
		{"below tier", snapshot, sessionRecord{model: "gemini-3.8-pro", usage: sessionUsage{input: 100_000, output: 1000}}, "0.212"},
		{"tier boundary", snapshot, sessionRecord{model: "gemini-3.8-pro", usage: sessionUsage{input: 199_000, cacheRead: 1000}}, ""},
		{"claude flag", snapshot, sessionRecord{model: "sonnet-alias", claude: true, usage: sessionUsage{input: 10}}, ""},
		{"claude model", snapshot, sessionRecord{model: "claude-sonnet-5", usage: sessionUsage{input: 1_000_000, cacheRead: 1_000_000}}, "3.3"},
		{"claude cache write", snapshot, sessionRecord{model: "claude-sonnet-5", usage: sessionUsage{input: 10, cacheWrite: 10}}, ""},
		{"google cache write without rate", snapshot, sessionRecord{model: "gemini-3.8-flash", usage: sessionUsage{input: 10, cacheWrite: 10}}, ""},
		{"legacy premium without boundary", legacy, sessionRecord{model: "gemini-old", usage: sessionUsage{input: 10}}, ""},
		{"empty snapshot", pricing.Snapshot{}, sessionRecord{model: "gemini-3.8-flash", usage: sessionUsage{input: 10}}, ""},
	}
	for _, c := range cases {
		cost, ok, reason := sessionCost(c.snapshot, c.rec)
		if c.want == "" {
			if ok || reason == "" {
				t.Fatalf("%s: priced %v", c.name, cost)
			}
			continue
		}
		if !ok || cost.String() != c.want {
			t.Fatalf("%s: cost = %v, %v, %s", c.name, cost, ok, reason)
		}
	}
	if sessionPriceProvider(sessionRecord{model: "gemini-3.8-flash", claude: true}) != "google" {
		t.Fatal("a Gemini model is priced as Google even when the call reports Claude")
	}
}

func TestSessionScanReadsWALWithoutTouchingLiveFiles(t *testing.T) {
	h := sessionNewTestHome(t)
	path := sessionWriteConversation(t, h.app, "live", sessionAppConversation(), true)
	before, err := os.Stat(path + "-wal")
	sessionMust(t, err)
	if before.Size() == 0 {
		t.Fatal("fixture rows are not in the WAL")
	}
	got, err := h.scanner(t).Scan(context.Background(), SessionScanOptions{RecentLimit: 1, Now: sessionT0.Add(72 * time.Hour)})
	sessionMust(t, err)
	if got.SessionCount != 1 || got.Totals.TotalTokens != 3650 || got.RecentItems[0].Title != sessionUntitled {
		t.Fatalf("scan = %+v", got)
	}
	after, err := os.Stat(path + "-wal")
	sessionMust(t, err)
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("scan changed the live WAL")
	}
}

func TestSessionCacheReusesUnchangedDatabase(t *testing.T) {
	h := sessionNewTestHome(t)
	path := sessionWriteConversation(t, h.app, "conv-a", sessionAppConversation(), false)
	scanner := h.scanner(t)
	scanner.Cache = &SessionCache{}
	opts := SessionScanOptions{RecentLimit: 1, Now: sessionT0.Add(72 * time.Hour)}
	first, err := scanner.Scan(context.Background(), opts)
	sessionMust(t, err)
	info, err := os.Stat(path)
	sessionMust(t, err)
	garbage := make([]byte, info.Size())
	sessionMust(t, os.WriteFile(path, garbage, 0o600))
	sessionMust(t, os.Chtimes(path, info.ModTime(), info.ModTime()))
	cached, err := scanner.Scan(context.Background(), opts)
	sessionMust(t, err)
	if cached.Totals.TotalTokens != first.Totals.TotalTokens || cached.Unreadable != 0 {
		t.Fatalf("unchanged database was read again: %+v", cached.Totals)
	}
	sessionMust(t, os.Remove(path))
	conv := sessionAppConversation()
	conv.steps = conv.steps[:2]
	sessionWriteConversation(t, h.app, "conv-a", conv, false)
	changed, err := scanner.Scan(context.Background(), opts)
	sessionMust(t, err)
	if changed.Totals.TotalTokens != 1350 {
		t.Fatalf("changed database not re-read: %+v", changed.Totals)
	}
	sessionMust(t, os.Remove(path))
	if _, err := scanner.Scan(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if len(scanner.Cache.files) != 0 {
		t.Fatal("cache kept a database no scan listed")
	}
}

func TestSessionScanSpeed(t *testing.T) {
	h := sessionNewTestHome(t)
	sessionWriteConversation(t, h.app, "conv-a", sessionAppConversation(), false)
	sessionWriteSummaries(t, h.app, sessionTestSummary{id: "conv-a", title: "Alpha", modified: "2026-11-11 09:00:10+00:00"})
	got, err := h.scanner(t).ScanSpeed(context.Background(), sessionT0.Add(48*time.Hour))
	sessionMust(t, err)
	if len(got) != 1 || len(got[0].Samples) != 2 {
		t.Fatalf("speed = %+v", got)
	}
	first := got[0].Samples[0]
	if first.Model != "gemini-3.8-flash" || !first.HasTTFT || first.TTFT != 2*time.Second || first.OutputTokens != 50 || first.Decode != 500*time.Millisecond || !first.At.Equal(sessionT0.Add(5*time.Second)) {
		t.Fatalf("sample = %+v", first)
	}
	late, err := h.scanner(t).ScanSpeed(context.Background(), sessionT0.Add(30*24*time.Hour))
	sessionMust(t, err)
	if len(late) != 0 {
		t.Fatalf("old conversation in speed window: %+v", late)
	}
}

func TestSessionWorkspaceDrivePath(t *testing.T) {
	want := "/C:/Users/a b"
	if runtime.GOOS == "windows" {
		want = `C:\Users\a b`
	}
	if got := sessionWorkspace(`["file:///C:/Users/a%20b"]`); got != want {
		t.Fatalf("workspace = %q, want %q", got, want)
	}
}

func TestSessionScanDiscoversT3ACPRootsAndHeliumPricing(t *testing.T) {
	userHome := t.TempDir()
	geminiHome := filepath.Join(userHome, ".gemini")
	acpRoot := filepath.Join(userHome, ".t3", "userdata", "providers", "antigravity", "hash-1", "antigravity-acp")

	conv := sessionTestConversation{
		steps: []sessionTestStep{
			{kind: 14, at: sessionT0},
			{kind: 15, at: sessionT0.Add(3 * time.Second), usage: &sessionTestUsage{input: 100_000, cacheRead: 900_000, response: 10_000}},
		},
		gens: []sessionTestGen{
			{model: "gemini-4-helium", lastStep: 0, usage: &sessionTestUsage{input: 100_000, cacheRead: 900_000, response: 10_000}, ttft: time.Second, stream: 2 * time.Second},
		},
	}
	sessionWriteConversation(t, acpRoot, "acp-conv-1", conv, false)
	sessionWriteSummaries(t, acpRoot, sessionTestSummary{id: "acp-conv-1", title: "ACP Task", workspace: "/work/acp", steps: 2, modified: "2026-11-10 10:00:05+00:00"})

	d := func(s string) *decimal.Decimal { v := decimal.MustParse(s); return &v }
	snap, err := pricing.NewSnapshot([]pricing.Model{
		{ProviderID: "google", ID: "gemini-helium", Rate: pricing.Rate{
			Input: d("1.5"), Output: d("7.5"), CacheRead: d("0.075"),
		}},
	})
	sessionMust(t, err)

	scanner := SessionScanner{
		GeminiHome:      geminiHome,
		Home:            userHome,
		Location:        time.UTC,
		PricingSnapshot: func() pricing.Snapshot { return snap },
	}
	if got := scanner.SessionClientOf(acpRoot); got != SessionClientACP {
		t.Fatalf("SessionClientOf(acpRoot) = %q, want %q", got, SessionClientACP)
	}

	win := usage.Window{Start: time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)}
	summary, err := scanner.Scan(context.Background(), SessionScanOptions{RecentLimit: 5, SessionLimit: 10, CostWindow: win, Now: sessionT0.Add(time.Hour)})
	sessionMust(t, err)
	// Cost = (100k*1.5 + 900k*0.075 + 10k*7.5)/1e6 = (150000 + 67500 + 75000)/1e6 = 0.2925
	if summary.Totals.EstimatedUSD == nil || summary.Totals.EstimatedUSD.String() != "0.2925" {
		t.Fatalf("ACP EstimatedUSD = %v, want 0.2925 (totals=%+v)", summary.Totals.EstimatedUSD, summary.Totals)
	}
	if len(summary.CostSummary.ClientRows) != 1 || summary.CostSummary.ClientRows[0].Name != SessionClientACP {
		t.Fatalf("ClientRows = %+v", summary.CostSummary.ClientRows)
	}

	cache, err := scanner.ScanCache(context.Background(), win, sessionT0.Add(time.Hour))
	sessionMust(t, err)
	if cache.Totals.InputTokens != 1_000_000 || cache.Totals.CachedInputTokens != 900_000 {
		t.Fatalf("ACP cache totals = %+v", cache.Totals)
	}

	sp, err := scanner.ScanSpeed(context.Background(), sessionT0.Add(time.Hour))
	sessionMust(t, err)
	if len(sp) != 1 || sp[0].ID != "acp-conv-1" || len(sp[0].Samples) != 1 {
		t.Fatalf("ACP speed = %+v", sp)
	}
}

func TestSessionACPRoots(t *testing.T) {
	h := sessionNewTestHome(t)
	userHome := filepath.Dir(h.home)
	sessionWriteConversation(t, h.app, "conv-a", sessionAppConversation(), false)
	profile := func(t3, name string) string {
		return filepath.Join(t3, "userdata", "providers", "antigravity", name, "antigravity-acp")
	}
	own := filepath.Join(h.home, "antigravity-acp")
	defaultT3 := profile(filepath.Join(userHome, ".t3"), "p1")
	customT3 := profile(filepath.Join(userHome, "custom"), "p2")
	for i, root := range []string{own, defaultT3, customT3} {
		sessionWriteConversation(t, root, "conv-"+strconv.Itoa(i), sessionAppConversation(), false)
	}
	scanner := h.scanner(t)
	scanner.Home = userHome
	want := []string{h.app, h.cli, own, defaultT3}
	for custom, extra := range map[string][]string{
		"": nil, "relative": nil, filepath.Join(userHome, ".t3"): nil,
		filepath.Join(userHome, "custom"): {customT3}, " ~/custom ": {customT3},
	} {
		scanner.T3Home = custom
		if got := scanner.SessionRoots(); !slices.Equal(got, append(slices.Clone(want), extra...)) {
			t.Fatalf("T3Home %q: roots = %v", custom, got)
		}
	}

	scanner.T3Home = ""
	total := func() (int, int) {
		t.Helper()
		summary, err := scanner.Scan(context.Background(), DefaultSessionScanOptions(sessionT0.AddDate(0, 0, 5)))
		sessionMust(t, err)
		return summary.SessionCount, summary.Unreadable
	}
	// A conversations path that is no folder cannot be listed. Windows
	// reports it as missing, like a client without conversations.
	wantUnreadable := 1
	if runtime.GOOS == "windows" {
		wantUnreadable = 0
	}
	broken := profile(filepath.Join(userHome, ".t3"), "p3")
	sessionWriteFile(t, filepath.Join(broken, "conversations"))
	if count, unreadable := total(); count != 3 || unreadable != wantUnreadable {
		t.Fatalf("broken ACP root: %d sessions, %d unreadable", count, unreadable)
	}
	sessionMust(t, os.RemoveAll(filepath.Dir(broken)))

	linked := profile(filepath.Join(userHome, ".t3"), "p4")
	sessionMust(t, os.MkdirAll(linked, 0o700))
	if err := os.Symlink(filepath.Join(h.app, "conversations"), filepath.Join(linked, "conversations")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if count, unreadable := total(); count != 3 || unreadable != 0 {
		t.Fatalf("linked ACP root: %d sessions, %d unreadable", count, unreadable)
	}
}

func TestSessionLookupCatalogNames(t *testing.T) {
	var models []pricing.Model
	for _, id := range []string{"gemini-helium", "gemini-flash-latest", "gemini-3.8-pro", "gemini-4-neon"} {
		models = append(models, pricing.Model{ProviderID: "google", ID: id, Rate: pricing.Rate{Input: sessionDec("1")}})
	}
	snapshot, err := pricing.NewSnapshot(models)
	sessionMust(t, err)
	for model, want := range map[string]string{
		"gemini-4-helium": "gemini-helium", "Gemini-4-Helium-High": "gemini-helium",
		"gemini-3-8-pro-max": "gemini-3.8-pro", "gemini-4-neon-xhigh": "gemini-4-neon",
		// Another model's price must not stand in for an unknown one's.
		"gemini-4-flash-latest": "", "gemini-4-argon": "",
	} {
		got, ok := sessionLookup(snapshot, "google", model)
		if ok != (want != "") || got.ID != want {
			t.Errorf("%s = %q %t, want %q", model, got.ID, ok, want)
		}
	}
}
