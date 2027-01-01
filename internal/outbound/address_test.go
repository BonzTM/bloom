package outbound

import (
	"net/netip"
	"testing"
)

func TestReachOf(t *testing.T) {
	t.Parallel()
	groups := map[reach][]string{
		reachForbidden: {
			"127.0.0.1", "127.9.9.9", "::1", "0.0.0.0", "0.1.2.3", "::", "169.254.169.254", "169.254.1.1",
			"fe80::1", "224.0.0.1", "ff02::1", "255.255.255.255", "fd00:ec2::254", "fd20:ce::254",
			"100.100.100.200", "168.63.129.16", "192.0.0.192", "fd12::1%eth0", "::ffff:10.0.0.1%eth0",
			"::ffff:127.0.0.1", "::127.0.0.1", "64:ff9b::7f00:1", "64:ff9b::a9fe:a9fe", "2002:7f00:1::",
		},
		reachPrivate: {
			"10.0.0.1", "172.16.0.1", "172.31.255.255", "192.168.1.1", "fd00::1", "fec0::1", "100.64.0.1",
			"198.18.0.1", "192.0.0.1", "240.0.0.1", "::ffff:10.0.0.1", "::ffff:192.168.1.1", "::10.0.0.1",
			"64:ff9b::a00:1", "64:ff9b:1::1", "2002:a00:1::", "2001::1",
		},
		reachPublic: {
			"8.8.8.8", "172.32.0.1", "172.15.0.1", "100.128.0.1", "203.0.113.5", "::ffff:8.8.8.8",
			"2606:4700::1", "64:ff9b::808:808", "2002:808:808::",
		},
	}
	for want, addresses := range groups {
		for _, address := range addresses {
			if got := reachOf(netip.MustParseAddr(address)); got != want {
				t.Errorf("reachOf(%s) = %d, want %d", address, got, want)
			}
		}
	}
	if got := reachOf(netip.Addr{}); got != reachForbidden {
		t.Errorf("reachOf(no address) = %d", got)
	}
}
