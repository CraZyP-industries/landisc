// Package safediscshim downloads and serves the separate, unmodified SafeDiscShim
// program. It contains none of SafeDiscShim's implementation.
package safediscshim

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const (
	Version       = "0.9.0"
	Commit        = "759b10399e81f971faf11d87e805463ff5e413cf"
	InstallerName = "SafeDiscShim_Setup_0.9.0.exe"
	SourceName    = "SafeDiscShim-0.9.0-source.tar.gz"
	LicenseName   = "SafeDiscShim-LICENSE.md"
	NoticeName    = "NOTICE.txt"
	InstallerSHA  = "b4c355ec63047a09c20c286c083fcad1031d47a2c17eac0de12b96d377ec369f"
	SourceSHA     = "bb21022d9080a6bac81e7a31b1dda60c7c01403df9ea2af9e752f2f72c4aa220"
	InstallerURL  = "https://github.com/RibShark/SafeDiscShim/releases/download/v0.9.0/SafeDiscShim_Setup_0.9.0.exe"
	SourceURL     = "https://github.com/RibShark/SafeDiscShim/archive/refs/tags/v0.9.0.tar.gz"
)

//go:embed SafeDiscShim-LICENSE.md
var License []byte

const Notice = `SafeDiscShim 0.9.0 (pre-release)
Copyright (c) 2024 RibShark
Project: https://github.com/RibShark/SafeDiscShim
Release: https://github.com/RibShark/SafeDiscShim/releases/tag/v0.9.0
Source commit: ` + Commit + `

This is a separate, unmodified program, supplied by LanDisc as a convenience.
It is not part of LanDisc's MIT-licensed code. It is licensed under the
GNU General Public License, version 3 or (at your option) any later version,
with the additional permission under section 7 stated in SafeDiscShim-LICENSE.md.
It comes with ABSOLUTELY NO WARRANTY.

SafeDiscShim_Setup_0.9.0.exe       SHA-256: ` + InstallerSHA + `
SafeDiscShim-0.9.0-source.tar.gz   SHA-256: ` + SourceSHA + `

The source archive beside the installer is the complete source of v0.9.0,
including its build files (src/CMakeLists.txt), dependency manifest
(src/vcpkg.json) and installer script. Source archives for the dependencies
named in that manifest are also stored beside it: MinHook 1.3.4 (BSD-2-Clause),
spdlog 1.15.3 (MIT), fmt 11.2.0 (MIT) and phnt.

SafeDiscShim replaces the old secdrv.sys driver so that SafeDisc programs can
start on newer Windows. Games still check for their original disc. Plain ISO
images served by LanDisc do not pass the SafeDisc disc check yet.
LanDisc has not tested this pre-release with a real game. Antivirus programs
may flag it.
`

type asset struct {
	name string
	url  string
	sha  string
	max  int64
}

var assets = []asset{
	{InstallerName, InstallerURL, InstallerSHA, 16 << 20},
	{SourceName, SourceURL, SourceSHA, 16 << 20},
	{"minhook-1.3.4.tar.gz", "https://codeload.github.com/TsudaKageyu/minhook/tar.gz/refs/tags/v1.3.4", "1aebeae4ca898330c507860acc2fca2eb335fe446a3a2b8444c3bf8b2660a14e", 16 << 20},
	{"spdlog-1.15.3.tar.gz", "https://codeload.github.com/gabime/spdlog/tar.gz/refs/tags/v1.15.3", "15a04e69c222eb6c01094b5c7ff8a249b36bb22788d72519646fb85feb267e67", 16 << 20},
	{"fmt-11.2.0.tar.gz", "https://codeload.github.com/fmtlib/fmt/tar.gz/refs/tags/11.2.0", "bc23066d87ab3168f27cef3e97d545fa63314f5c79df5ea444d41d56f962c6af", 16 << 20},
	{"phnt-48759c9.tar.gz", "https://codeload.github.com/winsiderss/phnt/tar.gz/48759c9b5916a359df706789f71053e49b528a18", "36857665f7b484465154f9177456e152318d2fdfcacd38e7b7ce7f105b7b7ba8", 16 << 20},
}

