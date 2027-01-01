// Command landiscd is the LanDisc network disc changer daemon.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/CraZyP-industries/landisc/internal/appdb"
	"github.com/CraZyP-industries/landisc/internal/bootdb"
	"github.com/CraZyP-industries/landisc/internal/command"
	"github.com/CraZyP-industries/landisc/internal/config"
	"github.com/CraZyP-industries/landisc/internal/controlshare"
	"github.com/CraZyP-industries/landisc/internal/iscsi"
	"github.com/CraZyP-industries/landisc/internal/library"
	"github.com/CraZyP-industries/landisc/internal/netdrive"
	"github.com/CraZyP-industries/landisc/internal/samba"
	"github.com/CraZyP-industries/landisc/internal/slots"
	"github.com/CraZyP-industries/landisc/internal/telnet"
	"github.com/CraZyP-industries/landisc/internal/web"
)

var version = "0.1.0-mvp"

// engine adapts the manager to command.Engine.
type engine struct {
	m *slots.Manager
}

func (e engine) Slots() []slots.Slot { return e.m.Slots() }
func (e engine) Load(slot, image, actor string) (slots.Slot, error) {
	return e.m.Load(slot, image, actor)
}
func (e engine) Eject(slot, actor string) (slots.Slot, error) { return e.m.Eject(slot, actor) }
func (e engine) Rescan() error                                { return e.m.Library().Rescan() }
func (e engine) LibraryList() []command.LibraryItem {
	var out []command.LibraryItem
	for _, im := range e.m.Library().List() {
		out = append(out, command.LibraryItem{Index: im.Index, Path: im.Path, Label: im.Label})
	}
	return out
}

func usage() {
	fmt.Fprintf(os.Stderr, `landiscd %s - LanDisc network disc changer

Usage:
  landiscd serve [--config landisc.yaml]     run the server
  landiscd scan [--config landisc.yaml]      list library images
  landiscd slot list|load|eject ...          control slots of a running server via its API
  landiscd smbconf [--config landisc.yaml]   print the generated smb.conf
  landiscd config check [--config file]      validate config and print it
  landiscd fetch-safediscshim [--config file] [--dir directory]
                                            fetch the verified SafeDiscShim installer and source
  landiscd healthcheck [--url URL]           exit 0 if the HTTP server answers
  landiscd version
`, version)
}

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = args[0]
		args = args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = runServe(args)
	case "scan", "library":
		err = runScan(args)
	case "smbconf":
		err = runSMBConf(args)
	case "config":
		if len(args) > 0 && args[0] == "check" {
			args = args[1:]
		}
		err = runConfigCheck(args)
	case "fetch-safediscshim":
		err = runFetchSafeDiscShim(args)
	case "healthcheck":
		err = runHealth(args)
	case "slot", "slots":
		err = runSlotCLI(args)
	case "version", "--version", "-v":
		fmt.Println("landiscd", version)
	case "help", "--help", "-h":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "landiscd:", err)
		os.Exit(1)
	}
}

func configFlag(fs *flag.FlagSet) *string {
	return fs.String("config", os.Getenv("LANDISC_CONFIG"), "path to landisc.yaml (optional)")
}

func loadConfig(path string) (*config.Config, error) {
	if path != "" {
		return config.Load(path)
	}
	cfg := config.Default()
	// Apply env overrides by loading defaults through Load with no file.
	c2, err := config.Load("")
	if err == nil {
		cfg = c2
	}
	return cfg, cfg.Validate()
}

func newLogger(cfg *config.Config) *slog.Logger {
	var lvl slog.Level
	_ = lvl.UnmarshalText([]byte(cfg.Server.LogLevel))
	opts := &slog.HandlerOptions{Level: lvl}
	if cfg.Server.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}

func buildManager(cfg *config.Config, log *slog.Logger) (*library.Library, *slots.Manager, error) {
	lib := library.New(cfg.Library.Path)
	if err := lib.Rescan(); err != nil {
		return nil, nil, fmt.Errorf("scan library %s: %w", cfg.Library.Path, err)
	}
	m, err := slots.New(lib, slots.Options{
		DataDir:        cfg.Server.DataDir,
		SlotNames:      cfg.SlotNames(),
		CacheMaxBytes:  cfg.Slots.CacheMaxBytes,
		KeepViewCache:  cfg.Slots.KeepViewCache,
		PCNames:        cfg.Views.PCNames,
		Symlinks:       cfg.Views.Symlinks,
		MacAppleDouble: cfg.Views.MacAppleDouble,
		Logger:         log,
	})
	if err != nil {
		return nil, nil, err
	}
	return lib, m, nil
}

