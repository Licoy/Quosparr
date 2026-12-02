package app

import (
	"path/filepath"

	"github.com/egoist/mygo/ui"
	"github.com/licoy/quosparr/internal/codex"
	"github.com/licoy/quosparr/internal/gemini"
	"github.com/licoy/quosparr/internal/l10n"
	"github.com/licoy/quosparr/internal/runway"
	"github.com/licoy/quosparr/internal/store"
)

// renderGeminiAccounts is the Gemini tab of the settings accounts page.
func renderGeminiAccounts(c *ui.Context, u *settingsUI, f *accountForm, rt *liveApp) {
	l := u.L()
	view := rt.svc.Snapshot().Gemini.Accounts
	panelAccountStatus(c, l, view)
	var agyPath string
	if rt.geminiReady() {
		agyPath = rt.geminiMod.AGYQuotaPath()
	}
	geminiQuotaToggles(c, u, f, agyPath)
	rows := view.Sidebar
	folder := accountFolder{l.Text(l10n.KeyGeminiFolder), rt.geminiFolder()}
	accountToolbar(c, u, f, accountCountTitle(l, len(rows)), folder, func(m *ui.Menu) {
		if m.Item(l.Text(l10n.KeyAccountsAddOAuth)).Chosen() {
			u.startGeminiLogin(f, rt)
		}
		if m.Item(l.Text(l10n.KeyAccountsAddPaste)).Chosen() {
			f.mode = "paste"
		}
		if m.Item(l.Text(l10n.KeyAccountsAddFile)).Chosen() {
			u.previewAccountFiles(f, rt)
		}
		if m.Item(l.Text(l10n.KeyGeminiImportCurrent)).Chosen() {
			u.accountAct(f, "", func() string { return rt.importGeminiOfficial(l) })
		}
	}, func() string {
		f.selection = exportAccountSelection(rows)
		return ""
	}, func() string {
		return rt.geminiRefresh(l, gemini.RefreshTarget{Kind: gemini.RefreshAll})
	})
	accountEditor(c, u, f)
	accountSelectionEditor(c, u, f, rt)
	renderGeminiLogin(c, u, f)
	if len(rows) == 0 {
		ui.Text(c, l.Text(l10n.KeyGeminiAccountsEmpty)).FontSize(12).TextColor(c.Theme().TextMuted)
	}
	priv := u.s.Prefs().AccountPrivacyModeEnabled
	accountRows(c, len(rows), func(i int) {
		renderGeminiAccountRow(c, u, f, rt, rows[i], placeAt(i, len(rows)), view.ActiveID, priv)
	})
}

func geminiQuotaToggles(c *ui.Context, u *settingsUI, f *accountForm, agyPath string) {
	s, l := u.s, u.L()
	p := s.Prefs()
	disabled := s.ReadOnly() || f.busy
	settingsGroup(c, "", "", nil, func(row rowFunc) {
		auto := l.Text(l10n.KeyGeminiQuotaReads)
		row(auto, l.Text(l10n.KeyGeminiQuotaReadsHint), func() {
			if on, changed := toggle(c, "gemini-quota-reads", auto, p.GeminiQuotaEnabled, disabled); changed {
				s.SetGeminiQuotaEnabled(on)
			}
		})
		fallback := l.Text(l10n.KeyGeminiQuotaCredentialFallback)
		row(fallback, l.Text(l10n.KeyGeminiQuotaCredentialFallbackHint), func() {
			on, changed := toggle(c, "gemini-quota-credential-fallback", fallback, p.GeminiQuotaCredentialFallback, disabled)
			if changed {
				u.changeGeminiQuotaCredentialFallback(f, on)
			}
		}, func() {
			status, tone := l.Text(l10n.KeyGeminiQuotaAGYMissing), toneRed
			if agyPath != "" {
				status, tone = l.Textf(l10n.KeyGeminiQuotaAGYDetected, agyPath), toneGreen
			}
			ui.Text(c, status).FontSize(11).TextColor(resolveTag(c.Theme(), tone).foreground).MaxLines(2).Tooltip(status)
		})
	})
}

