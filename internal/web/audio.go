package web

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/CraZyP-industries/landisc/internal/iscsi"
)

// AudioProvider exposes drive-side CD-DA playback state and bit-exact 44.1 kHz
// 16-bit stereo PCM streaming for a slot. Implemented by *iscsi.Server.
type AudioProvider interface {
	AudioSnapshot(slotName string) (iscsi.AudioSnapshot, bool)
	SetAudioControl(slotName, action string, startLBA, endLBA int64, volL, volR *byte) (iscsi.AudioSnapshot, error)
	StreamAudioPCM(slotName string, startLBA, endLBA int64, wav bool, w io.Writer) (int64, error)
}

func (s *Server) handleSlotAudio(w http.ResponseWriter, r *http.Request, slotName, sub string) {
	if s.Audio == nil {
		apiError(w, 503, "audio_unavailable", "CD audio streaming requires iSCSI server")
		return
	}
	switch sub {
	case "state":
		snap, ok := s.Audio.AudioSnapshot(slotName)
		if !ok {
			apiError(w, 404, "slot_not_found", "unknown slot")
			return
		}
		writeJSON(w, 200, snap)

	case "control":
		if r.Method != http.MethodPost {
			apiError(w, 405, "method_not_allowed", "POST required")
			return
		}
		var req struct {
			Action      string `json:"action"`
			StartLBA    int64  `json:"start_lba"`
			EndLBA      int64  `json:"end_lba"`
			VolumeLeft  *byte  `json:"volume_left"`
			VolumeRight *byte  `json:"volume_right"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			apiError(w, 400, "bad_request", err.Error())
			return
		}
		snap, err := s.Audio.SetAudioControl(slotName, req.Action, req.StartLBA, req.EndLBA, req.VolumeLeft, req.VolumeRight)
		if err != nil {
			apiError(w, 400, "audio_control_failed", err.Error())
			return
		}
		writeJSON(w, 200, snap)

	case "stream":
		q := r.URL.Query()
		var startLBA, endLBA int64
		if v := q.Get("start"); v != "" {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				startLBA = n
			}
		} else if snap, ok := s.Audio.AudioSnapshot(slotName); ok && snap.Status == "playing" {
			startLBA = snap.PositionLBA
			endLBA = snap.EndLBA
		}
		if v := q.Get("end"); v != "" {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				endLBA = n
			}
		}
		wav := q.Get("format") == "wav"
		if wav {
			w.Header().Set("Content-Type", "audio/wav")
		} else {
			w.Header().Set("Content-Type", "audio/L16; rate=44100; channels=2")
		}
		w.Header().Set("Cache-Control", "no-store")
		if _, err := s.Audio.StreamAudioPCM(slotName, startLBA, endLBA, wav, w); err != nil {
			// If nothing was written yet, return an error status.
			http.Error(w, err.Error(), http.StatusBadRequest)
		}

	default:
		apiError(w, 404, "not_found", "unknown audio endpoint")
	}
}
