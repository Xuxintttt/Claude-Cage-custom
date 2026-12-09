package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

func TestSSHModeSaveDoesNotApplyOrExposeCredentials(t *testing.T) {
	s := testServer(t)
	p, err := managedproxy.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Import("fixture", "https://example.com/sub", []byte("proxies: [{name: SSH, type: ssh, server: 203.0.113.8, port: 22, username: private-user, password: private-password}]"), "source", 0, ""); err != nil {
		t.Fatal(err)
	}
	id := p.Sources[0].Nodes[0].ID
	p.Selected = id
	if err := p.Save(s.profile); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"id": "source", "node_id": id, "ssh_mode": "independent"})
	w := request(s, "POST", "/api/proxy/ssh-mode", s.origin, string(body), true)
	if w.Code != http.StatusOK {
		t.Fatalf("saving SSH draft rejected: %d %s", w.Code, w.Body.String())
	}
	if job := awaitJobIdle(t, &s.jobs); job.Error != "" {
		t.Fatal(job.Error)
	}
	got, _ := managedproxy.Load(s.profile)
	if got.Revision != p.Revision {
		t.Fatal("save applied a new core revision")
	}
	out, err := got.Runtime(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) == "" {
		t.Fatal("missing runtime")
	}
	if strings.Contains(string(out), "client-per-connection: true") {
		t.Fatal("saved draft changed the runtime configuration")
	}
	var reply struct {
		Sources []struct {
			Nodes []struct {
				Mode    string `json:"ssh_mode"`
				Applied string `json:"ssh_mode_applied"`
				Pending bool   `json:"ssh_mode_pending"`
			} `json:"nodes"`
		} `json:"sources"`
		SelectedMode string `json:"selected_ssh_mode"`
	}
	status := request(s, "GET", "/api/proxy", s.origin, "", true)
	for _, secret := range []string{"private-user", "private-password", p.Auth} {
		if strings.Contains(status.Body.String(), secret) {
			t.Fatal("SSH mode status leaked credentials")
		}
	}
	if err := json.Unmarshal(status.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	node := reply.Sources[0].Nodes[0]
	if node.Mode != "independent" || !node.Pending || node.Applied != "" || reply.SelectedMode != "" {
		t.Fatalf("draft confused with running state: %+v", reply)
	}
}

func TestSSHModeApplyFailureKeepsDraftAndPreviousMode(t *testing.T) {
	s := testServer(t)
	p, _ := managedproxy.Load(t.TempDir())
	if err := p.Import("fixture", "", []byte("proxies: [{name: SSH, type: ssh, server: 203.0.113.8, port: 22, username: fixture}]"), "source", 0, ""); err != nil {
		t.Fatal(err)
	}
	id := p.Sources[0].Nodes[0].ID
	p.Selected = id
	if err := p.SetSSHModeDraft("source", id, "independent"); err != nil {
		t.Fatal(err)
	}
	if err := p.Save(s.profile); err != nil {
		t.Fatal(err)
	}
	validate, start, stop := validateProxyCore, startProxyCore, stopProxyCore
	t.Cleanup(func() { validateProxyCore, startProxyCore, stopProxyCore = validate, start, stop })
	validateProxyCore = func(_ context.Context, profile string, p managedproxy.Store) error {
		_, err := p.Runtime(profile)
		return err
	}
	stopProxyCore = func(string) error { return nil }
	startProxyCore = func(context.Context, string, managedproxy.Store) error { return errors.New("fixture failed to start") }
	if err := s.changeProxy("restart", proxyInput{}, nil); err == nil {
		t.Fatal("failed start accepted")
	}
	failed, _ := managedproxy.Load(s.profile)
	n, _ := failed.Find(id)
	if failed.SSHMode(n, false) != "shared" || failed.SSHMode(n, true) != "independent" || !failed.HasSSHModeDrafts() {
		t.Fatal("failed apply was marked applied or lost the saved draft")
	}
	startProxyCore = func(_ context.Context, _ string, next managedproxy.Store) error {
		n, _ := next.Find(id)
		if next.SSHMode(n, false) != "independent" {
			t.Fatal("start did not receive independent mode")
		}
		return nil
	}
	if err := s.changeProxy("restart", proxyInput{}, nil); err != nil {
		t.Fatal(err)
	}
	applied, _ := managedproxy.Load(s.profile)
	n, _ = applied.Find(id)
	if applied.SSHMode(n, false) != "independent" || applied.HasSSHModeDrafts() {
		t.Fatal("successful apply did not commit the mode")
	}
	if err := applied.SetSSHModeDraft("source", id, "shared"); err != nil {
		t.Fatal(err)
	}
	if err := applied.Save(s.profile); err != nil {
		t.Fatal(err)
	}
	if err := s.changeProxy("refresh", proxyInput{ID: "source", Content: "proxies: [{name: SSH, type: ssh, server: 203.0.113.9, port: 22, username: refreshed}]"}, nil); err != nil {
		t.Fatal(err)
	}
	refreshed, _ := managedproxy.Load(s.profile)
	n, _ = refreshed.Find(id)
	if refreshed.SSHMode(n, false) != "independent" || refreshed.SSHMode(n, true) != "shared" || !refreshed.HasSSHModeDrafts() {
		t.Fatal("automatic refresh prematurely applied the pending mode")
	}
}

