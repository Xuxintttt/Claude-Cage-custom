package managedproxy

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func sshModeFixture(t *testing.T) Store {
	t.Helper()
	p, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		if err := p.Import(id, "https://example.com/"+id, []byte("proxies: [{name: same, type: ssh, server: 203.0.113.8, port: 22, username: fixture, password: fixture-secret}]"), id, 0, ""); err != nil {
			t.Fatal(err)
		}
	}
	p.Selected = p.Sources[0].Nodes[0].ID
	return p
}

func TestSSHModeDraftRefreshPersistenceAndExplicitApply(t *testing.T) {
	p := sshModeFixture(t)
	id := p.Selected
	if err := p.SetSSHModeDraft("second", id, "independent"); err == nil {
		t.Fatal("wrong-source request accepted")
	}
	if err := p.SetSSHModeDraft("first", id, "independent"); err != nil {
		t.Fatal(err)
	}
	profile := t.TempDir()
	if err := p.Save(profile); err != nil {
		t.Fatal(err)
	}
	p, _ = Load(profile)
	if err := p.Import("first", "https://example.com/first", []byte("proxies: [{name: same, type: ssh, server: 203.0.113.9, port: 22, username: refreshed, password: refreshed-secret}]"), "first", 0, ""); err != nil {
		t.Fatal(err)
	}
	n, _ := p.Find(id)
	if p.SSHMode(n, false) != "shared" || p.SSHMode(n, true) != "independent" || !p.HasSSHModeDrafts() {
		t.Fatal("refresh applied or lost the draft")
	}
	p.ApplySSHModeDrafts()
	if p.SSHMode(n, false) != "independent" || p.HasSSHModeDrafts() {
		t.Fatal("explicit apply did not commit the saved draft")
	}
	// Refresh must preserve a false override as well as a true override.
	if err := p.SetSSHModeDraft("first", id, "shared"); err != nil {
		t.Fatal(err)
	}
	p.ApplySSHModeDrafts()
	if err := p.Import("first", "https://example.com/first", []byte("proxies: [{name: same, type: ssh, server: 203.0.113.9, port: 22, username: refreshed, client-per-connection: true}]"), "first", 0, ""); err != nil {
		t.Fatal(err)
	}
	n, _ = p.Find(id)
	if p.SSHMode(n, false) != "shared" {
		t.Fatal("subscription overwrote the saved explicit shared choice")
	}
	other := p.Sources[1].Nodes[0]
	if p.SSHMode(other, false) != "shared" {
		t.Fatal("same-name node in other source was changed")
	}
}

