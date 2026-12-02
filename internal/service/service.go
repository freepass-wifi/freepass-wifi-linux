package service

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/kecan0406/freepass-wifi-linux/internal/portal"
)

const (
	ServiceName    = "freepass-wifi"
	SystemUnitPath = "/etc/systemd/system/freepass-wifi.service"
	DispatcherPath = "/etc/NetworkManager/dispatcher.d/90-freepass-wifi"
)

// Log writes a timestamped log line to stdout and flushes immediately.
func Log(line string) {
	fmt.Printf("%s %s\n", time.Now().Format("2006-01-02 15:04:05"), line)
	_ = os.Stdout.Sync()
}

func openBrowser(url string) {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return
	}
	path, err := exec.LookPath("xdg-open")
	if err != nil {
		return
	}
	cmd := exec.Command(path, url)
	if err := cmd.Start(); err == nil {
		go func() {
			_ = cmd.Wait()
		}()
	}
}

// Run starts the foreground daemon watching for KT_starbucks Wi-Fi joins.
func Run(cfg portal.Config) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	Log("started")
	settled := make(map[string]string) // iface -> SSID

	react := func() {
		targets := ActiveTargetInterfaces()
		active := make(map[string]string, len(targets))
		for _, t := range targets {
			active[t.Name] = t.SSID
		}
		for iface, oldSSID := range settled {
			if active[iface] != oldSSID {
				delete(settled, iface)
			}
		}
		for _, t := range targets {
			if settled[t.Name] == t.SSID {
				continue
			}
			ifaceName := t.Name
			targetSSID := t.SSID
			claimed := func() bool {
				return ctx.Err() == nil && CurrentSSID(ifaceName) == targetSSID
			}
			portal.HandleContext(ctx, cfg, ifaceName, Log, claimed, openBrowser)
			if claimed() {
				settled[ifaceName] = targetSSID
			}
		}
	}

	react()

	events := make(chan struct{}, 1)
	go watchNmcli(ctx, events)

	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			Log("stopped")
			return 0
		case <-events:
			// Brief debounce so DHCP/IP assignment settles after link up.
			select {
			case <-time.After(500 * time.Millisecond):
			case <-ctx.Done():
				Log("stopped")
				return 0
			}
			react()
		case <-ticker.C:
			react()
		}
	}
}

func watchNmcli(ctx context.Context, events chan<- struct{}) {
	path, err := exec.LookPath("nmcli")
	if err != nil {
		return
	}
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, path, "monitor")
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return
		}
		if err := cmd.Start(); err != nil {
			return
		}
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.Contains(line, "connected") || strings.Contains(line, "connectivity") {
				select {
				case events <- struct{}{}:
				default:
				}
			}
		}
		_ = cmd.Wait()
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return
		}
	}
}

var (
	fileExists = func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	}
	runSystemctl = systemctl
	lookupSSID   = CurrentSSID
)

// HandleOnce runs a single portal authentication attempt for the given interface.
func HandleOnce(cfg portal.Config, iface string, force bool) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if !force {
		ssid := os.Getenv("CONNECTION_ID")
		if ssid == "" {
			ssid = lookupSSID(iface)
		}
		if !portal.IsTargetSSID(ssid) {
			return 0
		}
	}
	claimed := func() bool {
		if ctx.Err() != nil {
			return false
		}
		if force {
			return true
		}
		return portal.IsTargetSSID(lookupSSID(iface))
	}
	outcome := portal.HandleContext(ctx, cfg, iface, Log, claimed, openBrowser)
	if !outcome.OK {
		return 1
	}
	return 0
}

// ServiceScope describes how the background service is installed.
type ServiceScope int

const (
	ScopeNone ServiceScope = iota
	ScopeSystemdSystem
	ScopeSystemdUser
	ScopeNMDispatcher
)

func userUnitPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "systemd", "user", ServiceName+".service")
}

func detectScope() ServiceScope {
	if fileExists(SystemUnitPath) {
		return ScopeSystemdSystem
	}
	if p := userUnitPath(); p != "" {
		if fileExists(p) {
			return ScopeSystemdUser
		}
	}
	if fileExists(DispatcherPath) {
		return ScopeNMDispatcher
	}
	return ScopeNone
}

func systemctl(user bool, args ...string) (string, error) {
	if user {
		args = append([]string{"--user"}, args...)
	}
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func systemctlFail(prefix, out string) int {
	if out != "" {
		return fail(prefix + ": " + out)
	}
	return fail(prefix)
}

// CommandOn enables/restarts the installed Linux service.
func CommandOn() int {
	switch detectScope() {
	case ScopeSystemdSystem:
		if out, err := runSystemctl(false, "enable", "--now", ServiceName); err != nil {
			return systemctlFail("cannot start service (try sudo)", out)
		}
		return CommandStatus()
	case ScopeSystemdUser:
		if out, err := runSystemctl(true, "enable", "--now", ServiceName); err != nil {
			return systemctlFail("cannot start user service", out)
		}
		return CommandStatus()
	case ScopeNMDispatcher:
		fmt.Println("freepass-wifi is on (NetworkManager dispatcher)")
		return 0
	default:
		return fail("service is not installed; run packaging/install.sh or 'freepass-wifi run'")
	}
}

// CommandOff stops/disables the installed Linux service.
func CommandOff() int {
	switch detectScope() {
	case ScopeSystemdSystem:
		if out, err := runSystemctl(false, "disable", "--now", ServiceName); err != nil {
			return systemctlFail("cannot stop service (try sudo)", out)
		}
		return CommandStatus()
	case ScopeSystemdUser:
		if out, err := runSystemctl(true, "disable", "--now", ServiceName); err != nil {
			return systemctlFail("cannot stop user service", out)
		}
		return CommandStatus()
	case ScopeNMDispatcher:
		return fail("NetworkManager dispatcher is active; remove " + DispatcherPath + " to disable")
	default:
		return fail("service is not installed")
	}
}

// CommandStatus prints the current service status.
func CommandStatus() int {
	switch detectScope() {
	case ScopeSystemdSystem:
		return reportSystemctl(false)
	case ScopeSystemdUser:
		return reportSystemctl(true)
	case ScopeNMDispatcher:
		fmt.Println("freepass-wifi is on (NetworkManager dispatcher)")
		return 0
	default:
		fmt.Println("freepass-wifi is off (not installed)")
		return 0
	}
}

func reportSystemctl(user bool) int {
	activeOut, _ := runSystemctl(user, "is-active", ServiceName)
	enabledOut, _ := runSystemctl(user, "is-enabled", ServiceName)
	switch {
	case activeOut == "active":
		fmt.Println("freepass-wifi is on")
	case enabledOut == "enabled":
		fmt.Println("freepass-wifi is on but not running")
	default:
		fmt.Println("freepass-wifi is off")
	}
	return 0
}

func fail(msg string) int {
	fmt.Fprintf(os.Stderr, "error: %s\n", msg)
	return 1
}