// DependencySource is a separately archived build dependency of SafeDiscShim.
var DependencySources = []string{
	"minhook-1.3.4.tar.gz", "spdlog-1.15.3.tar.gz", "fmt-11.2.0.tar.gz", "phnt-48759c9.tar.gz",
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func readLimited(r io.Reader, max int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errors.New("file is larger than expected")
	}
	return b, nil
}

func readVerified(dir string, a asset) ([]byte, error) {
	f, err := os.Open(filepath.Join(dir, a.name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := readLimited(f, a.max)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", a.name, err)
	}
	if got := digest(b); got != a.sha {
		return nil, fmt.Errorf("SHA-256 mismatch for %s: got %s, expected %s", a.name, got, a.sha)
	}
	return b, nil
}

// Load returns the complete bundle only when every file is present and verified.
func Load(dir string) (map[string][]byte, error) {
	return load(dir, assets)
}

func load(dir string, list []asset) (map[string][]byte, error) {
	if dir == "" {
		return nil, errors.New("SafeDiscShim is not configured")
	}
	out := map[string][]byte{}
	for _, a := range list {
		b, err := readVerified(dir, a)
		if err != nil {
			return nil, err
		}
		out[a.name] = b
	}
	for name, want := range map[string][]byte{LicenseName: License, NoticeName: []byte(Notice)} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if string(b) != string(want) {
			return nil, fmt.Errorf("%s does not match the expected license or notice", name)
		}
		out[name] = b
	}
	return out, nil
}

// Fetch downloads the pinned release and stores it with its source and license.
// Nothing is published into dir until every download has been verified.
func Fetch(ctx context.Context, dir string) error {
	if dir == "" {
		return errors.New("a destination directory is required")
	}
	return fetch(ctx, dir, assets, &http.Client{Timeout: 45 * time.Second}, 3)
}

func download(ctx context.Context, c *http.Client, a asset) ([]byte, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return nil, false, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500,
			fmt.Errorf("HTTP %s", resp.Status)
	}
	b, err := readLimited(resp.Body, a.max)
	if err != nil {
		return nil, true, err
	}
	if got := digest(b); got != a.sha {
		return nil, false, fmt.Errorf("SHA-256 mismatch: got %s, expected %s", got, a.sha)
	}
	return b, false, nil
}

func writeAtomic(dir, name string, b []byte) error {
	f, err := os.CreateTemp(dir, ".safediscshim-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	_, err = f.Write(b)
	if err == nil {
		err = f.Chmod(0o644)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}

func fetch(ctx context.Context, dir string, list []asset, c *http.Client, attempts int) error {
	if _, err := load(dir, list); err == nil {
		return nil
	}
	files := map[string][]byte{LicenseName: License, NoticeName: []byte(Notice)}
	for _, a := range list {
		if b, err := readVerified(dir, a); err == nil {
			files[a.name] = b
			continue
		}
		var last error
		for i := 0; i < attempts; i++ {
			var b []byte
			var retry bool
			b, retry, last = download(ctx, c, a)
			if last == nil {
				files[a.name] = b
				break
			}
			if !retry || ctx.Err() != nil || i == attempts-1 {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
		if _, ok := files[a.name]; !ok {
			return fmt.Errorf("could not download SafeDiscShim %s file %s from %s: %w", Version, a.name, a.url, last)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Write the installer last. Load still requires the whole bundle.
	names := []string{LicenseName, NoticeName}
	for i := len(list) - 1; i >= 0; i-- {
		names = append(names, list[i].name)
	}
	for _, name := range names {
		if err := writeAtomic(dir, name, files[name]); err != nil {
			return fmt.Errorf("could not save SafeDiscShim file %s: %w", name, err)
		}
	}
	return nil
}
