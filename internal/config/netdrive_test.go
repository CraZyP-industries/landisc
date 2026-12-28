package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNetDriveDefaultsAndEnv(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NetDrive.Enabled || cfg.NetDrive.Listen != ":2002" {
		t.Fatalf("defaults: %+v", cfg.NetDrive)
	}
	p := filepath.Join(t.TempDir(), "landisc.yaml")
	if err := os.WriteFile(p, []byte("netdrive:\n  enabled: true\n  listen: \":2003\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.NetDrive.Enabled || cfg.NetDrive.Listen != ":2003" {
		t.Fatalf("yaml: %+v", cfg.NetDrive)
	}
	t.Setenv("LANDISC_NETDRIVE_ENABLED", "false")
	t.Setenv("LANDISC_NETDRIVE_LISTEN", ":2010")
	cfg, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NetDrive.Enabled || cfg.NetDrive.Listen != ":2010" {
		t.Fatalf("env: %+v", cfg.NetDrive)
	}
}
