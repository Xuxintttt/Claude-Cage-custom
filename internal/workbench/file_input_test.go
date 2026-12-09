package workbench

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileInputBrowserGestureAuthorizationAndTarget(t *testing.T) {
	s := testServer(t)
	s.ready = true
	s.credentials.Token = "guest-token"
	calls := 0
	s.browserControl = browserClientForTest(t, s, browserTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["id"] != "chromium-tab" || body["kind"] != "drop" || body["x"] != 0.25 || r.URL.Path != "/upload-start" || r.Header.Get("Authorization") != "Bearer guest-token" {
			t.Fatal("gesture changed", body, r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"` + testBrowserFileID + `"}`))}, nil
	}))
	body := `{"target":"browser","id":"chromium-tab","kind":"drop","x":0.25,"y":0.75}`
	path := "/api/input/files/start"
	for _, c := range []struct {
		origin string
		auth   bool
		code   int
	}{{s.origin, false, 401}, {"https://example.com", true, 403}, {s.origin, true, 200}} {
		if w := request(s, "POST", path, c.origin, body, c.auth); w.Code != c.code {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	s.account.lock()
	if w := request(s, "POST", path, s.origin, body, true); w.Code != 423 || calls != 1 {
		t.Fatal("locked gesture reached guest", w.Code, calls)
	}
}

func TestDesktopDownloadsRegisterOnlyCompletedFilesInSharedDownloadDirectory(t *testing.T) {
	s := testServer(t)
	name := "视频.mp4"
	item := map[string]any{"id": testBrowserFileID, "name": name, "state": "saved",
		"path": strings.TrimRight(guestPath(s.environmentDir()), "/") + "/Downloads/" + name}
	result := map[string]any{"downloads": []any{item}}
	s.rememberDesktopDownloads(result)
	saved, err := readSavedDownload(s.profile, testBrowserFileID)
	if err != nil || saved.Path != filepath.Join(s.environmentDir(), "Downloads", name) {
		t.Fatal(saved, err)
	}
	// A user-chosen host destination must survive later guest polling.
	saved.Path = filepath.Join(t.TempDir(), name)
	if err := rememberDownload(s.profile, saved, false); err != nil {
		t.Fatal(err)
	}
	item["path"] = strings.TrimRight(guestPath(s.environmentDir()), "/") + "/Downloads/" + name
	s.rememberDesktopDownloads(result)
	again, _ := readSavedDownload(s.profile, testBrowserFileID)
	if again.Path != saved.Path {
		t.Fatal("poll replaced user destination", again)
	}
	item["path"] = "/old-workspace/Downloads/" + name
	s.rememberDesktopDownloads(result)
	if item["path"] != saved.Path {
		t.Fatal("stale guest path replaced host receipt", item)
	}
	if err := os.Remove(savedDownloadPath(s.profile, testBrowserFileID)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/etc/passwd", strings.TrimRight(guestPath(s.environmentDir()), "/") + "/Downloads/../secret"} {
		item["path"], item["state"] = path, "saved"
		s.rememberDesktopDownloads(result)
		if item["state"] != "failed" || item["path"] != nil {
			t.Fatal("untrusted path accepted", item)
		}
	}
	item["name"] = "../secret"
	s.rememberDesktopDownloads(result)
	if len(result["downloads"].([]any)) != 0 {
		t.Fatal("path-like name accepted")
	}
	item["name"], item["state"] = name, "downloading"
	result["downloads"] = []any{item}
	s.rememberDesktopDownloads(result)
	if _, err := readSavedDownload(s.profile, testBrowserFileID); err == nil {
		t.Fatal("partial file registered")
	}
	if _, exists := item["path"]; exists {
		t.Fatal("partial host path leaked")
	}
}

func TestDesktopFilePollKeepsChooserAlongsideStaleDownload(t *testing.T) {
	s := testServer(t)
	const chooser = "61c716bb-5e8f-4a32-b872-cfa099a695ef"
	const current = "769fca45-8026-44bc-8952-79a4501f6998"
	result := map[string]any{
		"uploads": []any{map[string]any{"id": chooser, "target": "desktop"}},
		"downloads": []any{
			map[string]any{"id": testBrowserFileID, "name": "old.mp4", "state": "saved", "path": "/previous/Downloads/old.mp4"},
			map[string]any{"id": current, "name": "new.mp4", "state": "saved", "path": guestPath(filepath.Join(s.environmentDir(), "Downloads", "new.mp4"))},
		},
	}
	s.rememberDesktopDownloads(result)
	pending := result["uploads"].([]any)
	items := result["downloads"].([]any)
	if len(pending) != 1 || pending[0].(map[string]any)["id"] != chooser || len(items) != 2 {
		t.Fatal("poll lost independent file requests", result)
	}
	if _, err := readSavedDownload(s.profile, testBrowserFileID); err == nil {
		t.Fatal("old guest location became a host receipt")
	}
	if _, err := readSavedDownload(s.profile, current); err != nil {
		t.Fatal("old download blocked a new download", err)
	}
}

func TestFileInputTerminalRequiresOriginalLiveSession(t *testing.T) {
	s := testServer(t)
	s.ready = true
	id := "1234567890abcdef"
	terminal := newTerminalSession(nil)
	terminal.id = id
	s.terminals.sessions = map[string]*terminalSession{id: terminal}
	body := `{"target":"terminal","id":"` + id + `","kind":"paste"}`
	if w := request(s, "POST", "/api/input/files/start", s.origin, body, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	terminal.closed = true
	if w := request(s, "POST", "/api/input/files/start", s.origin, body, true); w.Code != 409 {
		t.Fatal("closed terminal accepted files", w.Code)
	}
	for _, target := range []string{"terminal", "browser", "desktop", "host"} {
		if w := request(s, "POST", "/api/input/files/"+target+"/invalid?name=file.mp4", s.origin, "bytes", true); w.Code < 400 {
			t.Fatal("invalid upload accepted", target)
		}
	}
}

func TestDesktopDirectorySelectionRequiresAuthorizedProject(t *testing.T) {
	s := testServer(t)
	s.ready = true
	workspace, _ := json.Marshal(t.TempDir())
	w := request(s, "POST", "/api/input/files/directory", s.origin,
		`{"target":"desktop","id":"`+testBrowserFileID+`","workspace":`+string(workspace)+`}`, true)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "请先通过打开项目") {
		t.Fatal("existing unshared directory accepted", w.Code, w.Body.String())
	}
	for _, body := range []string{
		`{"target":"desktop","id":"` + testBrowserFileID + `","workspace":"/unshared-project"}`,
		`{"target":"desktop","id":"` + testBrowserFileID + `"}`,
		`{"target":"browser","id":"` + testBrowserFileID + `","workspace":"/unshared-project"}`,
		`{"target":"terminal","id":"1234567890abcdef","workspace":"/unshared-project"}`,
	} {
		w := request(s, "POST", "/api/input/files/directory", s.origin, body, true)
		if w.Code < 400 || w.Code >= 500 {
			t.Fatal("unapproved directory reached guest", w.Code, w.Body.String())
		}
	}
}

func TestDesktopDownloadCleanupRequestBoundary(t *testing.T) {
	for _, action := range []string{"download-stop-waiting", "download-dismiss"} {
		t.Run(action, func(t *testing.T) {
			s := testServer(t)
			s.ready = true
			browserCalls := 0
			s.browserControl = browserClientForTest(t, s, browserTransport(func(r *http.Request) (*http.Response, error) {
				browserCalls++
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
			}))
			path := "/api/input/files/" + action
			validBody := `{"target":"desktop","id":"` + testBrowserFileID + `"}`
			for _, tc := range []struct {
				name, origin, body string
				auth               bool
				code               int
			}{
				{"unauthenticated", s.origin, validBody, false, 401},
				{"foreign origin", "https://example.invalid", validBody, true, 403},
				{"invalid file id", s.origin, `{"target":"desktop","id":"../escape"}`, true, 400},
				{"invalid desktop", s.origin, `{"target":"desktop","id":"` + testBrowserFileID + `","desktop":"../escape"}`, true, 400},
				{"browser target", s.origin, `{"target":"browser","id":"` + testBrowserFileID + `"}`, true, 400},
			} {
				t.Run(tc.name, func(t *testing.T) {
					if w := request(s, "POST", path, tc.origin, tc.body, tc.auth); w.Code != tc.code {
						t.Fatalf("got %d, want %d: %s", w.Code, tc.code, w.Body.String())
					}
				})
			}
			// Even a live terminal must not accept desktop cleanup as a successful no-op.
			terminal := newTerminalSession(nil)
			terminal.id = "1234567890abcdef"
			s.terminals.sessions = map[string]*terminalSession{terminal.id: terminal}
			if w := request(s, "POST", path, s.origin, `{"target":"terminal","id":"`+terminal.id+`"}`, true); w.Code != 400 {
				t.Fatalf("terminal cleanup was not rejected: %d %s", w.Code, w.Body.String())
			}
			// This reaches readiness validation only if the new action is registered.
			// No positive request can reach SSH from this offline fixture.
			s.ready = false
			if w := request(s, "POST", path, s.origin, validBody, true); w.Code != 409 {
				t.Fatalf("cleanup did not enforce readiness: %d %s", w.Code, w.Body.String())
			}
			s.ready = true
			s.account.lock()
			if w := request(s, "POST", path, s.origin, validBody, true); w.Code != 423 {
				t.Fatalf("locked cleanup was not rejected: %d %s", w.Code, w.Body.String())
			}
			if browserCalls != 0 {
				t.Fatalf("desktop cleanup reached browser transport %d times", browserCalls)
			}
		})
	}
}

func TestDesktopDownloadPollPreservesCleanupOwnerAndCapabilities(t *testing.T) {
	s := testServer(t)
	accountID := strings.Repeat("a", 24)
	const waitingID = "11111111-1111-4111-8111-111111111111"
	const failedID = "22222222-2222-4222-8222-222222222222"
	waiting := map[string]any{"id": waitingID, "name": "same.png", "target": "desktop", "state": "awaiting_file", "canStopWaiting": true, "canDismiss": false}
	failed := map[string]any{"id": failedID, "name": "same.png", "target": "desktop", "state": "failed", "canStopWaiting": false, "canDismiss": true, "error": "No complete file received"}
	raw := map[string]any{"sources": map[string]any{
		"default": map[string]any{"available": true, "downloads": []any{waiting}},
		accountID: map[string]any{"available": true, "downloads": []any{failed}},
	}}
	merged := s.mergeDesktopFilePoll(raw)
	items := merged["downloads"].([]any)
	if len(items) != 2 {
		t.Fatalf("same-name downloads were merged: %#v", items)
	}
	gotWaiting, gotFailed := items[0].(map[string]any), items[1].(map[string]any)
	if gotWaiting["id"] != waitingID || gotWaiting["desktop"] != "default" || gotWaiting["state"] != "awaiting_file" || gotWaiting["canStopWaiting"] != true || gotWaiting["canDismiss"] != false {
		t.Fatalf("waiting task lost its owner or capabilities: %#v", gotWaiting)
	}
	if gotFailed["id"] != failedID || gotFailed["desktop"] != accountID || gotFailed["state"] != "failed" || gotFailed["canStopWaiting"] != false || gotFailed["canDismiss"] != true || gotFailed["error"] != "No complete file received" {
		t.Fatalf("failed task lost its owner or capabilities: %#v", gotFailed)
	}
	for _, tc := range []struct{ id, owner, socket string }{
		{waitingID, "", "/run/desktop-session/files.sock"},
		{failedID, accountID, "/run/desktop-" + accountID + "/files.sock"},
	} {
		owner := s.desktopFileOwner(tc.id)
		if owner != tc.owner {
			t.Fatalf("cleanup owner for %s: got %q, want %q", tc.id, owner, tc.owner)
		}
		if socket, err := desktopFileSocket(owner); err != nil || socket != tc.socket {
			t.Fatalf("cleanup socket for %s: got %q (%v), want %q", tc.id, socket, err, tc.socket)
		}
	}
	// The next authoritative snapshot omits a dismissed UUID, without hiding
	// an independent request with the same filename on another desktop.
	raw["sources"].(map[string]any)[accountID].(map[string]any)["downloads"] = []any{}
	items = s.mergeDesktopFilePoll(raw)["downloads"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != waitingID {
		t.Fatalf("dismissed download remained in the poll: %#v", items)
	}
}
