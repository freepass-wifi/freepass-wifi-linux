package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/freepass-wifi/freepass-wifi-linux/internal/portal"
)

func withServiceHooks(t *testing.T, exists func(string) bool, sysctl func(...string) (string, error), ssidFn func(string) string) {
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

func TestCommands(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/cfg")
	unit := "/cfg/systemd/user/freepass-wifi.service"
	isUnit := func(p string) bool { return p == unit }

	var calls []string
	withServiceHooks(t, isUnit,
		func(args ...string) (string, error) {
			calls = append(calls, strings.Join(args, " "))
			switch args[0] {
			case "is-active":
				return "active", nil
			case "is-enabled":
				return "enabled", nil
			}
			return "", nil
		},
		nil,
	)
	if code := CommandOn(); code != 0 {
		t.Fatalf("CommandOn expected 0, got %d", code)
	}
	want := "enable freepass-wifi,restart freepass-wifi,is-active freepass-wifi,is-enabled freepass-wifi"
	if got := strings.Join(calls, ","); got != want {
		t.Fatalf("CommandOn calls = %q, want %q", got, want)
	}
	if code := CommandOff(); code != 0 {
		t.Fatalf("CommandOff expected 0, got %d", code)
	}

	// Systemctl failure returns 1
	withServiceHooks(t, isUnit,
		func(...string) (string, error) {
			return "Failed to connect to bus", errors.New("exit 1")
		},
		nil,
	)
	if code := CommandOn(); code != 1 {
		t.Fatalf("CommandOn failure expected 1, got %d", code)
	}
	if code := CommandOff(); code != 1 {
		t.Fatalf("CommandOff failure expected 1, got %d", code)
	}

	// Not installed
	withServiceHooks(t, func(string) bool { return false }, nil, nil)
	if code := CommandOn(); code != 1 {
		t.Fatalf("uninstalled CommandOn expected 1, got %d", code)
	}
	if code := CommandOff(); code != 1 {
		t.Fatalf("uninstalled CommandOff expected 1, got %d", code)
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
