package screenlive

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestRemoteScreenDisabledRejectsWithoutSideEffects(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	clock := newFakeClock()
	var helperCalls atomic.Int32
	var awakeCalls atomic.Int32
	hub := NewHub(Deps{
		Helper: helperFunc(func(_ context.Context, _ string, _ string, _ any, _ time.Duration) (any, error) {
			helperCalls.Add(1)
			return jsonx.NewObject(), nil
		}),
		HelperAvailable: func() bool { return true },
		KeepDisplayOn: func() func() {
			awakeCalls.Add(1)
			return func() {}
		},
		Now:        clock.Now,
		AfterFunc:  clock.AfterFunc,
		ReadFile:   func(string) ([]byte, error) { return nil, errors.New("no such file") },
		RemoveFile: func(string) error { return nil },
		TempDir:    t.TempDir(),
	})
	k := &Sockets{Hub: hub}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		k.ServeHTTP(w, r, ParseQuery(q), q.Get("revoked") == "1", func() bool { return q.Get("disabled") == "1" }, q.Get("phone") == "1")
	}))
	t.Cleanup(srv.Close)

	// Disabled socket receives JSON error frame and closes 4403 without opening a session.
	c := dialScreen(t, srv, "disabled=1&phone=1")
	msg, err := readMsg(t, c)
	if err != nil {
		t.Fatalf("expected error frame before close, got %v", err)
	}
	if msg.Val("type") != "error" || msg.Val("code") != RemoteScreenDisabledCode || msg.Val("message") != RemoteScreenDisabledMessage {
		t.Fatalf("unexpected error frame: %s", jsonx.MarshalString(msg))
	}
	if _, err := readMsg(t, c); websocket.CloseStatus(err) != RemoteScreenDisabledCloseCode {
		t.Fatalf("expected close 4403, got %v", err)
	}
	waitLive(t, k, 0)
	if got := helperCalls.Load(); got != 0 {
		t.Fatalf("expected zero helper calls when disabled, got %d", got)
	}
	if got := awakeCalls.Load(); got != 0 {
		t.Fatalf("expected zero KeepDisplayOn calls when disabled, got %d", got)
	}

	// Enabled socket opens normally.
	okConn := dialScreen(t, srv, "phone=1")
	m2, err := readMsg(t, okConn)
	if err != nil {
		t.Fatal(err)
	}
	if m2.Val("type") != "status" {
		t.Fatalf("expected status frame when enabled, got %s", jsonx.MarshalString(m2))
	}
	waitLive(t, k, 1)
}

func TestCloseAllTerminatesPhoneAndDesktopAndCancelsRelock(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	clock := newFakeClock()
	var lockCalls atomic.Int32
	hub := NewHub(Deps{
		Helper: helperFunc(func(_ context.Context, _ string, cmd string, _ any, _ time.Duration) (any, error) {
			if cmd == "lock_screen" {
				lockCalls.Add(1)
			}
			return jsonx.NewObject(), nil
		}),
		HelperAvailable: func() bool { return true },
		Now:             clock.Now,
		AfterFunc:       clock.AfterFunc,
		ReadFile:        func(string) ([]byte, error) { return nil, errors.New("no such file") },
		RemoveFile:      func(string) error { return nil },
		TempDir:         t.TempDir(),
	})
	k := &Sockets{Hub: hub}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		k.ServeHTTP(w, r, ParseQuery(q), false, nil, q.Get("phone") == "1")
	}))
	t.Cleanup(srv.Close)

	desk := dialScreen(t, srv, "")
	phone := dialScreen(t, srv, "phone=1")
	for _, c := range []*websocket.Conn{desk, phone} {
		if _, err := readMsg(t, c); err != nil {
			t.Fatal(err)
		}
	}
	waitLive(t, k, 2)

	// Mark phone session as having unlocked the Mac, and also set owedRelock.
	hub.mu.Lock()
	hub.owedRelock = true
	for _, s := range hub.sessions {
		s.mu.Lock()
		s.unlockedByPhone = true
		s.mu.Unlock()
	}
	hub.mu.Unlock()

	if !hub.CancelRelock() {
		t.Fatal("expected CancelRelock to report cleared relock state")
	}
	n := k.CloseAll(RemoteScreenDisabledCloseCode, RemoteScreenDisabledCode, RemoteScreenDisabledFrame())
	if n != 2 {
		t.Fatalf("expected 2 sockets closed, got %d", n)
	}

	for name, c := range map[string]*websocket.Conn{"desktop": desk, "phone": phone} {
		sawErr := false
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, b, err := c.Read(ctx)
			cancel()
			if err != nil {
				if websocket.CloseStatus(err) != RemoteScreenDisabledCloseCode {
					t.Fatalf("%s: expected close 4403, got %v", name, err)
				}
				break
			}
			v, perr := jsonx.Parse(b)
			if perr != nil {
				continue
			}
			if o, ok := jsonx.AsObject(v); ok && o.Val("type") == "error" && o.Val("code") == RemoteScreenDisabledCode {
				sawErr = true
			}
		}
		if !sawErr {
			t.Fatalf("%s: did not receive %s error frame", name, RemoteScreenDisabledCode)
		}
	}

	waitLive(t, k, 0)
	for i := 0; i < 200; i++ {
		k.mu.Lock()
		allN, phoneN := len(k.all), len(k.phones)
		k.mu.Unlock()
		if allN == 0 && phoneN == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	k.mu.Lock()
	allN, phoneN := len(k.all), len(k.phones)
	k.mu.Unlock()
	if allN != 0 || phoneN != 0 {
		t.Fatalf("expected maps empty, got all=%d phones=%d", allN, phoneN)
	}

	// Advancing past relockGrace must NOT lock the computer.
	clock.advance(relockGrace + time.Second)
	if got := lockCalls.Load(); got != 0 {
		t.Fatalf("expected 0 lock_screen calls after CancelRelock+CloseAll, got %d", got)
	}
}

