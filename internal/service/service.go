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

	"github.com/freepass-wifi/freepass-wifi-linux/internal/portal"
)

const ServiceName = "freepass-wifi"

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

func userUnitPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "systemd", "user", ServiceName+".service")
}

func installed() bool {
	p := userUnitPath()
	return p != "" && fileExists(p)
}

func systemctl(args ...string) (string, error) {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func systemctlFail(prefix, out string) int {
	if out != "" {
		return fail(prefix + ": " + out)
	}
	return fail(prefix)
}

const notInstalled = "service is not installed; run install.sh"

// CommandOn enables the user service and restarts it so an update takes effect.
func CommandOn() int {
	if !installed() {
		return fail(notInstalled)
	}
	if out, err := runSystemctl("enable", ServiceName); err != nil {
		return systemctlFail("cannot enable service", out)
	}
	if out, err := runSystemctl("restart", ServiceName); err != nil {
		return systemctlFail("cannot start service", out)
	}
	return CommandStatus()
}

// CommandOff stops and disables the user service.
func CommandOff() int {
	if !installed() {
		return fail(notInstalled)
	}
	if out, err := runSystemctl("disable", "--now", ServiceName); err != nil {
		return systemctlFail("cannot stop service", out)
	}
	return CommandStatus()
}

// CommandStatus prints the current service status.
func CommandStatus() int {
	if !installed() {
		fmt.Println("freepass-wifi is off (not installed)")
		return 0
	}
	activeOut, _ := runSystemctl("is-active", ServiceName)
	enabledOut, _ := runSystemctl("is-enabled", ServiceName)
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