func guestAccount(want string) string {
	if _, err := user.Lookup(want); err == nil {
		return want
	}
	if _, err := user.Lookup("nobody"); err == nil {
		return "nobody"
	}
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return want
}

func smbOptions(cfg *config.Config) samba.Options {
	return samba.Options{
		Name:         cfg.Server.Name,
		Workgroup:    cfg.Server.Workgroup,
		DataDir:      cfg.Server.DataDir,
		LibraryPath:  cfg.Library.Path,
		SlotNames:    cfg.SlotNames(),
		Layout:       cfg.SMB.Layout,
		GuestAccount: guestAccount(cfg.SMB.GuestAccount),
		ImagesShare:  cfg.SMB.ExposeImagesShare,
		ControlShare: cfg.SMB.ExposeControlShare,
		NetBIOS:      cfg.SMB.NetBIOS,
		NTLMAuth:     samba.DetectNTLMAuth(""),
	}
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := configFlag(fs)
	httpListen := fs.String("http", "", "override http.listen")
	telnetListen := fs.String("telnet", "", "override telnet.listen")
	noSMB := fs.Bool("no-smb", false, "do not start Samba")
	_ = fs.Parse(args)
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		return err
	}
	if *httpListen != "" {
		cfg.HTTP.Listen = *httpListen
	}
	if *telnetListen != "" {
		cfg.Telnet.Listen = *telnetListen
	}
	if *noSMB {
		cfg.SMB.Enabled = false
	}
	log := newLogger(cfg)
	slog.SetDefault(log)
	lib, m, err := buildManager(cfg, log)
	if err != nil {
		return err
	}
	if cfg.Slots.RestoreOnStart {
		if err := m.Restore(); err != nil {
			log.Warn("state restore failed", "err", err)
		}
	}
	eng := engine{m}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	watcher := &controlshare.Watcher{
		Dir:          cfg.ControlDir(),
		Engine:       eng,
		PollInterval: cfg.Control.PollInterval,
		StableFor:    cfg.Control.StableFor,
		Log:          log,
		BatSource:    findBat(),
	}
	if err := watcher.Setup(); err != nil {
		return fmt.Errorf("control share: %w", err)
	}
	m.OnChange(watcher.Refresh)
	if cfg.Control.ShareWatch {
		go watcher.Run(ctx)
	}

	pins := make([]bootdb.Pin, 0, len(cfg.Boot.Clients))
	for _, c := range cfg.Boot.Clients {
		pins = append(pins, bootdb.Pin{MAC: c.MAC, Label: c.Label, OSFamily: c.OSFamily, RecommendedImage: c.RecommendedImage})
	}
	bootStore, err := bootdb.Open(cfg.Server.DataDir, cfg.Boot.HardwareDBPath, pins, bootdb.LookupConfig{
		Enabled: cfg.Boot.Lookup.Enabled, SearxngURL: cfg.Boot.Lookup.SearxngURL,
		LLMURL: cfg.Boot.Lookup.LLMURL, LLMAPIKey: cfg.Boot.Lookup.LLMAPIKey,
		LLMModel: cfg.Boot.Lookup.LLMModel, Timeout: cfg.Boot.Lookup.Timeout,
	})
	if err != nil {
		return fmt.Errorf("boot catalog: %w", err)
	}

	appStore, err := appdb.Open(cfg.Server.DataDir, cfg.Apps.CatalogPath, appdb.LookupConfig{
		Enabled: cfg.Apps.Lookup.Enabled, SearxngURL: cfg.Boot.Lookup.SearxngURL,
		LLMURL: cfg.Boot.Lookup.LLMURL, LLMAPIKey: cfg.Boot.Lookup.LLMAPIKey,
		LLMModel: cfg.Boot.Lookup.LLMModel, Timeout: cfg.Boot.Lookup.Timeout,
	})
	if err != nil {
		return fmt.Errorf("app catalog: %w", err)
	}

	started := time.Now()
	if cfg.HTTP.Enabled {
		ws := &web.Server{
			SafeDiscShimDir: safeDiscShimDir(cfg),
			Mgr:             m, Engine: eng, AllowGetActions: cfg.Control.AllowGetActions,
			LegacyCharset: cfg.HTTP.LegacyCharset, RawImages: cfg.HTTP.RawImages,
			Password: cfg.Control.Password, Started: started, Version: version, Log: log,
			Boot: bootStore, Apps: appStore, InstallSlot: cfg.InstallSlot(), IQNPrefix: cfg.ISCSI.TargetIQN,
			ISCSIPort: portOf(cfg.ISCSI.Listen, "3260"), HTTPPort: portOf(cfg.HTTP.Listen, "8080"),
			NetDriveEnabled: cfg.NetDrive.Enabled, NetDrivePort: portOf(cfg.NetDrive.Listen, "2002"),
			Services: func() map[string]bool {
				return map[string]bool{"http": cfg.HTTP.Enabled, "telnet": cfg.Telnet.Enabled, "smb": cfg.SMB.Enabled, "control_share": cfg.Control.ShareWatch, "netdrive": cfg.NetDrive.Enabled}
			},
		}
		srv := &http.Server{Addr: cfg.HTTP.Listen, Handler: ws.Handler(), ReadHeaderTimeout: 15 * time.Second}
		ln, err := net.Listen("tcp", cfg.HTTP.Listen)
		if err != nil {
			return err
		}
		go func() {
			log.Info("http listening", "addr", ln.Addr().String())
			if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
				log.Error("http server", "err", err)
			}
		}()
		go func() {
			<-ctx.Done()
			sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = srv.Shutdown(sctx)
		}()
	}
	if cfg.Telnet.Enabled {
		ts := &telnet.Server{Engine: eng, Password: cfg.Telnet.Password, IdleTimeout: cfg.Telnet.IdleTimeout, MaxSessions: cfg.Telnet.MaxSessions}
		go func() {
			log.Info("telnet listening", "addr", cfg.Telnet.Listen)
			if err := ts.ListenAndServe(ctx, cfg.Telnet.Listen); err != nil {
				log.Error("telnet server", "err", err)
			}
		}()
	}
	if cfg.SMB.Enabled {
		confPath := cfg.SMB.ConfigPath
		if confPath == "" {
			confPath = filepath.Join(cfg.Server.DataDir, "smb.conf")
		}
		if err := os.WriteFile(confPath, []byte(samba.Generate(smbOptions(cfg))), 0o644); err != nil {
			return fmt.Errorf("write smb.conf: %w", err)
		}
		log.Info("wrote smb.conf", "path", confPath)
		sup := &samba.Supervisor{ConfigPath: confPath, NetBIOS: cfg.SMB.NetBIOS, Log: log, StateDir: filepath.Join(cfg.Server.DataDir, "samba")}
		go sup.Run(ctx)
	}
	if cfg.Library.RescanInterval > 0 {
		go func() {
			t := time.NewTicker(cfg.Library.RescanInterval)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if err := lib.Rescan(); err == nil {
						watcher.Refresh()
					}
				}
			}
		}()
	}
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		for range hup {
			if err := lib.Rescan(); err == nil {
				watcher.Refresh()
			}
		}
	}()
	if cfg.ISCSI.Enabled {
		is := &iscsi.Server{
			Listen: cfg.ISCSI.Listen, TargetIQN: cfg.ISCSI.TargetIQN, EjectDelay: cfg.ISCSI.EjectDelay, Advertise: cfg.ISCSI.Advertise, Log: log,
			ReproduceReadErrors: cfg.ISCSI.ReproduceReadErrors, ReadErrorsOff: cfg.ISCSI.ReadErrorsOff,
			Vendor: cfg.ISCSI.Vendor, Product: cfg.ISCSI.Product, Revision: cfg.ISCSI.Revision,
			Profile: cfg.ISCSI.Profile, ProfileOverrides: cfg.ISCSI.ProfileOverrides,
			Slots: func() []iscsi.Slot {
				var out []iscsi.Slot
				for _, st := range m.MediaSlots() {
					iso := iscsi.SlotPath(m.SlotsDir(), st.Name)
					src := ""
					if st.Image != "" {
						src = filepath.Join(lib.Root(), filepath.FromSlash(st.Image))
					}
					out = append(out, iscsi.Slot{Name: st.Name, ISOPath: iso, Generation: st.Generation, Loaded: st.State == "ready" && st.Image != "", SourcePath: src, Image: st.Image, Loading: st.Loading})
				}
				return out
			},
		}
		go func() {
			if err := is.ListenAndServe(ctx, cfg.ISCSI.Listen); err != nil {
				log.Error("iscsi server", "err", err)
			}
		}()
	}

	if cfg.NetDrive.Enabled {
		nd := &netdrive.Server{
			Listen: cfg.NetDrive.Listen, LibraryRoot: cfg.Library.Path, Log: log,
			ReproduceReadErrors: cfg.ISCSI.ReproduceReadErrors, ReadErrorsOff: cfg.ISCSI.ReadErrorsOff,
			Slots: func() []netdrive.Slot {
				var out []netdrive.Slot
				for _, st := range m.Slots() {
					src := ""
					if st.Image != "" {
						src = filepath.Join(lib.Root(), filepath.FromSlash(st.Image))
					}
					out = append(out, netdrive.Slot{Name: st.Name, Path: iscsi.SlotPath(m.SlotsDir(), st.Name), Generation: st.Generation, Loaded: st.State == "ready" && st.Image != "", SourcePath: src, Image: st.Image})
				}
				return out
			},
		}
		go func() {
			if err := nd.ListenAndServe(ctx, cfg.NetDrive.Listen); err != nil {
				log.Error("netdrive server", "err", err)
			}
		}()
	}

	log.Info("landiscd ready", "version", version, "slots", len(cfg.SlotNames()), "library", cfg.Library.Path)
	<-ctx.Done()
	log.Info("shutting down")
	return nil
}

