package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/licoy/quosparr/internal/codex"
	"github.com/licoy/quosparr/internal/gemini"
	"github.com/licoy/quosparr/internal/l10n"
	"github.com/licoy/quosparr/internal/runway"
	"github.com/licoy/quosparr/internal/store"
)

// geminiQuotaFixture is one Pro account with a 5-hour and a weekly Gemini
// window, an independent Argon week and a credit balance, read through
// the bridge like the live app.
func geminiQuotaFixture(t *testing.T, l l10n.Localizer, now time.Time) (codex.ManagedAccount, runway.GeminiState) {
	t.Helper()
	mod := geminiTestModule(t)
	short, long := now.Add(2*time.Hour), now.Add(4*24*time.Hour)
	snap := gemini.QuotaSnapshot{
		Tier: gemini.Tier{Kind: gemini.TierPro},
		Buckets: []gemini.QuotaBucket{
			{ID: "g5", Family: gemini.FamilyGemini, Window: gemini.WindowFiveHour, RemainingFraction: 0.51, ResetAt: &short},
			{ID: "gw", Family: gemini.FamilyGemini, Window: gemini.WindowWeekly, RemainingFraction: 0.39, ResetAt: &long},
			{ID: "gemini-argon-wtu-weekly", Family: gemini.FamilyArgon, Group: "Gemini 4 Argon", Window: gemini.WindowWeekly, RemainingFraction: 0.48, ResetAt: &long},
		},
		Credits:   []gemini.Credit{{Type: "GOOGLE_ONE_AI", Amount: 25}},
		UpdatedAt: now,
	}
	saveGeminiAccounts(t, mod, "one", gemini.ManagedAccount{
		ID: "one", Identity: gemini.Identity{Subject: "1", Email: "personal@example.com", Name: "Personal"}, LastQuotaAt: &now,
		CachedQuota: geminiSnapshotJSON(t, snap),
	})
	st := buildGeminiState(mod, l, geminiTestQuotaView(true))
	if len(st.Accounts.Sidebar) != 1 {
		t.Fatalf("sidebar: %+v", st.Accounts.Sidebar)
	}
	return st.Accounts.Sidebar[0], st
}

func TestGeminiAccountRowsShowQuotaAndControls(t *testing.T) {
	for _, lang := range []store.Language{store.LanguageEnglish, store.LanguageSimplifiedChinese, store.LanguageTraditionalChinese, store.LanguageFrench, store.LanguageRussian, store.LanguageJapanese, store.LanguageKorean} {
		for _, panel := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/panel=%t", lang, panel), func(t *testing.T) {
				u := cardSettingsUI(t, lang)
				l := u.L()
				a, _ := newPanel(t, nil, runway.Snapshot{}, PanelActions{})
				var acc codex.ManagedAccount
				var st runway.GeminiState
				var rt *liveApp
				width := settingsMinWidth - settingsSidebarWidth
				if panel {
					width = 320
				}
				tt := ui.NewTester(func(c *ui.Context) {
					applyTheme(c)
					if acc.ID == "" {
						acc, st = geminiQuotaFixture(t, l, c.Now())
						p := store.DefaultPreferences()
						p.ShowsQuotaEstimateSummary = false
						svc := runway.New(runway.Options{Preferences: p, Now: c.Now, Gemini: &geminiBridge{state: st}})
						svc.SetPreferences(p)
						t.Cleanup(svc.Close)
						rt = &liveApp{svc: svc}
					}
					ui.Column(c).Fill().Padding(16).Children(func() {
						if panel {
							a.geminiAccountCard(c, l, store.DefaultPreferences(), runway.Snapshot{Gemini: st}, acc, AccountActions{})
							return
						}
						renderGeminiAccountRow(c, u, &accountForm{}, rt, acc, rowPlace{}, "one", false)
					})
				}, width, 700)
				for _, want := range []string{"51% " + l.Text(l10n.KeyLeft), "39% " + l.Text(l10n.KeyLeft), "48% " + l.Text(l10n.KeyLeft), "Gemini 4 Argon · " + l.Text(l10n.KeyWeeklyUsage), "25", l.Text(l10n.KeyRefresh)} {
					if !hasExact(tt, want) {
						t.Fatalf("missing %q in %q", want, tt.Texts())
					}
				}
				if !panel {
					if !tt.HasText(accountQuotaUpdatedText(l, tt.Now())) {
						t.Fatalf("missing header updated time: %q", tt.Texts())
					}
					if _, ok := tt.Find(l.Text(l10n.KeyGeminiCurrentAccountCannotDelete)); !ok {
						t.Fatalf("the current account must explain why it cannot be removed: %q", tt.Texts())
					}
				}
				for _, s := range tt.Texts() {
					if r, _ := tt.Find(s); r.X < 0 || r.X+r.W > float32(width)+0.5 {
						t.Fatalf("%q exceeds width %d: %v", s, width, r)
					}
				}
			})
		}
	}
}

