// Package slots implements the virtual disc slot engine: N slots, materialized
// userspace views, atomic hot-swap, a view cache with a size cap, and state.json.
package slots

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"github.com/CraZyP-industries/landisc/internal/discimage"
	"github.com/CraZyP-industries/landisc/internal/library"
)

// Errors returned by the slot manager.
var (
	ErrSlotNotFound  = errors.New("slot not found")
	ErrImageNotFound = errors.New("image not found")
	ErrCacheFull     = errors.New("view cache is full")
	ErrNotOptical    = errors.New("not an optical disc image")
)

// Slot is the public state of one slot.
type Slot struct {
	Name       string    `json:"name"`
	Number     int       `json:"number"`
	Image      string    `json:"image"`
	Generation uint64    `json:"generation"`
	State      string    `json:"state"` // empty | ready | error
	LoadedAt   time.Time `json:"loaded_at,omitzero"`
	LoadedBy   string    `json:"loaded_by,omitempty"`
	Label      string    `json:"label,omitempty"`
	Format     string    `json:"format,omitempty"`
	LastError  string    `json:"last_error,omitempty"`
}

type slot struct {
	Slot
	mu       sync.Mutex
	snapshot atomic.Pointer[slotSnapshot]
	viewKey  string
	imgSize  int64
	imgMtime time.Time
}

// Options configures a Manager.
type Options struct {
	DataDir        string
	SlotNames      []string
	CacheMaxBytes  int64
	KeepViewCache  bool
	PCNames        string
	Symlinks       string
	MacAppleDouble bool
	Logger         *slog.Logger
}

type cacheEntry struct {
	Key      string    `json:"key"`
	Image    string    `json:"image"`
	Size     int64     `json:"size"`
	ModTime  time.Time `json:"mtime"`
	Label    string    `json:"label"`
	Format   string    `json:"format"`
	Bytes    int64     `json:"bytes"`
	LastUsed time.Time `json:"last_used"`
}

// Manager owns all slots.
type Manager struct {
	opts Options
	lib  *library.Library
	log  *slog.Logger

	slots []*slot
	seq   atomic.Uint64

	cacheMu sync.Mutex

	useMu sync.Mutex
	inUse map[string]string // slot name -> view key
	cache map[string]*cacheEntry

	listenersMu sync.Mutex
	listeners   []func()
}

// New creates the manager and its directory layout.
func New(lib *library.Library, opts Options) (*Manager, error) {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.CacheMaxBytes <= 0 {
		opts.CacheMaxBytes = 16 << 30
	}
	m := &Manager{opts: opts, lib: lib, log: opts.Logger, cache: map[string]*cacheEntry{}, inUse: map[string]string{}}
	for _, d := range []string{"slots", "slots/.staging", "slots/.trash", "view-cache", "views", "views-mac", "control"} {
		if err := os.MkdirAll(filepath.Join(opts.DataDir, d), 0o755); err != nil {
			return nil, err
		}
	}
	if err := m.migrateViewCache(); err != nil {
		return nil, err
	}
	for i, n := range opts.SlotNames {
		s := &slot{Slot: Slot{Name: n, Number: i + 1, State: "empty"}}
		s.publishSnapshot()
		m.slots = append(m.slots, s)
		if err := m.ensureSlotDir(s); err != nil {
			return nil, err
		}
	}
	m.loadCacheIndex()
	if err := m.rebuildAll(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) slotsDir() string { return filepath.Join(m.opts.DataDir, "slots") }

// SlotsDir is the directory that holds materialized slot views.
func (m *Manager) SlotsDir() string   { return m.slotsDir() }
func (m *Manager) viewsDir() string   { return filepath.Join(m.opts.DataDir, "view-cache") }
func (m *Manager) stagingDir() string { return filepath.Join(m.slotsDir(), ".staging") }
func (m *Manager) trashDir() string   { return filepath.Join(m.slotsDir(), ".trash") }

// ViewPath returns the directory that holds the PC view of a slot.
func (m *Manager) ViewPath(name string) string {
	return filepath.Join(m.slotsDir(), name, "pc")
}

// MacViewPath returns the directory that holds the Mac view of a slot.
func (m *Manager) MacViewPath(name string) string {
	return filepath.Join(m.slotsDir(), name, "mac")
}

func (m *Manager) ensureSlotDir(s *slot) error {
	pc := m.ViewPath(s.Name)
	if _, err := os.Lstat(pc); os.IsNotExist(err) {
		if err := os.MkdirAll(pc, 0o755); err != nil {
			return err
		}
		if err := writeEmpty(pc); err != nil {
			return err
		}
	}
	mac := m.MacViewPath(s.Name)
	if _, err := os.Lstat(mac); os.IsNotExist(err) {
		if err := os.MkdirAll(mac, 0o755); err != nil {
			return err
		}
		if err := writeEmpty(mac); err != nil {
			return err
		}
	}
	return nil
}

func writeEmpty(dir string) error {
	if err := os.Chmod(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "EMPTY.TXT"), []byte("This LanDisc slot is empty.\r\n"), 0o444)
}

