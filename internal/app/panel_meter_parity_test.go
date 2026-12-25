package app

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/licoy/quosparr/internal/grok"
	"github.com/licoy/quosparr/internal/l10n"
	"github.com/licoy/quosparr/internal/runway"
	"github.com/licoy/quosparr/internal/store"
)

func TestPanelParityQuotaShowsProjectionAndLocalizesLiveReset(t *testing.T) {
	l := l10n.New(l10n.SimplifiedChinese)
	m := runway.Meter{Title: "fixture", RemainingPercent: 70, UsedPercent: 30, ResetText: "stale English duration", ResetsAt: time.Now().Add(time.Hour), Projection: &runway.BurnProjection{ProjectedUsedPercentAtReset: 75}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { meterRows(c, l, []runway.Meter{m}, false, false, quotaView{}) })
	}, 368, 200)
	if !tt.HasText(l.Text(l10n.KeyProjectedAtReset)+" 25%") || tt.HasText("stale English duration") || !tt.HasText(l.Text(l10n.KeyNextResetIn)) {
		t.Fatalf("quota projection or live localized reset omitted; texts %q", tt.Texts())
	}
}

// The projection uses the unit of the row's percentage: 35% used after 119 of
// 168 hours projects 49% used, which is 51% left and never above the 65% left.
func TestQuotaProjectionFollowsDisplayMode(t *testing.T) {
	l := l10n.New(l10n.SimplifiedChinese)
	now := time.Now()
	m := runway.NewMeter("weekly", runway.MeterWindow{UsedPercent: 35, WindowMinutes: runway.WeeklyMinutes, ResetsAt: now.Add(49 * time.Hour)}, now, nil, runway.SourceStandard)
	for mode, want := range map[store.QuotaDisplayMode][2]string{
		store.QuotaDisplayRemaining: {"65% " + l.Text(l10n.KeyLeft), "51%"},
		store.QuotaDisplayUsed:      {"35% " + l.Text(l10n.KeyUsed), "49%"},
	} {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Children(func() { meterRows(c, l, []runway.Meter{m}, false, true, quotaView{mode: mode}) })
		}, 368, 200)
		if !tt.HasText(want[0]) || !tt.HasText(l.Text(l10n.KeyProjectedAtReset)+" "+want[1]) {
			t.Errorf("mode %q: want %q; texts %q", mode, want, tt.Texts())
		}
	}
}

func TestPanelParityQuotaDrawsThresholdMarkers(t *testing.T) {
	m := runway.Meter{RemainingPercent: 70, UsedPercent: 30}
	render := func() []byte {
		tt := ui.NewTester(func(c *ui.Context) { quotaBar(c, m) }, 368, 20)
		return append([]byte(nil), tt.Image().Pix...)
	}
	plain := render()
	m.MarkerPercents = []int{25, 50, 75}
	if bytes.Equal(plain, render()) {
		t.Fatal("threshold markers did not change the actual quota bar image")
	}
}

func TestQuotaResetLineSwitchesFormatOnClick(t *testing.T) {
	l := l10n.New(l10n.SimplifiedChinese)
	now := time.Now()
	m := runway.Meter{Title: "fixture", RemainingPercent: 57, UsedPercent: 43, ResetsAt: now.Add(6*24*time.Hour + 3*time.Hour)}
	format := store.ResetTimeRelative
	st := &panelState{setResetTimeFormat: func(f store.ResetTimeFormat) { format = f }}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { meterRows(c, l, []runway.Meter{m}, false, true, quotaView{reset: st.resetSwitch(format)}) })
	}, 368, 200)
	exact := l.Text(l10n.KeyNextResetIn) + runway.ResetExactTime(m.ResetsAt, now, l10n.SimplifiedChinese, nil)
	if tt.HasText(exact) || !tt.HasText(l.Text(l10n.KeyNextResetIn)) {
		t.Fatalf("relative reset expected; texts %q", tt.Texts())
	}
	label := resetText(l, m.ResetsAt, time.Now(), store.ResetTimeRelative)
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v; texts %q", label, err, tt.Texts())
	}
	tt.Frame()
	if format != store.ResetTimeExact || !tt.HasText(exact) {
		t.Fatalf("format %q after click; texts %q", format, tt.Texts())
	}
	if err := tt.Click(exact); err != nil {
		t.Fatal(err)
	}
	if format != store.ResetTimeRelative {
		t.Fatalf("second click left format %q", format)
	}
}

