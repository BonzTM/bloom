package db

import (
	"strings"

	"github.com/BonzTM/bloom/internal/core"
)

// The origin column of an imported export holds the record that first told of the
// play. A bare value is a Playback Reporting row. Other records carry a prefix, so
// they never match such a row.
const (
	backupOriginPrefix = "jellystat:"
	watchOriginPrefix  = "bloom_export:"
	// markOriginPrefix comes before the item of a played mark, which yields to any other
	// watch of the same person and item. DeleteJellyfinUserDataDuplicate reads it too.
	markOriginPrefix = "jellyfin_userdata:"
)

// playMatch names the stored imports that only the start time can recognize. An
// empty value means none.
type playMatch string

const (
	// matchUnidentified compares a known source record with imported exports of
	// earlier versions, which kept no source record.
	matchUnidentified playMatch = "unidentified"
	// matchIdentified is the other way round.
	matchIdentified playMatch = "identified"
)

// importIdentity lists every ID under which one play can be stored already.
type importIdentity struct {
	// watchID is the watch in the export, priorWatchID the watch that it was
	// imported from, and rootWatchID the first watch of a longer chain.
	watchID, priorWatchID, rootWatchID string
	reportingID, backupID              string
	plays                              playMatch
	playedMark                         bool
}

func importIdentityOf(source core.ImportSource, record core.ImportedWatch) importIdentity {
	var identity importIdentity
	if source == core.ImportSourceBloomExport {
		identity.watchID = record.RecordID
		source, record.RecordID = record.PriorSource, record.PriorRecordID
	}
	switch source {
	case core.ImportSourcePlaybackReporting:
		identity.reportingID = record.RecordID
	case core.ImportSourceStatisticsBackup:
		identity.backupID, identity.reportingID = record.RecordID, record.OriginRecordID
	case core.ImportSourceBloomExport:
		identity.priorWatchID, identity.plays = record.RecordID, matchIdentified
		identity.readOrigin(record.OriginRecordID)
	case core.ImportSourceJellyfinUserData:
		identity.playedMark = true
	default: // Recorded by Bloom itself.
		identity.readOrigin(record.OriginRecordID)
	}
	if identity.reportingID != "" || identity.backupID != "" {
		identity.plays = matchUnidentified
	}
	return identity
}

func (i *importIdentity) readOrigin(origin string) {
	if strings.HasPrefix(origin, markOriginPrefix) {
		i.playedMark = true
	} else if id, ok := strings.CutPrefix(origin, backupOriginPrefix); ok {
		i.backupID = id
	} else if id, ok := strings.CutPrefix(origin, watchOriginPrefix); ok {
		i.rootWatchID = id
	} else {
		i.reportingID = origin
	}
}

// importOrigin returns the origin to store with a record.
func importOrigin(source core.ImportSource, record core.ImportedWatch) string {
	if source != core.ImportSourceBloomExport {
		return record.OriginRecordID
	}
	identity := importIdentityOf(source, record)
	origin := identity.reportingID
	if identity.playedMark {
		origin = prefixedOrigin(markOriginPrefix, record.ItemID)
	}
	if origin == "" {
		origin = prefixedOrigin(backupOriginPrefix, identity.backupID)
	}
	if origin == "" {
		origin = prefixedOrigin(watchOriginPrefix, identity.rootWatchID)
	}
	if origin == "" {
		origin = prefixedOrigin(watchOriginPrefix, identity.priorWatchID)
	}
	if len(origin) > core.MaxImportOriginRecordIDBytes {
		return "" // The start time still recognizes the play.
	}
	return origin
}

func prefixedOrigin(prefix, id string) string {
	if id == "" {
		return ""
	}
	return prefix + id
}
