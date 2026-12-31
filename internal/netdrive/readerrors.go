package netdrive

import (
	"fmt"

	"github.com/CraZyP-industries/landisc/internal/rawdisc"
)

// rawErrorEntry caches the bad-sector checks for one slot, so clients that
// reconnect to the same disc do not rescan the whole raw image. Access is
// protected by Server.mu.
type rawErrorEntry struct {
	generation uint64
	source     string
	image      string
	cooked     int64
	disc       *rawdisc.Disc // nil when error reproduction does not apply
}

// badSector returns the first unreadable 2048-byte CD sector touched by the
// byte range, or -1. All four 512-byte NetDrive blocks of a bad CD sector fail.
func (s *Server) badSector(sess *session, off, length int64) int64 {
	if sess.slot == "" || sess.source == "" || length <= 0 {
		return -1
	}
	if s.ReproduceReadErrors != nil && !*s.ReproduceReadErrors {
		return -1
	}
	cooked := (sess.size + 2047) / 2048
	e, ok := s.rawErrors[sess.slot]
	if !ok || e.generation != sess.generation || e.source != sess.source || e.image != sess.image || e.cooked != cooked {
		if ok && e.disc != nil {
			e.disc.Close()
		}
		e = &rawErrorEntry{generation: sess.generation, source: sess.source, image: sess.image, cooked: cooked}
		if !rawdisc.ReadErrorsOff(sess.source, sess.image, s.ReadErrorsOff) {
			if d, err := rawdisc.Open(sess.source, cooked); err == nil {
				// Keep only the bad-sector map; the raw files are not needed
				// after the scan.
				d.BadCount()
				d.Close()
				e.disc = d
			}
		}
		if s.rawErrors == nil {
			s.rawErrors = map[string]*rawErrorEntry{}
		}
		s.rawErrors[sess.slot] = e
	}
	if e.disc == nil {
		return -1
	}
	first := off / 2048
	last := (off + length - 1) / 2048
	return e.disc.FirstBad(first, last-first+1)
}

func badSectorReply(h header, lba int64) []byte {
	return fail(h, fmt.Sprintf("read error: unreadable sector %d", lba))
}
