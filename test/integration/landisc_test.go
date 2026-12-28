package landisc_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CraZyP-industries/landisc/internal/config"
	"github.com/CraZyP-industries/landisc/internal/controlshare"
	"github.com/CraZyP-industries/landisc/internal/iso9660"
	"github.com/CraZyP-industries/landisc/internal/library"
	"github.com/CraZyP-industries/landisc/internal/samba"
	"github.com/CraZyP-industries/landisc/internal/slots"
)

type env struct {
	lib, data string
	libObj    *library.Library
	mgr       *slots.Manager
}

func makeISO(t *testing.T, path, label, marker string, opt iso9660.BuildOptions) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	opt.Label = label
	err := iso9660.BuildISO(path, []iso9660.BuildFile{
		{Path: "MARKER.TXT", Data: []byte(marker + "\n")},
		{Path: "DATA/FILE.BIN", Data: bytes.Repeat([]byte(marker), 300)},
	}, opt)
	if err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	e := &env{lib: filepath.Join(dir, "library"), data: filepath.Join(dir, "data")}
	makeISO(t, filepath.Join(e.lib, "dos", "doom.iso"), "DOOM", "doom-one", iso9660.BuildOptions{})
	makeISO(t, filepath.Join(e.lib, "dos", "doom2.iso"), "DOOM2", "doom-two", iso9660.BuildOptions{Joliet: true})
	makeISO(t, filepath.Join(e.lib, "win", "win98.iso"), "WIN98", "win98-disc", iso9660.BuildOptions{RockRidge: true})
	for i := 3; i <= 9; i++ {
		makeISO(t, filepath.Join(e.lib, "extra", fmt.Sprintf("disc%d.iso", i)), fmt.Sprintf("EXTRA%d", i), fmt.Sprintf("extra-%d", i), iso9660.BuildOptions{})
	}
	e.libObj = library.New(e.lib)
	if err := e.libObj.Rescan(); err != nil {
		t.Fatal(err)
	}
	names := config.Default().SlotNames()
	m, err := slots.New(e.libObj, slots.Options{DataDir: e.data, SlotNames: names, CacheMaxBytes: 16 << 30})
	if err != nil {
		t.Fatal(err)
	}
	e.mgr = m
	return e
}

