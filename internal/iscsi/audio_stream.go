package iscsi

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/CraZyP-industries/landisc/internal/discimage"
	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

// AudioSnapshot is a JSON-serializable view of a slot's CD-DA playback state,
// used by the generic audio streaming endpoint to drive client software
// playback, emulators, or an external CD-IN hardware DAC bridge.
type AudioSnapshot struct {
	Slot          string `json:"slot"`
	Status        string `json:"status"`
	StatusCode    byte   `json:"status_code"`
	StartLBA      int64  `json:"start_lba"`
	EndLBA        int64  `json:"end_lba"`
	PositionLBA   int64  `json:"position_lba"`
	PositionMS    int64  `json:"position_ms"`
	SampleRate    int    `json:"sample_rate"`
	Channels      int    `json:"channels"`
	BitsPerSample int    `json:"bits_per_sample"`
	VolumeLeft    byte   `json:"volume_left"`
	VolumeRight   byte   `json:"volume_right"`
	Port0         byte   `json:"port0"`
	Port1         byte   `json:"port1"`
	Generation    uint64 `json:"generation"`
}

func audioStatusName(code byte) string {
	switch code {
	case audioPlaying:
		return "playing"
	case audioPaused:
		return "paused"
	case audioCompleted:
		return "completed"
	default:
		return "stopped"
	}
}

func (a *audioState) ensureVolumeDefaults() {
	if !a.volInit {
		a.port0 = 0x01
		a.volLeft = 0xff
		a.port1 = 0x02
		a.volRight = 0xff
		a.volInit = true
	}
}

// AudioSnapshot returns the current CD-DA playback state for slotName.
func (s *Server) AudioSnapshot(slotName string) (AudioSnapshot, bool) {
	sl, ok := s.findSlot(slotName)
	if !ok {
		return AudioSnapshot{}, false
	}
	s.audioMu.Lock()
	defer s.audioMu.Unlock()
	if s.audioStates == nil {
		s.audioStates = map[string]*audioState{}
	}
	a := s.audioStates[slotName]
	if a == nil {
		a = &audioState{status: audioStopped}
		s.audioStates[slotName] = a
	}
	a.ensureVolumeDefaults()
	if a.gen != sl.Generation || a.source != sl.SourcePath {
		*a = audioState{
			gen: sl.Generation, source: sl.SourcePath, status: audioStopped,
			port0: a.port0, volLeft: a.volLeft, port1: a.port1, volRight: a.volRight, volInit: true,
		}
	}
	now := s.now()
	a.update(now)
	pos := a.position(now)
	if a.status == audioCompleted && pos > 0 {
		pos--
	}
	return AudioSnapshot{
		Slot:          slotName,
		Status:        audioStatusName(a.status),
		StatusCode:    a.status,
		StartLBA:      a.start,
		EndLBA:        a.end,
		PositionLBA:   pos,
		PositionMS:    pos * 1000 / audioSectorsPerSecond,
		SampleRate:    44100,
		Channels:      2,
		BitsPerSample: 16,
		VolumeLeft:    a.volLeft,
		VolumeRight:   a.volRight,
		Port0:         a.port0,
		Port1:         a.port1,
		Generation:    sl.Generation,
	}, true
}

// SetAudioControl allows the generic control endpoint to play, pause, resume,
// stop, or update left/right channel volumes for a slot.
func (s *Server) SetAudioControl(slotName, action string, startLBA, endLBA int64, volL, volR *byte) (AudioSnapshot, error) {
	sl, ok := s.findSlot(slotName)
	if !ok {
		return AudioSnapshot{}, fmt.Errorf("slot %q not found", slotName)
	}
	s.audioMu.Lock()
	if s.audioStates == nil {
		s.audioStates = map[string]*audioState{}
	}
	a := s.audioStates[slotName]
	if a == nil {
		a = &audioState{status: audioStopped}
		s.audioStates[slotName] = a
	}
	a.ensureVolumeDefaults()
	a.gen = sl.Generation
	a.source = sl.SourcePath
	now := s.now()
	switch action {
	case "play":
		a.play(startLBA, endLBA, now)
	case "pause":
		a.pause(false, now)
	case "resume":
		a.pause(true, now)
	case "stop":
		a.stop(now)
	case "volume":
		if volL != nil {
			a.volLeft = *volL
		}
		if volR != nil {
			a.volRight = *volR
		}
	default:
		s.audioMu.Unlock()
		return AudioSnapshot{}, fmt.Errorf("unknown audio action %q", action)
	}
	s.audioMu.Unlock()
	snap, _ := s.AudioSnapshot(slotName)
	return snap, nil
}

