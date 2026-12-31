package controlshare

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CraZyP-industries/landisc/internal/command"
	"github.com/CraZyP-industries/landisc/internal/slots"
)

// commandEngine simulates slot notifications that have not refreshed the
// control share yet.
type commandEngine struct {
	command.Engine
	t               *testing.T
	dir             string
	image           string
	loads           int
	refreshes       int
	awaitingRefresh bool
}

func (e *commandEngine) Load(name, image, actor string) (slots.Slot, error) {
	e.loads++
	e.image = image
	e.awaitingRefresh = true
	return slots.Slot{Name: name, Image: image}, nil
}

func (e *commandEngine) Slots() []slots.Slot {
	if e.image == "" {
		return []slots.Slot{{Name: "disc1", Number: 1}}
	}
	// pollTriggers also reads the slots; only check the first refresh after a load.
	if !e.awaitingRefresh {
		return []slots.Slot{{Name: "disc1", Number: 1, Image: e.image}}
	}
	e.awaitingRefresh = false
	e.refreshes++
	b, err := os.ReadFile(filepath.Join(e.dir, "COMMAND.TXT"))
	if err != nil {
		e.t.Error(err)
	} else if isHeaderOnly(b) {
		e.t.Errorf("COMMAND.TXT was reset before STATUS.TXT reflected %s", e.image)
	}
	return []slots.Slot{{Name: "disc1", Number: 1, Image: e.image}}
}

func (e *commandEngine) LibraryList() []command.LibraryItem { return nil }

func TestCommandResetFollowsStatusRefresh(t *testing.T) {
	dir := t.TempDir()
	e := &commandEngine{t: t, dir: dir}
	w := &Watcher{Dir: dir, Engine: e, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := w.Setup(); err != nil {
		t.Fatal(err)
	}
	cmd := filepath.Join(dir, "COMMAND.TXT")
	for i, image := range []string{"dos/doom.iso", "dos/doom2.iso"} {
		if err := os.WriteFile(cmd, []byte("LOAD disc1 "+image+"\r\n"), 0o666); err != nil {
			t.Fatal(err)
		}
		w.Poll()
		if e.loads != i+1 {
			t.Fatalf("loads = %d, want %d", e.loads, i+1)
		}
		if got, err := os.ReadFile(cmd); err != nil || string(got) != commandHeader {
			t.Fatalf("COMMAND.TXT = %q, %v; want reset header", got, err)
		}
		for _, f := range []string{"STATUS.TXT", "RESULT.TXT", "SLOTS/DISC1/CURRENT.TXT"} {
			b, err := os.ReadFile(filepath.Join(dir, f))
			if err != nil || !strings.Contains(string(b), image) {
				t.Errorf("%s = %q, %v; want %s", f, b, err, image)
			}
		}
	}
	if e.refreshes == 0 {
		t.Fatal("status was never refreshed")
	}
	w.Poll()
	if e.loads != 2 {
		t.Fatalf("commands ran again after reset: loads = %d", e.loads)
	}
}
