package slots

type slotSnapshot struct {
	Slot
	loading bool
}

// MediaState is a slot snapshot for media servers.
type MediaState struct {
	Slot
	Loading bool
}

// Caller holds s.mu.
func (s *slot) beginChange() {
	s.snapshot.Store(&slotSnapshot{Slot: s.Slot, loading: true})
}

// Caller holds s.mu, or owns s during initialization.
func (s *slot) publishSnapshot() {
	s.snapshot.Store(&slotSnapshot{Slot: s.Slot})
}

// MediaSlots returns the current media state without waiting for loads or
// ejects. A slot being changed is marked Loading.
func (m *Manager) MediaSlots() []MediaState {
	out := make([]MediaState, 0, len(m.slots))
	for _, s := range m.slots {
		v := s.snapshot.Load()
		out = append(out, MediaState{Slot: v.Slot, Loading: v.loading})
	}
	return out
}
