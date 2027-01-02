package reply

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/htmlindex"

	"github.com/BonzTM/bloom/internal/core"
)

var (
	// A version 1 hash has 40 hexadecimal or 32 base32 characters.
	infoHash    = regexp.MustCompile(`^(?i:[0-9a-f]{40}|[a-z2-7]{32})$`)
	wholeNumber = regexp.MustCompile(`^(0|-?[1-9][0-9]*)$`)
	// A version 2 hash names its kind and length first.
	infoHash2 = regexp.MustCompile(`^(?i:1220[0-9a-f]{64})$`)
)

// notAFile says why an answer is not the file of a release. It returns "" for a
// good one.
func notAFile(protocol core.IndexerProtocol, answer []byte) string {
	good, reason := isNZB(answer), "not_an_nzb"
	if protocol == core.IndexerTorznab {
		good, reason = isTorrent(answer), "not_a_torrent"
	}
	switch {
	case good:
		return ""
	case strings.HasPrefix(http.DetectContentType(answer), "text/html"):
		return "web_page"
	default:
		return reason
	}
}

// maxNZBLevels is far above the 4 levels of an NZB. The decoder remembers each open
// element, so without a limit a file of them would take more than 1 GB of memory.
const maxNZBLevels = 20

// isNZB reads the whole document, so that a file that is cut off anywhere is found.
// After the last tag, XML allows comments and instructions only.
func isNZB(answer []byte) bool {
	decoder := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(answer, []byte("\xef\xbb\xbf"))))
	decoder.Entity = xml.HTMLEntity
	decoder.CharsetReader = func(label string, input io.Reader) (io.Reader, error) {
		encoding, err := htmlindex.Get(label)
		if err != nil {
			return nil, err
		}
		return encoding.NewDecoder().Reader(input), nil
	}
	for level, roots := 0, 0; ; {
		token, err := decoder.Token()
		if err != nil {
			return errors.Is(err, io.EOF) && roots == 1
		}
		switch token := token.(type) {
		case xml.StartElement:
			if level == 0 {
				roots++
				if token.Name.Local != "nzb" {
					return false
				}
			}
			if level++; level > maxNZBLevels {
				return false
			}
		case xml.EndElement:
			level--
		case xml.CharData:
			if level == 0 && len(bytes.TrimSpace(token)) > 0 {
				return false
			}
		}
	}
}

// The parts of a torrent file that can be open.
const (
	openList  = 'l'
	needKey   = 'k' // a dictionary before a key
	needValue = 'v' // a dictionary after a key
	// A torrent has a level for each directory in it. Real ones stay far below this.
	maxTorrentLevels = 100
)

// isTorrent reads the structure of the whole file: one dictionary whose key info has
// a dictionary.
func isTorrent(answer []byte) bool {
	if len(answer) == 0 || answer[0] != 'd' {
		return false
	}
	open, hasInfo, key := []byte{needKey}, false, ""
	for at := 1; at < len(answer); {
		length, ok := nextToken(answer[at:])
		if !ok {
			return false
		}
		token, level := answer[at:at+length], len(open)-1
		at += length
		switch {
		case token[0] == 'e':
			if open[level] == needValue {
				return false
			}
			if level == 0 {
				return hasInfo && at == len(answer)
			}
			open = open[:level]
			continue
		case open[level] == needKey:
			if token[0] < '0' || token[0] > '9' {
				return false
			}
			key, open[level] = string(token[:min(length, len("4:info")+1)]), needValue
			continue
		case open[level] == needValue:
			open[level] = needKey
			hasInfo = hasInfo || level == 0 && key == "4:info" && token[0] == 'd'
		}
		switch token[0] {
		case 'd':
			open = append(open, needKey)
		case 'l':
			open = append(open, openList)
		}
		if len(open) > maxTorrentLevels {
			return false
		}
	}
	return false
}

// nextToken measures one number, text, start, or end.
func nextToken(rest []byte) (length int, ok bool) {
	switch rest[0] {
	case 'd', 'l', 'e':
		return 1, true
	case 'i':
		end := bytes.IndexByte(rest[:min(len(rest), 32)], 'e')
		return end + 1, end > 1 && wholeNumber.Match(rest[1:end])
	}
	colon := bytes.IndexByte(rest[:min(len(rest), 16)], ':')
	if colon < 1 || colon > 1 && rest[0] == '0' {
		return 0, false
	}
	size, err := strconv.ParseUint(string(rest[:colon]), 10, 31)
	length = colon + 1 + int(size)
	return length, err == nil && length <= len(rest)
}

// IsMagnet reports whether the link names a torrent.
func IsMagnet(link string) bool {
	address, err := url.Parse(link)
	if err != nil || !strings.EqualFold(address.Scheme, "magnet") {
		return false
	}
	for _, topic := range address.Query()["xt"] {
		if hash, found := strings.CutPrefix(topic, "urn:btih:"); found && infoHash.MatchString(hash) {
			return true
		}
		if hash, found := strings.CutPrefix(topic, "urn:btmh:"); found && infoHash2.MatchString(hash) {
			return true
		}
	}
	return false
}

// MagnetFor makes a link from a hash. It returns "" when the hash is not valid.
func MagnetFor(hash, title string) string {
	hash = strings.TrimSpace(hash)
	if !infoHash.MatchString(hash) {
		return ""
	}
	return "magnet:?xt=urn:btih:" + strings.ToLower(hash) + "&dn=" + url.QueryEscape(title)
}