// OnChange registers a callback invoked after every slot change.
func (m *Manager) OnChange(fn func()) {
	m.listenersMu.Lock()
	m.listeners = append(m.listeners, fn)
	m.listenersMu.Unlock()
}

func (m *Manager) notify() {
	m.listenersMu.Lock()
	ls := append([]func(){}, m.listeners...)
	m.listenersMu.Unlock()
	for _, fn := range ls {
		fn()
	}
}

// Library exposes the library.
func (m *Manager) Library() *library.Library { return m.lib }

// FindSlot resolves a slot reference: a name ("disc1", case-insensitive) or a
// 1-based number ("1").
func (m *Manager) FindSlot(ref string) (*slot, error) {
	ref = strings.ToLower(strings.TrimSpace(ref))
	ref = strings.TrimPrefix(ref, "slot")
	for _, s := range m.slots {
		if s.Name == ref {
			return s, nil
		}
	}
	var n int
	if _, err := fmt.Sscanf(ref, "%d", &n); err == nil && fmt.Sprint(n) == ref {
		if n >= 1 && n <= len(m.slots) {
			return m.slots[n-1], nil
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrSlotNotFound, ref)
}

// Slots returns a snapshot of all slots.
func (m *Manager) Slots() []Slot {
	out := make([]Slot, 0, len(m.slots))
	for _, s := range m.slots {
		s.mu.Lock()
		out = append(out, s.Slot)
		s.mu.Unlock()
	}
	return out
}

// Get returns one slot.
func (m *Manager) Get(ref string) (Slot, error) {
	s, err := m.FindSlot(ref)
	if err != nil {
		return Slot{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Slot, nil
}

func viewKey(img library.Image) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("v2|%s|%d|%d", img.Path, img.Size, img.ModTime.UnixNano())))
	return hex.EncodeToString(h[:8])
}

