package netdrive

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// FloppyExt are the raw 512-byte sector floppy/disk image extensions served
// directly from the library.
var FloppyExt = map[string]bool{".img": true, ".ima": true, ".vfd": true, ".dsk": true, ".flp": true}

// IsFloppyName reports whether name has a floppy/disk image extension.
func IsFloppyName(name string) bool {
	return FloppyExt[strings.ToLower(filepath.Ext(name))]
}

// Slot is the media state of one LanDisc slot as seen by NetDrive.
type Slot struct {
	Name       string
	Path       string // cooked 2048-byte image (slots/<slot>/raw/disc.iso)
	Generation uint64
	Loaded     bool
	SourcePath string // original library image, used to check raw sectors
	Image      string // library-relative name of the original image
}

// Server is a read-only mTCP NetDrive UDP server.
type Server struct {
	Listen      string
	LibraryRoot string
	Slots       func() []Slot
	Log         *slog.Logger
	// IdleTimeout drops sessions with no traffic. Zero means 30 minutes.
	IdleTimeout time.Duration
	// DisableReadAhead stops the server from sending optional read-ahead packets.
	DisableReadAhead bool
	// ReproduceReadErrors makes reads of raw-image sectors stored with a bad
	// EDC fail. Default is on. ReadErrorsOff lists library images (paths or
	// file names) for which read errors are not reproduced.
	ReproduceReadErrors *bool
	ReadErrorsOff       []string

	mu        sync.Mutex
	sessions  map[uint16]*session
	nextID    uint16
	connects  map[string]*connectCache // client addr -> last connect reply
	conn      *net.UDPConn
	addr      net.Addr
	rawErrors map[string]*rawErrorEntry
}

type connectCache struct {
	seq  uint16
	resp []byte
	id   uint16
}

type session struct {
	id         uint16
	client     string
	version    uint16
	clientType uint16
	blockSize  int64
	name       string
	slot       string // slot name if backed by a slot
	path       string
	generation uint64
	source     string
	image      string
	file       *os.File
	size       int64
	lastSeq    uint16
	haveSeq    bool
	lastResp   []byte
	lastSeen   time.Time
}

// clientIP returns the sender's IP address without the UDP source port.
func clientIP(from *net.UDPAddr) string {
	if from == nil || from.IP == nil {
		return ""
	}
	if ip := from.IP.To16(); ip != nil {
		return ip.String()
	}
	return from.IP.String()
}

func (s *Server) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// Addr returns the bound address, or nil before the listener starts.
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addr
}

// ListenAndServe serves until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	if addr == "" {
		addr = s.Listen
	}
	if addr == "" {
		addr = ":2002"
	}
	ua, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return err
	}
	conn, err := net.ListenUDP("udp", ua)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.conn = conn
	s.addr = conn.LocalAddr()
	if s.sessions == nil {
		s.sessions = map[uint16]*session{}
	}
	if s.connects == nil {
		s.connects = map[string]*connectCache{}
	}
	if s.nextID == 0 {
		s.nextID = 32768
	}
	s.mu.Unlock()
	s.log().Info("netdrive listening", "addr", conn.LocalAddr().String())

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-done:
		}
	}()
	go s.reapLoop(done)

	buf := make([]byte, 65535)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil {
				s.closeAll()
				return nil
			}
			return err
		}
		pkt := make([]byte, n)
		copy(pkt, buf[:n])
		for _, resp := range s.handle(from, pkt) {
			if _, err := conn.WriteToUDP(resp, from); err != nil {
				s.log().Debug("netdrive write", "err", err)
			}
		}
	}
}

func (s *Server) closeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sess := range s.sessions {
		sess.file.Close()
		delete(s.sessions, id)
	}
	for name, e := range s.rawErrors {
		if e.disc != nil {
			e.disc.Close()
		}
		delete(s.rawErrors, name)
	}
}

func (s *Server) idle() time.Duration {
	if s.IdleTimeout > 0 {
		return s.IdleTimeout
	}
	return 30 * time.Minute
}

func (s *Server) reapLoop(done <-chan struct{}) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case now := <-t.C:
			s.mu.Lock()
			for id, sess := range s.sessions {
				if now.Sub(sess.lastSeen) > s.idle() {
					sess.file.Close()
					delete(s.sessions, id)
				}
			}
			s.mu.Unlock()
		}
	}
}