func (u *settingsUI) changeGeminiQuotaCredentialFallback(f *accountForm, on bool) {
	if !on {
		u.s.SetGeminiQuotaCredentialFallback(false)
		return
	}
	l := u.L()
	u.accountAct(f, "", func() string {
		confirmed, err := confirmDialog(l, l.Text(l10n.KeyGeminiQuotaCredentialFallbackConfirmTitle),
			l.Text(l10n.KeyGeminiQuotaCredentialFallbackConfirmMessage), "", l.Text(l10n.KeyGeminiQuotaCredentialFallbackConfirm))
		if err != nil {
			return accountFailure(l, l.Text(l10n.KeyStatusError), err)
		}
		if confirmed {
			u.post(func() { u.s.SetGeminiQuotaCredentialFallback(true) })
		}
		return ""
	})
}

// geminiFolder holds the official Antigravity login files; "" without a store.
func (rt *liveApp) geminiFolder() string {
	if !rt.geminiReady() || rt.geminiMod.Store.Official == nil || len(rt.geminiMod.Store.Official.Files) == 0 {
		return ""
	}
	return filepath.Dir(rt.geminiMod.Store.Official.Files[0])
}

func renderGeminiAccountRow(c *ui.Context, u *settingsUI, f *accountForm, rt *liveApp, acc codex.ManagedAccount, place rowPlace, current string, priv bool) {
	l := u.L()
	name := maskAccount(priv, acc.ResolvedDisplayName())
	var quota *runway.GeminiAccountQuota
	if rt != nil {
		if q, ok := rt.svc.Snapshot().Gemini.AccountQuotas[acc.ID]; ok {
			quota = &q
		}
	}
	accountSettingsRow(c, l, accountIdentityView{account: acc, current: acc.ID == current, privacy: priv, provider: store.ProviderGemini, geminiQuota: quota, quota: quotaOptionsFor(u.s.Prefs(), false)}, func() {
		if accountRefreshButton(c, l, f, acc.ID, !rt.geminiReady()).Clicked() {
			id := acc.ID
			u.accountRefresh(f, id, func() string {
				return rt.geminiRefresh(l, gemini.RefreshTarget{Kind: gemini.RefreshAccount, ID: id})
			})
		}
		accountRowActions(c, f.busy || rt == nil, geminiRowActions(u, f, rt, acc, place, name, acc.ID == current))
	})
}

func geminiRowActions(u *settingsUI, f *accountForm, rt *liveApp, acc codex.ManagedAccount, place rowPlace, name string, current bool) []rowAction {
	l := u.L()
	out := []rowAction{makeCurrentAction(l, l10n.KeyGeminiMakeCurrent, l10n.KeyAccountsCurrent, current, func() {
		f.mode, f.editID, f.switchName = "gemini-switch", acc.ID, name
		f.restartAfterSwitch = codexRestartDefault
	})}
	out = append(out, rowAction{icon: icPencil, label: l.Text(l10n.KeyAlias), run: func() { f.mode, f.editID, f.alias = "alias", acc.ID, acc.Alias }})
	out = append(out, moveActions(l, place, func(dir int) { u.accountAct(f, "", func() string { return rt.moveGemini(acc.ID, dir) }) })...)
	title := l.Text(l10n.KeyAccountsDelete)
	if current {
		title = l.Text(l10n.KeyGeminiCurrentAccountCannotDelete)
	}
	return append(out, rowAction{icon: icTrash, label: title, disabled: current, run: func() {
		u.accountAct(f, "", func() string { return rt.deleteGemini(l, acc.ID) })
	}})
}

func (rt *liveApp) deleteGemini(l l10n.Localizer, id string) string {
	confirmed, err := confirmDialog(l, l.Text(l10n.KeyAccountsDeleteConfirmTitle), l.Text(l10n.KeyGeminiDeleteConfirmMessage), "", l.Text(l10n.KeyAccountsDelete))
	if err != nil {
		return accountFailure(l, l.Text(l10n.KeyStatusError), err)
	}
	if !confirmed {
		return ""
	}
	return rt.removeGemini(l, id)
}
