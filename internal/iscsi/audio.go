package iscsi

import (
	"encoding/binary"
	"time"
)

// CD audio playback emulation.
//
// An iSCSI CD-ROM cannot send sound to the client's speakers, so PLAY AUDIO
// is emulated the way virtual drives do it: the drive reports the audio
// status and a play position that advances in real time (75 sectors per
// second), and READ SUB-CHANNEL returns that position while playing. Games
// that wait for a track to finish or poll the position keep working, but no
// sound is produced.

// Audio status codes in the READ SUB-CHANNEL header (MMC-3 table 172).
const (
	audioPlaying   = 0x11
	audioPaused    = 0x12
	audioCompleted = 0x13
	audioStopped   = 0x15 // no current audio status to return
)

// audioSectorsPerSecond is the CD-DA sector rate.
const audioSectorsPerSecond = 75

type audioState struct {
	gen    uint64
	source string
	status byte
	start  int64 // first sector of the play range
	end    int64 // one past the last sector of the play range
	pos      int64 // position when paused, stopped or completed
	since    time.Time
	port0    byte
	volLeft  byte
	port1    byte
	volRight byte
	volInit  bool
}

func (s *Server) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

// audio returns the play state of the current slot, reset when the disc changed.
func (cn *conn) audio() *audioState {
	s := cn.s
	sl, ok := cn.current()
	if s.audioStates == nil {
		s.audioStates = map[string]*audioState{}
	}
	a := s.audioStates[cn.slot]
	if a == nil {
		a = &audioState{status: audioStopped}
		s.audioStates[cn.slot] = a
	}
	if ok && (a.gen != sl.Generation || a.source != sl.SourcePath) {
		*a = audioState{gen: sl.Generation, source: sl.SourcePath, status: audioStopped}
	}
	if !ok || !cn.mediumReady() {
		a.status = audioStopped
	}
	return a
}

// position returns the current play position, advancing it for real time.
func (a *audioState) position(now time.Time) int64 {
	if a.status != audioPlaying {
		return a.pos
	}
	adv := int64(now.Sub(a.since) * audioSectorsPerSecond / time.Second)
	if adv < 0 {
		adv = 0
	}
	return a.pos + adv
}

// update finishes playback that reached the end of its range.
func (a *audioState) update(now time.Time) {
	if a.status == audioPlaying && a.position(now) >= a.end {
		a.status = audioCompleted
		a.pos = a.end
	}
}

func (a *audioState) play(start, end int64, now time.Time) {
	if end <= start {
		return // zero-length play: no change
	}
	a.status = audioPlaying
	a.start, a.end, a.pos = start, end, start
	a.since = now
}

func (a *audioState) pause(resume bool, now time.Time) {
	a.update(now)
	switch {
	case !resume && a.status == audioPlaying:
		a.pos = a.position(now)
		a.status = audioPaused
	case resume && a.status == audioPaused:
		a.status = audioPlaying
		a.since = now
	}
}

func (a *audioState) stop(now time.Time) {
	a.update(now)
	if a.status == audioPlaying || a.status == audioPaused {
		a.pos = a.position(now)
	}
	a.status = audioStopped
}

// audioStatus returns the audio status and the play position for READ SUB-CHANNEL.
func (cn *conn) audioStatus() (byte, int64, bool) {
	s := cn.s
	s.audioMu.Lock()
	defer s.audioMu.Unlock()
	a := cn.audio()
	now := s.now()
	a.update(now)
	pos := a.position(now)
	if a.status == audioCompleted && pos > 0 {
		pos-- // the last sector played
	}
	return a.status, pos, a.status == audioPlaying || a.status == audioPaused
}

// audioReady checks unit attention and medium for audio commands.
func (cn *conn) audioReady(itt uint32, h []byte, lunChanged bool) (bool, error) {
	if lunChanged {
		cn.pendingUA = true
		return false, cn.check(itt, h, 0x06, 0x28, 0x00)
	}
	if !cn.mediumReady() {
		return false, cn.check(itt, h, 0x02, 0x3a, 0x00)
	}
	return true, nil
}

func (cn *conn) startPlay(itt uint32, h []byte, start, end int64) error {
	blocks := int64(cn.mediumBlocks())
	if start < 0 || start > blocks || end < 0 {
		return cn.check(itt, h, 0x05, 0x21, 0x00)
	}
	if end > blocks {
		end = blocks
	}
	s := cn.s
	s.audioMu.Lock()
	cn.audio().play(start, end, s.now())
	s.audioMu.Unlock()
	return cn.good(itt, h)
}