func (e *env) marker(t *testing.T, slot string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.data, "slots", slot, "pc", "MARKER.TXT"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func TestLibraryScan(t *testing.T) {
	e := setup(t)
	imgs := e.libObj.List()
	if len(imgs) != 10 {
		t.Fatalf("want 10 images, got %d", len(imgs))
	}
	if imgs[0].Index != 1 {
		t.Fatalf("index starts at %d", imgs[0].Index)
	}
	if _, _, err := e.libObj.Resolve("../../etc/passwd"); err == nil {
		t.Fatal("path traversal accepted")
	}
	if img, _, err := e.libObj.Resolve("DOOM2.ISO"); err != nil || img.Path != "dos/doom2.iso" {
		t.Fatalf("bare name resolve: %+v %v", img, err)
	}
}

func TestMultiSlotLoadSwapEject(t *testing.T) {
	e := setup(t)
	loads := map[string]string{"disc1": "dos/doom.iso", "disc2": "dos/doom2.iso", "disc3": "win/win98.iso"}
	for i := 4; i <= 8; i++ {
		loads[fmt.Sprintf("disc%d", i)] = fmt.Sprintf("extra/disc%d.iso", i-1)
	}
	for s, img := range loads {
		if _, err := e.mgr.Load(s, img, "test"); err != nil {
			t.Fatalf("load %s: %v", s, err)
		}
	}
	want := map[string]string{"disc1": "doom-one", "disc2": "doom-two", "disc3": "win98-disc", "disc4": "extra-3", "disc8": "extra-7"}
	for s, w := range want {
		if got := e.marker(t, s); got != w {
			t.Errorf("%s marker %q want %q", s, got, w)
		}
	}
	// combined share symlinks resolve to each slot view
	for s, w := range want {
		b, err := os.ReadFile(filepath.Join(e.data, "slots", "_all", s, "MARKER.TXT"))
		if err != nil || strings.TrimSpace(string(b)) != w {
			t.Errorf("_all/%s: %q %v", s, b, err)
		}
	}
	// numeric slot reference, hot-swap keeps old open file readable
	old, err := os.Open(filepath.Join(e.data, "slots", "disc1", "pc", "MARKER.TXT"))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	st, err := e.mgr.Load("1", "#2", "test")
	if err != nil {
		t.Fatal(err)
	}
	if st.Image != "dos/doom2.iso" || st.Generation != 2 {
		t.Fatalf("swap result %+v", st)
	}
	if got := e.marker(t, "disc1"); got != "doom-two" {
		t.Fatalf("after swap disc1 = %q", got)
	}
	b, _ := io.ReadAll(old)
	if strings.TrimSpace(string(b)) != "doom-one" {
		t.Fatalf("open handle after swap read %q", b)
	}
	// failed load keeps previous content
	if _, err := e.mgr.Load("disc1", "missing.iso", "test"); err == nil {
		t.Fatal("missing image accepted")
	}
	if got := e.marker(t, "disc1"); got != "doom-two" {
		t.Fatalf("failed load changed slot: %q", got)
	}
	if _, err := e.mgr.Load("disc99", "dos/doom.iso", "test"); err == nil {
		t.Fatal("bad slot accepted")
	}
	st, err = e.mgr.Eject("disc2", "test")
	if err != nil || st.State != "empty" || st.Image != "" {
		t.Fatalf("eject: %+v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(e.data, "slots", "disc2", "pc", "EMPTY.TXT")); err != nil {
		t.Fatalf("ejected slot lacks EMPTY.TXT: %v", err)
	}
	// view files are read-only
	fi, _ := os.Stat(filepath.Join(e.data, "slots", "disc3", "pc", "MARKER.TXT"))
	if fi.Mode().Perm()&0o222 != 0 {
		t.Errorf("view file writable: %v", fi.Mode())
	}
}

func TestCacheEvictionAndCap(t *testing.T) {
	e := setup(t)
	// Tiny cap: room for roughly one extracted view.
	m, err := slots.New(e.libObj, slots.Options{DataDir: filepath.Join(e.data, "small"), SlotNames: []string{"disc1", "disc2"}, CacheMaxBytes: 4000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Load("disc1", "dos/doom.iso", "test"); err != nil {
		t.Fatal(err)
	}
	// disc2 needs another view while disc1 is in use: must fail cleanly.
	if _, err := m.Load("disc2", "dos/doom2.iso", "test"); err == nil {
		t.Fatal("expected cache full error")
	}
	// swapping disc1 frees its old view for eviction
	if _, err := m.Load("disc1", "dos/doom2.iso", "test"); err != nil {
		t.Fatalf("swap with eviction: %v", err)
	}
	used, limit := m.CacheUsage()
	if used > limit {
		t.Fatalf("cache %d over cap %d", used, limit)
	}
}

func TestStateRestore(t *testing.T) {
	e := setup(t)
	if _, err := e.mgr.Load("disc5", "win/win98.iso", "test"); err != nil {
		t.Fatal(err)
	}
	m2, err := slots.New(e.libObj, slots.Options{DataDir: e.data, SlotNames: config.Default().SlotNames(), CacheMaxBytes: 16 << 30})
	if err != nil {
		t.Fatal(err)
	}
	if err := m2.Restore(); err != nil {
		t.Fatal(err)
	}
	st, _ := m2.Get("disc5")
	if st.Image != "win/win98.iso" {
		t.Fatalf("restore: %+v", st)
	}
}

func TestConfig(t *testing.T) {
	cfg := config.Default()
	if len(cfg.SlotNames()) != 9 || cfg.SlotNames()[7] != "disc8" || cfg.SlotNames()[8] != "install" || cfg.HTTP.Listen != ":8080" || cfg.Telnet.Listen != ":2323" {
		t.Fatalf("bad defaults: %+v", cfg)
	}
	p := filepath.Join(t.TempDir(), "landisc.yaml")
	os.WriteFile(p, []byte("slots:\n  count: 3\nlibrary:\n  path: /isos\nsmb:\n  enabled: false\n"), 0o644)
	t.Setenv("LANDISC_HTTP_LISTEN", ":9090")
	c, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Slots.Count != 3 || c.Library.Path != "/isos" || c.SMB.Enabled || c.HTTP.Listen != ":9090" || c.Telnet.Listen != ":2323" {
		t.Fatalf("loaded %+v", c)
	}
	os.WriteFile(p, []byte("slots:\n  names: [Bad Name]\n"), 0o644)
	if _, err := config.Load(p); err == nil {
		t.Fatal("invalid slot name accepted")
	}
}

func TestSambaConfig(t *testing.T) {
	out := samba.Generate(samba.Options{Name: "LANDISC", Workgroup: "WORKGROUP", DataDir: "/var/lib/landisc", LibraryPath: "/library",
		SlotNames: config.Default().SlotNames(), Layout: "per-slot", GuestAccount: "landisc", ImagesShare: true, ControlShare: true})
	for _, want := range []string{"server min protocol = CORE", "lanman auth = yes", "[disc1]", "[disc8]", "[landisc]", "[images]", "[_LANDISC]",
		"path = /var/lib/landisc/slots/disc1/pc", "path = /var/lib/landisc/control", "read only = no"} {
		if !strings.Contains(out, want) {
			t.Errorf("smb.conf missing %q", want)
		}
	}
	if strings.Contains(out, "[disc9]") {
		t.Error("unexpected disc9")
	}
	if tp, err := exec.LookPath("testparm"); err == nil {
		p := filepath.Join(t.TempDir(), "smb.conf")
		os.WriteFile(p, []byte(out), 0o644)
		b, err := exec.Command(tp, "-s", p).CombinedOutput()
		if err != nil {
			t.Errorf("testparm failed: %v\n%s", err, b)
		}
		if strings.Contains(strings.ToLower(string(b)), "unknown parameter") {
			t.Logf("testparm warnings:\n%s", b)
		}
	}
	combined := samba.Generate(samba.Options{Layout: "combined", SlotNames: []string{"disc1"}, DataDir: "/d", LibraryPath: "/l"})
	if strings.Contains(combined, "[disc1]") {
		t.Error("combined layout should not export per-slot shares")
	}
}

// ---------- daemon-level tests ----------

type daemon struct {
	*env
	http, telnet string
	cmd          *exec.Cmd
	control      string
}

var binPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "landiscd-bin")
	if err != nil {
		panic(err)
	}
	binPath = filepath.Join(dir, "landiscd")
	cmd := exec.Command("go", "build", "-o", binPath, "github.com/CraZyP-industries/landisc/cmd/landiscd")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func freePort(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func startDaemon(t *testing.T) *daemon {
	t.Helper()
	e := setup(t)
	d := &daemon{env: e, http: freePort(t), telnet: freePort(t), control: filepath.Join(e.data, "control")}
	cfg := filepath.Join(t.TempDir(), "landisc.yaml")
	bat, _ := filepath.Abs(filepath.Join("..", "..", "dos", "LANDISC.BAT"))
	y := fmt.Sprintf("library:\n  path: %s\nserver:\n  data_dir: %s\nsmb:\n  enabled: false\ncontrol:\n  poll_interval: 100ms\n  stable_for: 200ms\n", e.lib, e.data)
	os.WriteFile(cfg, []byte(y), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	d.cmd = exec.CommandContext(ctx, binPath, "serve", "--config", cfg, "--http", d.http, "--telnet", d.telnet, "--no-smb")
	d.cmd.Dir = filepath.Dir(filepath.Dir(bat))
	d.cmd.Stdout = os.Stderr
	d.cmd.Stderr = os.Stderr
	if err := d.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = d.cmd.Wait()
	})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://" + d.http + "/healthz")
		if err == nil {
			resp.Body.Close()
			return d
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("daemon did not start")
	return nil
}

func (d *daemon) get(t *testing.T, path string) (int, string) {
	t.Helper()
	resp, err := http.Get("http://" + d.http + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func TestLegacyHTMLSwap(t *testing.T) {
	d := startDaemon(t)
	// HTTP/1.0 request like old browsers
	conn, err := net.Dial("tcp", d.http)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(conn, "GET / HTTP/1.0\r\n\r\n")
	b, _ := io.ReadAll(conn)
	conn.Close()
	page := string(b)
	if !strings.HasPrefix(page, "HTTP/1.0 200") {
		t.Fatalf("not HTTP/1.0 response: %.40s", page)
	}
	for _, want := range []string{"<TABLE", "disc1", "disc8", "<A HREF=\"/swap?slot=disc1\">"} {
		if !strings.Contains(page, want) {
			t.Errorf("legacy page missing %q", want)
		}
	}
	if strings.Contains(strings.ToLower(page), "<script") {
		t.Error("legacy page contains script")
	}
	if code, body := d.get(t, "/legacy"); code != 200 || !strings.Contains(body, "disc4") {
		t.Fatalf("/legacy: %d", code)
	}
	code, form := d.get(t, "/swap?slot=disc3")
	if code != 200 || !strings.Contains(form, "<FORM METHOD=\"POST\" ACTION=\"/swap\"") || !strings.Contains(form, "dos/doom2.iso") {
		t.Fatalf("swap form: %d\n%s", code, form)
	}
	resp, err := http.PostForm("http://"+d.http+"/swap", url.Values{"slot": {"disc3"}, "image": {"dos/doom2.iso"}, "action": {"Load"}})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Loaded dos/doom2.iso into disc3") {
		t.Fatalf("form load: %d %s", resp.StatusCode, body)
	}
	if got := d.marker(t, "disc3"); got != "doom-two" {
		t.Fatalf("disc3 marker %q", got)
	}
	resp, _ = http.PostForm("http://"+d.http+"/swap", url.Values{"slot": {"disc3"}, "action": {"Eject"}})
	resp.Body.Close()
	if _, err := os.Stat(filepath.Join(d.data, "slots", "disc3", "pc", "EMPTY.TXT")); err != nil {
		t.Fatal("form eject failed")
	}
	if code, body := d.get(t, "/slots/disc3/"); code != 200 || !strings.Contains(body, "EMPTY.TXT") {
		t.Fatalf("slot listing: %d %s", code, body)
	}
	if code, _ := d.get(t, "/images/../../etc/passwd"); code != 404 {
		t.Errorf("traversal status %d", code)
	}
	if code, body := d.get(t, "/ui"); code != 200 || !strings.Contains(body, "/api/v1/slots") {
		t.Fatalf("/ui: %d", code)
	}
}

func TestRESTAPISwap(t *testing.T) {
	d := startDaemon(t)
	code, body := d.get(t, "/api/v1/status")
	if code != 200 || !strings.Contains(body, "\"slots\":9") {
		t.Fatalf("status %d %s", code, body)
	}
	var imgs []library.Image
	_, body = d.get(t, "/api/v1/images")
	if err := json.Unmarshal([]byte(body), &imgs); err != nil || len(imgs) != 10 {
		t.Fatalf("images: %v %s", err, body)
	}
	post := func(path, payload string) (int, string) {
		resp, err := http.Post("http://"+d.http+path, "application/json", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := post("/api/v1/slots/disc1/load", `{"image":"dos/doom.iso"}`); code != 200 {
		t.Fatalf("load %d %s", code, body)
	}
	if code, body := post("/api/v1/slots/2/load", `{"image":"win/win98.iso"}`); code != 200 {
		t.Fatalf("load 2 %d %s", code, body)
	}
	if d.marker(t, "disc1") != "doom-one" || d.marker(t, "disc2") != "win98-disc" {
		t.Fatal("api load did not populate slots")
	}
	// swap via PUT (spec form)
	req, _ := http.NewRequest(http.MethodPut, "http://"+d.http+"/api/v1/slots/disc1", strings.NewReader(`{"image":"#2"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || d.marker(t, "disc1") != "doom-two" {
		t.Fatalf("PUT swap failed: %d %q", resp.StatusCode, d.marker(t, "disc1"))
	}
	if code, body := post("/api/v1/slots/disc2/eject", ""); code != 200 {
		t.Fatalf("eject %d %s", code, body)
	}
	if _, err := os.Stat(filepath.Join(d.data, "slots", "disc2", "pc", "EMPTY.TXT")); err != nil {
		t.Fatal("api eject failed")
	}
	if code, body := post("/api/v1/slots/disc1/load", `{"image":"nope.iso"}`); code != 404 || !strings.Contains(body, "image_not_found") {
		t.Fatalf("missing image: %d %s", code, body)
	}
	if code, _ := post("/api/v1/slots/disc42/load", `{"image":"dos/doom.iso"}`); code != 404 {
		t.Fatalf("missing slot: %d", code)
	}
	_, body = d.get(t, "/api/v1/slots")
	var ss []slots.Slot
	if err := json.Unmarshal([]byte(body), &ss); err != nil || len(ss) != 9 {
		t.Fatalf("slots list: %v %s", err, body)
	}
}

type telnetClient struct {
	c net.Conn
	r *bufio.Reader
}

func (tc *telnetClient) readUntil(t *testing.T, prompt string) string {
	t.Helper()
	tc.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	var b strings.Builder
	buf := make([]byte, 1)
	for {
		n, err := tc.r.Read(buf)
		if n > 0 {
			b.Write(buf[:n])
			if strings.HasSuffix(b.String(), prompt) {
				return b.String()
			}
		}
		if err != nil {
			t.Fatalf("telnet read: %v (got %q)", err, b.String())
		}
	}
}

func TestTelnetSwap(t *testing.T) {
	d := startDaemon(t)
	c, err := net.Dial("tcp", d.telnet)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	tc := &telnetClient{c: c, r: bufio.NewReader(c)}
	// Telnet negotiation bytes from a real client must be ignored.
	c.Write([]byte{255, 251, 1, 255, 253, 3})
	banner := tc.readUntil(t, "> ")
	if !strings.Contains(banner, "disc8") || !strings.Contains(banner, "[L] Load") {
		t.Fatalf("banner: %q", banner)
	}
	send := func(line, prompt string) string {
		c.Write([]byte(line))
		return tc.readUntil(t, prompt)
	}
	// one-line commands with CR, LF and CRLF endings
	out := send("LOAD 1 dos/doom.iso\r", "> ")
	if !strings.Contains(out, "OK loaded dos/doom.iso into disc1") {
		t.Fatalf("LOAD: %q", out)
	}
	winIdx := 0
	for _, im := range d.libObj.List() {
		if im.Path == "win/win98.iso" {
			winIdx = im.Index
		}
	}
	out = send(fmt.Sprintf("LOAD disc2 #%d\n", winIdx), "> ")
	if !strings.Contains(out, "OK loaded win/win98.iso into disc2") {
		t.Fatalf("LOAD #: %q", out)
	}
	out = send("LIST\r\n", "> ")
	if !strings.Contains(out, "dos/doom2.iso") {
		t.Fatalf("LIST: %q", out)
	}
	out = send("STATUS\r\n", "> ")
	if !strings.Contains(out, "dos/doom.iso") || !strings.Contains(out, "win/win98.iso") {
		t.Fatalf("STATUS: %q", out)
	}
	if d.marker(t, "disc1") != "doom-one" || d.marker(t, "disc2") != "win98-disc" {
		t.Fatal("telnet loads not applied")
	}
	// interactive numbered menu
	send("L\r\n", "Slot number or name: ")
	lib := send("1\r\n", "Image number, path, or 0 to cancel: ")
	if !strings.Contains(lib, "dos/doom2.iso") {
		t.Fatalf("interactive library: %q", lib)
	}
	// find index of doom2
	idx := 0
	for _, im := range d.libObj.List() {
		if im.Path == "dos/doom2.iso" {
			idx = im.Index
		}
	}
	out = send(fmt.Sprintf("%d\r\n", idx), "> ")
	if !strings.Contains(out, "OK loaded dos/doom2.iso into disc1") || d.marker(t, "disc1") != "doom-two" {
		t.Fatalf("interactive load: %q", out)
	}
	send("E\r\n", "Slot number or name: ")
	out = send("2\r\n", "> ")
	if !strings.Contains(out, "OK ejected disc2") {
		t.Fatalf("interactive eject: %q", out)
	}
	out = send("EJECT 1\r\n", "> ")
	if !strings.Contains(out, "OK ejected disc1") {
		t.Fatalf("EJECT: %q", out)
	}
	out = send("LOAD 1 missing.iso\r\n", "> ")
	if !strings.Contains(out, "ERR") {
		t.Fatalf("bad load: %q", out)
	}
	c.Write([]byte("QUIT\r\n"))
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	rest, _ := io.ReadAll(c)
	if !strings.Contains(string(rest), "Bye.") {
		t.Fatalf("quit: %q", rest)
	}
}

func TestControlShareCommandFile(t *testing.T) {
	d := startDaemon(t)
	for _, f := range []string{"COMMAND.TXT", "STATUS.TXT", "LIBRARY.TXT", "README.TXT", "SLOTS/DISC1/CURRENT.TXT", "PICK"} {
		if _, err := os.Stat(filepath.Join(d.control, f)); err != nil {
			t.Errorf("control share missing %s", f)
		}
	}
	if _, err := os.Stat(filepath.Join(d.control, "LANDISC.BAT")); err != nil {
		t.Errorf("LANDISC.BAT not copied into control share: %v", err)
	}
	// Simulate DOS: write CRLF commands to COMMAND.TXT
	cmd := filepath.Join(d.control, "COMMAND.TXT")
	if err := os.WriteFile(cmd, []byte("LOAD disc1 dos/doom.iso\r\nLOAD 4 win/win98.iso\r\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "COMMAND.TXT load", func() bool {
		return d.marker(t, "disc1") == "doom-one" && d.marker(t, "disc4") == "win98-disc"
	})
	waitFor(t, "COMMAND.TXT reset", func() bool {
		b, _ := os.ReadFile(cmd)
		return strings.HasPrefix(string(b), "# LanDisc command file")
	})
	res, _ := os.ReadFile(filepath.Join(d.control, "RESULT.TXT"))
	if !strings.Contains(string(res), "OK loaded dos/doom.iso into disc1") || !strings.Contains(string(res), "\r\n") {
		t.Fatalf("RESULT.TXT: %q", res)
	}
	st, _ := os.ReadFile(filepath.Join(d.control, "STATUS.TXT"))
	if !strings.Contains(string(st), "dos/doom.iso") {
		t.Fatalf("STATUS.TXT: %q", st)
	}
	// swap and eject through COMMAND.TXT, using a library number
	os.WriteFile(cmd, []byte("LOAD disc1 #2\r\nEJECT 4\r\n"), 0o666)
	waitFor(t, "COMMAND.TXT swap", func() bool {
		_, err := os.Stat(filepath.Join(d.data, "slots", "disc4", "pc", "EMPTY.TXT"))
		return d.marker(t, "disc1") == "doom-two" && err == nil
	})
	// trigger file: copy PICK marker into SLOTS/DISC2
	var doom library.Image
	for _, im := range d.libObj.List() {
		if im.Path == "dos/doom.iso" {
			doom = im
		}
	}
	marker := controlshare.MarkerName(doom.Index, doom.Path)
	if _, err := os.Stat(filepath.Join(d.control, "PICK", marker)); err != nil {
		t.Fatalf("pick marker %s missing: %v", marker, err)
	}
	os.WriteFile(filepath.Join(d.control, "SLOTS", "DISC2", marker), nil, 0o666)
	waitFor(t, "trigger load", func() bool { return d.marker(t, "disc2") == "doom-one" })
	os.WriteFile(filepath.Join(d.control, "SLOTS", "DISC2", "EJECT.TXT"), nil, 0o666)
	waitFor(t, "trigger eject", func() bool {
		_, err := os.Stat(filepath.Join(d.data, "slots", "disc2", "pc", "EMPTY.TXT"))
		_, merr := os.Stat(filepath.Join(d.control, "SLOTS", "DISC2", "EJECT.TXT"))
		return err == nil && merr != nil
	})
}

func TestDOSBatchHelper(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "dos", "LANDISC.BAT"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"COMMAND.TXT", "LOAD", "EJECT", "\r\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("LANDISC.BAT missing %q", want)
		}
	}
}
