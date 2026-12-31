// Package config loads landisc.yaml, applies defaults and environment overrides.
package config

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the full landisc.yaml schema.
type Config struct {
	Server   Server   `yaml:"server"`
	Library  Library  `yaml:"library"`
	Slots    Slots    `yaml:"slots"`
	Views    Views    `yaml:"views"`
	SMB      SMB      `yaml:"smb"`
	HTTP     HTTP     `yaml:"http"`
	Telnet   Telnet   `yaml:"telnet"`
	Control  Control  `yaml:"control"`
	ISCSI    ISCSI    `yaml:"iscsi"`
	NetDrive NetDrive `yaml:"netdrive"`
	Boot     Boot     `yaml:"boot"`
	Apps     Apps     `yaml:"apps"`
}

type Server struct {
	Name      string `yaml:"name"`
	Workgroup string `yaml:"workgroup"`
	DataDir   string `yaml:"data_dir"`
	LogLevel  string `yaml:"log_level"`
	LogFormat string `yaml:"log_format"`
}

type Library struct {
	Path           string        `yaml:"path"`
	RescanInterval time.Duration `yaml:"rescan_interval"`
}

type Slots struct {
	Count          int      `yaml:"count"`
	Names          []string `yaml:"names"`
	RestoreOnStart bool     `yaml:"restore_on_start"`
	CacheMaxBytes  int64    `yaml:"cache_max_bytes"`
	KeepViewCache  bool     `yaml:"keep_view_cache"`
}

type Views struct {
	PCNames        string `yaml:"pc_names"`
	Symlinks       string `yaml:"symlinks"`
	MacAppleDouble bool   `yaml:"mac_appledouble"` // write ._* AppleDouble sidecars in Mac views
}

type SMB struct {
	Enabled            bool   `yaml:"enabled"`
	Layout             string `yaml:"layout"`
	Guest              bool   `yaml:"guest"`
	GuestAccount       string `yaml:"guest_account"`
	ExposeImagesShare  bool   `yaml:"expose_images_share"`
	ExposeControlShare bool   `yaml:"expose_control_share"`
	NetBIOS            bool   `yaml:"netbios"`
	ConfigPath         string `yaml:"config_path"`
}

type HTTP struct {
	Enabled       bool   `yaml:"enabled"`
	Listen        string `yaml:"listen"`
	LegacyCharset string `yaml:"legacy_charset"`
	RawImages     bool   `yaml:"raw_images"`
}

type Telnet struct {
	Enabled     bool          `yaml:"enabled"`
	Listen      string        `yaml:"listen"`
	Password    string        `yaml:"password"`
	IdleTimeout time.Duration `yaml:"idle_timeout"`
	MaxSessions int           `yaml:"max_sessions"`
}

type ISCSI struct {
	Enabled    bool          `yaml:"enabled"`
	Listen     string        `yaml:"listen"`
	TargetIQN  string        `yaml:"target_iqn"`
	EjectDelay time.Duration `yaml:"eject_delay"`
	// Advertise is an optional host or host:port sent as TargetAddress in SendTargets.
	Advertise string `yaml:"advertise"`
	// These read-error settings also apply to NetDrive, even when iSCSI is disabled.
	// ReproduceReadErrors makes READ(10)/READ(12) of a raw-image sector that
	// is stored with a bad EDC fail with a medium error, as a real drive does.
	// Default true. Plain ISO images are never affected.
	ReproduceReadErrors *bool `yaml:"reproduce_read_errors"`
	// ReadErrorsOff lists library images (path or file name) for which read
	// errors are not reproduced. A sidecar file "<image>.landisc" with
	// "reproduce_read_errors: false" does the same for one image.
	ReadErrorsOff []string `yaml:"read_errors_off"`
	// Vendor, Product, Revision customize INQUIRY strings (up to 8, 16, 4 ASCII chars).
	Vendor   string `yaml:"vendor"`
	Product  string `yaml:"product"`
	Revision string `yaml:"revision"`
	// Profile forces an MMC profile ("auto", "cd", "dvd", "bd", "hddvd").
	Profile string `yaml:"profile"`
	// ProfileOverrides maps library paths or file names to an MMC profile.
	ProfileOverrides map[string]string `yaml:"profile_overrides"`
}

