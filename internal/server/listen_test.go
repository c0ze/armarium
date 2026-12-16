package server

import (
	"errors"
	"net"
	"strconv"
	"syscall"
	"testing"
)

// A program holding only the IPv4 side of the port must stop an
// every-interface listen: on Windows the dual-stack [::] listen would succeed
// beside it, and 127.0.0.1 would reach that program instead (REPLY-31 §8).
func TestListenWildcardRefusesIPv4OnlyHolder(t *testing.T) {
	for _, holder := range []string{"0.0.0.0", "127.0.0.1"} {
		busy, err := net.Listen("tcp4", holder+":0")
		if err != nil {
			t.Fatal(err)
		}
		port := strconv.Itoa(busy.Addr().(*net.TCPAddr).Port)
		for _, addr := range []string{":" + port, "[::]:" + port, "0.0.0.0:" + port} {
			ln, err := Listen(addr)
			if err == nil {
				ln.Close()
				t.Errorf("holder %s: Listen(%q) succeeded", holder, addr)
				continue
			}
			if !AddrInUse(err) {
				t.Errorf("holder %s: Listen(%q): %v is not 'address in use'", holder, addr, err)
			}
		}
		busy.Close()
	}
}

func TestListenFreePort(t *testing.T) {
	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(probe.Addr().(*net.TCPAddr).Port)
	probe.Close()
	for _, addr := range []string{":" + port, "127.0.0.1:" + port} {
		ln, err := Listen(addr)
		if err != nil {
			t.Fatalf("Listen(%q): %v", addr, err)
		}
		ln.Close()
	}
}

func TestAddrInUse(t *testing.T) {
	if !AddrInUse(&net.OpError{Op: "listen", Err: syscall.EADDRINUSE}) || !AddrInUse(wsaeaddrinuse) {
		t.Fatal("address-in-use errors not recognised")
	}
	if AddrInUse(errors.New("other")) || AddrInUse(syscall.EACCES) {
		t.Fatal("other errors taken for address in use")
	}
}
