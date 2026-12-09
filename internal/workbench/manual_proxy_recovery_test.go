package workbench

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
	"github.com/Lee-xeo/Claude-Cage/internal/managedproxy"
)

func TestManualProxyRecoveryStartsBehindClosedGateWithoutChangingSettings(t *testing.T) {
	for _, scenario := range []string{"stopped", "running", "start failure", "configuration mismatch", "already paused"} {
		t.Run(scenario, func(t *testing.T) {
			s, gate := interfaceMonitorServer(t)
			previousRunning, previousResume := proxyInterfaceCoreRunning, resumeAppliedProxyCore
			t.Cleanup(func() { proxyInterfaceCoreRunning, resumeAppliedProxyCore = previousRunning, previousResume })
			proxyInterfaceCoreRunning = func(context.Context, string, managedproxy.Store) bool { return scenario == "running" }
			if scenario == "configuration mismatch" {
				cfg, _ := loadConfig(s.configPath)
				cfg.ProxyRevision = "different-generation"
				if err := writePrivate(s.configPath, cfg); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "already paused" {
				pauseProxyNetwork(t, s)
			}
			paths := []string{s.configPath, filepath.Join(s.profile, "proxy", "sources.json"), filepath.Join(s.profile, "proxy", "config.yaml")}
			before := make([][]byte, len(paths))
			for i, path := range paths {
				before[i], _ = os.ReadFile(path)
			}
			s.safety.Report = &cage.SafetyReport{}
			s.safety.VerifiedAt = time.Now()
			starts := 0
			failure := errors.New("fixture core start failure")
			resumeAppliedProxyCore = func(_ context.Context, _ string, _ managedproxy.Store) error {
				starts++
				if gate.Status().Mode != cage.GateClosed || s.safety.Report != nil || !s.safety.VerifiedAt.IsZero() {
					t.Fatal("core started while old authorization/report remained")
				}
				if scenario == "start failure" {
					return failure
				}
				return nil
			}
			err := s.recoverProxyForManualCheck()
			wantStarts := 0
			if scenario == "stopped" || scenario == "start failure" {
				wantStarts = 1
			}
			if starts != wantStarts {
				t.Fatalf("starts=%d, want %d", starts, wantStarts)
			}
			wantErr := scenario == "start failure" || scenario == "configuration mismatch" || scenario == "already paused"
			if (err != nil) != wantErr {
				t.Fatalf("error=%v, want error=%v", err, wantErr)
			}
			if scenario != "running" && gate.Status().Mode != cage.GateClosed {
				t.Fatal("preparing the core granted networking")
			}
			for i, path := range paths {
				after, _ := os.ReadFile(path)
				if !bytes.Equal(before[i], after) {
					t.Fatalf("changed saved file %s", filepath.Base(path))
				}
			}
		})
	}
}

func TestManualProxyRecoveryPauseCancelsStartupAndCannotGrant(t *testing.T) {
	for _, lateReady := range []bool{false, true} {
		t.Run(map[bool]string{false: "canceled while starting", true: "readiness raced with pause"}[lateReady], func(t *testing.T) {
			s, gate := interfaceMonitorServer(t)
			previousRunning, previousResume, previousStop := proxyInterfaceCoreRunning, resumeAppliedProxyCore, stopProxyCore
			t.Cleanup(func() {
				proxyInterfaceCoreRunning, resumeAppliedProxyCore, stopProxyCore = previousRunning, previousResume, previousStop
			})
			proxyInterfaceCoreRunning = func(context.Context, string, managedproxy.Store) bool { return false }
			started := make(chan struct{})
			stops := 0
			stopProxyCore = func(string) error { stops++; return nil }
			resumeAppliedProxyCore = func(ctx context.Context, _ string, _ managedproxy.Store) error {
				close(started)
				<-ctx.Done()
				if lateReady {
					return nil
				}
				return ctx.Err() // Platform startup owns cleanup on failure.
			}
			finished := make(chan error, 1)
			go func() { finished <- s.recoverProxyForManualCheck() }()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("core startup did not begin")
			}
			pauseProxyNetwork(t, s)
			select {
			case err := <-finished:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("pause result: %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("pause did not cancel startup")
			}
			if lateReady && stops != 1 || !lateReady && stops != 0 {
				t.Fatalf("unexpected cleanup calls: %d", stops)
			}
			if !s.networkPaused || gate.Status().Mode != cage.GateClosed {
				t.Fatal("pause was lost")
			}
		})
	}
}

func TestManualCheckStopsBeforeBrowserAndGrantWhenCoreStartupFails(t *testing.T) {
	s, gate := interfaceMonitorServer(t)
	previousRunning, previousResume := proxyInterfaceCoreRunning, resumeAppliedProxyCore
	t.Cleanup(func() { proxyInterfaceCoreRunning, resumeAppliedProxyCore = previousRunning, previousResume })
	proxyInterfaceCoreRunning = func(context.Context, string, managedproxy.Store) bool { return false }
	failure := errors.New("fixture startup failed")
	resumeAppliedProxyCore = func(context.Context, string, managedproxy.Store) error { return failure }
	if err := s.runManualSafetyCheck(); !errors.Is(err, failure) {
		t.Fatalf("startup failure did not short-circuit the manual check: %v", err)
	}
	if gate.Status().Mode != cage.GateClosed {
		t.Fatal("failed startup left the gate open")
	}
}
