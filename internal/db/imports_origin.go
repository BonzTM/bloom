package db

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
)

// originKind says what an ID names. Equal IDs of two kinds are different records.
type originKind byte

const (
	originPlugin originKind = 'p' // a row of the Playback Reporting plugin
	// originReference is the plugin row that a statistics backup says it copied.
	originReference originKind = 'r'
	originBackup    originKind = 's' // a row of a statistics backup
	originWatch     originKind = 'w' // a watch of another Bloom
	originMark      originKind = 'm' // the item of a Jellyfin played mark
)

// originTag starts each stored origin but a plain reference, and carries a version.
const originTag = "bloom:1:"

// originRecord is the record that first told of a play. Its text is empty when only
// the digest of a long ID is known.
type originRecord struct {
	kind         originKind
	text, digest string
}

func newOriginRecord(kind originKind, text string) originRecord {
	return originRecord{kind: kind, text: text}
}

func (o originRecord) empty() bool { return o.text == "" && o.digest == "" }

// sameID compares the IDs alone, for kinds that the caller has checked.
func (o originRecord) sameID(other originRecord) bool {
	if o.empty() || other.empty() {
		return false
	}
	if o.text != "" && other.text != "" {
		return o.text == other.text
	}
	return o.idDigest() == other.idDigest()
}

func (o originRecord) idDigest() string {
	if o.digest != "" {
		return o.digest
	}
	sum := sha256.Sum256([]byte(o.text))
	return hex.EncodeToString(sum[:])
}

// stored returns the value for the origin column. It is at most
// core.MaxImportOriginRecordIDBytes long, and two records never share one. A
// reference stays plain, because earlier versions store and read it so.
func (o originRecord) stored() string {
	if o.empty() {
		return ""
	}
	if o.kind == originReference && o.text != "" && len(o.text) <= core.MaxImportOriginRecordIDBytes &&
		!strings.HasPrefix(o.text, originTag) {
		return o.text
	}
	prefix := originTag + string(o.kind) + ":"
	if o.text != "" && len(prefix)+1+len(o.text) <= core.MaxImportOriginRecordIDBytes {
		return prefix + "=" + o.text
	}
	return prefix + "#" + o.idDigest()
}

// parseOrigin reads a stored value. Whatever does not have the exact form of a tagged
// one is the plain reference of an earlier version.
func parseOrigin(value string) originRecord {
	plain := newOriginRecord(originReference, value)
	rest, ok := strings.CutPrefix(value, originTag)
	if !ok || len(rest) < 4 || rest[1] != ':' {
		return plain
	}
	record := originRecord{kind: originKind(rest[0])}
	switch rest[2] {
	case '=':
		record.text = rest[3:]
	case '#':
		record.digest = rest[3:]
	}
	if record.stored() != value || !validOriginKind(record.kind) || record.digest != "" && !validDigest(record.digest) {
		return plain
	}
	return record
}

func validOriginKind(kind originKind) bool {
	return strings.IndexByte("prswm", byte(kind)) >= 0
}

func validDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && hex.EncodeToString(decoded) == value
}
