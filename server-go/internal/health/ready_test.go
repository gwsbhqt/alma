package health

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadyG18(t *testing.T) {
	no := func() bool { return false }
	yes := func() bool { return true }
	for _, k := range []string{"ALMA_NODE_GEN_HEALTH", "ALMA_NODE_GEN_OWNER", "ALMA_NODE_GEN_REGISTRY"} {
		t.Setenv(k, "")
	}
	if !Ready(no, yes)() || !Ready(yes, no)() || Ready(no, no)() {
		t.Fatal("go readiness: node up or database open")
	}
	for _, k := range []string{"ALMA_NODE_GEN_HEALTH", "ALMA_NODE_GEN_OWNER", "ALMA_NODE_GEN_REGISTRY"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, "1")
			if Ready(no, yes)() || !Ready(yes, no)() {
				t.Fatal("kill switch: the Node child alone")
			}
		})
	}
}

func TestGetStartingBytes(t *testing.T) {
	s := &Service{Ready: func() bool { return false }}
	w := httptest.NewRecorder()
	if err := s.Get(w, httptest.NewRequest(http.MethodGet, "/api/health", nil), nil, false); err != nil {
		t.Fatal(err)
	}
	if w.Code != 503 || strings.TrimSpace(w.Body.String()) != `{"status":"starting"}` {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
}

func TestGetSaysNoDisplay(t *testing.T) {
	for _, headless := range []func() bool{nil, func() bool { return false }, func() bool { return true }} {
		s := &Service{Headless: headless}
		w := httptest.NewRecorder()
		if err := s.Get(w, httptest.NewRequest(http.MethodGet, "/api/health", nil), nil, false); err != nil {
			t.Fatal(err)
		}
		if got, want := strings.Contains(w.Body.String(), `"display":false`), headless != nil && headless(); got != want {
			t.Fatalf("display:false said %v, want %v: %s", got, want, w.Body.String())
		}
	}
}

func TestGetRemoteScreen(t *testing.T) {
	cases := []struct {
		name     string
		headless func() bool
		remote   func(context.Context) bool
		wantRS   string // empty = omitted
		wantNoD  bool
	}{
		{"nil remote nil headless", nil, nil, "", false},
		{"remote false non-headless", func() bool { return false }, func(context.Context) bool { return false }, `"remoteScreen":false`, true},
		{"remote true non-headless", func() bool { return false }, func(context.Context) bool { return true }, `"remoteScreen":true`, false},
		{"remote true headless", func() bool { return true }, func(context.Context) bool { return true }, `"remoteScreen":true`, true},
		{"remote false headless", func() bool { return true }, func(context.Context) bool { return false }, `"remoteScreen":false`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Service{Headless: tc.headless, RemoteScreen: tc.remote}
			w := httptest.NewRecorder()
			if err := s.Get(w, httptest.NewRequest(http.MethodGet, "/api/health", nil), nil, false); err != nil {
				t.Fatal(err)
			}
			body := w.Body.String()
			if tc.wantRS == "" {
				if strings.Contains(body, `"remoteScreen"`) {
					t.Fatalf("unexpected remoteScreen field: %s", body)
				}
			} else if !strings.Contains(body, tc.wantRS) {
				t.Fatalf("want %s in %s", tc.wantRS, body)
			}
			if got := strings.Contains(body, `"display":false`); got != tc.wantNoD {
				t.Fatalf("display:false got %v, want %v: %s", got, tc.wantNoD, body)
			}
		})
	}
}
