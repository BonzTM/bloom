package downloader

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // The name of a torrent, no protection.
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
)

var torrentHash = regexp.MustCompile(`^[0-9a-f]{40}$`)

// IsTorrentHash reports whether id is the version 1 hash of a torrent, or the first 40
// digits of version 2. qBittorrent uses one of them as the ID.
func IsTorrentHash(id string) bool { return torrentHash.MatchString(id) }

// errNoHash is a release that is no torrent.
var errNoHash = errors.New("no torrent")

// TorrentHashes returns each ID that a client can give a torrent. A hybrid torrent has two,
// and the torrent library of the client decides: the official image of qBittorrent 5.0.0
// took the version 1 hash, and the one of 5.3.2 takes the other one. A hash of version 2 is
// cut to 40 characters, as the clients do.
func TorrentHashes(addition core.DownloadAddition) (core.TorrentHashes, error) {
	magnet := addition.Magnet.Reveal()
	if (len(addition.File) == 0) == (magnet == "") {
		return core.TorrentHashes{}, errNoHash // Neither of them, or both.
	}
	if magnet != "" {
		return magnetHashes(magnet)
	}
	info, ok := infoOf(addition.File)
	if !ok {
		return core.TorrentHashes{}, errNoHash
	}
	one, two := sha1.Sum(info), sha256.Sum256(info) //nolint:gosec // As above.
	return core.TorrentHashes{One: hex.EncodeToString(one[:]), Two: hex.EncodeToString(two[:20])}, nil
}

func magnetHashes(magnet string) (core.TorrentHashes, error) {
	link, err := url.Parse(magnet)
	if err != nil || !strings.EqualFold(link.Scheme, "magnet") {
		return core.TorrentHashes{}, errNoHash
	}
	var found core.TorrentHashes
	for _, topic := range link.Query()["xt"] {
		topic = strings.ToLower(topic)
		if one, isOne := strings.CutPrefix(topic, "urn:btih:"); isOne && found.One == "" {
			found.One = versionOne(one)
		}
		if two, isTwo := strings.CutPrefix(topic, "urn:btmh:1220"); isTwo && found.Two == "" && len(two) == 64 && IsTorrentHash(two[:40]) {
			found.Two = two[:40]
		}
	}
	if found == (core.TorrentHashes{}) {
		return core.TorrentHashes{}, errNoHash
	}
	return found, nil
}

// versionOne reads both ways to write a hash, and returns nothing for anything else.
func versionOne(hash string) string {
	if raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(hash)); len(hash) == 32 && err == nil {
		hash = hex.EncodeToString(raw)
	}
	if !IsTorrentHash(hash) {
		return ""
	}
	return hash
}

// infoOf returns the bytes of the part "info" of a torrent file. Their hash is its name.
func infoOf(file []byte) ([]byte, bool) {
	if len(file) == 0 || file[0] != 'd' {
		return nil, false
	}
	for at := 1; at < len(file) && file[at] != 'e'; {
		value, ok := skip(file, at)
		if !ok {
			return nil, false
		}
		end, ok := skip(file, value)
		if !ok {
			return nil, false
		}
		if bytes.Equal(file[at:value], []byte("4:info")) {
			return file[value:end], file[value] == 'd'
		}
		at = end
	}
	return nil, false
}

// skip returns the end of the value that begins at. It counts the open lists and
// dictionaries, and needs no memory for them.
func skip(file []byte, at int) (end int, ok bool) {
	for open := 0; at < len(file); {
		switch file[at] {
		case 'd', 'l':
			open++
			at++
		case 'e':
			open--
			at++
		case 'i':
			length := bytes.IndexByte(file[at:min(len(file), at+32)], 'e')
			if length < 0 {
				return 0, false
			}
			at += length + 1
		default:
			digits := bytes.IndexByte(file[at:min(len(file), at+16)], ':')
			if digits < 1 {
				return 0, false
			}
			size, err := strconv.ParseUint(string(file[at:at+digits]), 10, 31)
			if err != nil || int(size) > len(file)-at-digits-1 {
				return 0, false
			}
			at += digits + 1 + int(size)
		}
		if open <= 0 {
			return at, open == 0
		}
	}
	return 0, false
}