func TestQuotaBarZeroPercentLeavesTrackEmpty(t *testing.T) {
	emptyTrack := func(height float32, track func(*ui.Theme) ui.Color) []byte {
		tt := ui.NewTester(func(c *ui.Context) {
			applyTheme(c)
			ui.Box(c).Height(height).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(r, track(c.Theme()), r.H/2)
			})
		}, 200, 12)
		return append([]byte(nil), tt.Image().Pix...)
	}
	renderQuota := func(m runway.Meter, mode store.QuotaDisplayMode) []byte {
		tt := ui.NewTester(func(c *ui.Context) {
			applyTheme(c)
			quotaBarMode(c, m, mode)
		}, 200, 12)
		return append([]byte(nil), tt.Image().Pix...)
	}
	renderShare := func(m runway.Meter) []byte {
		tt := ui.NewTester(func(c *ui.Context) {
			applyTheme(c)
			usedBar(c, m)
		}, 200, 12)
		return append([]byte(nil), tt.Image().Pix...)
	}
	quotaEmpty := emptyTrack(quotaBarHeight, surfaceSunken)
	if !bytes.Equal(quotaEmpty, renderQuota(runway.Meter{RemainingPercent: 0, UsedPercent: 100, Health: runway.HealthRed}, store.QuotaDisplayRemaining)) {
		t.Fatal("0% remaining quota bar drew a filled stub")
	}
	if !bytes.Equal(quotaEmpty, renderQuota(runway.Meter{RemainingPercent: 100, UsedPercent: 0, Health: runway.HealthGreen}, store.QuotaDisplayUsed)) {
		t.Fatal("0% used quota bar drew a filled stub")
	}
	if bytes.Equal(quotaEmpty, renderQuota(runway.Meter{RemainingPercent: 99, UsedPercent: 1, Health: runway.HealthGreen}, store.QuotaDisplayUsed)) {
		t.Fatal("1% used quota bar did not draw any fill")
	}
	shareEmpty := emptyTrack(max(3, quotaBarHeight-1), func(t *ui.Theme) ui.Color { return mono(t, 0.065, 0.095) })
	if !bytes.Equal(shareEmpty, renderShare(runway.Meter{RemainingPercent: 100, UsedPercent: 0, Health: runway.HealthGreen, Kind: runway.MeterUsageShare})) {
		t.Fatal("0% usage share bar drew a filled stub")
	}
	if bytes.Equal(shareEmpty, renderShare(runway.Meter{RemainingPercent: 99, UsedPercent: 1, Health: runway.HealthGreen, Kind: runway.MeterUsageShare})) {
		t.Fatal("1% usage share bar did not draw any fill")
	}
}

func TestGrokUsageShareUsesNonAlertColorDistinctFromQuotaHealth(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, health := range []runway.Health{runway.HealthGreen, runway.HealthYellow, runway.HealthRed} {
			var quotaColor, shareColor ui.Color
			tt := ui.NewTester(func(c *ui.Context) {
				applyTheme(c)
				quotaColor = healthFill(c.Theme(), health)
				shareColor = usageShareFill(c.Theme())
			}, 40, 20)
			tt.SetDark(dark)
			if quotaColor == shareColor {
				t.Fatalf("dark=%v health=%v collided with usage share color %v", dark, health, shareColor)
			}
		}
	}
	// Verify rendered pixels of a 50% green quota bar differ from a 50% blue usage share bar.
	render := func(draw func(*ui.Context)) []byte {
		tt := ui.NewTester(func(c *ui.Context) {
			applyTheme(c)
			draw(c)
		}, 200, 12)
		return append([]byte(nil), tt.Image().Pix...)
	}
	m := runway.Meter{RemainingPercent: 50, UsedPercent: 50, Health: runway.HealthGreen}
	quotaPix := render(func(c *ui.Context) { quotaBarMode(c, m, store.QuotaDisplayUsed) })
	sharePix := render(func(c *ui.Context) { usedBar(c, m) })
	if bytes.Equal(quotaPix, sharePix) {
		t.Fatal("usage share bar rendered identically to a quota health bar")
	}
}