// NetDrive configures the optional mTCP NetDrive UDP server for DOS and Windows 3.1.
type NetDrive struct {
	Enabled bool   `yaml:"enabled"`
	Listen  string `yaml:"listen"`
}

type Control struct {
	AllowGetActions bool          `yaml:"allow_get_actions"`
	Password        string        `yaml:"password"`
	ShareWatch      bool          `yaml:"share_watch"`
	PollInterval    time.Duration `yaml:"poll_interval"`
	StableFor       time.Duration `yaml:"stable_for"`
}

type Boot struct {
	InstallSlot    string       `yaml:"install_slot"`
	HardwareDBPath string       `yaml:"hardware_db_path"`
	Clients        []BootClient `yaml:"clients"`
	Lookup         BootLookup   `yaml:"lookup"`
}

// Apps configures the app and game disc catalog and auto-mount API.
// Live lookup reuses the boot.lookup endpoints and RetroNAS ai-lookup environment.
type Apps struct {
	CatalogPath string     `yaml:"catalog_path"`
	Lookup      AppsLookup `yaml:"lookup"`
}

type AppsLookup struct {
	Enabled bool `yaml:"enabled"`
}

type BootClient struct {
	MAC              string `yaml:"mac"`
	Label            string `yaml:"label"`
	OSFamily         string `yaml:"os_family"`
	RecommendedImage string `yaml:"recommended_image"`
}

type BootLookup struct {
	Enabled    bool          `yaml:"enabled"`
	SearxngURL string        `yaml:"searxng_url"`
	LLMURL     string        `yaml:"llm_url"`
	LLMAPIKey  string        `yaml:"llm_api_key"`
	LLMModel   string        `yaml:"llm_model"`
	Timeout    time.Duration `yaml:"timeout"`
}

// Default returns the default configuration.
func Default() *Config {
	return &Config{
		Server:  Server{Name: "LANDISC", Workgroup: "WORKGROUP", DataDir: "/var/lib/landisc", LogLevel: "info", LogFormat: "text"},
		Library: Library{Path: "/library", RescanInterval: 5 * time.Minute},
		Slots:   Slots{Count: 8, RestoreOnStart: true, CacheMaxBytes: 16 << 30, KeepViewCache: true},
		Views:   Views{PCNames: "auto", Symlinks: "skip", MacAppleDouble: true},
		SMB: SMB{Enabled: true, Layout: "per-slot", Guest: true, GuestAccount: "landisc",
			ExposeImagesShare: true, ExposeControlShare: true, NetBIOS: true},
		HTTP:   HTTP{Enabled: true, Listen: ":8080", LegacyCharset: "iso-8859-1", RawImages: true},
		Telnet: Telnet{Enabled: true, Listen: ":2323", IdleTimeout: 10 * time.Minute, MaxSessions: 8},
		Control: Control{AllowGetActions: true, ShareWatch: true, PollInterval: 2 * time.Second,
			StableFor: 1 * time.Second},
		ISCSI:    ISCSI{Enabled: false, Listen: ":3260", TargetIQN: "iqn.2026-12.productions.crazyp.landisc", EjectDelay: 2 * time.Second},
		Boot:     Boot{InstallSlot: "install", Lookup: BootLookup{Timeout: 8 * time.Second}},
		NetDrive: NetDrive{Enabled: false, Listen: ":2002"},
		Apps:     Apps{},
	}
}