// Sessions returns the number of open sessions.
func (s *Server) Sessions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

func (s *Server) handle(from *net.UDPAddr, pkt []byte) [][]byte {
	h, err := parseHeader(pkt)
	if err != nil {
		return nil
	}
	if h.Op == opConnect {
		return s.handleConnect(from, h, pkt)
	}
	if h.Version != 1 && h.Version != 2 && h.Version != 3 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[h.Session]
	// Match the client IP, not IP:port. NETDRIVE.EXE opens each drive session
	// from its own ephemeral UDP port, but the resident NETDRIVE.SYS driver
	// sends reads and disconnects for every drive from one shared port.
	// Replies still go back to from, the address that sent this packet.
	if sess == nil || sess.client != clientIP(from) {
		if h.Op == opDisconnect {
			// Unknown session: tell the client, it cleans up anyway.
			return [][]byte{fail(h, "no such session")}
		}
		return [][]byte{fail(h, "no such session")}
	}
	if h.Version != sess.version {
		return [][]byte{fail(h, "protocol version changed")}
	}
	sess.lastSeen = time.Now()

	if sess.haveSeq && h.Sequence == sess.lastSeq {
		// Retry of the last command: replay the stored response.
		if sess.lastResp != nil {
			return [][]byte{sess.lastResp}
		}
	} else if sess.haveSeq && h.Sequence != uint16(sess.lastSeq+1) {
		// Older duplicate or out-of-order packet.
		return nil
	}

	var resp []byte
	var extra [][]byte
	switch h.Op {
	case opDisconnect:
		resp = h.append(nil)
		resp = append(resp, "OK"...)
		sess.file.Close()
		delete(s.sessions, sess.id)
		return [][]byte{resp}
	case opRead:
		resp, extra = s.handleRead(sess, h, pkt)
	case opWrite, opWriteVerify:
		resp = fail(h, "image is read-only")
	case opMarkCP, opGotoCP, opListCP:
		resp = fail(h, "checkpoints are not supported")
	case opMediaStatus:
		resp = s.handleMediaStatus(sess, h)
	default:
		resp = fail(h, "unsupported operation")
	}
	sess.lastSeq = h.Sequence
	sess.haveSeq = true
	sess.lastResp = resp
	return append([][]byte{resp}, extra...)
}

func (s *Server) handleConnect(from *net.UDPAddr, h header, pkt []byte) [][]byte {
	if h.Version != 1 && h.Version != 2 && h.Version != 3 {
		// Unknown version: answer with our version so the client can tell.
		h.Version = 3
		return [][]byte{fail(h, "unsupported protocol version")}
	}
	req, err := parseConnect(h, pkt)
	if err != nil {
		return [][]byte{fail(h, "bad connect request")}
	}
	key := from.String() // connect retries come from the same NETDRIVE.EXE port
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.connects[key]; c != nil && c.seq == h.Sequence {
		if sess := s.sessions[c.id]; sess != nil || c.id == 0 {
			return [][]byte{c.resp}
		}
	}

	clientType := req.ClientType
	if clientType == clientUnknown {
		clientType = clientBlock
	}
	if clientType != clientBlock && clientType != clientOptical {
		resp := fail(h, "unsupported client type")
		s.connects[key] = &connectCache{seq: h.Sequence, resp: resp}
		return [][]byte{resp}
	}
	block := int64(req.BlockSize)
	if block == 0 {
		block = 512
	}
	// The DOS client always talks in 512-byte blocks. Accept 2048 only when a
	// client explicitly asks for it.
	if block != 512 && block != 2048 {
		resp := fail(h, "unsupported block size")
		s.connects[key] = &connectCache{seq: h.Sequence, resp: resp}
		return [][]byte{resp}
	}

	src, err := s.resolve(req.Image, clientType)
	if err != nil {
		resp := fail(h, err.Error())
		s.connects[key] = &connectCache{seq: h.Sequence, resp: resp}
		return [][]byte{resp}
	}
	f, err := os.Open(src.path)
	if err != nil {
		resp := fail(h, "image not available")
		s.connects[key] = &connectCache{seq: h.Sequence, resp: resp}
		return [][]byte{resp}
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		resp := fail(h, "image not available")
		s.connects[key] = &connectCache{seq: h.Sequence, resp: resp}
		return [][]byte{resp}
	}

	id := s.allocID()
	if id == 0 {
		f.Close()
		resp := fail(h, "too many sessions")
		return [][]byte{resp}
	}
	sess := &session{
		id: id, client: clientIP(from), version: h.Version, clientType: clientType, blockSize: block,
		name: req.Image, slot: src.slot, path: src.path, generation: src.generation,
		source: src.source, image: src.image,
		file: f, size: st.Size(), lastSeq: h.Sequence, haveSeq: true, lastSeen: time.Now(),
	}

	rh := h
	rh.Session = id
	rh.Result = resultOK
	resp := rh.append(nil)
	resp = appendConnectPayload(resp, sess)
	sess.lastResp = resp
	s.sessions[id] = sess
	s.connects[key] = &connectCache{seq: h.Sequence, resp: resp, id: id}
	s.log().Info("netdrive connect", "session", id, "image", req.Image, "client_type", clientType, "bytes", sess.size)
	return [][]byte{resp}
}

