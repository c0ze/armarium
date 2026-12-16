package server

import (
	"errors"
	"net"
	"syscall"
)

// wsaeaddrinuse is Windows' "Only one usage of each socket address" error.
const wsaeaddrinuse = syscall.Errno(10048)

// Listen listens on addr like net.Listen("tcp", addr), but for an
// every-interface address (":8580", "0.0.0.0:8580", "[::]:8580") it first
// checks that no other program holds the port on 0.0.0.0 or 127.0.0.1.
//
// A dual-stack listen on [::] succeeds on Windows even while another program
// holds 0.0.0.0 or 127.0.0.1 on the same port (and on macOS while one holds
// 127.0.0.1): the browser's 127.0.0.1 then reaches that program, not Armarium,
// and hangs. The probes find it and fail with the same "address in use" error
// the listen itself would give. A probe that fails for another reason (a
// machine without IPv4, say) is ignored.
func Listen(addr string) (net.Listener, error) {
	if host, port, err := net.SplitHostPort(addr); err == nil && wildcard(host) {
		for _, probe := range []string{"0.0.0.0", "127.0.0.1"} {
			ln, err := net.Listen("tcp4", net.JoinHostPort(probe, port))
			if err != nil {
				if AddrInUse(err) {
					return nil, err
				}
				continue
			}
			ln.Close()
		}
	}
	return net.Listen("tcp", addr)
}

func wildcard(host string) bool {
	if host == "" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsUnspecified()
}

// AddrInUse reports a listen that failed because the address is taken.
func AddrInUse(err error) bool {
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == wsaeaddrinuse
}