// Load loads an image (path, bare name or #number) into a slot.
func (m *Manager) Load(slotRef, imageRef, actor string) (Slot, error) {
	s, err := m.FindSlot(slotRef)
	if err != nil {
		return Slot{}, err
	}
	img, full, err := m.lib.Resolve(imageRef)
	if err != nil {
		s.mu.Lock()
		s.LastError = err.Error()
		cur := s.Slot
		s.publishSnapshot()
		s.mu.Unlock()
		return cur, fmt.Errorf("%w: %v", ErrImageNotFound, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if img.MediaKind != "" && !img.Capabilities.OpticalSlot {
		err := fmt.Errorf("%w: %s is a %s image (%s), not an optical disc, so it cannot be loaded into CD-ROM slot %s; download it as a file instead (for example over HTTP, SMB or AFP)", ErrNotOptical, img.Path, img.MediaKind, img.FormatID, s.Name)
		s.LastError = err.Error()
		s.publishSnapshot()
		return s.Slot, err
	}

	s.beginChange()
	defer s.publishSnapshot()

	key := viewKey(img)
	viewDir, entry, err := m.ensureView(key, img, full, s.Name)
	if err != nil {
		s.LastError = err.Error()
		return s.Slot, err
	}
	staging := filepath.Join(m.stagingDir(), fmt.Sprintf("%s-%d", s.Name, m.seq.Add(1)))
	if err := os.MkdirAll(staging, 0o755); err != nil {
		s.LastError = err.Error()
		return s.Slot, err
	}
	if err := linkTree(viewDir, staging); err != nil {
		makeWritableRemove(staging)
		s.LastError = err.Error()
		return s.Slot, err
	}
	if err := m.swapIn(s, staging); err != nil {
		makeWritableRemove(staging)
		s.LastError = err.Error()
		return s.Slot, err
	}
	s.Image = img.Path
	s.Generation++
	s.State = "ready"
	s.LoadedAt = time.Now()
	s.LoadedBy = actor
	s.Label = entry.Label
	s.Format = entry.Format
	s.LastError = ""
	s.viewKey = key
	m.setUse(s.Name, key)
	s.imgSize = img.Size
	s.imgMtime = img.ModTime
	m.log.Info("slot loaded", "slot", s.Name, "image", img.Path, "generation", s.Generation, "by", actor)
	m.afterChange()
	return s.Slot, nil
}

// Eject empties a slot.
func (m *Manager) Eject(slotRef, actor string) (Slot, error) {
	s, err := m.FindSlot(slotRef)
	if err != nil {
		return Slot{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.beginChange()
	defer s.publishSnapshot()
	staging := filepath.Join(m.stagingDir(), fmt.Sprintf("%s-%d", s.Name, m.seq.Add(1)))
	for _, sub := range []string{"pc", "mac"} {
		if err := os.MkdirAll(filepath.Join(staging, sub), 0o755); err != nil {
			return s.Slot, err
		}
		if err := writeEmpty(filepath.Join(staging, sub)); err != nil {
			return s.Slot, err
		}
	}
	if err := m.swapIn(s, staging); err != nil {
		makeWritableRemove(staging)
		return s.Slot, err
	}
	s.Image = ""
	s.Generation++
	s.State = "empty"
	s.LoadedAt = time.Now()
	s.LoadedBy = actor
	s.Label = ""
	s.Format = ""
	s.LastError = ""
	s.viewKey = ""
	m.setUse(s.Name, "")
	m.log.Info("slot ejected", "slot", s.Name, "generation", s.Generation, "by", actor)
	m.afterChange()
	return s.Slot, nil
}

// swapIn atomically replaces the slot directory (pc and mac views) with
// staging. Caller holds s.mu.
func (m *Manager) swapIn(s *slot, staging string) error {
	live := filepath.Join(m.slotsDir(), s.Name)
	if err := os.MkdirAll(filepath.Dir(live), 0o755); err != nil {
		return err
	}
	if _, err := os.Lstat(live); os.IsNotExist(err) {
		return os.Rename(staging, live)
	}
	// renameat2 RENAME_EXCHANGE swaps the two directories atomically, so a
	// client never sees the slot path missing.
	err := unix.Renameat2(unix.AT_FDCWD, staging, unix.AT_FDCWD, live, unix.RENAME_EXCHANGE)
	if err != nil {
		// Fallback: move old aside, then move new in.
		aside := filepath.Join(m.trashDir(), fmt.Sprintf("%s-%d", s.Name, m.seq.Add(1)))
		if err := os.Rename(live, aside); err != nil {
			return err
		}
		if err := os.Rename(staging, live); err != nil {
			_ = os.Rename(aside, live)
			return err
		}
		go makeWritableRemove(aside)
		return nil
	}
	old := staging // now holds the previous view
	trash := filepath.Join(m.trashDir(), fmt.Sprintf("%s-%d", s.Name, m.seq.Add(1)))
	if err := os.Rename(old, trash); err != nil {
		trash = old
	}
	// Unlinking keeps open file handles valid on Unix; the inode lives until closed.
	go makeWritableRemove(trash)
	return nil
}

func (m *Manager) afterChange() {
	_ = m.rebuildAll()
	_ = m.saveState()
	m.saveCacheIndex()
	go m.notify()
}

// rebuildAll refreshes slots/_all/<slot> symlinks (used by the combined share).
func (m *Manager) rebuildAll() error {
	all := filepath.Join(m.slotsDir(), "_all")
	if err := os.MkdirAll(all, 0o755); err != nil {
		return err
	}
	for _, s := range m.slots {
		link := filepath.Join(all, s.Name)
		target := filepath.Join("..", s.Name, "pc")
		if cur, err := os.Readlink(link); err == nil && cur == target {
			continue
		}
		_ = os.Remove(link)
		if err := os.Symlink(target, link); err != nil {
			return err
		}
	}
	// Touch mtime so some clients notice changes.
	now := time.Now()
	_ = os.Chtimes(all, now, now)
	return m.publishHostViews()
}

// migrateViewCache moves an older cache stored directly in views/.
func (m *Manager) migrateViewCache() error {
	oldIndex := filepath.Join(m.opts.DataDir, "views", "index.json")
	newIndex := filepath.Join(m.viewsDir(), "index.json")
	if _, err := os.Stat(newIndex); err == nil {
		return nil
	}
	if _, err := os.Stat(oldIndex); err != nil {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(m.opts.DataDir, "views"))
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if name != "index.json" && !isCacheKey(name) {
			continue
		}
		src := filepath.Join(m.opts.DataDir, "views", name)
		dst := filepath.Join(m.viewsDir(), name)
		if err := os.Rename(src, dst); err != nil {
			return err
		}
	}
	return nil
}

func isCacheKey(name string) bool {
	if len(name) != 16 {
		return false
	}
	for _, c := range name {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

func replaceSymlink(link, target string) error {
	if cur, err := os.Readlink(link); err == nil && cur == target {
		return nil
	}
	_ = os.Remove(link)
	return os.Symlink(target, link)
}

// publishHostViews maintains stable host-visible links for a co-located file server.
func (m *Manager) publishHostViews() error {
	views := filepath.Join(m.opts.DataDir, "views")
	macViews := filepath.Join(m.opts.DataDir, "views-mac")
	if err := os.MkdirAll(views, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(macViews, 0o755); err != nil {
		return err
	}
	for _, s := range m.slots {
		if err := replaceSymlink(filepath.Join(views, s.Name), filepath.Join("..", "slots", s.Name, "pc")); err != nil {
			return err
		}
		if err := replaceSymlink(filepath.Join(macViews, s.Name), filepath.Join("..", "slots", s.Name, "mac")); err != nil {
			return err
		}
	}
	return replaceSymlink(filepath.Join(views, "_LANDISC"), filepath.Join("..", "control"))
}

// ensureView returns a cached materialized view, extracting if needed.
func (m *Manager) ensureView(key string, img library.Image, full string, slotName string) (string, *cacheEntry, error) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	dir := filepath.Join(m.viewsDir(), key)
	if e, ok := m.cache[key]; ok {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			if _, err := os.Stat(filepath.Join(dir, "raw", "disc.iso")); err != nil {
				if err := writeRawView(dir, full); err != nil {
					return "", nil, err
				}
			}
			e.LastUsed = time.Now()
			return dir, e, nil
		}
		delete(m.cache, key)
	}
	im, err := discimage.Open(full)
	if err != nil {
		return "", nil, fmt.Errorf("cannot read %s: %w", img.Path, err)
	}
	defer im.Close()
	tmp := dir + ".tmp"
	makeWritableRemove(tmp)
	for _, sub := range []string{"pc", "mac"} {
		if err := os.MkdirAll(filepath.Join(tmp, sub), 0o755); err != nil {
			return "", nil, err
		}
	}
	opt := discimage.Options{PCNames: m.opts.PCNames, Symlinks: m.opts.Symlinks, AppleDouble: m.opts.MacAppleDouble}
	_, written, err := im.ExtractPC(filepath.Join(tmp, "pc"), opt)
	if err != nil {
		makeWritableRemove(tmp)
		return "", nil, fmt.Errorf("extract %s: %w", img.Path, err)
	}
	if im.IsMac() {
		_, macBytes, err := im.ExtractMac(filepath.Join(tmp, "mac"), opt)
		if err != nil {
			makeWritableRemove(tmp)
			return "", nil, fmt.Errorf("extract Mac view of %s: %w", img.Path, err)
		}
		written += macBytes
	} else {
		// Non-Mac discs: the Mac view is the same tree, hard-linked from pc/.
		_ = os.Remove(filepath.Join(tmp, "mac"))
		if err := linkTree(filepath.Join(tmp, "pc"), filepath.Join(tmp, "mac")); err != nil {
			makeWritableRemove(tmp)
			return "", nil, err
		}
	}
	if err := m.makeRoom(written, slotName); err != nil {
		makeWritableRemove(tmp)
		return "", nil, err
	}
	if err := os.MkdirAll(filepath.Join(tmp, "raw"), 0o755); err != nil {
		makeWritableRemove(tmp)
		return "", nil, err
	}
	if _, err := im.WriteCookedISO(filepath.Join(tmp, "raw", "disc.iso")); err != nil {
		makeWritableRemove(tmp)
		return "", nil, fmt.Errorf("raw view of %s: %w", img.Path, err)
	}
	meta := fmt.Sprintf("{\n  \"image\": %q,\n  \"label\": %q,\n  \"format\": %q\n}\n", img.Path, im.Label(), im.Format())
	_ = os.WriteFile(filepath.Join(tmp, ".view.json"), []byte(meta), 0o644)
	makeReadOnly(tmp)
	_ = os.RemoveAll(dir)
	if err := os.Rename(tmp, dir); err != nil {
		makeWritableRemove(tmp)
		return "", nil, err
	}
	e := &cacheEntry{Key: key, Image: img.Path, Size: img.Size, ModTime: img.ModTime, Label: im.Label(), Format: im.Format(), Bytes: written, LastUsed: time.Now()}
	m.cache[key] = e
	return dir, e, nil
}

func (m *Manager) cacheBytes() int64 {
	var total int64
	for _, e := range m.cache {
		total += e.Bytes
	}
	return total
}

// CacheUsage returns bytes used by cached views and the cap.
func (m *Manager) CacheUsage() (int64, int64) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	return m.cacheBytes(), m.opts.CacheMaxBytes
}

// makeRoom evicts cached views not used by any slot (least recently used first)
// until needed bytes fit under the cap. Caller holds cacheMu.
func (m *Manager) makeRoom(needed int64, replacing string) error {
	if m.cacheBytes()+needed <= m.opts.CacheMaxBytes {
		return nil
	}
	inUse := map[string]bool{}
	m.useMu.Lock()
	for name, k := range m.inUse {
		if name == replacing {
			continue
		}
		if k != "" {
			inUse[k] = true
		}
	}
	m.useMu.Unlock()
	var cands []*cacheEntry
	for k, e := range m.cache {
		if !inUse[k] {
			cands = append(cands, e)
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].LastUsed.Before(cands[j].LastUsed) })
	for _, e := range cands {
		if m.cacheBytes()+needed <= m.opts.CacheMaxBytes {
			break
		}
		makeWritableRemove(filepath.Join(m.viewsDir(), e.Key))
		delete(m.cache, e.Key)
		m.log.Info("evicted cached view", "image", e.Image, "bytes", e.Bytes)
	}
	if m.cacheBytes()+needed <= m.opts.CacheMaxBytes {
		return nil
	}
	return fmt.Errorf("%w: need %d bytes, %d of %d used", ErrCacheFull, needed, m.cacheBytes(), m.opts.CacheMaxBytes)
}

func linkTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			t, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(t, target)
		}
		if err := os.Link(p, target); err != nil {
			return copyFile(p, target)
		}
		return nil
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o444)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func makeReadOnly(root string) {
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		if d.Type()&fs.ModeSymlink == 0 {
			_ = os.Chmod(p, 0o444)
		}
		return nil
	})
	for _, d := range dirs {
		_ = os.Chmod(d, 0o755)
	}
}