func TestCancelRelockStopsPendingTimer(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	clock := newFakeClock()
	var lockCalls atomic.Int32
	hub := NewHub(Deps{
		Helper: helperFunc(func(_ context.Context, _ string, cmd string, _ any, _ time.Duration) (any, error) {
			if cmd == "lock_screen" {
				lockCalls.Add(1)
			}
			return jsonx.NewObject(), nil
		}),
		HelperAvailable: func() bool { return true },
		Now:             clock.Now,
		AfterFunc:       clock.AfterFunc,
		ReadFile:        func(string) ([]byte, error) { return nil, errors.New("no such file") },
		RemoveFile:      func(string) error { return nil },
		TempDir:         t.TempDir(),
	})
	hub.scheduleRelock(relockGrace, nil)
	if !hub.CancelRelock() {
		t.Fatal("expected CancelRelock to clear pending timer")
	}
	clock.advance(relockGrace + time.Second)
	if got := lockCalls.Load(); got != 0 {
		t.Fatalf("expected 0 lock_screen calls, got %d", got)
	}
}

func TestReplaceAndCloseDropsQueuedFrames(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		// Construct wsConn before starting writeLoop so replaceAndClose
		// deterministically drops queued stale frames before draining.
		c := &wsConn{ws: ws, done: make(chan struct{})}
		c.cond = sync.NewCond(&c.mu)
		c.queue = append(c.queue,
			wsFrame{websocket.MessageBinary, []byte{0x01, 0x02, 0x03}},
			wsFrame{websocket.MessageText, []byte(`{"type":"frame","data":"stale"}`)},
		)
		c.buffered = 3 + len(`{"type":"frame","data":"stale"}`)
		c.replaceAndClose(RemoteScreenDisabledFrame(), RemoteScreenDisabledCloseCode, RemoteScreenDisabledCode)
		go c.writeLoop()
		c.wait()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cl, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.CloseNow()
	var texts []string
	for {
		typ, b, err := cl.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) != RemoteScreenDisabledCloseCode {
				t.Fatalf("expected close 4403, got %v", err)
			}
			break
		}
		if typ == websocket.MessageBinary {
			t.Fatalf("stale binary frame leaked before errFrame: %x", b)
		}
		texts = append(texts, string(b))
	}
	if len(texts) != 1 || texts[0] != string(RemoteScreenDisabledFrame()) {
		t.Fatalf("expected only errFrame, got %v", texts)
	}
}

