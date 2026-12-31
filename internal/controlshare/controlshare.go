// Package controlshare implements the writable _LANDISC control folder:
// COMMAND.TXT commands, trigger files in SLOTS/DISCn, and the generated
// STATUS.TXT, LIBRARY.TXT, RESULT.TXT and README.TXT files.
package controlshare

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/CraZyP-industries/landisc/internal/command"
)

const commandHeader = "# LanDisc command file. Write one command per line, save, and wait a moment.\r\n# Examples: LOAD disc1 dos/doom2.iso | LOAD 2 #12 | EJECT disc3 | LIST\r\n"

// Watcher watches the control directory.
type Watcher struct {
	Dir          string
	Engine       command.Engine
	PollInterval time.Duration
	StableFor    time.Duration
	Log          *slog.Logger
	BatSource    string // optional path of LANDISC.BAT to copy in

	mu          sync.Mutex
	lastSize    int64
	lastMod     time.Time
	changedAt   time.Time
	pending     bool
	initialized bool
	triggers    map[string]fileSig // path -> signature already processed
}

type fileSig struct {
	size int64
	mod  time.Time
}

// Setup creates the control directory layout and static files.
func (w *Watcher) Setup() error {
	if w.Log == nil {
		w.Log = slog.Default()
	}
	if w.PollInterval <= 0 {
		w.PollInterval = 2 * time.Second
	}
	w.triggers = map[string]fileSig{}
	for _, d := range []string{"", "SLOTS", "PICK"} {
		if err := os.MkdirAll(filepath.Join(w.Dir, d), 0o777); err != nil {
			return err
		}
		_ = os.Chmod(filepath.Join(w.Dir, d), 0o777)
	}
	for _, s := range w.Engine.Slots() {
		d := filepath.Join(w.Dir, "SLOTS", strings.ToUpper(s.Name))
		if err := os.MkdirAll(d, 0o777); err != nil {
			return err
		}
		_ = os.Chmod(d, 0o777)
	}
	cmd := filepath.Join(w.Dir, "COMMAND.TXT")
	if _, err := os.Stat(cmd); os.IsNotExist(err) {
		if err := writeShared(cmd, commandHeader); err != nil {
			return err
		}
	}
	if err := writeShared(filepath.Join(w.Dir, "README.TXT"), readme); err != nil {
		return err
	}
	if w.BatSource != "" {
		if b, err := os.ReadFile(w.BatSource); err == nil {
			_ = writeSharedBytes(filepath.Join(w.Dir, "LANDISC.BAT"), b)
		}
	}
	w.Refresh()
	return nil
}

func writeShared(p, s string) error { return writeSharedBytes(p, []byte(s)) }

func writeSharedBytes(p string, b []byte) error {
	_, err := writeSharedInfo(p, b)
	return err
}

// writeSharedInfo publishes a file atomically and returns the metadata of the
// file it wrote. The metadata is read before publishing, so a client that
// immediately replaces the published file cannot change what is returned.
func writeSharedInfo(p string, b []byte) (os.FileInfo, error) {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o666); err != nil {
		return nil, err
	}
	_ = os.Chmod(tmp, 0o666)
	info, err := os.Stat(tmp)
	if err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, p); err != nil {
		return nil, err
	}
	return info, nil
}

const readme = "LanDisc control share (_LANDISC)\r\n" +
	"================================\r\n\r\n" +
	"Swap discs from any computer that can write files here.\r\n\r\n" +
	"1. Edit COMMAND.TXT, add one command per line, and save it:\r\n" +
	"     LOAD disc1 dos/doom2.iso\r\n" +
	"     LOAD 2 #12\r\n" +
	"     EJECT disc3\r\n" +
	"   LanDisc runs the commands, writes the outcome to RESULT.TXT, and\r\n" +
	"   clears COMMAND.TXT again.\r\n\r\n" +
	"2. Or copy a marker from PICK into SLOTS\\DISCn to load that image,\r\n" +
	"   or create SLOTS\\DISCn\\EJECT.TXT to eject slot n.\r\n\r\n" +
	"3. DOS: map this share to Z: and run LANDISC.BAT, for example\r\n" +
	"     LANDISC LOAD 1 DOOM2.ISO\r\n\r\n" +
	"STATUS.TXT shows what is in each slot. LIBRARY.TXT lists the images.\r\n" +
	"After a swap, refresh the disc folder on your computer.\r\n"

func crlf(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

// Refresh regenerates STATUS.TXT, LIBRARY.TXT, CURRENT.TXT and PICK markers.
func (w *Watcher) Refresh() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.refreshLocked()
}

