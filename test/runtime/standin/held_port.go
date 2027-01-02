package standin

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"syscall"
)

// heldPort keeps the address of a server that is down. The socket is bound and does not listen,
// so each connection is refused, and nobody else gets the port.
type heldPort struct{ socket int }

// holdPort takes an IPv4 address whose listener has just closed.
func holdPort(address string) (_ *heldPort, err error) {
	parsed, err := netip.ParseAddrPort(address)
	if err != nil {
		return nil, fmt.Errorf("hold a port: %w", err)
	}
	socket, err := newSocket()
	if err != nil {
		return nil, fmt.Errorf("hold a port: %w", err)
	}
	held := &heldPort{socket: socket}
	// The old connections can still be there, so the address is used again. Without this option
	// afterwards, no other socket with it can have the address too, as each listener of Go would.
	err = held.share(1)
	if err == nil {
		err = syscall.Bind(socket, &syscall.SockaddrInet4{Port: int(parsed.Port()), Addr: parsed.Addr().As4()})
	}
	if err == nil {
		err = held.share(0)
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("hold the address %s: %w", address, err), held.release())
	}
	return held, nil
}

// newSocket makes a socket that no child process gets. macOS cannot say so in one call, so no
// process may start in between.
func newSocket() (int, error) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	socket, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(socket)
	}
	return socket, err
}

func (h *heldPort) share(value int) error {
	return syscall.SetsockoptInt(h.socket, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, value)
}

// listen makes the same socket listen, so the port is never free in between.
func (h *heldPort) listen() (net.Listener, error) {
	file := os.NewFile(uintptr(h.socket), "held port")
	defer file.Close()
	if err := errors.Join(h.share(1), syscall.Listen(h.socket, syscall.SOMAXCONN)); err != nil {
		return nil, fmt.Errorf("listen at a held port: %w", err)
	}
	return net.FileListener(file)
}

func (h *heldPort) release() error { return syscall.Close(h.socket) }
