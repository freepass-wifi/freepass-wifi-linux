//go:build !linux

package portal

import "net"

func configureInterfaceDialer(dialer *net.Dialer, ifaceName string, _ func(string)) {
	// Bind to IPv4 address on non-Linux hosts for local testing.
	if ip4 := firstInterfaceIPv4(ifaceName); ip4 != nil {
		dialer.LocalAddr = &net.TCPAddr{IP: ip4}
	}
}
