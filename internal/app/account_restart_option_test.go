package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/licoy/quosparr/internal/l10n"
)

func TestCodexRestartOptionExplainsUnsupportedPlatform(t *testing.T) {
	for _, language := range l10n.Languages() {
		for _, supported := range []bool{true, false} {
			l, restart := l10n.New(language), false
			tt := ui.NewTester(func(c *ui.Context) {
				applyTheme(c)
				ui.Column(c).Fill().Padding(14).Gap(10).Children(func() {
					codexRestartOption(c, l, supported, &restart, false)
				})
			}, 420, 240)
			if tt.HasText(l.CodexRuntime("restart")) != supported || tt.HasText(l.CodexRuntime("restart_hint")) != supported {
				t.Errorf("%s supported=%v: restart choice shown wrongly", language, supported)
			}
			if tt.HasText(l.CodexRuntime("restart_unsupported")) == supported {
				t.Errorf("%s supported=%v: manual restart note shown wrongly", language, supported)
			}
			if !supported {
				continue
			}
			if err := tt.Click(l.CodexRuntime("restart")); err != nil {
				t.Fatal(err)
			}
			if !restart {
				t.Errorf("%s: the restart choice did not respond", language)
			}
		}
	}
}

func TestCodexSwitchDialogRestartOptionMatchesPlatform(t *testing.T) {
	e := newEnv(t, nil)
	u := newSettingsUI(e.s, SettingsOptions{})
	l := u.L()
	f := &accountForm{mode: "switch", switchName: "Synthetic"}
	tt := ui.NewTester(func(c *ui.Context) {
		applyTheme(c)
		ui.Column(c).Fill().Padding(14).Gap(10).Children(func() { accountEditorFields(c, u, f) })
	}, 480, 400)
	if tt.HasText(l.CodexRuntime("restart")) != codexRestartSupported || tt.HasText(l.CodexRuntime("restart_unsupported")) == codexRestartSupported {
		t.Fatal("the switch dialog does not match the platform's restart support")
	}
}
