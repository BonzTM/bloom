package newznab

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

// isNZB looks at both ends, so that a file that is cut off is found.
func isNZB(answer []byte) bool {
	beginning, err := toUTF8(answer[:min(len(answer), maxErrorBytes)])
	if err != nil || rootOf(beginning) != "nzb" {
		return false
	}
	_, rest, found := bytes.CutLast(answer, []byte("</nzb"))
	return found && isEndOfDocument(rest)
}

// isEndOfDocument allows what XML allows after the last tag: comments and
// instructions.
func isEndOfDocument(rest []byte) bool {
	rest, closed := bytes.CutPrefix(bytes.TrimLeft(rest, " \t\r\n"), []byte(">"))
	decoder := newDecoder(rest)
	for closed {
		token, err := decoder.Token()
		if err != nil {
			return errors.Is(err, io.EOF)
		}
		switch token := token.(type) {
		case xml.Comment, xml.ProcInst:
		case xml.CharData:
			closed = len(bytes.TrimSpace(token)) == 0
		default:
			closed = false
		}
	}
	return false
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

// isMagnet reports whether the link names a torrent.
func isMagnet(link string) bool {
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

// magnetFor makes a link from a hash. It returns "" when the hash is not valid.
func magnetFor(hash, title string) string {
	hash = strings.TrimSpace(hash)
	if !infoHash.MatchString(hash) {
		return ""
	}
	return "magnet:?xt=urn:btih:" + strings.ToLower(hash) + "&dn=" + url.QueryEscape(title)
}