func findBat() string {
	exe, _ := os.Executable()
	for _, p := range []string{
		"/usr/share/landisc/LANDISC.BAT",
		filepath.Join(filepath.Dir(exe), "LANDISC.BAT"),
		"dos/LANDISC.BAT",
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func runScan(args []string) error {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	cfgPath := configFlag(fs)
	_ = fs.Parse(args)
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		return err
	}
	lib := library.New(cfg.Library.Path)
	if err := lib.Rescan(); err != nil {
		return err
	}
	fmt.Print(command.FormatLibrary(engine{}.listOf(lib)))
	fmt.Println()
	return nil
}

func (e engine) listOf(lib *library.Library) []command.LibraryItem {
	var out []command.LibraryItem
	for _, im := range lib.List() {
		out = append(out, command.LibraryItem{Index: im.Index, Path: im.Path, Label: im.Label})
	}
	return out
}

func runSMBConf(args []string) error {
	fs := flag.NewFlagSet("smbconf", flag.ExitOnError)
	cfgPath := configFlag(fs)
	_ = fs.Parse(args)
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		return err
	}
	fmt.Print(samba.Generate(smbOptions(cfg)))
	return nil
}

func runConfigCheck(args []string) error {
	fs := flag.NewFlagSet("config", flag.ExitOnError)
	cfgPath := configFlag(fs)
	_ = fs.Parse(args)
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	fmt.Println(string(b))
	fmt.Println("config OK")
	return nil
}

