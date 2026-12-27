package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/capturehost"
	"github.com/yetone/alma/server-go/internal/computeruse"
	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/iabhost"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/screenlive"
	"github.com/yetone/alma/server-go/internal/settings"
	"github.com/yetone/alma/server-go/internal/threads"
	"github.com/yetone/alma/server-go/internal/wshub"
)

func TestG201e2ScreenDisplays(t *testing.T) {
	v, err := jsonx.Parse([]byte(`[
		{"id":1,"label":"Built-in Retina Display","bounds":{"x":0,"y":0,"width":1512,"height":982},"workArea":{"x":0,"y":25,"width":1512,"height":957},"scaleFactor":2,"rotation":0,"internal":true,"primary":true},
		{"id":7,"bounds":{"x":1512,"y":0,"width":2560,"height":1440},"scaleFactor":0},
		{"id":9,"label":5,"bounds":{"x":0,"y":0,"width":800,"height":600},"internal":"yes","primary":1}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	got := screenDisplays(v.([]any))
	want := []screenlive.Display{
		{ID: 1, HasID: true, Label: "Built-in Retina Display", Internal: true, Primary: true, Width: 1512, Height: 982, Scale: 2},
		{ID: 7, HasID: true, Width: 2560, Height: 1440, Scale: 1},
		{ID: 9, HasID: true, Width: 800, Height: 600, Scale: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if d := screenDisplays(nil); len(d) != 0 {
		t.Fatalf("%+v", d)
	}
}

func TestG201e2Sources(t *testing.T) {
	list := []capturehost.Source{{ID: "screen:5:0", DisplayID: "5"}, {ID: "screen:1:0", DisplayID: "1"}}
	if s := displaySourceIn(list, 1); s != "screen:1:0" {
		t.Fatal(s)
	}
	if s := displaySourceIn(list, 3); s != "screen:5:0" {
		t.Fatal(s)
	}
	if s := displaySourceIn(nil, 3); s != "" {
		t.Fatal(s)
	}
	wins := []capturehost.Source{{ID: "window:120:0"}, {ID: "window:12:0"}}
	if s := windowSourceIn(wins, 12); s != "window:12:0" {
		t.Fatal(s)
	}
	if s := windowSourceIn(wins, 1); s != "" {
		t.Fatal(s)
	}
}

func TestG201e2Relock(t *testing.T) {
	for in, want := range map[string]bool{
		`{}`: true, `{"screen":null}`: true, `{"screen":{}}`: true,
		`{"screen":{"relockWhenPhoneLeaves":0}}`:     true,
		`{"screen":{"relockWhenPhoneLeaves":true}}`:  true,
		`{"screen":{"relockWhenPhoneLeaves":false}}`: false,
	} {
		v, err := jsonx.Parse([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		o, _ := jsonx.AsObject(v)
		if got := relockIn(o); got != want {
			t.Fatalf("%s: %v", in, got)
		}
	}
	if !relockIn(nil) {
		t.Fatal("nil")
	}
	if v, err := (&Server{}).relockWhenPhoneLeaves(); !v || err != nil {
		t.Fatal(v, err)
	}
}

type pingHelper struct {
	reply any
	err   error
	wait  bool
}

func (p pingHelper) Call(ctx context.Context, lane, cmd string, _ any, _ time.Duration) (any, error) {
	if lane != "" || cmd != "ping" {
		return nil, errors.New("not a ping")
	}
	if p.wait {
		<-ctx.Done()
		return nil, &screenlive.HelperError{Code: "aborted", Message: "computer-use ping was cancelled"}
	}
	return p.reply, p.err
}

func TestG201e2DiagReport(t *testing.T) {
	pong, _ := jsonx.Parse([]byte(`{"version":"1.4.0","uptime_s":42}`))
	o := pingReport(context.Background(), pingHelper{reply: pong}, time.Now)
	o.Set("ms", 0)
	if got := jsonx.MarshalString(o); got != `{"available":true,"ok":true,"ms":0,"version":"1.4.0","uptimeS":42}` {
		t.Fatal(got)
	}
	o = pingReport(context.Background(), pingHelper{reply: jsonx.NewObject()}, time.Now)
	o.Set("ms", 0)
	if got := jsonx.MarshalString(o); got != `{"available":true,"ok":true,"ms":0}` {
		t.Fatal(got)
	}
	o = pingReport(context.Background(), pingHelper{err: &screenlive.HelperError{Code: "helper_disconnected", Message: "computer-use daemon disconnected."}}, time.Now)
	o.Set("ms", 0)
	if got := jsonx.MarshalString(o); got != `{"available":true,"ok":false,"ms":0,"error":"computer-use daemon disconnected."}` {
		t.Fatal(got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	o = pingReport(ctx, pingHelper{wait: true}, time.Now)
	if o.Val("error") != "no answer in 3s" {
		t.Fatal(jsonx.MarshalString(o))
	}

	d := jsonx.NewObject()
	d.Set("at", "2026-12-10T08:00:00.000Z")
	d.Set("sessions", []any{})
	d.Set("events", []any{})
	h := jsonx.NewObject()
	h.Set("available", false)
	if got := jsonx.MarshalString(screenDiagReport(d, h, 123)); got != `{"at":"2026-12-10T08:00:00.000Z","sessions":[],"helper":{"available":false},"mainThread":{"stalls":0,"worstMs":0,"recent":[]},"rss":123,"events":[]}` {
		t.Fatal(got)
	}
}

func TestG201e2HelperErrors(t *testing.T) {
	h := screenHelper{&computeruse.Lanes{GOOS: "linux"}}
	_, err := h.Call(context.Background(), "input", "ping", nil, time.Second)
	var he *screenlive.HelperError
	if !errors.As(err, &he) || he.Code != "unsupported_platform" || he.Retryable {
		t.Fatalf("%#v", err)
	}
	l := &computeruse.Lanes{GOOS: "darwin", Ensure: func(context.Context, bool) (string, error) {
		return "", &computeruse.Error{Code: "timeout", Message: "slow"}
	}}
	_, err = screenHelper{l}.Call(context.Background(), "", "ping", nil, time.Second)
	if !errors.As(err, &he) || he.Code != "timeout" || !he.Retryable || he.Message != "slow" {
		t.Fatalf("%#v", err)
	}
	if ce := screenlive.CaptureErrorFor(err); ce.Code != "timeout" || ce.Message != "Screen capture timed out" {
		t.Fatalf("%+v", ce)
	}
}

func TestG201e2DiagDefersWithoutGo(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/screen-live/diag", nil)
	if err := s.screenLiveDiag(rec, req, nil, false); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal(err)
	}
	if s.screenLiveSocket(rec, httptest.NewRequest(http.MethodGet, "/ws/screen", nil)) {
		t.Fatal("served without Go's screen")
	}
}

func TestRemoteScreenInFailClosed(t *testing.T) {
	for in, want := range map[string]bool{
		`{}`:                                        false,
		`{"screen":null}`:                           false,
		`{"screen":{}}`:                             false,
		`{"mobileRelay":{"enabled":true}}`:          false,
		`{"screen":{"remoteEnabled":false}}`:        false,
		`{"screen":{"remoteEnabled":1}}`:            false,
		`{"screen":{"remoteEnabled":"true"}}`:       false,
		`{"screen":{"remoteEnabled":true}}`:         true,
		`{"screen":{"remoteEnabled":true,"relock":false}}`: true,
	} {
		v, err := jsonx.Parse([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		o, _ := jsonx.AsObject(v)
		if got := remoteScreenIn(o); got != want {
			t.Fatalf("%s: got %v, want %v", in, got, want)
		}
	}
	if remoteScreenIn(nil) {
		t.Fatal("nil must fail closed")
	}
	if (&Server{}).remoteScreenEnabled(context.Background()) {
		t.Fatal("nil Settings must fail closed")
	}
}

func newRemoteScreenTestServer(t *testing.T) (*Server, *sql.DB, chan string, *httptest.Server) {
	t.Helper()
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	const schema = `CREATE TABLE app_settings (
		id TEXT PRIMARY KEY,
		settings_data TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE TABLE memories (id TEXT PRIMARY KEY);`
	db := routetest.DB(t, schema)
	bridgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(bridgeSrv.Close)

	broadcasts := make(chan string, 16)
	upReady := make(chan struct{})
	// Capture settings_changed broadcasts via a mock /ws/threads upstream.
	upSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		select {
		case <-upReady:
		default:
			close(upReady)
		}
		for {
			_, data, rerr := ws.Read(context.Background())
			if rerr != nil {
				return
			}
			v, perr := jsonx.Parse(data)
			if perr != nil {
				continue
			}
			if o, ok := jsonx.AsObject(v); ok {
				if p, ok := jsonx.AsObject(o.Val("payload")); ok {
					if typ, ok := p.Val("type").(string); ok {
						broadcasts <- typ
					}
				}
			}
		}
	}))
	t.Cleanup(upSrv.Close)

	ch := &wshub.Channel{
		Name:     "threads",
		Upstream: func() string { return "ws" + strings.TrimPrefix(upSrv.URL, "http") },
	}
	runCtx, runCancel := context.WithCancel(context.Background())
	t.Cleanup(runCancel)
	go ch.RunUpstream(runCtx)
	select {
	case <-upReady:
	case <-time.After(3 * time.Second):
		t.Fatal("threads upstream did not connect")
	}
	wctx, wcancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer wcancel()
	if err := ch.WaitUpstream(wctx); err != nil {
		t.Fatalf("WaitUpstream: %v", err)
	}

	hub := screenlive.NewHub(screenlive.Deps{
		HelperAvailable: func() bool { return false },
		ReadFile:        func(string) ([]byte, error) { return nil, errors.New("no file") },
		RemoveFile:      func(string) error { return nil },
		TempDir:         t.TempDir(),
	})
	svc := &settings.Service{
		DB:     func() *sql.DB { return db },
		Bridge: nodebridge.New(func() string { return strings.TrimPrefix(bridgeSrv.URL, "http://") }, "secret"),
	}
	s := &Server{
		Registry:   router.New("all"),
		Settings:   svc,
		SettingsW:  &wshub.Channel{Name: settings.Group},
		Iab:        &iabhost.Hub{},
		ScreenLive: &screenlive.Sockets{Hub: hub},
		Threads:    &threads.Service{Channel: ch},
	}
	svc.AfterWrite = func(previous, current *jsonx.Object) {
		prevRS, curRS := remoteScreenIn(previous), remoteScreenIn(current)
		if prevRS != curRS {
			if !curRS {
				s.disableRemoteScreenSessions()
			}
			s.broadcastSettingsChanged()
		}
	}
	svc.OnReset = func() {
		s.disableRemoteScreenSessions()
		s.broadcastSettingsChanged()
	}

	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.screenLiveSocket(w, r) {
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(wsSrv.Close)
	return s, db, broadcasts, wsSrv
}

func TestRemoteScreenSocketDiagResetAndSync(t *testing.T) {
	s, db, broadcasts, wsSrv := newRemoteScreenTestServer(t)
	ctx := context.Background()

	// 1. Default-off: /api/screen-live/diag reports enabled:false.
	diagRec := httptest.NewRecorder()
	if err := s.screenLiveDiag(diagRec, httptest.NewRequest(http.MethodGet, "/api/screen-live/diag", nil), nil, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diagRec.Body.String(), `"enabled":false`) {
		t.Fatalf("expected enabled:false in diag, got %s", diagRec.Body.String())
	}

	// 2. Default-off: /ws/screen sends error frame + closes 4403.
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(wsSrv.URL, "http")+"/ws/screen", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, b, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("expected error frame, got %v", err)
	}
	if !strings.Contains(string(b), `"code":"remote_screen_disabled"`) {
		t.Fatalf("unexpected error frame: %s", b)
	}
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != 4403 {
		t.Fatalf("expected close 4403, got %v", err)
	}

	putJSON := func(body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/settings", nil)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		if err := s.Settings.Put(rec, req, body, false); err != nil {
			t.Fatal(err)
		}
		return rec
	}

	// 3. PUT remoteEnabled:true broadcasts settings_changed and enables /ws/screen + diag.
	putBody := []byte(`{"screen":{"remoteEnabled":true}}`)
	putRec := putJSON(putBody)
	if putRec.Code != 200 {
		t.Fatalf("PUT failed: %d %s", putRec.Code, putRec.Body.String())
	}
	select {
	case ev := <-broadcasts:
		if ev != "settings_changed" {
			t.Fatalf("expected settings_changed, got %q", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for settings_changed after enabling")
	}

	diagRec2 := httptest.NewRecorder()
	if err := s.screenLiveDiag(diagRec2, httptest.NewRequest(http.MethodGet, "/api/screen-live/diag", nil), nil, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diagRec2.Body.String(), `"enabled":true`) {
		t.Fatalf("expected enabled:true in diag, got %s", diagRec2.Body.String())
	}

	// Open an active socket while enabled.
	active, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(wsSrv.URL, "http")+"/ws/screen", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer active.CloseNow()
	if _, _, err := active.Read(ctx); err != nil {
		t.Fatal(err)
	}

	// 4. PUT remoteEnabled:false closes active socket with 4403 and broadcasts settings_changed.
	putOff := putJSON([]byte(`{"screen":{"remoteEnabled":false}}`))
	if putOff.Code != 200 {
		t.Fatalf("PUT off failed: %d %s", putOff.Code, putOff.Body.String())
	}
	select {
	case ev := <-broadcasts:
		if ev != "settings_changed" {
			t.Fatalf("expected settings_changed, got %q", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for settings_changed after disabling")
	}
	for {
		_, _, err := active.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) != 4403 {
				t.Fatalf("expected active socket closed 4403, got %v", err)
			}
			break
		}
	}

	// 5. Re-enable, open socket, then POST /api/settings/reset closes active socket + broadcasts settings_changed.
	putOn2 := putJSON(putBody)
	if putOn2.Code != 200 {
		t.Fatalf("PUT on2 failed: %d %s", putOn2.Code, putOn2.Body.String())
	}
	<-broadcasts
	active2, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(wsSrv.URL, "http")+"/ws/screen", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer active2.CloseNow()
	if _, _, err := active2.Read(ctx); err != nil {
		t.Fatal(err)
	}
	resetRec := httptest.NewRecorder()
	if err := s.Settings.Reset(resetRec, httptest.NewRequest(http.MethodPost, "/api/settings/reset", nil), nil, false); err != nil {
		t.Fatal(err)
	}
	if resetRec.Code != 204 {
		t.Fatalf("Reset failed: %d %s", resetRec.Code, resetRec.Body.String())
	}
	select {
	case ev := <-broadcasts:
		if ev != "settings_changed" {
			t.Fatalf("expected settings_changed on reset, got %q", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for settings_changed after reset")
	}
	for {
		_, _, err := active2.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) != 4403 {
				t.Fatalf("expected reset socket closed 4403, got %v", err)
			}
			break
		}
	}

	// 6. onNodeSettingsSync with s.trash == nil still tears down Go /ws/screen sessions and broadcasts settings_changed.
	if _, err := db.Exec(`INSERT INTO app_settings (id, settings_data, created_at, updated_at) VALUES ('default', '{"screen":{"remoteEnabled":true}}', 't', 't')`); err != nil {
		t.Fatal(err)
	}
	active3, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(wsSrv.URL, "http")+"/ws/screen", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer active3.CloseNow()
	if _, _, err := active3.Read(ctx); err != nil {
		t.Fatal(err)
	}
	s.onNodeSettingsSync([]byte(`{"type":"settings_updated","data":{"screen":{"remoteEnabled":false}}}`))
	select {
	case ev := <-broadcasts:
		if ev != "settings_changed" {
			t.Fatalf("expected settings_changed on node sync, got %q", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for settings_changed after node sync")
	}
	for {
		_, _, err := active3.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) != 4403 {
				t.Fatalf("expected node-synced socket closed 4403, got %v", err)
			}
			break
		}
	}
}