func (s *Server) allocID() uint16 {
	for i := 0; i < 32766; i++ {
		id := s.nextID
		s.nextID++
		if s.nextID < 32768 || s.nextID == 65535 {
			s.nextID = 32768
		}
		if id >= 32768 && id < 65535 {
			if _, used := s.sessions[id]; !used {
				return id
			}
		}
	}
	return 0
}

func appendConnectPayload(resp []byte, sess *session) []byte {
	var b [8]byte
	size32 := sess.size
	if size32 > 0xffffffff {
		size32 = 0xffffffff
	}
	binary.LittleEndian.PutUint32(b[0:4], uint32(size32))
	resp = append(resp, b[0:4]...)
	binary.LittleEndian.PutUint16(b[0:2], flagReadOnly)
	resp = append(resp, b[0:2]...)
	if sess.clientType == clientOptical {
		sectors := cdSectors(sess.file, sess.size)
		binary.LittleEndian.PutUint32(b[0:4], sectors)
		resp = append(resp, b[0:4]...)
		// Lead-out MSF, stored as frames, seconds, minutes, 0. CD addresses
		// carry the 150-frame (2 second) offset.
		total := sectors + 150
		resp = append(resp, byte(total%75), byte((total/75)%60), byte(total/(75*60)), 0)
		binary.LittleEndian.PutUint64(b[0:8], uint64(sess.size))
		resp = append(resp, b[0:8]...)
		return resp
	}
	boot := make([]byte, 64)
	n, _ := sess.file.ReadAt(boot, 0)
	if n < 64 {
		for i := n; i < 64; i++ {
			boot[i] = 0
		}
	}
	resp = append(resp, boot...)
	media := boot[21]
	fat := make([]byte, 1)
	if _, err := sess.file.ReadAt(fat, 512); err == nil && fat[0] != 0 {
		media = fat[0]
	}
	return append(resp, media)
}

// cdSectors returns the number of 2048-byte sectors. It prefers the volume
// space size in the ISO 9660 primary volume descriptor, and otherwise uses the
// file size.
func cdSectors(f *os.File, size int64) uint32 {
	pvd := make([]byte, 2048)
	if n, err := f.ReadAt(pvd, 16*2048); (err == nil || err == io.EOF) && n >= 88 && string(pvd[1:6]) == "CD001" {
		if v := binary.LittleEndian.Uint32(pvd[80:84]); v > 0 {
			return v
		}
	}
	return uint32((size + 2047) / 2048)
}