func makeWritableRemove(root string) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o755)
		}
		return nil
	})
	_ = os.RemoveAll(root)
}

// ---- state persistence ----

type savedSlot struct {
	Name       string    `json:"name"`
	Image      string    `json:"image"`
	Generation uint64    `json:"generation"`
	LoadedBy   string    `json:"loaded_by"`
	LoadedAt   time.Time `json:"loaded_at"`
}

type stateFile struct {
	Slots []savedSlot `json:"slots"`
}

func (m *Manager) saveState() error {
	var st stateFile
	for _, s := range m.slots {
		st.Slots = append(st.Slots, savedSlot{Name: s.Name, Image: s.Image, Generation: s.Generation, LoadedBy: s.LoadedBy, LoadedAt: s.LoadedAt})
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(m.opts.DataDir, "state.json")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (m *Manager) loadCacheIndex() {
	b, err := os.ReadFile(filepath.Join(m.viewsDir(), "index.json"))
	if err != nil {
		return
	}
	var idx []*cacheEntry
	if json.Unmarshal(b, &idx) == nil {
		for _, e := range idx {
			m.cache[e.Key] = e
		}
	}
}

func (m *Manager) saveCacheIndex() {
	m.cacheMu.Lock()
	var idx []*cacheEntry
	for _, e := range m.cache {
		idx = append(idx, e)
	}
	m.cacheMu.Unlock()
	b, _ := json.MarshalIndent(idx, "", "  ")
	p := filepath.Join(m.viewsDir(), "index.json")
	_ = os.WriteFile(p+".tmp", b, 0o644)
	_ = os.Rename(p+".tmp", p)
}

// Restore reloads slots from state.json.
func (m *Manager) Restore() error {
	b, err := os.ReadFile(filepath.Join(m.opts.DataDir, "state.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var st stateFile
	if err := json.Unmarshal(b, &st); err != nil {
		return err
	}
	for _, ss := range st.Slots {
		s, err := m.FindSlot(ss.Name)
		if err != nil {
			continue
		}
		if ss.Image == "" {
			s.mu.Lock()
			s.Generation = ss.Generation
			s.publishSnapshot()
			s.mu.Unlock()
			continue
		}
		if _, err := m.Load(ss.Name, ss.Image, "restore"); err != nil {
			m.log.Warn("could not restore slot", "slot", ss.Name, "image", ss.Image, "err", err)
		}
		s.mu.Lock()
		if ss.Generation > s.Generation {
			s.Generation = ss.Generation
		}
		s.LoadedBy = ss.LoadedBy
		s.publishSnapshot()
		s.mu.Unlock()
	}
	_ = m.saveState()
	return nil
}

func (m *Manager) setUse(slotName, key string) {
	m.useMu.Lock()
	m.inUse[slotName] = key
	m.useMu.Unlock()
}

func writeRawView(dir, full string) error {
	im, err := discimage.Open(full)
	if err != nil {
		return err
	}
	defer im.Close()
	raw := filepath.Join(dir, "raw")
	if err := os.MkdirAll(raw, 0o755); err != nil {
		return err
	}
	_, err = im.WriteCookedISO(filepath.Join(raw, "disc.iso"))
	return err
}

type hashCacheEntry struct {
	size  int64
	mtime time.Time
	sum   string
}

var imageHashes sync.Map

// ImageSHA256 returns the SHA-256 of the image currently loaded in a slot.
// The digest is cached by image size and modification time.
func (m *Manager) ImageSHA256(slotRef string) (string, error) {
	st, err := m.Get(slotRef)
	if err != nil {
		return "", err
	}
	if st.Image == "" {
		return "", nil
	}
	img, full, err := m.lib.Resolve(st.Image)
	if err != nil {
		return "", err
	}
	if cached, ok := imageHashes.Load(full); ok {
		e := cached.(hashCacheEntry)
		if e.size == img.Size && e.mtime.Equal(img.ModTime) {
			return e.sum, nil
		}
	}
	f, err := os.Open(full)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	imageHashes.Store(full, hashCacheEntry{size: img.Size, mtime: img.ModTime, sum: sum})
	return sum, nil
}
