package newznab

import (
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	usenetFile  = "application/x-nzb"
	torrentFile = "application/x-bittorrent"
)

// spokenProtocol tells from a feed which protocol the site speaks. Both have the same
// calls, so nothing else shows it. What the releases link to counts first. Without a
// clear answer, the name that the feed gives to its attributes counts. Some sites
// declare both names, and an empty feed can have none: then it is unknown.
func spokenProtocol(document []byte) core.IndexerProtocol {
	usenet, torrents := false, false
	items, _ := splitItems(document)
	for _, source := range items {
		var found item
		if len(source) > maxItemBytes || newDecoder(source).Decode(&found) != nil {
			continue
		}
		usenet = usenet || found.hasFile(usenetFile)
		torrents = torrents || found.isTorrent()
	}
	if usenet == torrents {
		usenet, torrents = declares(document, core.IndexerNewznab), declares(document, core.IndexerTorznab)
	}
	switch {
	case usenet == torrents:
		return ""
	case usenet:
		return core.IndexerNewznab
	default:
		return core.IndexerTorznab
	}
}

func (i item) hasFile(kind string) bool {
	for _, enclosure := range i.Enclosures {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(enclosure.Type)), kind) {
			return true
		}
	}
	return false
}

func (i item) isTorrent() bool {
	for _, link := range i.Links {
		if outbound.IsMagnet(strings.TrimSpace(link)) {
			return true
		}
	}
	for _, name := range []string{"infohash", "magneturl", "seeders"} {
		if i.attribute(name) != "" {
			return true
		}
	}
	return i.hasFile(torrentFile)
}

// declares looks for the namespace of a protocol in the root of the feed.
func declares(document []byte, protocol core.IndexerProtocol) bool {
	root, _ := firstElement(document)
	for _, attribute := range root.Attr {
		if attribute.Name.Space == "xmlns" && strings.EqualFold(attribute.Name.Local, string(protocol)) {
			return true
		}
	}
	return false
}
