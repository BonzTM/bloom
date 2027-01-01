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
	infoHash = regexp.MustCompile(`^(?i:[0-9a-f]{40}|[a-z2-7]{32})$`)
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

// isTorrent reads the structure of the whole file: one dictionary with an info
// dictionary in it. It follows the nesting with a counter, so depth costs nothing.
func isTorrent(answer []byte) bool {
	if len(answer) == 0 || answer[0] != 'd' {
		return false
	}
	depth, hasInfo, previous := 0, false, ""
	for at := 0; at < len(answer); {
		length, opens, ok := nextToken(answer[at:])
		if !ok {
			return false
		}
		token := answer[at : at+length]
		at += length
		switch {
		case opens:
			hasInfo = hasInfo || depth == 1 && previous == "4:info" && token[0] == 'd'
			depth++
		case token[0] == 'e':
			depth--
		}
		if depth == 0 {
			return hasInfo && at == len(answer)
		}
		previous = string(token[:min(len(token), len("4:info")+1)])
	}
	return false
}

// nextToken measures one number, text, start, or end.
func nextToken(rest []byte) (length int, opens, ok bool) {
	switch rest[0] {
	case 'd', 'l':
		return 1, true, true
	case 'e':
		return 1, false, true
	case 'i':
		end := bytes.IndexByte(rest[:min(len(rest), 32)], 'e')
		return end + 1, false, end > 1
	}
	colon := bytes.IndexByte(rest[:min(len(rest), 16)], ':')
	if colon < 1 {
		return 0, false, false
	}
	size, err := strconv.ParseUint(string(rest[:colon]), 10, 31)
	length = colon + 1 + int(size)
	return length, false, err == nil && length <= len(rest)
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
