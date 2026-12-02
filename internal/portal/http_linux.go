//go:build linux

package portal

import (
	"errors"
	"net"
	"syscall"
)

func configureInterfaceDialer(dialer *net.Dialer, ifaceName string, trace func(string)) {
	// Also resolve interface's IPv4 address as a fallback if SO_BINDTODEVICE gets EPERM.
	if ip4 := firstInterfaceIPv4(ifaceName); ip4 != nil {
		dialer.LocalAddr = &net.TCPAddr{IP: ip4}
	}

	dialer.Control = func(network, address string, c syscall.RawConn) error {
		var sockErr error
		err := c.Control(func(fd uintptr) {
			sockErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, ifaceName)
		})
		if err != nil {
			return err
		}
		if sockErr != nil {
			// If unprivileged without CAP_NET_RAW, LocalAddr still binds to the interface IP.
			if errors.Is(sockErr, syscall.EPERM) && dialer.LocalAddr != nil {
				if trace != nil {
					trace("SO_BINDTODEVICE EPERM; using interface IP bind")
				}
				return nil
			}
			return sockErr
		}
		return nil
	}
}