func TestSSHRuntimeEvidenceDoesNotReadPendingDraft(t *testing.T) {
	p := sshModeFixture(t)
	profile := t.TempDir()
	data, err := p.Runtime(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(filepath.Join(Dir(profile), "config.yaml"), data); err != nil {
		t.Fatal(err)
	}
	if err := p.SetSSHModeDraft("first", p.Selected, "independent"); err != nil {
		t.Fatal(err)
	}
	if got := RuntimeSSHModes(profile)[p.Selected]; got != "shared" {
		t.Fatalf("running artifact mode = %q", got)
	}
	if got := RuntimeSSHModes(t.TempDir())[p.Selected]; got != "" {
		t.Fatalf("invented runtime evidence %q", got)
	}
}

// Catch a draft accidentally changing Runtime, and source-unscoped overrides.
func TestSSHModeRuntimeSeparatesDraftAndSource(t *testing.T) {
	p := sshModeFixture(t)
	id := p.Selected
	b, _ := json.Marshal(p)
	var raw map[string]any
	_ = json.Unmarshal(b, &raw)
	raw["ssh_mode_overrides"] = map[string]bool{id: true}
	raw["ssh_mode_drafts"] = map[string]bool{id: false}
	b, _ = json.Marshal(raw)
	_ = json.Unmarshal(b, &p)
	data, err := p.Runtime(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Count(text, "client-per-connection: true") != 1 {
		t.Fatalf("applied override absent or leaked to same-name node in another source: %s", text)
	}
}

func TestSSHImportedExplicitIndependentSurvivesRefresh(t *testing.T) {
	p := sshModeFixture(t)
	data := []byte("proxies: [{name: same, type: ssh, server: 203.0.113.8, port: 22, username: fixture, client-per-connection: true}]")
	if err := p.Import("first", "https://example.com/first", data, "first", 0, ""); err != nil {
		t.Fatal(err)
	}
	out, err := p.Runtime(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(out), "client-per-connection: true") != 1 {
		t.Fatal("explicit imported mode was lost")
	}
}

// A source-scoped name is stable across a continuous SSH refresh, but is not
// an identity for a new SSH node appearing after removal or a protocol change.
func TestSSHModeAcceptedRefreshRetiresAbsentAndNonSSH(t *testing.T) {
	for _, tc := range []struct{ name, replacement string }{
		{"removed", "proxies: [{name: replacement, type: ssh, server: 203.0.113.9, port: 22, username: fixture}]"},
		{"protocol changed", "proxies: [{name: same, type: socks5, server: 203.0.113.9, port: 1080}]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := sshModeFixture(t)
			retired, kept := p.Sources[0].Nodes[0].ID, p.Sources[1].Nodes[0].ID
			p.Selected = kept // The source being replaced is not on the live route.
			p.SSHModeOverrides = map[string]bool{retired: true, kept: false}
			p.SSHModeDrafts = map[string]bool{retired: false, kept: true}
			before := p // Candidate cleanup must not mutate another store's maps.
			if err := p.Import("first", "https://example.com/first", []byte(tc.replacement), "first", 0, ""); err != nil {
				t.Fatal(err)
			}
			if _, ok := p.SSHModeOverrides[retired]; ok {
				t.Fatal("retired SSH override survived accepted refresh")
			}
			if _, ok := p.SSHModeDrafts[retired]; ok {
				t.Fatal("retired SSH draft survived accepted refresh")
			}
			if v, ok := p.SSHModeOverrides[kept]; !ok || v {
				t.Fatal("unrelated source's shared override was removed")
			}
			if !p.SSHModeDrafts[kept] {
				t.Fatal("unrelated source's draft was removed")
			}
			if !before.SSHModeOverrides[retired] {
				t.Fatal("cleanup mutated a previous store's shared map")
			}
			profile := t.TempDir()
			if err := p.Save(profile); err != nil {
				t.Fatal(err)
			}
			var err error
			p, err = Load(profile)
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Import("first", "https://example.com/first", []byte("proxies: [{name: same, type: ssh, server: 203.0.113.10, port: 22, username: new-user}]"), "first", 0, ""); err != nil {
				t.Fatal(err)
			}
			n, ok := p.Find(retired)
			if !ok || p.SSHMode(n, false) != "shared" || p.SSHMode(n, true) != "shared" || p.SSHModePending(n) {
				t.Fatal("new same-name SSH node inherited retired settings")
			}
		})
	}
}

func TestSSHModeRejectedRefreshKeepsAppliedAndPending(t *testing.T) {
	p := sshModeFixture(t)
	id := p.Selected
	p.SSHModeOverrides = map[string]bool{id: true}
	p.SSHModeDrafts = map[string]bool{id: false}
	if err := p.Import("first", "https://example.com/first", []byte("proxies: [{name: replacement, type: ssh, server: 203.0.113.9, port: 22, username: fixture}]"), "first", 0, ""); err == nil {
		t.Fatal("removing active route without confirmation was accepted")
	}
	n, ok := p.Find(id)
	if !ok || p.SSHMode(n, false) != "independent" || p.SSHMode(n, true) != "shared" || !p.SSHModePending(n) {
		t.Fatal("rejected update cleaned or altered retained SSH settings")
	}
}

func TestSSHModeConfirmedRouteDropRetiresSettings(t *testing.T) {
	for _, withHops := range []bool{false, true} {
		p := sshModeFixture(t)
		id := p.Selected
		if withHops {
			if err := p.Import("second", "https://example.com/second", []byte("proxies: [{name: relay-a, type: ssh, server: 203.0.113.10, port: 22, username: fixture}, {name: relay-b, type: ssh, server: 203.0.113.11, port: 22, username: fixture}]"), "second", 0, ""); err != nil {
				t.Fatal(err)
			}
			if err := p.SetRouteHops([]RouteHop{
				{Relay: &RelayGroup{Strategy: RelayStrategyFallback, SourceID: "second"}},
				{NodeID: id},
			}); err != nil {
				t.Fatal(err)
			}
			if len(p.RouteHops) == 0 {
				t.Fatal("fixture must exercise the relay refresh path")
			}
		}
		p.SSHModeOverrides = map[string]bool{id: true}
		p.SSHModeDrafts = map[string]bool{id: false}
		_, err := p.ImportDroppingRoute("first", "https://example.com/first", []byte("proxies: [{name: replacement, type: ssh, server: 203.0.113.9, port: 22, username: fixture}]"), "first", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		if p.Selected != "" || len(p.SSHModeOverrides) != 0 || len(p.SSHModeDrafts) != 0 {
			t.Fatal("confirmed route drop retained retired SSH settings")
		}
	}
}
