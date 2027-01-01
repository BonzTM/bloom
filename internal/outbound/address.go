package outbound

import (
	"net/netip"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// reach says who can be behind an address.
type reach int

const (
	// reachForbidden is this machine, its link, or the metadata service of a cloud.
	reachForbidden reach = iota
	// reachPrivate is a network that the public internet does not route.
	reachPrivate
	reachPublic
)

var (
	// Metadata services outside the link-local range: Alibaba, Azure, Oracle, Google.
	metadataAddresses = []netip.Addr{
		netip.MustParseAddr("100.100.100.200"), netip.MustParseAddr("168.63.129.16"),
		netip.MustParseAddr("192.0.0.192"), netip.MustParseAddr("fd20:ce::254"),
	}
	thisNetwork = netip.MustParsePrefix("0.0.0.0/8")
	// notPublic holds special networks that netip.Addr.IsPrivate does not name.
	notPublic = []netip.Prefix{
		netip.MustParsePrefix("100.64.0.0/10"), // carriers, clusters, and overlay networks
		netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("fec0::/10"),
		netip.MustParsePrefix("64:ff9b:1::/48"), // local translation to IPv4
		netip.MustParsePrefix("2001::/32"),      // Teredo, which hides an IPv4 address
	}
	// The IPv6 networks that carry an IPv4 address, and its first byte.
	carriesIPv4 = map[netip.Prefix]int{
		netip.MustParsePrefix("::/96"):        12,
		netip.MustParsePrefix("64:ff9b::/96"): 12,
		netip.MustParsePrefix("2002::/16"):    2,
	}
)

func reachOf(address netip.Addr) reach {
	if !core.MediaServerAddressAllowed(address) {
		return reachForbidden
	}
	address = address.Unmap()
	if thisNetwork.Contains(address) || slices.Contains(metadataAddresses, address) || !address.IsGlobalUnicast() {
		return reachForbidden
	}
	for network, first := range carriesIPv4 {
		if network.Contains(address) {
			bytes := address.As16()
			return reachOf(netip.AddrFrom4([4]byte(bytes[first : first+4])))
		}
	}
	inNetwork := func(network netip.Prefix) bool { return network.Contains(address) }
	if address.IsPrivate() || slices.ContainsFunc(notPublic, inNetwork) {
		return reachPrivate
	}
	return reachPublic
}
