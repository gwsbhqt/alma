package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestScreenRemoteEnabledDefaultAndFailClosed(t *testing.T) {
	if v, ok := settingsDefaults[screenRemoteEnabledPath]; !ok || v != false {
		t.Fatalf("settingsDefaults[%q] = %#v (ok=%v), want false", screenRemoteEnabledPath, v, ok)
	}
	s := &settingsWindow{local: map[string]any{}, saved: map[string]any{}}
	if s.on(screenRemoteEnabledPath) {
		t.Fatal("default switch state should be off")
	}
	s.flip(screenRemoteEnabledPath)
	scr, _ := s.local["screen"].(map[string]any)
	if v, ok := scr["remoteEnabled"].(bool); !ok || !v {
		t.Fatalf("after one flip: screen = %#v, want remoteEnabled: true", s.local["screen"])
	}
	s.flip(screenRemoteEnabledPath)
	if s.on(screenRemoteEnabledPath) {
		t.Fatal("after two flips: want off")
	}

	for _, tc := range []struct {
		name string
		tree map[string]any
		want bool
	}{
		{"nil", nil, false},
		{"empty", map[string]any{}, false},
		{"false", map[string]any{"screen": map[string]any{"remoteEnabled": false}}, false},
		{"string true", map[string]any{"screen": map[string]any{"remoteEnabled": "true"}}, false},
		{"number 1", map[string]any{"screen": map[string]any{"remoteEnabled": 1}}, false},
		{"true", map[string]any{"screen": map[string]any{"remoteEnabled": true}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &App{settingsTree: tc.tree}
			if got := a.screenRemoteEnabled(); got != tc.want {
				t.Fatalf("screenRemoteEnabled() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestScreenRemoteSearchIndexed(t *testing.T) {
	orig := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(orig)

	a := New()
	defer a.Close()
	a.settingsTree = map[string]any{}
	hits := a.settingsSearch("Allow remote screen")
	for _, h := range hits {
		if h.tab == "mobileRelay" && h.anchor == "settings-mobile-relay-remote-screen" {
			return
		}
	}
	t.Fatalf("expected settings-mobile-relay-remote-screen hit, got %+v", hits)
}

func TestScreenRemoteGatingAndRedirect(t *testing.T) {
	hdsNoOtherComputer(t)
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")

	// Local computer alone, remoteEnabled off (default).
	a := New()
	defer a.Close()
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", noDisplayRemote(nil), hdsPrefs{})
	a.hds.reg.Refresh()
	a.settingsTree = map[string]any{}

	if !a.hdsNoDisplay(herdr.LocalHostID) {
		t.Fatal("hdsNoDisplay(local) should be true when screen.remoteEnabled is false")
	}

	// ⌘⇧D with host == nil (Alma side local computer) must be blocked when off.
	tt := ui.NewTester(func(c *ui.Context) {
		a.remoteDesktopKey(c, nil, nil)
		a.hdsShortcuts(c)
	}, 200, 100)
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyD)
	tt.Frame()
	if got := a.cvRoute(); got == herdr.ScreenRoute(herdr.LocalHostID) {
		t.Fatalf("⌘⇧D opened local screen route %q while disabled", got)
	}

	// Visiting local screen route while disabled closes viewer & redirects to Herdr (or Alma).
	a.navigate(herdr.ScreenRoute(herdr.LocalHostID))
	tt.Frame()
	if got := a.cvRoute(); got == herdr.ScreenRoute(herdr.LocalHostID) {
		t.Fatalf("hdsShortcuts stayed on local screen route %q while disabled", got)
	}
	if got := a.cvRoute(); got != "/agents" {
		t.Fatalf("redirected to %q, want /agents", got)
	}
	if a.hds.lastScreen == herdr.ScreenRoute(herdr.LocalHostID) {
		t.Fatal("lastScreen should not stay stuck on disabled local screen route")
	}

	// With another screen-capable computer present, redirect lands on it.
	mini := herdr.RemoteHost{ID: "mini", Label: "Studio Mac"}
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", noDisplayRemote{mini}, hdsPrefs{})
	a.hds.reg.Refresh()
	a.navigate(herdr.ScreenRoute(herdr.LocalHostID))
	tt.Frame()
	if got := a.cvRoute(); got != herdr.ScreenRoute("mini") {
		t.Fatalf("redirected to %q, want %q", got, herdr.ScreenRoute("mini"))
	}

	// Once enabled via applySettings, stale cached noDisplay for local is cleared
	// immediately (even if pref was previously true), and ⌘⇧D opens local screen.
	a.hds.noDisplay = map[string]bool{herdr.LocalHostID: true}
	artPrefSet(hdsNoDisplayPref+herdr.LocalHostID, true)
	a.applySettings(map[string]any{"screen": map[string]any{"remoteEnabled": true}})
	if a.hdsNoDisplay(herdr.LocalHostID) {
		t.Fatal("hdsNoDisplay(local) should be false immediately when screen.remoteEnabled turns true")
	}
	a.navigate("/agents")
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyD)
	tt.Frame()
	if got := a.cvRoute(); got != herdr.ScreenRoute(herdr.LocalHostID) {
		t.Fatalf("⌘⇧D went to %q when enabled, want %q", got, herdr.ScreenRoute(herdr.LocalHostID))
	}
}

func TestScreenRemoteToggleUIAndAutosave(t *testing.T) {
	orig := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(orig)
	theme.RegisterFonts()

	var mu sync.Mutex
	var lastPut map[string]any
	putCh := make(chan map[string]any, 4)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/mobile-relay/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"enabled":       false,
				"serverUrl":     "https://relay.alma.now",
				"hasToken":      false,
				"state":         "stopped",
				"e2eEncryption": true,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/settings":
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/settings":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			lastPut = body
			mu.Unlock()
			putCh <- body
			_ = json.NewEncoder(w).Encode(body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	a.client = api.NewClient(srv.URL)
	a.post = func(fn func()) { fn() }
	a.settingsTree = map[string]any{}
	a.sw.tab, a.settingsTab, a.settingsOpen = "mobileRelay", "mobileRelay", true

	st := pageState[mobileRelayState](&a.sw, "mobileRelay")
	st.status = &api.MobileRelayStatus{
		Enabled:       false,
		ServerURL:     "https://relay.alma.now",
		State:         "stopped",
		E2EEncryption: func() *bool { b := true; return &b }(),
	}

	shotDir := os.Getenv("ALMA_761_SHOTS")
	saveShot := func(tt *ui.Tester, name string) {
		if shotDir == "" {
			return
		}
		if err := os.MkdirAll(shotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, tt.Image()); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(shotDir, name), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	tt := ui.NewTester(a.SettingsView, 980, 740)
	tt.SetScale(2)
	settle := func() {
		for range 20 {
			tt.Advance(20 * time.Millisecond)
			tt.Frame()
		}
	}
	settle()

	// Visible even when Mobile Relay is OFF.
	if _, ok := tt.Find("Allow remote screen"); !ok {
		t.Fatalf("Remote Access (relay off) missing Allow remote screen; texts=%v", tt.Texts())
	}
	saveShot(tt, "remote-access-relay-off-screen-off.png")

	// Switch to relay ON + screen OFF.
	st.status = &api.MobileRelayStatus{
		Enabled:       true,
		ServerURL:     "https://relay.alma.now",
		HasToken:      true,
		State:         "connected",
		E2EEncryption: func() *bool { b := true; return &b }(),
		PairingLink:   func() *string { s := "alma://connect?u=https%3A%2F%2Frelay.alma.now&k=4hkhciVxqZqxvLkhouES9u8abcdefghijklmnopqrstu&e2e=1"; return &s }(),
	}
	settle()
	if _, ok := tt.Find("Allow remote screen"); !ok {
		t.Fatalf("Remote Access (relay on) missing Allow remote screen; texts=%v", tt.Texts())
	}
	saveShot(tt, "remote-access-relay-on-screen-off.png")

	// Click the switch button itself (second match after the row title).
	rs := tt.FindAll("Allow remote screen")
	if len(rs) < 2 {
		t.Fatalf("expected title and switch for Allow remote screen, got %d matches", len(rs))
	}
	sw := rs[len(rs)-1]
	tt.ClickAt(sw.X+sw.W/2, sw.Y+sw.H/2)
	settle()
	select {
	case got := <-putCh:
		scr, _ := got["screen"].(map[string]any)
		if v, ok := scr["remoteEnabled"].(bool); !ok || !v {
			t.Fatalf("PUT /api/settings body = %#v, want screen.remoteEnabled=true", got)
		}
	case <-time.After(3 * time.Second):
		mu.Lock()
		got := lastPut
		mu.Unlock()
		t.Fatalf("timed out waiting for PUT /api/settings (lastPut=%#v)", got)
	}
	settle()
	if !a.screenRemoteEnabled() {
		t.Fatal("a.screenRemoteEnabled() should be true after toggle + save")
	}
	saveShot(tt, "remote-access-relay-on-screen-on.png")
}

func TestScreenRemoteDisabledViewerClearsFrame(t *testing.T) {
	orig := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(orig)
	theme.RegisterFonts()

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}

	disableNow := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/screen" {
			http.NotFound(w, r)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ctx := r.Context()
		status, _ := json.Marshal(map[string]any{"type": "status", "bound": true, "width": 8, "height": 8})
		_ = ws.Write(ctx, websocket.MessageText, status)
		frame, _ := json.Marshal(map[string]any{"type": "frame", "seq": 1, "data": base64.StdEncoding.EncodeToString(pngBuf.Bytes())})
		_ = ws.Write(ctx, websocket.MessageText, frame)
		select {
		case <-disableNow:
		case <-ctx.Done():
			return
		}
		errMsg, _ := json.Marshal(map[string]any{
			"type":    "error",
			"code":    herdr.RemoteScreenDisabledCode,
			"message": "Remote screen is disabled on this computer",
		})
		_ = ws.Write(ctx, websocket.MessageText, errMsg)
		_ = ws.Close(websocket.StatusCode(4403), herdr.RemoteScreenDisabledCode)
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	a.post = func(fn func()) { fn() }
	pane := &hdtPane{
		HostID:   "mini",
		HostName: "Studio Mac",
		Remote:   true,
		Backend:  &herdr.Backend{HostID: "mini", Base: srv.URL, HTTP: srv.Client()},
	}

	tt := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		ui.Box(c).Fill().Background(p.Background).Children(func() {
			a.hdtRemoteScreen(c, p, pane, func() {})
		})
	}, 900, 560)

	waitFor := func(cond func() bool, msg string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
			tt.Frame()
			if time.Now().After(end) {
				t.Fatal(msg)
			}
		}
	}

	waitFor(func() bool {
		st := a.hdt().remotes["mini"]
		return st != nil && st.img != nil
	}, "expected initial frame to decode")

	close(disableNow)
	wantText := i18n.T("herdr.remoteScreen.disabled", "Remote screen is disabled on this computer. Turn on Allow remote screen in Settings → Remote Access.")
	waitFor(func() bool {
		st := a.hdt().remotes["mini"]
		return st != nil && st.img == nil && st.disabledRefreshed && tt.HasText(wantText)
	}, "expected frozen frame cleared and disabled message rendered")
}
