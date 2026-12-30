package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/CraZyP-industries/landisc/internal/config"
	"github.com/CraZyP-industries/landisc/internal/safediscshim"
)

func safeDiscShimDir(cfg *config.Config) string {
	if d := os.Getenv("LANDISC_SAFEDISCSHIM_DIR"); d != "" {
		return d
	}
	return filepath.Join(cfg.Server.DataDir, "safediscshim")
}

func runFetchSafeDiscShim(args []string) error {
	fs := flag.NewFlagSet("fetch-safediscshim", flag.ContinueOnError)
	cfgPath := configFlag(fs)
	dir := fs.String("dir", "", "destination directory (default: LANDISC_SAFEDISCSHIM_DIR or <data_dir>/safediscshim)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("fetch-safediscshim: unexpected arguments")
	}
	if *dir == "" {
		cfg, err := loadConfig(*cfgPath)
		if err != nil {
			return err
		}
		*dir = safeDiscShimDir(cfg)
	}
	if err := safediscshim.Fetch(context.Background(), *dir); err != nil {
		return err
	}
	fmt.Println("SafeDiscShim", safediscshim.Version, "installer, source, license and notice are ready in", *dir)
	return nil
}