func (s *Server) handleRead(sess *session, h header, pkt []byte) ([]byte, [][]byte) {
	if err := s.checkMedia(sess); err != nil {
		return fail(h, err.Error()), nil
	}
	if h.Count == 0 {
		return fail(h, "zero length read"), nil
	}
	bs := sess.blockSize
	length := int64(h.Count) * bs
	if length > maxPayload {
		return fail(h, "read too large"), nil
	}
	off := int64(h.StartLBA) * bs
	if off < 0 || off+length > sess.size {
		return fail(h, "read past end of image"), nil
	}
	if bad := s.badSector(sess, off, length); bad >= 0 {
		return badSectorReply(h, bad), nil
	}
	data := make([]byte, length)
	if _, err := sess.file.ReadAt(data, off); err != nil && err != io.EOF {
		return fail(h, "read error"), nil
	}
	rh := h
	rh.Result = resultOK
	resp := append(rh.append(nil), data...)

	var extra [][]byte
	if h.Version >= 3 && !s.DisableReadAhead {
		hint := parseReadHint(h, pkt)
		extra = s.readAhead(sess, h, hint)
	}
	return resp, extra
}

func (s *Server) readAhead(sess *session, h header, hint readHint) [][]byte {
	if hint.MaxAhead == 0 || hint.Remaining <= h.Count {
		return nil
	}
	want := int(hint.Remaining - h.Count)
	if int(hint.MaxAhead) < want {
		want = int(hint.MaxAhead)
	}
	bs := sess.blockSize
	per := int(maxPayload / bs)
	if per < 1 {
		per = 1
	}
	next := int64(h.StartLBA) + int64(h.Count)
	var out [][]byte
	for want > 0 {
		n := per
		if n > want {
			n = want
		}
		off := next * bs
		length := int64(n) * bs
		if off+length > sess.size {
			break
		}
		// Stop optional read-ahead before a bad sector. The client gets the
		// error when it explicitly reads that sector.
		if s.badSector(sess, off, length) >= 0 {
			break
		}
		data := make([]byte, length)
		if _, err := sess.file.ReadAt(data, off); err != nil && err != io.EOF {
			break
		}
		ah := h
		ah.Op = opReadAhead
		ah.Result = resultOK
		ah.StartLBA = uint32(next)
		ah.Count = uint16(n)
		out = append(out, append(ah.append(nil), data...))
		next += int64(n)
		want -= n
	}
	return out
}


// handleMediaStatus handles the optional LanDisc v0.4.0 op 9 (Media Status).
// It reports the current slot generation, loaded/slot-backed flags, and sector
// count without failing when a slot has been swapped or ejected.
//
// Reply payload (10 bytes after header):
//   0..3  generation   (uint32 LE, low 32 bits of current slot generation)
//   4..5  flags        (uint16 LE: bit 0 = loaded, bit 1 = slot-backed)
//   6..9  sector_count (uint32 LE, 2048-byte sectors for optical, blockSize blocks otherwise)
func (s *Server) handleMediaStatus(sess *session, h header) []byte {
	var gen uint32
	var flags uint16
	var sectors uint32

	if sess.slot != "" && s.Slots != nil {
		flags |= mediaFlagSlotBacked
		gen = uint32(sess.generation)
		for _, sl := range s.Slots() {
			if strings.EqualFold(sl.Name, sess.slot) {
				gen = uint32(sl.Generation)
				if sl.Loaded {
					flags |= mediaFlagLoaded
					if sl.Generation == sess.generation {
						sectors = sessionSectors(sess)
					} else if sl.Path != "" {
						sectors = pathSectors(sl.Path, sess.clientType, sess.blockSize)
					}
				}
				break
			}
		}
	} else {
		gen = uint32(sess.generation)
		flags = mediaFlagLoaded
		sectors = sessionSectors(sess)
	}

	rh := h
	rh.Result = resultOK
	resp := rh.append(nil)
	var b [10]byte
	binary.LittleEndian.PutUint32(b[0:4], gen)
	binary.LittleEndian.PutUint16(b[4:6], flags)
	binary.LittleEndian.PutUint32(b[6:10], sectors)
	return append(resp, b[:]...)
}

func sessionSectors(sess *session) uint32 {
	if sess.clientType == clientOptical {
		return cdSectors(sess.file, sess.size)
	}
	if sess.blockSize <= 0 {
		return 0
	}
	return uint32(sess.size / sess.blockSize)
}

func pathSectors(path string, clientType uint16, blockSize int64) uint32 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return 0
	}
	if clientType == clientOptical {
		return cdSectors(f, st.Size())
	}
	if blockSize <= 0 {
		return 0
	}
	return uint32(st.Size() / blockSize)
}

