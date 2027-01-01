package httpx

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

type lookup struct {
	addresses []netip.Addr
	err       error
}

func (l lookup) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return l.addresses, l.err
}

// brokenDialer refuses each address, so that the record shows all attempts.
type brokenDialer struct{ dialed []string }

var errRefused = errors.New("refused")

func (d *brokenDialer) DialContext(_ context.Context, _, address string) (net.Conn, error) {
	d.dialed = append(d.dialed, address)
	return nil, errRefused
}

// This pins what notification channels may reach. It passes before and after the
// dial check moved to internal/outbound.
func TestDialPolicyOfNotificationChannels(t *testing.T) {
	t.Parallel()
	addresses := func(values ...string) lookup {
		result := lookup{}
		for _, value := range values {
			result.addresses = append(result.addresses, netip.MustParseAddr(value))
		}
		return result
	}
	rows := map[string]struct {
		lookup          lookup
		public, private []string // the attempts without and with the private exception
	}{
		"public addresses in order": {
			addresses("203.0.113.5", "2606:4700::1"),
			[]string{"203.0.113.5:443", "[2606:4700::1]:443"},
			[]string{"203.0.113.5:443", "[2606:4700::1]:443"},
		},
		"private":              {addresses("10.0.0.5"), nil, []string{"10.0.0.5:443"}},
		"IPv6 form of private": {addresses("::ffff:10.0.0.5"), nil, []string{"10.0.0.5:443"}},
		"public and private":   {addresses("203.0.113.5", "10.0.0.5"), nil, []string{"203.0.113.5:443", "10.0.0.5:443"}},
		"public and loopback":  {addresses("203.0.113.5", "127.0.0.1"), nil, nil},
		"metadata":             {addresses("169.254.169.254"), nil, nil},
		"shared address space": {addresses("100.64.0.1"), []string{"100.64.0.1:443"}, []string{"100.64.0.1:443"}},
		"no address":           {addresses(), nil, nil},
		"too many addresses":   {lookup{addresses: slices.Repeat(addresses("203.0.113.5").addresses, 65)}, nil, nil},
		"failed lookup":        {lookup{err: &net.DNSError{IsTimeout: true}}, nil, nil},
	}
	for name, row := range rows {
		for allowPrivate, want := range map[bool][]string{false: row.public, true: row.private} {
			dialer := &brokenDialer{}
			_, err := SafeDialContext(row.lookup, dialer, allowPrivate)(t.Context(), "tcp", "hook.test:443")
			if err == nil || !slices.Equal(dialer.dialed, want) {
				t.Errorf("%s, private %v: %v, dialed %v, want %v", name, allowPrivate, err, dialer.dialed, want)
			}
			if errors.Is(err, errRefused) != (len(want) > 0) || errors.Is(err, core.ErrInvalidArgument) {
				t.Errorf("%s, private %v: error %v", name, allowPrivate, err)
			}
			if _, isNetwork := errors.AsType[net.Error](err); isNetwork {
				t.Errorf("%s, private %v: the lookup error is exposed: %v", name, allowPrivate, err)
			}
		}
	}
}