func TestPanelQuotaDisplayModeAndIndependentWindowsAcrossProviders(t *testing.T) {
	l := l10n.New(l10n.English)
	now := time.Now()
	short, long := now.Add(2*time.Hour), now.Add(4*24*time.Hour)
	snap := panelFixture()
	snap.Codex.Meters = []runway.Meter{
		runway.NewMeter("5-hour", runway.MeterWindow{UsedPercent: 30, WindowMinutes: runway.FiveHourMinutes, ResetsAt: short}, now, runway.DefaultMarkers(), runway.SourceStandard),
		runway.NewMeter("Weekly", runway.MeterWindow{UsedPercent: 60, WindowMinutes: runway.WeeklyMinutes, ResetsAt: long}, now, runway.DefaultMarkers(), runway.SourceStandard),
	}
	snap.Claude = runway.ClaudeState{
		Availability: runway.ClaudeReady,
		Meters: []runway.Meter{
			runway.NewMeter("5-hour", runway.MeterWindow{UsedPercent: 25, WindowMinutes: runway.FiveHourMinutes, ResetsAt: short}, now, runway.DefaultMarkers(), runway.SourceStandard),
			runway.NewMeter("Weekly", runway.MeterWindow{UsedPercent: 65, WindowMinutes: runway.WeeklyMinutes, ResetsAt: long}, now, runway.DefaultMarkers(), runway.SourceStandard),
		},
	}
	snap.Gemini = runway.GeminiState{
		Availability: runway.GeminiReady,
		Meters: []runway.Meter{
			runway.NewMeter("Gemini · 5-hour", runway.MeterWindow{UsedPercent: 20, WindowMinutes: runway.FiveHourMinutes, ResetsAt: short}, now, runway.DefaultMarkers(), runway.SourceStandard),
			runway.NewMeter("Gemini · Weekly", runway.MeterWindow{UsedPercent: 55, WindowMinutes: runway.WeeklyMinutes, ResetsAt: long}, now, runway.DefaultMarkers(), runway.SourceStandard),
		},
	}
	grokSnap := grok.BillingSnapshot{
		Source:               grok.BillingSourceCurrent,
		IncludedUsagePercent: 18,
		UpdatedAt:            now,
		Period:               &grok.BillingPeriod{Kind: grok.BillingWeekly, ResetsAt: &long},
		ProductUsage: []grok.BillingProductUsage{
			{Product: "GrokBuild", UsagePercent: 12},
			{Product: "Cursor", UsagePercent: 6},
		},
	}
	snap.Grok = runway.GrokState{
		Availability: runway.GrokReady,
		Plan:         "SuperGrok",
		Meters:       grokMeters(l, grokSnap, now),
		Detail:       &grokSnap,
	}

	// Claude and Gemini secondary windows are independent pools: in remaining mode
	// both windows show "% left" and their own reset lines (not indented "% used").
	for _, tc := range []struct {
		provider store.Provider
		wantLeft []string
		wantUsed []string
	}{
		{store.ProviderCodex, []string{"70% left", "40% left"}, []string{"30% used", "60% used"}},
		{store.ProviderClaude, []string{"75% left", "35% left"}, []string{"25% used", "65% used"}},
		{store.ProviderGemini, []string{"80% left", "45% left"}, []string{"20% used", "55% used"}},
	} {
		t.Run(string(tc.provider), func(t *testing.T) {
			a, tt := newPanel(t, func(p *store.Preferences) {
				p.SelectedProvider = tc.provider
				p.QuotaResetTimeFormat = store.ResetTimeExact
			}, snap, PanelActions{})
			for _, want := range tc.wantLeft {
				if !hasExact(tt, want) {
					t.Fatalf("remaining mode missing %q; texts %q", want, tt.Texts())
				}
			}
			for _, unwanted := range tc.wantUsed {
				if hasExact(tt, unwanted) {
					t.Fatalf("remaining mode unexpectedly showed %q; texts %q", unwanted, tt.Texts())
				}
			}
			for _, resetAt := range []time.Time{short, long} {
				wantReset := resetText(a.L(), resetAt, now, store.ResetTimeExact)
				if !hasExact(tt, wantReset) {
					t.Fatalf("missing per-window reset %q; texts %q", wantReset, tt.Texts())
				}
			}

			a.settings.SetQuotaDisplayMode(store.QuotaDisplayUsed)
			tt.Frame()
			for _, want := range tc.wantUsed {
				if !hasExact(tt, want) {
					t.Fatalf("used mode missing %q; texts %q", want, tt.Texts())
				}
			}
			for _, unwanted := range tc.wantLeft {
				if hasExact(tt, unwanted) {
					t.Fatalf("used mode still showed %q; texts %q", unwanted, tt.Texts())
				}
			}
		})
	}

	// Grok groups per-product usage under "Product usage" and keeps them as "% used"
	// regardless of whether the overall included quota shows remaining or used.
	t.Run("grok", func(t *testing.T) {
		a, tt := newPanel(t, func(p *store.Preferences) {
			p.SelectedProvider = store.ProviderGrok
		}, snap, PanelActions{})
		for _, want := range []string{"82% left", l.Text(l10n.KeyGrokProductUsage), "Grok Build", "12% used", "Cursor", "6% used"} {
			if !hasExact(tt, want) {
				t.Fatalf("grok remaining mode missing %q; texts %q", want, tt.Texts())
			}
		}
		if hasExact(tt, "88% left") || hasExact(tt, "94% left") {
			t.Fatalf("grok product share became remaining: %q", tt.Texts())
		}

		a.settings.SetQuotaDisplayMode(store.QuotaDisplayUsed)
		tt.Frame()
		for _, want := range []string{"18% used", l.Text(l10n.KeyGrokProductUsage), "12% used", "6% used"} {
			if !hasExact(tt, want) {
				t.Fatalf("grok used mode missing %q; texts %q", want, tt.Texts())
			}
		}
		if hasExact(tt, "82% left") {
			t.Fatalf("grok overall quota did not switch to used: %q", tt.Texts())
		}
	})
}

func TestStripBarFollowsQuotaDisplayModeExceptBalance(t *testing.T) {
	render := func(m runway.Meter, mode store.QuotaDisplayMode) []byte {
		tt := ui.NewTester(func(c *ui.Context) {
			applyTheme(c)
			stripBar(c, m, true, true, mode)
		}, 120, 10)
		return append([]byte(nil), tt.Image().Pix...)
	}
	quota := runway.Meter{RemainingPercent: 80, UsedPercent: 20, Health: runway.HealthGreen}
	if bytes.Equal(render(quota, store.QuotaDisplayRemaining), render(quota, store.QuotaDisplayUsed)) {
		t.Fatal("stripBar ignored QuotaDisplayUsed for a quota meter")
	}
	balance := runway.Meter{RemainingPercent: 80, UsedPercent: 20, Health: runway.HealthGreen, Balance: true}
	if !bytes.Equal(render(balance, store.QuotaDisplayRemaining), render(balance, store.QuotaDisplayUsed)) {
		t.Fatal("stripBar inverted an API balance meter in QuotaDisplayUsed mode")
	}
}
