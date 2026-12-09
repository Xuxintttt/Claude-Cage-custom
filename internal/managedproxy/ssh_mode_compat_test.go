package managedproxy

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSSHModeImportMatchesCoreBooleanAndKeySemantics(t *testing.T) {
	for _, tc := range []struct {
		name, field, mode string
		valid             bool
	}{
		{"underscore", "client_per_connection: true", "independent", true},
		{"integer", "client-per-connection: 1", "independent", true},
		{"negative", "client-per-connection: -2", "independent", true},
		{"zero", "client-per-connection: 0", "shared", true},
		{"boolean", "client-per-connection: false", "shared", true},
		{"invalid text", "client-per-connection: secret-value", "", false},
		{"nonintegral", "client-per-connection: 0.5", "", false},
		{"ambiguous", "client-per-connection: false, client_per_connection: true", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := Load(t.TempDir())
			input := []byte("proxies: [{name: node, type: ssh, server: 203.0.113.8, port: 22, username: fixture, " + tc.field + "}]")
			err := p.Import("fixture", "", input, "fixture", 0, "")
			if !tc.valid {
				if err == nil {
					t.Fatal("invalid SSH flag accepted")
				}
				if strings.Contains(err.Error(), "secret-value") {
					t.Fatal("invalid private input echoed")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			node := p.Sources[0].Nodes[0]
			if got := p.SSHMode(node, false); got != tc.mode {
				t.Fatalf("mode = %s, want %s", got, tc.mode)
			}
			if _, ok := node.Config["client-per-connection"].(bool); !ok {
				t.Fatal("flag was not normalized to canonical bool")
			}
			if _, ok := node.Config["client_per_connection"]; ok {
				t.Fatal("alias remained")
			}
		})
	}
}

func TestSSHModeLegacyJSONNormalizesWithoutSilentlyDowngrading(t *testing.T) {
	for _, value := range []any{true, 1, -2, 0, false, "wrong", 0.5} {
		p := sshModeFixture(t)
		config := p.Sources[0].Nodes[0].Config
		config["client_per_connection"] = value
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		restored, err := parseStore(data, false)
		switch value.(type) {
		case string, float64:
			if err == nil {
				t.Fatalf("invalid legacy value accepted: %T", value)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		want := "independent"
		if value == 0 || value == false {
			want = "shared"
		}
		if got := restored.SSHMode(restored.Sources[0].Nodes[0], false); got != want {
			t.Fatalf("legacy %v became %s, want %s", value, got, want)
		}
	}
}
