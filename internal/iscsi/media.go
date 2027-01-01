package iscsi

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
)

const maxMediaStates = 4096

type mediaKey struct {
	initiator string
	slot      string
	lun       uint64
}

type mediaState struct {
	generation     uint64
	initialUA      bool
	gesnGeneration uint64
	initialGESN    bool
	lastUsed       uint64
}

type mediaTracker struct {
	states map[mediaKey]*mediaState
	clock  uint64
}

// mediaKey identifies the initiator independently of its TCP connection.
// Each slot is a separate target, and only LUN 0 is supported.
func (cn *conn) mediaKey(sl Slot) mediaKey {
	id := "name:" + cn.initiator
	if cn.initiator == "" {
		host := cn.id
		if h, _, err := net.SplitHostPort(cn.id); err == nil {
			host = h
		}
		id = "host:" + host
	}
	if len(id) > 255 {
		sum := sha256.Sum256([]byte(id))
		id = "sha256:" + hex.EncodeToString(sum[:])
	}
	return mediaKey{initiator: id, slot: sl.Name, lun: 0}
}

// Caller holds s.mu. A new target instance cannot know what disc an initiator
// saw before a restart, so first contact is treated as a possible media change.
func (s *Server) mediaState(k mediaKey, gen uint64) *mediaState {
	t := &s.media
	if t.states == nil {
		t.states = make(map[mediaKey]*mediaState)
	}
	t.clock++
	if st, ok := t.states[k]; ok {
		st.lastUsed = t.clock
		return st
	}
	if len(t.states) >= maxMediaStates {
		// Eviction is safe: the next contact produces another media-change notice.
		var oldest mediaKey
		var age uint64
		first := true
		for key, st := range t.states {
			if first || st.lastUsed < age {
				oldest, age, first = key, st.lastUsed, false
			}
		}
		delete(t.states, oldest)
	}
	st := &mediaState{
		generation: gen, initialUA: true,
		gesnGeneration: gen, initialGESN: true,
		lastUsed: t.clock,
	}
	t.states[k] = st
	return st
}

func (cn *conn) mediaChanged() bool {
	return cn.mediaChangedMode(true)
}

func (cn *conn) peekMediaChanged() bool {
	return cn.mediaChangedMode(false)
}

func (cn *conn) mediaChangedMode(consume bool) bool {
	sl, ok := cn.current()
	if !ok || sl.Loading || cn.s.inGap(sl.Name) {
		return false
	}
	k := cn.mediaKey(sl)
	cn.s.mu.Lock()
	defer cn.s.mu.Unlock()
	st := cn.s.mediaState(k, sl.Generation)
	changed := st.initialUA || st.generation != sl.Generation
	if consume {
		st.generation = sl.Generation
		st.initialUA = false
		if changed {
			cn.reportedMedia = &k
		}
	}
	return changed
}

func (cn *conn) gesnMediaChanged() bool {
	sl, ok := cn.current()
	if !ok || sl.Loading || cn.s.inGap(sl.Name) {
		return false
	}
	k := cn.mediaKey(sl)
	cn.s.mu.Lock()
	defer cn.s.mu.Unlock()
	st := cn.s.mediaState(k, sl.Generation)
	changed := st.initialGESN || st.gesnGeneration != sl.Generation
	st.gesnGeneration = sl.Generation
	st.initialGESN = false
	return changed
}

// restoreMediaChange keeps the notification if the response could not be sent.
func (cn *conn) restoreMediaChange(k mediaKey) {
	cn.s.mu.Lock()
	defer cn.s.mu.Unlock()
	if st, ok := cn.s.media.states[k]; ok {
		st.initialUA = true
	}
}

func reportsMediaChange(cdb []byte) bool {
	switch cdb[0] {
	case 0x00, 0x03, 0x25, 0x28, 0xa8, 0xbe, 0xb9,
		0x42, 0x43, 0x51, 0x52, 0xa4, 0xad,
		0x45, 0x47, 0xa5, 0x48, 0x4b, 0xba, 0x4e:
		return true
	case 0x9e:
		return cdb[1]&0x1f == 0x10
	}
	return false
}
