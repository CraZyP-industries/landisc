package slots

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/CraZyP-industries/landisc/internal/iso9660"
	"github.com/CraZyP-industries/landisc/internal/library"
)

func TestMediaSlotsDuringLoad(t *testing.T) {
	dir := t.TempDir()
	libDir := filepath.Join(dir, "library")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first", "second"} {
		if err := iso9660.BuildISO(filepath.Join(libDir, name+".iso"), []iso9660.BuildFile{
			{Path: "MARKER.TXT", Data: []byte(name)},
		}, iso9660.BuildOptions{Label: name}); err != nil {
			t.Fatal(err)
		}
	}
	lib := library.New(libDir)
	if err := lib.Rescan(); err != nil {
		t.Fatal(err)
	}
	m, err := New(lib, Options{DataDir: filepath.Join(dir, "data"), SlotNames: []string{"disc1", "disc2"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Load("disc1", "first.iso", "test"); err != nil {
		t.Fatal(err)
	}

	// Hold the cache lock to simulate a long image load.
	m.cacheMu.Lock()
	locked := true
	defer func() {
		if locked {
			m.cacheMu.Unlock()
		}
	}()
	done := make(chan error, 1)
	go func() {
		_, err := m.Load("disc1", "second.iso", "test")
		done <- err
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		got := make(chan []MediaState, 1)
		go func() { got <- m.MediaSlots() }()
		var states []MediaState
		select {
		case states = <-got:
		case <-time.After(2 * time.Second):
			t.Fatal("media snapshot blocked during load")
		}
		if states[0].Loading {
			if states[0].Image != "first.iso" || states[0].Generation != 1 {
				t.Fatalf("unexpected previous state: %+v", states[0])
			}
			if states[1].Loading {
				t.Fatalf("other slot marked loading: %+v", states[1])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("load did not start")
		}
		time.Sleep(time.Millisecond)
	}
	m.cacheMu.Unlock()
	locked = false
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("load did not finish")
	}
	st := m.MediaSlots()[0]
	if st.Loading || st.Image != "second.iso" || st.Generation != 2 || st.State != "ready" {
		t.Fatalf("after load: %+v", st)
	}

	if _, err := m.Load("disc1", "missing.iso", "test"); err == nil {
		t.Fatal("expected missing image error")
	}
	st = m.MediaSlots()[0]
	if st.Loading || st.Image != "second.iso" || st.Generation != 2 {
		t.Fatalf("after failed load: %+v", st)
	}
	if _, err := m.Eject("disc1", "test"); err != nil {
		t.Fatal(err)
	}
	st = m.MediaSlots()[0]
	if st.Loading || st.State != "empty" || st.Generation != 3 {
		t.Fatalf("after eject: %+v", st)
	}
}
