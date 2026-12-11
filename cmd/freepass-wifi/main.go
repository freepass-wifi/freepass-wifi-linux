package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/freepass-wifi/freepass-wifi-linux/internal/portal"
	"github.com/freepass-wifi/freepass-wifi-linux/internal/service"
)

var version = "dev"

const usage = `usage: freepass-wifi {on,off,status,run,handle}

  on              start sending the portal consent on each join
  off             stop sending it
  status          show whether it is on
  run             run watcher daemon in the foreground
  handle <iface>  handle portal once on interface (e.g. wlan0)`

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}

	cfg := portal.DefaultConfig()

	switch args[0] {
	case "on":
		os.Exit(service.CommandOn())
	case "off":
		os.Exit(service.CommandOff())
	case "status":
		os.Exit(service.CommandStatus())
	case "run":
		os.Exit(service.Run(cfg))
	case "handle":
		iface, force, ok := parseHandleArgs(args[1:])
		if !ok {
			fmt.Fprintln(os.Stderr, "error: missing interface name (e.g. freepass-wifi handle wlan0)")
			os.Exit(2)
		}
		os.Exit(service.HandleOnce(cfg, iface, force))
	case "-v", "--version":
		fmt.Println("freepass-wifi " + version)
	case "-h", "--help":
		fmt.Println(usage)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
}

func parseHandleArgs(args []string) (iface string, force bool, ok bool) {
	for _, a := range args {
		if a == "--force" {
			force = true
			continue
		}
		if iface == "" && !strings.HasPrefix(a, "-") {
			iface = a
			continue
		}
		return "", false, false
	}
	return iface, force, iface != ""
}
