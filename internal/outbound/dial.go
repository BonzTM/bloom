// Package outbound holds the rules for calls to addresses that an operator or
// another service names: which hosts a call may reach, and who gets a credential.
package outbound

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"
)

const maxResolvedAddresses = 64

// Resolver looks up the addresses of a name.
type Resolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

// Dialer opens a connection to one address.
type Dialer interface {
	DialContext(context.Context, string, string) (net.Conn, error)
}

// SafeDialContext passes every address of a name to check before it connects.
// It connects to an address that it checked, so a later lookup cannot replace it.
// The endpoint that check gets is the host and port that the caller asked for.
func SafeDialContext(
	r Resolver, d Dialer, check func(endpoint string, address netip.Addr) error,
) func(context.Context, string, string) (net.Conn, error) {
	if r == nil {
		r = net.DefaultResolver
	}
	if d == nil {
		d = &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	}
	return func(ctx context.Context, network, endpoint string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(endpoint)
		if err != nil {
			return nil, fmt.Errorf("split destination: %w", err)
		}
		addresses, err := r.LookupNetIP(ctx, "ip", host)
		if err != nil || len(addresses) == 0 || len(addresses) > maxResolvedAddresses {
			return nil, errors.New("resolve destination") // The cause repeats the name, which can hold a secret.
		}
		for _, address := range addresses {
			if err := check(endpoint, address); err != nil {
				return nil, err
			}
		}
		return dialFirst(ctx, d, network, port, addresses)
	}
}

func dialFirst(ctx context.Context, d Dialer, network, port string, addresses []netip.Addr) (net.Conn, error) {
	var last error
	for _, address := range addresses {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("dial destination: %w", err)
		}
		connection, err := d.DialContext(ctx, network, net.JoinHostPort(address.Unmap().String(), port))
		if err == nil {
			return connection, nil
		}
		last = err
	}
	return nil, fmt.Errorf("dial destination: %w", last)
}

// callKey finds the context of the call in the context of its dialer.
type callKey struct{}

// dialWithinCall ends the lookup and the dialing together with their call. The
// transport gives the dialer a context that keeps the values of the call, but not
// its cancellation and deadline.
func dialWithinCall(
	dial func(context.Context, string, string) (net.Conn, error),
) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, endpoint string) (net.Conn, error) {
		if call, ok := ctx.Value(callKey{}).(context.Context); ok {
			ctx = call
		}
		return dial(ctx, network, endpoint)
	}
}
