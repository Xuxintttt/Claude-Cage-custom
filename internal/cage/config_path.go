package cage

import (
	"os"
	"path/filepath"
	"strings"
)

// CustomApplicationDirectory recognizes the same package-owned marker as the
// native shell. It is tied to the executable, never the current working directory
// or a selected profile, so an explicit config does not enable official updates.
func CustomApplicationDirectory() string {
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	resources := filepath.Dir(executable)
	if !strings.EqualFold(filepath.Base(resources), "resources") {
		return ""
	}
	if marker, err := os.Stat(filepath.Join(resources, "custom-profile")); err != nil || !marker.Mode().IsRegular() {
		return ""
	}
	return filepath.Dir(resources)
}

// ResolveConfigPath preserves explicit --config/CLAUDE_CAGE_CONFIG selection.
// Packaged custom CLI entry points share the native shell's independent profile;
// ordinary upstream executables retain their historical user-home default.
func ResolveConfigPath(configured string, clientOnly bool) (string, error) {
	if configured != "" {
		return filepath.Abs(configured)
	}
	var profile string
	if app := CustomApplicationDirectory(); app != "" {
		profile = filepath.Join(app, "Profile")
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		profile = filepath.Join(home, ".claude-cage")
	}
	if clientOnly {
		profile = filepath.Join(profile, "client")
	}
	return filepath.Abs(filepath.Join(profile, "config.json"))
}

func OfficialAppUpdatesDisabled() bool {
	return CustomApplicationDirectory() != "" || os.Getenv("CAGE_DISABLE_OFFICIAL_UPGRADE") == "1"
}
