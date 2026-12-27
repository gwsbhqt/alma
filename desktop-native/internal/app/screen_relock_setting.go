package app

// Settings → Remote Access → Advanced → "Lock the computer again when the
// phone leaves". A computer the phone unlocked is locked again once the
// phone has gone (electron/screen-live.ts scheduleRelock); turned off, it
// stays unlocked, so the agents working on it can keep using the screen
// (X: @JasonLeeForOnly). Read by the server when the re-lock is due
// (electron/screen-relock.ts).

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	screenRelockPath        = "screen.relockWhenPhoneLeaves"
	screenRemoteEnabledPath = "screen.remoteEnabled"
)

// screenRemoteEnabled reports whether this computer allows remote screen
// viewing and control. Fail-closed: missing or non-true values return false.
func (a *App) screenRemoteEnabled() bool {
	return a.rcRoot().settingAt(screenRemoteEnabledPath) == true
}

// screenRemoteCard is the top-level Remote Access switch allowing paired
// phones and other computers to view and control this computer's screen.
func (a *App) screenRemoteCard(c *ui.Context, p *theme.Palette) {
	s := &a.sw
	title := i18n.T("settings.mobileRelay.remoteScreenTitle", "Allow remote screen")
	desc := mobileRelayThisMacT(
		"settings.mobileRelay.remoteScreenDescription",
		"Let paired phones and other computers view and control this Mac's screen. Off, chat and agents still work remotely.",
		"settings.mobileRelay.remoteScreenDescriptionComputer",
		"Let paired phones and other computers view and control this computer's screen. Off, chat and agents still work remotely.",
	)
	a2Mark(c, p, "settings-mobile-relay-remote-screen", sCard(c.Key("mr-screen"), p, func() {
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Start).Gap(sgRowGapX).Children(func() {
			ui.Row(c).Gap(sgListItemPad).AlignItems(ui.Start).Shrink(1).MinWidth(0).Children(func() {
				ui.Icon(c, siMobileRelayMonitor).Size(18, 18).TextColor(p.MutedForeground).Shrink(0).Margin(sgTextY, 0, 0, 0)
				ui.Column(c).Shrink(1).MinWidth(0).Children(func() {
					ui.Text(c, title).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground)
					ui.Text(c, desc).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Margin(sgTextY, 0, 0, 0)
				})
			})
			if sSwitch(c.Key("mr-remote-screen"), p, title, s.on(screenRemoteEnabledPath)) {
				s.flip(screenRemoteEnabledPath)
			}
		})
	}))
}

// screenRelockRow is the switch, as a titled field of the Advanced fold.
func (a *App) screenRelockRow(c *ui.Context, p *theme.Palette) {
	s := &a.sw
	title := i18n.T("settings.mobileRelay.relockTitle", "Lock the computer again when the phone leaves")
	ui.Row(c.Key("screen-relock")).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(sgRowGapX).Children(func() {
		ui.Text(c, title).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).TextAlign(ui.Start).
			Shrink(1).MinWidth(0)
		if sSwitch(c, p, title, s.on(screenRelockPath)) {
			s.flip(screenRelockPath)
		}
	})
}

// keepAwakeForPhonesRow is Advanced's "Keep this computer awake for the
// phone" switch (ux22_awake.go).
func (a *App) keepAwakeForPhonesRow(c *ui.Context, p *theme.Palette) {
	s := &a.sw
	title := i18n.T("settings.mobileRelay.keepAwakeTitle", "Keep this computer awake for the phone")
	ui.Row(c.Key("mr-keep-awake")).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(sgRowGapX).Children(func() {
		ui.Text(c, title).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).TextAlign(ui.Start).
			Shrink(1).MinWidth(0)
		if sSwitch(c, p, title, s.on(ux22KeepAwakeForPhonesPath)) {
			s.flip(ux22KeepAwakeForPhonesPath)
		}
	})
}
