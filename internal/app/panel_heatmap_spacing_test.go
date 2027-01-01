package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/licoy/quosparr/internal/l10n"
	"github.com/licoy/quosparr/internal/store"
	"github.com/licoy/quosparr/internal/usage"
)

func TestPanelHeatmapSpansYearOnJanuaryFirst(t *testing.T) {
	l := l10n.New(l10n.English)
	for _, year := range []int{2027, 2028} { // 53 and 54 week columns
		heat := panelFixture().Codex.Heatmap
		heat.CalculatedAt = time.Date(year, 1, 1, 12, 0, 0, 0, time.UTC)
		today := heat.CalculatedAt.Format(time.DateOnly)
		heat.AllDevices = map[string]int64{today: 900}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Padding(16).Children(func() {
				panelChart(c, l, store.ChartStyleHeatmap, store.ProviderCodex, heat, false, &panelState{})
			})
		}, panelWidth, 160)
		cell, ok := tt.Find(today)
		if !ok {
			t.Fatalf("missing day %s", today)
		}
		// Find the last painted column on today's row, excluding the month labels.
		img := tt.Image()
		y := int(cell.Y + cell.H/2)
		right := panelWidth - 1
		for right > 0 && img.RGBAAt(right, y) == img.RGBAAt(0, y) {
			right--
		}
		if right < panelWidth-24 || right >= panelWidth-16 {
			t.Errorf("%s: heatmap ends at x=%d, want near the right inset", today, right)
			continue
		}
		tt.Move(float32(right)-2, float32(y))
		if tt.HasText(l.Text(l10n.KeyHeatmapAllDevices)) {
			t.Errorf("%s: future cell shows a usage tooltip", today)
		}
		tt.Move(cell.X+cell.W/2, cell.Y+cell.H/2)
		if !tt.HasText(heatTooltip(l, store.ProviderCodex, today, 900, 900, 0)) {
			t.Errorf("%s: missing usage tooltip", today)
		}
	}
}

func TestHeatmapHeightFollowsActualCells(t *testing.T) {
	heat := uiReviewSnapshot().Codex.Heatmap
	grid := usage.BuildHeatmap(usage.HeatmapInput{AllDevices: heat.AllDevices, Now: heat.CalculatedAt, FirstWeekday: heatmapWeekStart})
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			panelHeatmap(c, l10n.New(l10n.English), grid, store.ProviderCodex)
			ui.Text(c, "following section")
		})
	}, 400, 200)
	r, ok := tt.Find("following section")
	want := heatCellSize(368, len(grid.Weeks))*7 + heatSpacing*6 + heatLabelGap + heatLabelH
	if !ok || r.Y > want+1 {
		t.Fatalf("heatmap reserves unused vertical space: next=%v actual chart height=%v", r, want)
	}
}