func TestSSHModeSourceDeletionClearsOnlyDeletedSettings(t *testing.T) {
	s := testServer(t)
	p, err := managedproxy.Load(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"ssh-delete", "ssh-retain"} {
		if err := p.Import(source, "", []byte("proxies: [{name: same, type: ssh, server: 203.0.113.8, port: 22, username: fixture}]"), source, 0, ""); err != nil {
			t.Fatal(err)
		}
	}
	removed := p.Sources[len(p.Sources)-2].Nodes[0].ID
	kept := p.Sources[len(p.Sources)-1].Nodes[0].ID
	p.SSHModeOverrides = map[string]bool{removed: true, kept: false}
	p.SSHModeDrafts = map[string]bool{removed: false, kept: true}
	p.Revision = "" // Leave the test's existing route without an applied core.
	if err := p.Save(s.profile); err != nil {
		t.Fatal(err)
	}
	if err := s.changeProxy("delete", proxyInput{ID: "ssh-delete"}, nil); err != nil {
		t.Fatal(err)
	}
	after, err := managedproxy.Load(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := after.SSHModeOverrides[removed]; ok {
		t.Fatal("deleted source retained SSH override")
	}
	if _, ok := after.SSHModeDrafts[removed]; ok {
		t.Fatal("deleted source retained SSH draft")
	}
	if value, ok := after.SSHModeOverrides[kept]; !ok || value || !after.SSHModeDrafts[kept] {
		t.Fatal("deletion altered the other source's settings")
	}
	if err := after.Import("reimported", "", []byte("proxies: [{name: same, type: ssh, server: 203.0.113.9, port: 22, username: fresh}]"), "ssh-delete", 0, ""); err != nil {
		t.Fatal(err)
	}
	n, ok := after.Find(removed)
	if !ok || after.SSHMode(n, false) != "shared" || after.SSHMode(n, true) != "shared" || after.SSHModePending(n) {
		t.Fatal("reimported source inherited deleted settings")
	}
}

func TestSSHModeRejectedSourceDeletionKeepsSettings(t *testing.T) {
	s := testServer(t)
	p, err := managedproxy.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Import("active", "", []byte("proxies: [{name: entry, type: ssh, server: 203.0.113.8, port: 22, username: fixture}, {name: exit, type: ssh, server: 203.0.113.9, port: 22, username: fixture}]"), "ssh-active", 0, ""); err != nil {
		t.Fatal(err)
	}
	id := p.Sources[0].Nodes[0].ID
	// Fixed chains are protected against deletion by UsesSource. The
	// upstream legacy single-exit case instead allows deletion and disconnects.
	if err := p.SetRouteHops([]managedproxy.RouteHop{{NodeID: id}, {NodeID: p.Sources[0].Nodes[1].ID}}); err != nil {
		t.Fatal(err)
	}
	p.SSHModeOverrides = map[string]bool{id: true}
	p.SSHModeDrafts = map[string]bool{id: false}
	if err := p.Save(s.profile); err != nil {
		t.Fatal(err)
	}
	if err := s.changeProxy("delete", proxyInput{ID: "ssh-active"}, nil); err == nil {
		t.Fatal("active route source was deleted")
	}
	after, err := managedproxy.Load(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	n, ok := after.Find(id)
	if !ok || after.SSHMode(n, false) != "independent" || after.SSHMode(n, true) != "shared" || !after.SSHModePending(n) {
		t.Fatal("rejected deletion altered retained settings")
	}
}

func TestSSHModeRejectedCoreValidationKeepsRetiredCandidateSettings(t *testing.T) {
	s := testServer(t)
	p, err := managedproxy.Load(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Import("refresh", "", []byte("proxies: [{name: same, type: ssh, server: 203.0.113.8, port: 22, username: fixture}]"), "ssh-refresh", 0, ""); err != nil {
		t.Fatal(err)
	}
	id := p.Sources[len(p.Sources)-1].Nodes[0].ID
	p.SSHModeOverrides = map[string]bool{id: true}
	p.SSHModeDrafts = map[string]bool{id: false}
	if err := p.Save(s.profile); err != nil {
		t.Fatal(err)
	}
	validate := validateProxyCore
	t.Cleanup(func() { validateProxyCore = validate })
	validateProxyCore = func(context.Context, string, managedproxy.Store) error {
		return errors.New("fixture rejected runtime configuration")
	}
	err = s.changeProxy("refresh", proxyInput{ID: "ssh-refresh", Content: "proxies: [{name: replacement, type: ssh, server: 203.0.113.9, port: 22, username: fixture}]"}, nil)
	if err == nil {
		t.Fatal("invalid candidate configuration accepted")
	}
	after, err := managedproxy.Load(s.profile)
	if err != nil {
		t.Fatal(err)
	}
	n, ok := after.Find(id)
	if !ok || after.SSHMode(n, false) != "independent" || after.SSHMode(n, true) != "shared" || !after.SSHModePending(n) {
		t.Fatal("rejected candidate persisted retired SSH cleanup")
	}
}
