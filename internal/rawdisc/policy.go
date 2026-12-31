package rawdisc

import (
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// ReadErrorsOff reports whether one image has error reproduction disabled,
// either by its optional "<image>.landisc" sidecar or by the configured list
// of library paths or file names.
func ReadErrorsOff(source, image string, disabled []string) bool {
	for _, p := range disabled {
		if strings.EqualFold(filepath.ToSlash(p), filepath.ToSlash(image)) || strings.EqualFold(filepath.Base(p), filepath.Base(image)) {
			return true
		}
	}
	b, err := os.ReadFile(source + ".landisc")
	if err != nil {
		return false
	}
	var sc struct {
		Reproduce *bool `yaml:"reproduce_read_errors"`
	}
	if yaml.Unmarshal(b, &sc) != nil || sc.Reproduce == nil {
		return false
	}
	return !*sc.Reproduce
}