// checkMedia fails reads when a slot was swapped or ejected after connect, so
// the client reconnects and picks up the new disc.
func (s *Server) checkMedia(sess *session) error {
	if sess.slot == "" || s.Slots == nil {
		return nil
	}
	for _, sl := range s.Slots() {
		if strings.EqualFold(sl.Name, sess.slot) {
			if !sl.Loaded {
				return errors.New("medium ejected; reconnect")
			}
			if sl.Generation != sess.generation {
				return errors.New("medium changed; reconnect")
			}
			return nil
		}
	}
	return errors.New("slot not found")
}

type resolved struct {
	path       string
	slot       string
	generation uint64
	source     string
	image      string
}

func (s *Server) resolve(name string, clientType uint16) (resolved, error) {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "\\", "/")
	name = strings.TrimPrefix(name, "/")
	if name == "" || strings.Contains(name, "..") {
		return resolved{}, errors.New("invalid image name")
	}
	base := name
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	slotRef := base
	if ext := filepath.Ext(slotRef); ext != "" && !strings.Contains(name, "/") {
		slotRef = strings.TrimSuffix(slotRef, ext)
	}
	if s.Slots != nil && !strings.Contains(name, "/") {
		for _, sl := range s.Slots() {
			if strings.EqualFold(sl.Name, slotRef) {
				if !sl.Loaded || sl.Path == "" {
					return resolved{}, fmt.Errorf("slot %s is empty", sl.Name)
				}
				if _, err := os.Stat(sl.Path); err != nil {
					return resolved{}, fmt.Errorf("slot %s is empty", sl.Name)
				}
				return resolved{path: sl.Path, slot: sl.Name, generation: sl.Generation, source: sl.SourcePath, image: sl.Image}, nil
			}
		}
	}
	if s.LibraryRoot == "" {
		return resolved{}, fmt.Errorf("image %q not found", name)
	}
	p, err := findLibrary(s.LibraryRoot, name)
	if err != nil {
		return resolved{}, err
	}
	return resolved{path: p}, nil
}

// findLibrary locates a library file by relative path or unique base name.
// Only floppy/disk extensions and .iso files are served this way.
func findLibrary(root, name string) (string, error) {
	clean := filepath.ToSlash(filepath.Clean(name))
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("invalid image name")
	}
	allowed := func(p string) bool {
		ext := strings.ToLower(filepath.Ext(p))
		return FloppyExt[ext] || ext == ".iso"
	}
	if strings.Contains(clean, "/") {
		if !allowed(clean) {
			return "", fmt.Errorf("image %q is not a supported NetDrive image", name)
		}
		full, err := safeJoin(root, clean)
		if err != nil {
			return "", err
		}
		if st, err := os.Stat(full); err == nil && st.Mode().IsRegular() {
			return full, nil
		}
		// case-insensitive path match
		if p := caseInsensitivePath(root, clean); p != "" {
			return p, nil
		}
		return "", fmt.Errorf("image %q not found", name)
	}
	if !allowed(clean) {
		return "", fmt.Errorf("image %q is not a supported NetDrive image", name)
	}
	var matches []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if strings.EqualFold(d.Name(), clean) && allowed(p) {
			matches = append(matches, p)
		}
		return nil
	})
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("image %q not found", name)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("image %q is ambiguous; use the full path", name)
	}
}

func safeJoin(root, rel string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	p := filepath.Join(absRoot, filepath.FromSlash(rel))
	r, err := filepath.Rel(absRoot, p)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(os.PathSeparator)) {
		return "", errors.New("path escapes library")
	}
	return p, nil
}

func caseInsensitivePath(root, rel string) string {
	cur, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	for _, part := range strings.Split(rel, "/") {
		entries, err := os.ReadDir(cur)
		if err != nil {
			return ""
		}
		found := ""
		for _, e := range entries {
			if strings.EqualFold(e.Name(), part) {
				found = e.Name()
				break
			}
		}
		if found == "" {
			return ""
		}
		cur = filepath.Join(cur, found)
	}
	if st, err := os.Stat(cur); err == nil && st.Mode().IsRegular() {
		return cur
	}
	return ""
}
