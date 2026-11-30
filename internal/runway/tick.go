package runway

import (
	"context"
	"strings"
	"time"

	"github.com/licoy/quosparr/internal/store"
	"github.com/licoy/quosparr/internal/usage"
)

// Tick is the once-a-second heartbeat (the tick loop calls it; tests drive it
// with a fake clock). It refreshes countdown texts and starts the refreshes
// that are due: a passed quota reset, the refresh interval, the widget
// interval and the reset-today feed.
func (s *Service) Tick(now time.Time) {
	s.mu.Lock()
	snap := s.buildLocked(now)
	if key := tickKey(snap); key != s.lastTickKey {
		s.lastTickKey = key
		s.publishSnapLocked(snap)
	}
	hasWidgets := s.widgetReqs != 0 && s.opts.WidgetSink != nil
	refreshWidgets := hasWidgets && s.widgetSchedule.IsDue(now)
	// Section refreshes never hold the schedule back; only a full refresh
	// already running does.
	idle := !s.allBusy
	start := false
	if reset := s.nextDueResetLocked(s.lastReset, now); !reset.IsZero() && idle {
		s.lastReset = reset
		start = true
	} else if (s.schedule.IsDue(now) || refreshWidgets) && idle {
		start = true
	}
	var geminiCtx context.Context
	if !start {
		geminiCtx = s.beginGeminiScheduledLocked(s.root, now, false)
	}
	resetTodayDue := false
	if s.opts.ResetToday != nil && s.resetTodayWantedLocked() {
		interval := time.Duration(s.prefs.RateLimitResetTodayRefreshIntervalSeconds) * time.Second
		last := s.opts.ResetToday.LastFetch()
		resetTodayDue = last.IsZero() || now.Sub(last) >= interval
	}
	geminiResetDue := false
	if s.opts.GeminiResetToday != nil && s.geminiResetTodayWantedLocked() {
		interval := time.Duration(s.prefs.RateLimitResetTodayRefreshIntervalSeconds) * time.Second
		last := s.opts.GeminiResetToday.LastFetch()
		geminiResetDue = last.IsZero() || now.Sub(last) >= interval
	}
	s.mu.Unlock()

	if start {
		s.startFull(usage.RefreshIfChanged, refreshWidgets, fullBackground)
	} else if geminiCtx != nil {
		s.spawn(func() { _ = s.refreshGeminiScheduled(geminiCtx) })
	}
	if resetTodayDue {
		s.RefreshResetToday(false)
	}
	if geminiResetDue {
		s.RefreshGeminiResetToday(false)
	}
}

// tickKey is everything a tick can change in a snapshot: the countdown
// texts. Only a change republishes, so an idle app stays quiet.
func tickKey(s Snapshot) string {
	var b strings.Builder
	b.WriteString(s.Codex.StatusText)
	b.WriteByte(0)
	b.WriteString(s.Codex.CostSubtitle)
	b.WriteByte(0)
	b.WriteString(s.StatusBar.Tooltip)
	for _, comp := range s.StatusBar.Components {
		for _, c := range comp.Cells {
			b.WriteByte(0)
			b.WriteString(c.Percent + "|" + c.Countdown + "|" + c.BatteryText + "|" + c.MeterText)
		}
	}
	b.WriteByte(0)
	b.WriteString(s.ResetToday.Text)
	b.WriteByte(0)
	b.WriteString(s.GeminiResetToday.Text)
	return b.String()
}

// NextDueQuotaReset returns the earliest quota reset after `after` that passed
// at least a second ago, or the zero time. The other providers' panels use
// their first meter, or the 5-hour one when present.
func (s *Service) NextDueQuotaReset(after, now time.Time) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextDueResetLocked(after, now)
}

func (s *Service) nextDueResetLocked(after, now time.Time) time.Time {
	if p := s.prefs.SelectedProvider; p != store.ProviderCodex {
		var meters []Meter
		switch {
		case p == store.ProviderGrok && s.opts.Grok != nil:
			meters = s.opts.Grok.State(now).Meters
		case p == store.ProviderClaude && s.opts.Claude != nil:
			meters = s.opts.Claude.State(now).Meters
		case p == store.ProviderGemini && s.opts.Gemini != nil:
			meters = s.opts.Gemini.State(now).Meters
		}
		if len(meters) == 0 {
			return time.Time{}
		}
		r := meters[0].ResetsAt
		for _, m := range meters {
			if m.WindowMinutes == FiveHourMinutes && m.HasReset() {
				r = m.ResetsAt
				break
			}
		}
		if r.IsZero() || !r.After(after) || now.Sub(r) < time.Second {
			return time.Time{}
		}
		return r
	}
	if s.quota == nil {
		return time.Time{}
	}
	return s.quota.NextDueReset(after, now)
}
