package herdr

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestStoreRefreshDisplay(t *testing.T) {
	var health atomic.Value
	health.Store(`{"status":"ok","remoteScreen":true}`)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(health.Load().(string)))
	})
	srv := httptest.NewServer(http.StripPrefix("/api/herdr-remote/t/box", mux))
	defer srv.Close()

	s := NewStore(BackendFor("box", srv.URL, "t"))
	s.RefreshDisplay()
	waitFor := func(cond func() bool, msg string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(msg)
			}
		}
	}
	waitFor(func() bool { return s.State().DisplayAsked && !s.State().NoDisplay }, "expected NoDisplay=false")

	health.Store(`{"status":"ok","remoteScreen":false,"display":false}`)
	s.RefreshDisplay()
	waitFor(func() bool { return s.State().NoDisplay }, "expected NoDisplay=true after refresh")

	health.Store(`{"status":"ok","remoteScreen":true}`)
	s.RefreshDisplay()
	waitFor(func() bool { return !s.State().NoDisplay }, "expected NoDisplay=false after re-enable refresh")
}

func TestScreenLiveDisabledStopsReconnectAndClearsStill(t *testing.T) {
	var dials atomic.Int32
	frameReady := make(chan struct{}, 1)
	disableNow := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/screen" {
			http.NotFound(w, r)
			return
		}
		dials.Add(1)
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ctx := r.Context()
		status, _ := json.Marshal(map[string]any{"type": "status", "bound": true, "width": 100, "height": 100})
		_ = ws.Write(ctx, websocket.MessageText, status)
		frame, _ := json.Marshal(map[string]any{"type": "frame", "seq": 1, "data": base64.StdEncoding.EncodeToString([]byte("fake-jpeg"))})
		_ = ws.Write(ctx, websocket.MessageText, frame)
		select {
		case frameReady <- struct{}{}:
		default:
		}
		select {
		case <-disableNow:
		case <-ctx.Done():
			return
		}
		errMsg, _ := json.Marshal(map[string]any{
			"type":    "error",
			"code":    RemoteScreenDisabledCode,
			"message": "Remote screen is disabled on this computer",
		})
		_ = ws.Write(ctx, websocket.MessageText, errMsg)
		_ = ws.Close(websocket.StatusCode(4403), RemoteScreenDisabledCode)
	}))
	defer srv.Close()

	live := NewScreenLive(&Backend{HostID: "box", Base: srv.URL, HTTP: srv.Client()}, nil, nil)
	defer live.Close()

	select {
	case <-frameReady:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for initial frame")
	}
	for end := time.Now().Add(5 * time.Second); live.State().StillSeq == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out waiting for still to be recorded")
		}
	}

	close(disableNow)
	for end := time.Now().Add(5 * time.Second); live.State().ErrorCode != RemoteScreenDisabledCode; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for disabled error, got %+v", live.State())
		}
	}
	st := live.State()
	if st.Phase != ScreenError {
		t.Fatalf("Phase = %q, want %q", st.Phase, ScreenError)
	}
	if st.Still != nil {
		t.Fatalf("Still should be cleared on remote_screen_disabled, got %d bytes", len(st.Still))
	}
	if st.Video {
		t.Fatal("Video should be false on remote_screen_disabled")
	}

	// Ensure no reconnect attempt fires after the terminal error.
	time.Sleep(400 * time.Millisecond)
	if got := dials.Load(); got != 1 {
		t.Fatalf("dial count = %d, want 1 (must not reconnect after remote_screen_disabled)", got)
	}
}
