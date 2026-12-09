package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCustomProfileCLIHelper(t *testing.T) {
	if os.Getenv("CAGE_CUSTOM_PROFILE_HELPER") != "1" {
		t.Skip("subprocess helper")
	}
	for i, a := range os.Args {
		if a == "--" {
			os.Args = append([]string{os.Args[0]}, os.Args[i+1:]...)
			os.Exit(run())
		}
	}
	os.Exit(99)
}

func TestPackagedCLIProfileAndUpdateBoundary(t *testing.T) {
	root := t.TempDir()
	resources := filepath.Join(root, "app", "resources")
	if e := os.MkdirAll(resources, 0700); e != nil {
		t.Fatal(e)
	}
	current, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(current)
	if e != nil {
		t.Fatal(e)
	}
	executable := filepath.Join(resources, "cage-test.exe")
	if e = os.WriteFile(executable, data, 0700); e != nil {
		t.Fatal(e)
	}
	home := filepath.Join(root, "home")
	if e = os.MkdirAll(home, 0700); e != nil {
		t.Fatal(e)
	}
	runChild := func(config string, args ...string) (int, string) {
		t.Helper()
		cmd := exec.Command(executable, append([]string{"-test.run=^TestCustomProfileCLIHelper$", "--"}, args...)...)
		for _, v := range os.Environ() {
			name, _, _ := strings.Cut(v, "=")
			if name != "USERPROFILE" && name != "HOME" && name != "CLAUDE_CAGE_CONFIG" && name != "CAGE_DISABLE_OFFICIAL_UPGRADE" {
				cmd.Env = append(cmd.Env, v)
			}
		}
		cmd.Env = append(cmd.Env, "CAGE_CUSTOM_PROFILE_HELPER=1", "USERPROFILE="+home, "HOME="+home, "CLAUDE_CAGE_CONFIG="+config)
		out, e := cmd.CombinedOutput()
		if e == nil {
			return 0, string(out)
		}
		if exit, ok := e.(*exec.ExitError); ok {
			return exit.ExitCode(), string(out)
		}
		t.Fatal(e)
		return -1, ""
	}
	marker := filepath.Join(resources, "custom-profile")
	if e = os.WriteFile(marker, []byte("0.2.5-custom.1"), 0600); e != nil {
		t.Fatal(e)
	}
	customConfig := filepath.Join(root, "app", "Profile", "config.json")
	t.Run("direct init isolates profile", func(t *testing.T) {
		if code, out := runChild("", "init"); code != 0 {
			t.Fatalf("exit %d: %s", code, out)
		}
		if _, e := os.Stat(customConfig); e != nil {
			t.Errorf("custom config missing: %v", e)
		}
		if _, e := os.Stat(filepath.Join(home, ".claude-cage", "config.json")); !os.IsNotExist(e) {
			t.Error("default home profile was touched")
		}
	})
	t.Run("agent implicit path uses same profile", func(t *testing.T) {
		code, out := runChild("", "agent", "capabilities")
		var reply struct {
			Path string `json:"config_path"`
		}
		if json.Unmarshal([]byte(out), &reply) != nil || code != 0 || reply.Path != customConfig {
			t.Fatalf("agent path mismatch (exit %d): %q", code, reply.Path)
		}
	})
	t.Run("agent init writes only packaged profile", func(t *testing.T) {
		if e := os.Remove(customConfig); e != nil {
			t.Fatal(e)
		}
		if code, out := runChild("", "agent", "init"); code != 0 {
			t.Fatalf("exit %d: %s", code, out)
		}
		if _, e := os.Stat(customConfig); e != nil {
			t.Fatal(e)
		}
		if _, e := os.Stat(filepath.Join(home, ".claude-cage", "config.json")); !os.IsNotExist(e) {
			t.Error("agent init touched home profile")
		}
	})
	t.Run("prepare update remains available for custom management", func(t *testing.T) {
		code, out := runChild("", "prepare-update", "--json")
		var reply struct {
			Status string `json:"status"`
		}
		if json.Unmarshal([]byte(out), &reply) != nil || code != 0 || reply.Status != "prepared" {
			t.Fatalf("custom prepare-update failed (exit %d): %s", code, out)
		}
		if _, e := os.Stat(filepath.Join(home, ".claude-cage", "config.json")); !os.IsNotExist(e) {
			t.Error("prepare-update touched home profile")
		}
	})
	t.Run("environment override wins", func(t *testing.T) {
		config := filepath.Join(root, "explicit-env", "config.json")
		if code, out := runChild(config, "init"); code != 0 {
			t.Fatalf("exit %d: %s", code, out)
		}
		if _, e := os.Stat(config); e != nil {
			t.Fatal(e)
		}
	})
	t.Run("agent flag wins over environment", func(t *testing.T) {
		config := filepath.Join(root, "explicit-flag", "config.json")
		if code, out := runChild(filepath.Join(root, "ignored", "config.json"), "agent", "init", "--config", config); code != 0 {
			t.Fatalf("exit %d: %s", code, out)
		}
		if _, e := os.Stat(config); e != nil {
			t.Fatal(e)
		}
		if _, e := os.Stat(filepath.Join(root, "ignored")); !os.IsNotExist(e) {
			t.Fatal("ignored environment profile touched")
		}
	})
	t.Run("custom update entry points reject before work", func(t *testing.T) {
		for _, args := range [][]string{{"update", "--check"}, {"app-update", "invalid"}} {
			untouched := filepath.Join(root, "update-profile", strings.Join(args, "-"), "config.json")
			code, out := runChild(untouched, args...)
			if code != 2 || !bytes.Contains([]byte(out), []byte("custom build")) {
				t.Errorf("update not blocked at custom boundary (exit %d): %s", code, out)
			}
			if _, e := os.Stat(filepath.Dir(untouched)); !os.IsNotExist(e) {
				t.Error("blocked update touched profile")
			}
		}
	})
	t.Run("ordinary upstream default unchanged", func(t *testing.T) {
		if e := os.Remove(marker); e != nil {
			t.Fatal(e)
		}
		// The only existing home file could be from the regression under test.
		config := filepath.Join(home, ".claude-cage", "config.json")
		if _, e := os.Stat(config); e == nil {
			if e = os.Remove(config); e != nil {
				t.Fatal(e)
			}
		}
		if code, out := runChild("", "init"); code != 0 {
			t.Fatalf("exit %d: %s", code, out)
		}
		if _, e := os.Stat(config); e != nil {
			t.Fatal(e)
		}
	})
}
