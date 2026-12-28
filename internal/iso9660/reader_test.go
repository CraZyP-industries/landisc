package iso9660

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name string
		opt  BuildOptions
		want string
	}{
		{"plain", BuildOptions{Label: "PLAIN"}, "iso9660"},
		{"joliet", BuildOptions{Label: "JOL", Joliet: true}, "iso9660+joliet"},
		{"rr", BuildOptions{Label: "RR", RockRidge: true}, "iso9660+rockridge"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			iso := filepath.Join(dir, "t.iso")
			files := []BuildFile{
				{"README.TXT", []byte("hello")},
				{"Games/Long Game Name.txt", []byte("game data")},
				{"Games/Sub/deep.bin", make([]byte, 5000)},
				{"empty.dat", nil},
			}
			if err := BuildISO(iso, files, tc.opt); err != nil {
				t.Fatal(err)
			}
			im, err := Open(iso)
			if err != nil {
				t.Fatal(err)
			}
			defer im.Close()
			if im.Format() != tc.want {
				t.Errorf("format %s want %s", im.Format(), tc.want)
			}
			out := filepath.Join(dir, "out")
			os.Mkdir(out, 0755)
			n, _, err := im.Extract(out, ExtractOptions{})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("label=%q files=%d", im.Label(), n)
			filepath.Walk(out, func(p string, i os.FileInfo, err error) error {
				r, _ := filepath.Rel(out, p)
				t.Logf("  %s %d", r, i.Size())
				return nil
			})
		})
	}
}