func runHealth(args []string) error {
	fs := flag.NewFlagSet("healthcheck", flag.ExitOnError)
	u := fs.String("url", "http://127.0.0.1:8080/healthz", "health URL")
	_ = fs.Parse(args)
	c := &http.Client{Timeout: 4 * time.Second}
	resp, err := c.Get(*u)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("health status %d", resp.StatusCode)
	}
	return nil
}

// runSlotCLI talks to a running server's REST API.
func runSlotCLI(args []string) error {
	fs := flag.NewFlagSet("slot", flag.ExitOnError)
	base := fs.String("url", "http://127.0.0.1:8080", "server URL")
	_ = fs.Parse(args)
	rest := fs.Args()
	if len(rest) == 0 {
		rest = []string{"list"}
	}
	c := &http.Client{Timeout: 30 * time.Second}
	var resp *http.Response
	var err error
	switch rest[0] {
	case "list", "status":
		resp, err = c.Get(*base + "/api/v1/slots")
	case "load":
		if len(rest) < 3 {
			return fmt.Errorf("usage: landiscd slot load <slot> <image>")
		}
		body, _ := json.Marshal(map[string]string{"image": rest[2]})
		resp, err = c.Post(*base+"/api/v1/slots/"+rest[1]+"/load", "application/json", strings.NewReader(string(body)))
	case "eject":
		if len(rest) < 2 {
			return fmt.Errorf("usage: landiscd slot eject <slot>")
		}
		resp, err = c.Post(*base+"/api/v1/slots/"+rest[1]+"/eject", "application/json", nil)
	default:
		return fmt.Errorf("unknown slot command %q", rest[0])
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var v any
	_ = json.NewDecoder(resp.Body).Decode(&v)
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("server returned %s", resp.Status)
	}
	return nil
}

func portOf(addr, fallback string) string {
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return fallback
	}
	return port
}
