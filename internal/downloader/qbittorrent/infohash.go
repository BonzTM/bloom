package qbittorrent

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // The name of a torrent, no protection.
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
)

// errNoHash is a release that is no torrent.
var errNoHash = errors.New("no torrent")

// hashesOf returns each ID that qBittorrent can give a release. A hybrid torrent has two,
// and the torrent library of the build decides: the official image of 5.0.0 took the version
// 1 hash, and the one of 5.3.2 takes the other one.
func hashesOf(addition core.DownloadAddition) ([]string, error) {
	magnet := addition.Magnet.Reveal()
	if (len(addition.File) == 0) == (magnet == "") {
		return nil, errNoHash // Neither of them, or both.
	}
	if magnet != "" {
		return magnetHashes(magnet)
	}
	info, ok := infoOf(addition.File)
	if !ok {
		return nil, errNoHash
	}
	one, two := sha1.Sum(info), sha256.Sum256(info) //nolint:gosec // As above.
	return []string{hex.EncodeToString(one[:]), hex.EncodeToString(two[:20])}, nil
}

func magnetHashes(magnet string) ([]string, error) {
	link, err := url.Parse(magnet)
	if err != nil || !strings.EqualFold(link.Scheme, "magnet") {
		return nil, errNoHash
	}
	var found []string
	for _, topic := range link.Query()["xt"] {
		topic = strings.ToLower(topic)
		one, isOne := strings.CutPrefix(topic, "urn:btih:")
		two, isTwo := strings.CutPrefix(topic, "urn:btmh:1220")
		if raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(one)); isOne && len(one) == 32 && err == nil {
			one = hex.EncodeToString(raw)
		}
		if isTwo && len(two) == 64 {
			one = two[:40]
		}
		if (isOne || isTwo) && isHash(one) && !slices.Contains(found, one) {
			found = append(found, one)
		}
	}
	if len(found) == 0 {
		return nil, errNoHash
	}
	return found, nil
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