// Load reads path (which may be empty or missing, in which case defaults are used),
// then applies LANDISC_<SECTION>_<KEY> environment overrides.
func Load(path string) (*Config, error) {
	cfg := Default()
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if err := yaml.Unmarshal(b, cfg); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	if err := applyEnv(cfg); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func envBool(key string, dst *bool) error {
	if v, ok := os.LookupEnv(key); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		*dst = b
	}
	return nil
}

func envStr(key string, dst *string) {
	if v, ok := os.LookupEnv(key); ok {
		*dst = v
	}
}

func applyEnv(c *Config) error {
	envStr("LANDISC_SERVER_NAME", &c.Server.Name)
	envStr("LANDISC_SERVER_WORKGROUP", &c.Server.Workgroup)
	envStr("LANDISC_SERVER_DATA_DIR", &c.Server.DataDir)
	envStr("LANDISC_SERVER_LOG_LEVEL", &c.Server.LogLevel)
	envStr("LANDISC_SERVER_LOG_FORMAT", &c.Server.LogFormat)
	envStr("LANDISC_LIBRARY_PATH", &c.Library.Path)
	if v, ok := os.LookupEnv("LANDISC_SLOTS_COUNT"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("LANDISC_SLOTS_COUNT: %w", err)
		}
		c.Slots.Count = n
	}
	if v, ok := os.LookupEnv("LANDISC_SLOTS_CACHE_MAX_BYTES"); ok {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("LANDISC_SLOTS_CACHE_MAX_BYTES: %w", err)
		}
		c.Slots.CacheMaxBytes = n
	}
	if err := envBool("LANDISC_SMB_ENABLED", &c.SMB.Enabled); err != nil {
		return err
	}
	envStr("LANDISC_HTTP_LISTEN", &c.HTTP.Listen)
	if err := envBool("LANDISC_HTTP_ENABLED", &c.HTTP.Enabled); err != nil {
		return err
	}
	envStr("LANDISC_TELNET_LISTEN", &c.Telnet.Listen)
	if err := envBool("LANDISC_TELNET_ENABLED", &c.Telnet.Enabled); err != nil {
		return err
	}
	if err := envBool("LANDISC_NETDRIVE_ENABLED", &c.NetDrive.Enabled); err != nil {
		return err
	}
	envStr("LANDISC_NETDRIVE_LISTEN", &c.NetDrive.Listen)
	envStr("LANDISC_ISCSI_VENDOR", &c.ISCSI.Vendor)
	envStr("LANDISC_ISCSI_PRODUCT", &c.ISCSI.Product)
	envStr("LANDISC_ISCSI_REVISION", &c.ISCSI.Revision)
	envStr("LANDISC_ISCSI_PROFILE", &c.ISCSI.Profile)
	applyBootEnv(c)
	return nil
}

func applyBootEnv(c *Config) {
	if c.Boot.InstallSlot == "" {
		c.Boot.InstallSlot = "install"
	}
	if c.Boot.Lookup.Timeout <= 0 {
		c.Boot.Lookup.Timeout = 8 * time.Second
	}
	envStr("LANDISC_BOOT_SEARXNG_URL", &c.Boot.Lookup.SearxngURL)
	envStr("LANDISC_BOOT_LLM_URL", &c.Boot.Lookup.LLMURL)
	envStr("LANDISC_BOOT_LLM_API_KEY", &c.Boot.Lookup.LLMAPIKey)
	envStr("LANDISC_BOOT_LLM_MODEL", &c.Boot.Lookup.LLMModel)
	if os.Getenv("RETRONAS_AI_LOOKUP_ENABLED") == "1" {
		c.Boot.Lookup.Enabled = true
		if c.Boot.Lookup.SearxngURL == "" {
			envStr("RETRONAS_SEARXNG_URL", &c.Boot.Lookup.SearxngURL)
		}
		if c.Boot.Lookup.LLMURL == "" {
			envStr("RETRONAS_LLM_URL", &c.Boot.Lookup.LLMURL)
		}
		if c.Boot.Lookup.LLMAPIKey == "" {
			envStr("RETRONAS_LLM_API_KEY", &c.Boot.Lookup.LLMAPIKey)
		}
		if c.Boot.Lookup.LLMModel == "" {
			envStr("RETRONAS_LLM_MODEL", &c.Boot.Lookup.LLMModel)
		}
	}
	if v, ok := os.LookupEnv("LANDISC_BOOT_LOOKUP_ENABLED"); ok {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Boot.Lookup.Enabled = b
		}
	}
	envStr("LANDISC_APPS_CATALOG_PATH", &c.Apps.CatalogPath)
	if v, ok := os.LookupEnv("LANDISC_APPS_LOOKUP_ENABLED"); ok {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Apps.Lookup.Enabled = b
		}
	}
}

var slotNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,11}$`)

// SlotNames returns the configured slot names.
func (c *Config) SlotNames() []string {
	var names []string
	if len(c.Slots.Names) > 0 {
		names = append([]string(nil), c.Slots.Names...)
	} else {
		names = make([]string, 0, c.Slots.Count+1)
		for i := 1; i <= c.Slots.Count; i++ {
			names = append(names, "disc"+strconv.Itoa(i))
		}
	}
	install := c.InstallSlot()
	for _, n := range names {
		if n == install {
			return names
		}
	}
	return append(names, install)
}

// InstallSlot returns the dedicated installer slot name.
func (c *Config) InstallSlot() string {
	if c.Boot.InstallSlot == "" {
		return "install"
	}
	return c.Boot.InstallSlot
}

// Validate checks the configuration.
func (c *Config) Validate() error {
	if c.Slots.Count < 1 || c.Slots.Count > 64 {
		if len(c.Slots.Names) == 0 {
			return fmt.Errorf("slots.count must be between 1 and 64")
		}
	}
	seen := map[string]bool{}
	for _, n := range c.Slots.Names {
		if !slotNameRe.MatchString(n) {
			return fmt.Errorf("invalid slot name %q (must match %s)", n, slotNameRe)
		}
		if seen[n] {
			return fmt.Errorf("duplicate slot name %q", n)
		}
		seen[n] = true
	}
	if c.Boot.InstallSlot != "" && !slotNameRe.MatchString(c.Boot.InstallSlot) {
		return fmt.Errorf("invalid boot.install_slot %q", c.Boot.InstallSlot)
	}
	if c.Slots.CacheMaxBytes <= 0 {
		return fmt.Errorf("slots.cache_max_bytes must be positive")
	}
	if c.NetDrive.Listen == "" {
		c.NetDrive.Listen = ":2002"
	}
	if c.Server.DataDir == "" || c.Library.Path == "" {
		return fmt.Errorf("server.data_dir and library.path are required")
	}
	if len(c.Server.Name) > 15 {
		return fmt.Errorf("server.name must be at most 15 characters")
	}
	switch c.SMB.Layout {
	case "per-slot", "combined":
	default:
		return fmt.Errorf("smb.layout must be per-slot or combined")
	}
	switch c.Views.Symlinks {
	case "skip", "keep":
	default:
		return fmt.Errorf("views.symlinks must be skip or keep")
	}
	if c.Control.PollInterval <= 0 {
		c.Control.PollInterval = 2 * time.Second
	}
	if c.Control.StableFor < 0 {
		c.Control.StableFor = 0
	}
	c.Server.Name = strings.ToUpper(c.Server.Name)
	return nil
}

// SlotsDir, ViewsDir and ControlDir are derived paths under data_dir.
func (c *Config) SlotsDir() string   { return c.Server.DataDir + "/slots" }
func (c *Config) ViewsDir() string   { return c.Server.DataDir + "/views" }
func (c *Config) ControlDir() string { return c.Server.DataDir + "/control" }
func (c *Config) StatePath() string  { return c.Server.DataDir + "/state.json" }