// handlePlayAudio answers PLAY AUDIO (10) (0x45), PLAY AUDIO MSF (0x47) and
// PLAY AUDIO (12) (0xA5).
func (cn *conn) handlePlayAudio(itt uint32, h, cdb []byte, lunChanged bool) error {
	if ok, err := cn.audioReady(itt, h, lunChanged); !ok {
		return err
	}
	var start, end int64
	switch cdb[0] {
	case 0x45:
		start = int64(int32(binary.BigEndian.Uint32(cdb[2:6])))
		end = start + int64(binary.BigEndian.Uint16(cdb[7:9]))
	case 0xa5:
		start = int64(int32(binary.BigEndian.Uint32(cdb[2:6])))
		end = start + int64(binary.BigEndian.Uint32(cdb[6:10]))
	case 0x47:
		start = msfToLBA(cdb[3], cdb[4], cdb[5])
		if cdb[6] == 0xff && cdb[7] == 0xff && cdb[8] == 0xff {
			end = int64(cn.mediumBlocks())
		} else {
			end = msfToLBA(cdb[6], cdb[7], cdb[8])
		}
		if cdb[3] == cdb[6] && cdb[4] == cdb[7] && cdb[5] == cdb[8] {
			return cn.good(itt, h)
		}
	}
	if end < start {
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}
	return cn.startPlay(itt, h, start, end)
}

// trackIndexLBA returns the cooked LBA of a track index. Index 0 is the
// pregap when the image records one.
func (cn *conn) trackIndexLBA(track, index int) (int64, bool) {
	blocks := int64(cn.mediumBlocks())
	ts, lead, multi := cn.cookedTracks()
	if !multi {
		if track == 0xaa {
			return blocks, true
		}
		if track == 1 {
			return 0, true
		}
		return 0, false
	}
	if track == 0xaa {
		return lead, true
	}
	for _, t := range ts {
		if t.Number == track {
			st := t.Start
			if index == 0 && t.Index0 >= 0 {
				st = t.Index0
			}
			if st < 0 {
				st = 0
			}
			return st, true
		}
	}
	return 0, false
}

// handlePlayTrackIndex answers the obsolete PLAY AUDIO TRACK INDEX (0x48).
// Play runs from the start of the starting track through the end of the
// ending track.
func (cn *conn) handlePlayTrackIndex(itt uint32, h, cdb []byte, lunChanged bool) error {
	if ok, err := cn.audioReady(itt, h, lunChanged); !ok {
		return err
	}
	st, si, et, ei := int(cdb[4]), int(cdb[5]), int(cdb[7]), int(cdb[8])
	if st == 0 && et == 0 {
		return cn.good(itt, h)
	}
	if et == 0 {
		et = st
	}
	start, ok1 := cn.trackIndexLBA(st, si)
	var end int64
	var ok2 bool
	if ei == 0 {
		end, ok2 = cn.trackIndexLBA(et, 1)
	} else {
		// End of the ending track: the next track's start, or the lead-out.
		end, ok2 = cn.trackIndexLBA(et+1, 0)
		if !ok2 {
			end, ok2 = cn.trackIndexLBA(0xaa, 1)
		}
	}
	if !ok1 || !ok2 {
		return cn.check(itt, h, 0x05, 0x24, 0x00)
	}
	return cn.startPlay(itt, h, start, end)
}

// handlePauseResume answers PAUSE/RESUME (0x4B).
func (cn *conn) handlePauseResume(itt uint32, h, cdb []byte, lunChanged bool) error {
	if ok, err := cn.audioReady(itt, h, lunChanged); !ok {
		return err
	}
	s := cn.s
	s.audioMu.Lock()
	cn.audio().pause(cdb[8]&0x01 != 0, s.now())
	s.audioMu.Unlock()
	return cn.good(itt, h)
}

// stopAudio ends any emulated playback on the current slot.
func (cn *conn) stopAudio() {
	s := cn.s
	s.audioMu.Lock()
	cn.audio().stop(s.now())
	s.audioMu.Unlock()
}

// audioSector reports whether cooked LBA lba lies in an audio track of a raw disc.
func (cn *conn) audioSector(lba int64) bool {
	_, d := cn.rawDisc()
	if d == nil {
		return false
	}
	_, audio, ok := d.RawSector(lba)
	return ok && audio
}
