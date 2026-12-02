package service

import (
	"errors"
	"testing"

	"github.com/kecan0406/freepass-wifi-linux/internal/portal"
)

func withServiceHooks(t *testing.T, exists func(string) bool, sysctl func(bool, ...string) (string, error), ssidFn func(string) string) {
	t.Helper()
	origExists := fileExists
	origSysctl := runSystemctl
	origSSID := lookupSSID
	t.Cleanup(func() {
		fileExists = origExists
		runSystemctl = origSysctl
		lookupSSID = origSSID
	})
	if exists != nil {
		fileExists = exists
	}
	if sysctl != nil {
		runSystemctl = sysctl
	}
	if ssidFn != nil {
		lookupSSID = ssidFn
	}
}

func TestDetectScope(t *testing.T) {
	withServiceHooks(t, func(p string) bool { return p == SystemUnitPath }, nil, nil)
	if got := detectScope(); got != ScopeSystemdSystem {
		t.Fatalf("expected ScopeSystemdSystem, got %v", got)
	}

	userPath := userUnitPath()
	withServiceHooks(t, func(p string) bool { return userPath != "" && p == userPath }, nil, nil)
	if userPath != "" {
		if got := detectScope(); got != ScopeSystemdUser {
			t.Fatalf("expected ScopeSystemdUser, got %v", got)
		}
	}

	withServiceHooks(t, func(p string) bool { return p == DispatcherPath }, nil, nil)
	if got := detectScope(); got != ScopeNMDispatcher {
		t.Fatalf("expected ScopeNMDispatcher, got %v", got)
	}

	withServiceHooks(t, func(string) bool { return false }, nil, nil)
	if got := detectScope(); got != ScopeNone {
		t.Fatalf("expected ScopeNone, got %v", got)
	}
}

func TestCommandsSystemdAndDispatcher(t *testing.T) {
	// Systemd system unit: CommandOn succeeds
	withServiceHooks(t,
		func(p string) bool { return p == SystemUnitPath },
		func(user bool, args ...string) (string, error) {
			if user {
				t.Fatalf("expected user=false for system unit")
			}
			if args[0] == "is-active" {
				return "active", nil
			}
			if args[0] == "is-enabled" {
				return "enabled", nil
			}
			return "", nil
		},
		nil,
	)
	if code := CommandOn(); code != 0 {
		t.Fatalf("CommandOn expected 0, got %d", code)
	}
	if code := CommandOff(); code != 0 {
		t.Fatalf("CommandOff expected 0, got %d", code)
	}

	// Systemctl failure returns 1
	withServiceHooks(t,
		func(p string) bool { return p == SystemUnitPath },
		func(bool, ...string) (string, error) {
			return "permission denied", errors.New("exit 1")
		},
		nil,
	)
	if code := CommandOn(); code != 1 {
		t.Fatalf("CommandOn failure expected 1, got %d", code)
	}
	if code := CommandOff(); code != 1 {
		t.Fatalf("CommandOff failure expected 1, got %d", code)
	}

	// Dispatcher scope
	withServiceHooks(t, func(p string) bool { return p == DispatcherPath }, nil, nil)
	if code := CommandOn(); code != 0 {
		t.Fatalf("dispatcher CommandOn expected 0, got %d", code)
	}
	if code := CommandStatus(); code != 0 {
		t.Fatalf("dispatcher CommandStatus expected 0, got %d", code)
	}
	if code := CommandOff(); code != 1 {
		t.Fatalf("dispatcher CommandOff expected 1, got %d", code)
	}

	// Not installed
	withServiceHooks(t, func(string) bool { return false }, nil, nil)
	if code := CommandOn(); code != 1 {
		t.Fatalf("uninstalled CommandOn expected 1, got %d", code)
	}
	if code := CommandStatus(); code != 0 {
		t.Fatalf("uninstalled CommandStatus expected 0, got %d", code)
	}
}

func TestHandleOnceSkipsNonTargetSSID(t *testing.T) {
	t.Setenv("CONNECTION_ID", "Other_WiFi")
	called := false
	withServiceHooks(t, nil, nil, func(string) string {
		called = true
		return ""
	})

	if code := HandleOnce(portal.DefaultConfig(), "wlan0", false); code != 0 {
		t.Fatalf("expected 0 for non-target CONNECTION_ID, got %d", code)
	}
	if called {
		t.Fatalf("did not expect lookupSSID when CONNECTION_ID is already set")
	}

	t.Setenv("CONNECTION_ID", "")
	withServiceHooks(t, nil, nil, func(string) string {
		called = true
		return "Home_WiFi"
	})
	if code := HandleOnce(portal.DefaultConfig(), "wlan0", false); code != 0 {
		t.Fatalf("expected 0 for non-target lookupSSID, got %d", code)
	}
	if !called {
		t.Fatalf("expected lookupSSID to be called when CONNECTION_ID is empty")
	}
}
