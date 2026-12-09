package managedproxy

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestAppliedCoreResumePreservesConfigAndRejectsDrift(t *testing.T) {
	for _, scenario := range []string{"unchanged", "runtime changed", "interface changed", "store changed", "store missing", "runtime missing", "unapplied"} {
		t.Run(scenario, func(t *testing.T) {
			profile := t.TempDir()
			s, err := Load(profile)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Import("test", "", []byte(testNodes), "test", 0, ""); err != nil {
				t.Fatal(err)
			}
			s.Selected, s.Revision = s.Sources[0].Nodes[0].ID, "applied-generation"
			if scenario == "unapplied" {
				s.Revision = ""
			}
			if err := s.Save(profile); err != nil {
				t.Fatal(err)
			}
			s, err = Load(profile)
			if err != nil {
				t.Fatal(err)
			}
			if err := prepareCoreConfig(profile, s, "en0", false); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(Dir(profile), "config.yaml")
			storePath := filepath.Join(Dir(profile), "sources.json")
			name := "en0"
			switch scenario {
			case "runtime changed":
				if err := Write(path, []byte("mixed-port: 12345\n")); err != nil {
					t.Fatal(err)
				}
			case "interface changed":
				name = "en1"
			case "store changed":
				next := s
				next.Revision = "later-generation"
				if err := next.Save(profile); err != nil {
					t.Fatal(err)
				}
			case "store missing":
				if err := os.Remove(storePath); err != nil {
					t.Fatal(err)
				}
			case "runtime missing":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			before, readErr := os.ReadFile(path)
			storeBefore, storeErr := os.ReadFile(storePath)
			err = prepareCoreConfig(profile, s, name, true)
			if (err == nil) != (scenario == "unchanged") {
				t.Fatalf("scenario %s, error %v", scenario, err)
			}
			after, afterErr := os.ReadFile(path)
			storeAfter, storeAfterErr := os.ReadFile(storePath)
			if !bytes.Equal(before, after) || (readErr == nil) != (afterErr == nil) || !bytes.Equal(storeBefore, storeAfter) || (storeErr == nil) != (storeAfterErr == nil) {
				t.Fatal("resuming rewrote or created the saved configuration")
			}
		})
	}
}