// StreamAudioPCM streams bit-exact 44.1 kHz 16-bit signed little-endian stereo
// PCM audio for [startLBA, endLBA) from the slot's raw image. When wav is true,
// a 44-byte RIFF/WAVE header is written first.
func (s *Server) StreamAudioPCM(slotName string, startLBA, endLBA int64, wav bool, w io.Writer) (int64, error) {
	sl, ok := s.findSlot(slotName)
	if !ok || !sl.Loaded || sl.SourcePath == "" {
		return 0, fmt.Errorf("slot %q has no loaded image", slotName)
	}
	d, err := rawdisc.Open(sl.SourcePath, 0)
	if err != nil {
		return 0, err
	}
	defer d.Close()

	if endLBA <= 0 || endLBA > d.LeadOut {
		endLBA = d.LeadOut
	}
	if startLBA < 0 {
		startLBA = 0
	}
	if startLBA >= endLBA {
		return 0, fmt.Errorf("empty audio range [%d, %d)", startLBA, endLBA)
	}

	var written int64
	if wav {
		if err := discimage.WriteWAVHeader(w, uint32((endLBA-startLBA)*2352)); err != nil {
			return 0, err
		}
		written += 44
	}
	base := d.Base()
	zero := make([]byte, 2352)
	for dlba := startLBA; dlba < endLBA; dlba++ {
		sec, _, ok := d.RawSector(dlba - base)
		if !ok || len(sec) < 2352 {
			sec = zero
		}
		n, err := w.Write(sec[:2352])
		written += int64(n)
		if err != nil {
			return written, err
		}
	}
	return written, nil
}

func (s *Server) findSlot(name string) (Slot, bool) {
	if s.Slots == nil {
		return Slot{}, false
	}
	for _, sl := range s.Slots() {
		if sl.Name == name {
			return sl, true
		}
	}
	return Slot{}, false
}

// handleScan answers SCAN (0xBA, MMC-3) by positioning the audio play state
// at the requested starting address (LBA, MSF, or Track Number).
func (cn *conn) handleScan(itt uint32, h, cdb []byte, lunChanged bool) error {
	if ok, err := cn.audioReady(itt, h, lunChanged); !ok {
		return err
	}
	addrType := (cdb[9] >> 6) & 0x03
	var start int64
	switch addrType {
	case 0x00: // LBA
		start = int64(binary.BigEndian.Uint32(cdb[2:6]))
	case 0x01: // MSF
		start = msfToLBA(cdb[3], cdb[4], cdb[5])
	case 0x02: // Track number
		start = cn.trackStartLBA(int(cdb[5]))
	default:
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}
	blocks := int64(cn.mediumBlocks())
	if start < 0 || start >= blocks {
		return cn.check(itt, h, 0x05, 0x21, 0x00)
	}
	return cn.startPlay(itt, h, start, blocks)
}

func (cn *conn) trackStartLBA(num int) int64 {
	if _, d := cn.rawDisc(); d != nil {
		for _, t := range d.Tracks {
			if t.Number == num {
				return t.Start - d.Base()
			}
		}
	}
	return 0
}

// audioControlPage returns the current Mode Page 0x0E bytes for MODE SENSE.
func (cn *conn) audioControlPage() []byte {
	cn.s.audioMu.Lock()
	defer cn.s.audioMu.Unlock()
	a := cn.audio()
	a.ensureVolumeDefaults()
	return []byte{
		0x0e, 0x0e, 0x04, 0x00, 0x00, 0x00, 0x00, 0x4b,
		a.port0, a.volLeft, a.port1, a.volRight,
		0x00, 0x00, 0x00, 0x00,
	}
}

// setAudioControlPage updates Mode Page 0x0E port/volume settings from MODE SELECT.
func (cn *conn) setAudioControlPage(page []byte) {
	if len(page) < 12 {
		return
	}
	cn.s.audioMu.Lock()
	defer cn.s.audioMu.Unlock()
	a := cn.audio()
	a.port0 = page[8]
	a.volLeft = page[9]
	a.port1 = page[10]
	a.volRight = page[11]
	a.volInit = true
}
