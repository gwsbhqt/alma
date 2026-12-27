package herdr

import (
	"context"
	"time"
)

// loadDisplay asks the host whether it has a desktop at all: its
// /api/health says `display: false` on a server nobody is signed in to,
// or `remoteScreen: false` when remote screen sharing is turned off,
// where Remote Desktop has nothing to show (Discord: Kayphoon). Asked each
// time the host is reached, as either may have changed since. An older
// Alma doesn't say, and is taken to have one.
func (s *Store) loadDisplay(ctx context.Context) {
	r, err := s.Backend.Get(ctx, "/api/health")
	if err != nil || !r.OK {
		return
	}
	obj := jobj(r.JSON)
	hasDisplay, saidDisplay := obj["display"].(bool)
	hasRemote, saidRemote := obj["remoteScreen"].(bool)
	none := (saidDisplay && !hasDisplay) || (saidRemote && !hasRemote)
	if st := s.State(); st.DisplayAsked && st.NoDisplay == none {
		return
	}
	s.update(func(st *State) { st.DisplayAsked, st.NoDisplay = true, none })
}

// RefreshDisplay re-checks the host's /api/health display capability.
func (s *Store) RefreshDisplay() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		s.loadDisplay(ctx)
	}()
}
