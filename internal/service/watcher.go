package service

import (
	"bufio"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/freepass-wifi/freepass-wifi-linux/internal/portal"
)

// WifiInterface represents a wireless network interface and its current SSID.
type WifiInterface struct {
	Name string
	SSID string
}

// ActiveTargetInterfaces returns wireless interfaces currently connected to a target SSID.
func ActiveTargetInterfaces() []WifiInterface {
	// 1. Try nmcli first (most common on desktop Linux).
	if ifaces, ok := activeViaNmcli(); ok {
		return filterTargets(ifaces)
	}
	// 2. Fall back to scanning wireless interfaces via /sys/class/net + iw / iwgetid.
	var found []WifiInterface
	for _, name := range wirelessInterfaces() {
		if ssid := ssidForInterface(name); ssid != "" {
			found = append(found, WifiInterface{Name: name, SSID: ssid})
		}
	}
	return filterTargets(found)
}

// CurrentSSID returns the active SSID for ifaceName, or empty string if unknown/disconnected.
func CurrentSSID(ifaceName string) string {
	if ifaces, ok := activeViaNmcli(); ok {
		for _, w := range ifaces {
			if w.Name == ifaceName {
				return w.SSID
			}
		}
	}
	return ssidForInterface(ifaceName)
}

func filterTargets(ifaces []WifiInterface) []WifiInterface {
	var out []WifiInterface
	for _, w := range ifaces {
		if portal.IsTargetSSID(w.SSID) {
			out = append(out, w)
		}
	}
	return out
}

func activeViaNmcli() ([]WifiInterface, bool) {
	path, err := exec.LookPath("nmcli")
	if err != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Output format: yes:KT_starbucks:wlan0 (colons in SSID are escaped as \: by nmcli -t)
	cmd := exec.CommandContext(ctx, path, "-t", "-f", "ACTIVE,SSID,DEVICE", "dev", "wifi")
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	return parseNmcliOutput(string(out)), true
}

func parseNmcliOutput(out string) []WifiInterface {
	var res []WifiInterface
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "yes:") {
			continue
		}
		rest := strings.TrimPrefix(line, "yes:")
		// Split on last unescaped colon for DEVICE.
		idx := strings.LastIndexByte(rest, ':')
		if idx < 0 {
			continue
		}
		ssid := strings.ReplaceAll(rest[:idx], `\:`, `:`)
		dev := rest[idx+1:]
		if dev != "" && ssid != "" {
			res = append(res, WifiInterface{Name: dev, SSID: ssid})
		}
	}
	return res
}

func wirelessInterfaces() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var names []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		wirelessPath := filepath.Join("/sys/class/net", iface.Name, "wireless")
		if info, err := os.Stat(wirelessPath); err == nil && info.IsDir() {
			names = append(names, iface.Name)
		}
	}
	return names
}

func ssidForInterface(ifaceName string) string {
	if path, err := exec.LookPath("iwgetid"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, path, "-r", ifaceName).Output()
		if err == nil {
			return strings.TrimSpace(string(out))
		}
	}
	if path, err := exec.LookPath("iw"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, path, "dev", ifaceName, "link").Output()
		if err == nil {
			if ssid := parseIwLinkOutput(string(out)); ssid != "" {
				return ssid
			}
		}
	}
	return ""
}

func parseIwLinkOutput(out string) string {
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "SSID:") {
			return strings.TrimSpace(strings.TrimPrefix(trimmed, "SSID:"))
		}
	}
	return ""
}