func TestGeminiAccountRowRefreshWithAutomaticReadsOff(t *testing.T) {
	e := newEnv(t, nil)
	if err := e.s.Load(); err != nil {
		t.Fatal(err)
	}
	e.s.SetGeminiQuotaEnabled(false)
	e.s.SetGeminiQuotaCredentialFallback(true)
	e.settle()
	u := newSettingsUI(e.s, SettingsOptions{})
	f := &accountForm{kind: accountKindGemini}
	mod := geminiTestModule(t)
	mod.RunningProcessIDs = func(context.Context) ([]int, error) {
		t.Error("quota refresh inspected running processes")
		return nil, nil
	}
	mod.Quota = func(context.Context, string) (gemini.QuotaSnapshot, error) {
		return gemini.QuotaSnapshot{UpdatedAt: time.Now()}, nil
	}
	data, err := gemini.NewCredential("fixture", "", "", time.Now().Add(time.Hour)).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	account, err := mod.Store.Upsert(data, gemini.Identity{Subject: "fixture"}, gemini.UpsertOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rt := &liveApp{
		geminiMod: mod,
		geminiB:   newGeminiBridge(mod, t.TempDir(), e.s.Prefs(), nil),
		svc:       runway.New(runway.Options{Preferences: e.s.Prefs()}),
	}
	t.Cleanup(rt.svc.Close)
	acc := codex.ManagedAccount{ID: account.ID, DisplayName: "Fixture"}
	tt := ui.NewTester(func(c *ui.Context) {
		applyTheme(c)
		ui.Column(c).Fill().Children(func() { renderGeminiAccountRow(c, u, f, rt, acc, rowPlace{}, "", false) })
	}, 640, 320)
	if err := tt.Click(u.L().Text(l10n.KeyRefresh)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		e.q.drain()
		return len(f.refreshing) == 0
	})
	if u.noticeOpen {
		t.Fatalf("refresh did not complete successfully: %q", u.notice)
	}
	idx, err := mod.Store.LoadIndex()
	if err != nil {
		t.Fatal(err)
	}
	if refreshed, ok := idx.Account(acc.ID); !ok || len(refreshed.CachedQuota) == 0 {
		t.Fatal("clicking refresh did not save the account quota")
	}
}

func TestGeminiQuotaSettingsShowCLIAndSeparateAutomaticReads(t *testing.T) {
	e := newEnv(t, nil)
	if err := e.s.Load(); err != nil {
		t.Fatal(err)
	}
	e.s.SetLanguage(store.LanguageEnglish)
	e.settle()
	u := newSettingsUI(e.s, SettingsOptions{})
	l := u.L()
	f := &accountForm{kind: accountKindGemini}
	const width = 640
	var path string
	tt := ui.NewTester(func(c *ui.Context) {
		applyTheme(c)
		ui.Column(c).Fill().Padding(16).Children(func() { geminiQuotaToggles(c, u, f, path) })
	}, width, 340)
	automatic, autoHint := l.Text(l10n.KeyGeminiQuotaReads), l.Text(l10n.KeyGeminiQuotaReadsHint)
	fallback, riskHint := l.Text(l10n.KeyGeminiQuotaCredentialFallback), l.Text(l10n.KeyGeminiQuotaCredentialFallbackHint)
	missing := l.Text(l10n.KeyGeminiQuotaAGYMissing)
	if e.s.Prefs().GeminiQuotaCredentialFallback {
		t.Fatal("credential quota requests must be off by default")
	}
	assertHintUnder := func(label, hint string) {
		t.Helper()
		first, labelOK := tt.Find(label)
		second, hintOK := tt.Find(hint)
		if !labelOK || !hintOK || second.Y < first.Y+first.H || first.X != second.X {
			t.Fatalf("%q should appear under %q, got %q", hint, label, tt.Texts())
		}
	}
	assertHintUnder(automatic, autoHint)
	assertHintUnder(fallback, riskHint)
	assertHintUnder(riskHint, missing)
	path = "/test/bin/agy"
	tt.Frame()
	detected := l.Textf(l10n.KeyGeminiQuotaAGYDetected, path)
	assertHintUnder(riskHint, detected)
	if hasExact(tt, missing) {
		t.Fatal("the missing status remained after agy was detected")
	}
	first, _ := tt.Find(automatic)
	last, _ := tt.Find(autoHint)
	tt.ClickAt(width-46, (first.Y+last.Y+last.H)/2)
	if e.s.Prefs().GeminiQuotaEnabled || e.s.Prefs().GeminiQuotaCredentialFallback {
		t.Fatal("the automatic switch did not toggle independently")
	}
	e.settle()
}
