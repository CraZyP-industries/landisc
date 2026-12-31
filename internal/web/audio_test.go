package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/landisc/internal/iscsi"
)

func TestWebSlotAudioEndpoints(t *testing.T) {
	dir := t.TempDir()
	raw := make([]byte, 10*2352)
	raw[0] = 0x77
	_ = os.WriteFile(filepath.Join(dir, "t.bin"), raw, 0o644)
	cue := filepath.Join(dir, "t.cue")
	_ = os.WriteFile(cue, []byte("FILE \"t.bin\" BINARY\n  TRACK 01 AUDIO\n    INDEX 01 00:00:00\n"), 0o644)

	is := &iscsi.Server{
		Slots: func() []iscsi.Slot {
			return []iscsi.Slot{{Name: "disc1", ISOPath: cue, SourcePath: cue, Generation: 1, Loaded: true}}
		},
	}
	srv := &Server{Audio: is}
	h := srv.Handler()

	// GET state
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/slots/disc1/audio/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("state status=%d body=%s", rec.Code, rec.Body.String())
	}
	var snap iscsi.AudioSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil || snap.SampleRate != 44100 {
		t.Fatalf("state json=%s err=%v", rec.Body.String(), err)
	}

	// POST control (play)
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/slots/disc1/audio/control", bytes.NewBufferString(`{"action":"play","start_lba":0,"end_lba":10}`))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("control status=%d body=%s", rec.Code, rec.Body.String())
	}

	// GET stream (wav)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/slots/disc1/audio/stream?start=0&end=2&format=wav", nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != 44+2*2352 || rec.Body.Bytes()[44] != 0x77 {
		t.Fatalf("stream status=%d len=%d", rec.Code, rec.Body.Len())
	}
}