func (w *Watcher) refreshLocked() {
	slots := w.Engine.Slots()
	var st strings.Builder
	st.WriteString("LanDisc slot status\r\n")
	st.WriteString(crlf(command.FormatSlots(slots)))
	st.WriteString("\r\n")
	_ = writeShared(filepath.Join(w.Dir, "STATUS.TXT"), st.String())
	for _, s := range slots {
		d := filepath.Join(w.Dir, "SLOTS", strings.ToUpper(s.Name))
		_ = os.MkdirAll(d, 0o777)
		cur := "(empty)"
		if s.Image != "" {
			cur = s.Image
			if s.Label != "" {
				cur += " (" + s.Label + ")"
			}
		}
		_ = writeShared(filepath.Join(d, "CURRENT.TXT"), cur+"\r\n")
	}
	items := w.Engine.LibraryList()
	var lb strings.Builder
	lb.WriteString("LanDisc library\r\n")
	lb.WriteString(crlf(command.FormatLibrary(items)))
	lb.WriteString("\r\n")
	_ = writeShared(filepath.Join(w.Dir, "LIBRARY.TXT"), lb.String())

	pick := filepath.Join(w.Dir, "PICK")
	_ = os.MkdirAll(pick, 0o777)
	want := map[string]bool{}
	for _, it := range items {
		name := MarkerName(it.Index, it.Path)
		want[name] = true
		p := filepath.Join(pick, name)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			_ = os.WriteFile(p, nil, 0o666)
		}
	}
	if ents, err := os.ReadDir(pick); err == nil {
		for _, e := range ents {
			if !want[e.Name()] {
				_ = os.Remove(filepath.Join(pick, e.Name()))
			}
		}
	}
}

// MarkerName returns an 8.3-safe marker name such as 0012-DOOM2.ISO.
func MarkerName(index int, path string) string {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	clean := func(s string, n int) string {
		var b strings.Builder
		for _, r := range strings.ToUpper(s) {
			if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
				b.WriteRune(r)
			}
			if b.Len() >= n {
				break
			}
		}
		return b.String()
	}
	e := clean(strings.TrimPrefix(ext, "."), 3)
	if e == "" {
		e = "ISO"
	}
	st := clean(stem, 8)
	if st == "" {
		st = "DISC"
	}
	return fmt.Sprintf("%04d-%s.%s", index, st, e)
}

// Run polls until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(w.PollInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.Poll()
		}
	}
}

// Poll checks COMMAND.TXT and trigger files once.
func (w *Watcher) Poll() {
	w.pollCommand()
	w.pollTriggers()
}

func isHeaderOnly(b []byte) bool {
	for _, line := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		return false
	}
	return true
}

func (w *Watcher) pollCommand() {
	p := filepath.Join(w.Dir, "COMMAND.TXT")
	st, err := os.Stat(p)
	if err != nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.initialized || st.Size() != w.lastSize || !st.ModTime().Equal(w.lastMod) {
		w.initialized = true
		w.lastSize, w.lastMod = st.Size(), st.ModTime()
		w.changedAt = time.Now()
		w.pending = true
		if w.StableFor > 0 {
			return
		}
	}
	if !w.pending {
		return
	}
	if time.Since(w.changedAt) < w.StableFor {
		return
	}
	w.pending = false
	b, err := os.ReadFile(p)
	if err != nil || isHeaderOnly(b) {
		return
	}
	var results []string
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	for _, line := range strings.Split(text, "\n") {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		res := command.Run(w.Engine, l, "control-share")
		results = append(results, "> "+l, res.Output)
		w.Log.Info("control share command", "line", l, "result", res.Output)
	}
	// Resetting COMMAND.TXT tells clients that the batch is complete and the
	// file is ready for more commands. Publish all results and status first:
	// slot-change notifications refresh the status asynchronously.
	w.refreshLocked()
	w.writeResult(results)
	if info, err := writeSharedInfo(p, []byte(commandHeader)); err == nil {
		w.lastSize, w.lastMod = info.Size(), info.ModTime()
	} else {
		w.Log.Warn("control share command reset failed", "err", err)
	}
}

func (w *Watcher) writeResult(results []string) {
	var b strings.Builder
	b.WriteString("LanDisc result " + time.Now().Format("2006-01-02 15:04:05") + "\r\n")
	for _, r := range results {
		b.WriteString(r + "\r\n")
	}
	_ = writeShared(filepath.Join(w.Dir, "RESULT.TXT"), b.String())
}

func (w *Watcher) pollTriggers() {
	changed := false
	for _, s := range w.Engine.Slots() {
		dir := filepath.Join(w.Dir, "SLOTS", strings.ToUpper(s.Name))
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if e.IsDir() {
				continue
			}
			name := strings.ToUpper(e.Name())
			if name == "CURRENT.TXT" {
				continue
			}
			p := filepath.Join(dir, e.Name())
			if name == "EJECT.TXT" || name == "EJECT" {
				_, err := w.Engine.Eject(s.Name, "control-share")
				_ = os.Remove(p)
				msg := "OK ejected " + s.Name + "."
				if err != nil {
					msg = "ERR " + err.Error()
				}
				w.mu.Lock()
				w.writeResult([]string{"> EJECT " + s.Name + " (trigger file)", msg})
				w.mu.Unlock()
				changed = true
				continue
			}
			// marker: NNNN-NAME.EXT
			if len(name) >= 5 && name[4] == '-' {
				if n, err := strconv.Atoi(name[:4]); err == nil {
					_, lerr := w.Engine.Load(s.Name, "#"+strconv.Itoa(n), "control-share")
					_ = os.Remove(p)
					msg := fmt.Sprintf("OK loaded #%d into %s.", n, s.Name)
					if lerr != nil {
						msg = "ERR " + lerr.Error()
					}
					w.mu.Lock()
					w.writeResult([]string{"> LOAD " + s.Name + " #" + strconv.Itoa(n) + " (trigger file)", msg})
					w.mu.Unlock()
					changed = true
				}
			}
		}
	}
	if changed {
		w.Refresh()
	}
}

var _ = sort.Strings