func TestCloseAllStopsSessionImmediatelyAndIgnoresClosedInput(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	clock := newFakeClock()
	var inputCalls atomic.Int32
	var lockCalls atomic.Int32
	hub := NewHub(Deps{
		Helper: helperFunc(func(_ context.Context, _ string, cmd string, _ any, _ time.Duration) (any, error) {
			if cmd == "lock_screen" {
				lockCalls.Add(1)
			}
			if cmd == "remote_input" || cmd == "unlock_screen" {
				inputCalls.Add(1)
			}
			return jsonx.NewObject(), nil
		}),
		HelperAvailable: func() bool { return true },
		Now:             clock.Now,
		AfterFunc:       clock.AfterFunc,
		ReadFile:        func(string) ([]byte, error) { return nil, errors.New("no such file") },
		RemoveFile:      func(string) error { return nil },
		TempDir:         t.TempDir(),
	})
	k := &Sockets{Hub: hub}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k.ServeHTTP(w, r, ParseQuery(r.URL.Query()), false, nil, true)
	}))
	t.Cleanup(srv.Close)

	// Dial and intentionally do NOT read/ack close right away.
	cl := dialScreen(t, srv, "phone=1")
	if _, err := readMsg(t, cl); err != nil {
		t.Fatal(err)
	}
	waitLive(t, k, 1)

	var sess *Session
	k.mu.Lock()
	for _, entry := range k.all {
		sess = entry.sess
	}
	k.mu.Unlock()
	if sess == nil {
		t.Fatal("expected active session")
	}

	// CancelRelock + CloseAll must stop the session immediately (LiveSockets == 0)
	// before the peer reads or acknowledges the close frame.
	hub.CancelRelock()
	if n := k.CloseAll(RemoteScreenDisabledCloseCode, RemoteScreenDisabledCode, RemoteScreenDisabledFrame()); n != 1 {
		t.Fatalf("expected 1 socket closed, got %d", n)
	}
	if got := hub.LiveSockets(); got != 0 {
		t.Fatalf("expected LiveSockets == 0 immediately after CloseAll, got %d", got)
	}

	// Reset counters after any initial status/open calls; input on closed session must be ignored.
	inputCalls.Store(0)
	lockCalls.Store(0)
	sess.Message([]byte(`{"type":"pointer","action":"click","x":0.5,"y":0.5}`))
	sess.Message([]byte(`{"type":"key","key":"a"}`))
	sess.Message([]byte(`{"type":"unlock","password":"secret"}`))
	sess.mu.Lock()
	closed := sess.closed
	unlocked := sess.unlockedByPhone
	sess.mu.Unlock()
	if !closed || unlocked {
		t.Fatalf("expected closed=true unlockedByPhone=false, got closed=%v unlocked=%v", closed, unlocked)
	}
	clock.advance(relockGrace + time.Second)
	if got := inputCalls.Load(); got != 0 {
		t.Fatalf("expected 0 input/unlock calls on closed session, got %d", got)
	}
	if got := lockCalls.Load(); got != 0 {
		t.Fatalf("expected 0 lock_screen calls after closed session, got %d", got)
	}
}

func TestRemoteScreenDisabledTOCTOURace(t *testing.T) {
	t.Setenv("ALMA_USER_DATA_DIR", t.TempDir())
	clock := newFakeClock()
	var helperCalls atomic.Int32
	var awakeCalls atomic.Int32
	var disabledChecks atomic.Int32
	hub := NewHub(Deps{
		Helper: helperFunc(func(_ context.Context, _ string, _ string, _ any, _ time.Duration) (any, error) {
			helperCalls.Add(1)
			return jsonx.NewObject(), nil
		}),
		HelperAvailable: func() bool { return true },
		KeepDisplayOn: func() func() {
			awakeCalls.Add(1)
			return func() {}
		},
		Now:        clock.Now,
		AfterFunc:  clock.AfterFunc,
		ReadFile:   func(string) ([]byte, error) { return nil, errors.New("no such file") },
		RemoveFile: func(string) error { return nil },
		TempDir:    t.TempDir(),
	})
	k := &Sockets{Hub: hub}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k.ServeHTTP(w, r, ParseQuery(r.URL.Query()), false, func() bool {
			// Simulate flipping remoteEnabled=false between the pre-register check
			// and the post-register re-check.
			return disabledChecks.Add(1) >= 2
		}, true)
	}))
	t.Cleanup(srv.Close)

	c := dialScreen(t, srv, "phone=1")
	msg, err := readMsg(t, c)
	if err != nil {
		t.Fatalf("expected error frame before close, got %v", err)
	}
	if msg.Val("type") != "error" || msg.Val("code") != RemoteScreenDisabledCode || msg.Val("message") != RemoteScreenDisabledMessage {
		t.Fatalf("unexpected error frame: %s", jsonx.MarshalString(msg))
	}
	if _, err := readMsg(t, c); websocket.CloseStatus(err) != RemoteScreenDisabledCloseCode {
		t.Fatalf("expected close 4403, got %v", err)
	}
	waitLive(t, k, 0)
	for i := 0; i < 200; i++ {
		k.mu.Lock()
		allN, phoneN := len(k.all), len(k.phones)
		k.mu.Unlock()
		if allN == 0 && phoneN == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	k.mu.Lock()
	allN, phoneN := len(k.all), len(k.phones)
	k.mu.Unlock()
	if allN != 0 || phoneN != 0 {
		t.Fatalf("expected maps empty after TOCTOU reject, got all=%d phones=%d", allN, phoneN)
	}
	if got := disabledChecks.Load(); got != 2 {
		t.Fatalf("expected 2 disabled checks (pre- and post-register), got %d", got)
	}
	if got := helperCalls.Load(); got != 0 {
		t.Fatalf("expected zero helper calls on TOCTOU reject, got %d", got)
	}
	if got := awakeCalls.Load(); got != 0 {
		t.Fatalf("expected zero KeepDisplayOn calls on TOCTOU reject, got %d", got)
	}
}

type helperFunc func(ctx context.Context, lane, cmd string, args any, timeout time.Duration) (any, error)

func (f helperFunc) Call(ctx context.Context, lane, cmd string, args any, timeout time.Duration) (any, error) {
	return f(ctx, lane, cmd, args, timeout)
}
