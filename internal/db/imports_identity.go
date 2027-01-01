package db

import (
	"slices"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// maxReferenceDistance is how far the time of a backup row can be from the plugin row
// that it copied: one is the end and one the start, and their time zones can differ. A
// plugin that starts counting again uses the same number for a later play.
const maxReferenceDistance = 24 * time.Hour

// maxDurationDifference is the interval in which the plugin counts the playing time
// (docs/research/media-server-apis.md). A copy can be one interval behind.
const maxDurationDifference = 20 // seconds

// playFacts are what an import copies without a change.
type playFacts struct {
	started, ended                           time.Time
	activeSeconds                            int64
	deviceID, deviceName, client, playMethod string
}

func (f playFacts) equal(other playFacts) bool {
	return f.started.Equal(other.started) && f.ended.Equal(other.ended) && f.activeSeconds == other.activeSeconds &&
		f.deviceID == other.deviceID && f.deviceName == other.deviceName && f.client == other.client &&
		f.playMethod == other.playMethod
}

// contradicts reports whether two facts speak against one play. A missing one does not.
func (f playFacts) contradicts(other playFacts) bool {
	differ := func(mine, theirs string) bool {
		mine, theirs = strings.TrimSpace(mine), strings.TrimSpace(theirs)
		return mine != "" && theirs != "" && !strings.EqualFold(mine, theirs)
	}
	return differ(f.deviceID, other.deviceID) || differ(f.deviceName, other.deviceName) || differ(f.client, other.client) ||
		f.activeSeconds != 0 && other.activeSeconds != 0 &&
			max(f.activeSeconds, other.activeSeconds)-min(f.activeSeconds, other.activeSeconds) > maxDurationDifference
}

// storedPlay is a watch of the database, or the trace of a deleted one.
type storedPlay struct {
	id, source, recordID, origin string
	facts                        playFacts
}

// playIdentity is everything that names one play. The caller compares only plays of
// one person and item.
type playIdentity struct {
	watchIDs []string
	origins  []originRecord
	facts    playFacts
	// imported is false for a watch that Bloom recorded itself.
	imported bool
}

func recordIdentity(source core.ImportSource, record core.ImportedWatch) playIdentity {
	identity := playIdentity{imported: true, facts: playFacts{
		started: core.NormalizeTime(record.StartedAt), ended: importEndedAt(record),
		activeSeconds: int64(record.Duration / time.Second),
		deviceID:      record.DeviceID, deviceName: record.DeviceName, client: record.Client, playMethod: string(record.PlayMethod),
	}}
	origin := record.OriginRecordID
	if source == core.ImportSourceBloomExport {
		identity.watchIDs = []string{record.RecordID}
		identity.imported = record.PriorSource != ""
		source, record.RecordID = record.PriorSource, record.PriorRecordID
	}
	return identity.with(source, record.RecordID, origin)
}

func (p storedPlay) identity() playIdentity {
	identity := playIdentity{watchIDs: []string{p.id}, facts: p.facts, imported: p.source != ""}
	return identity.with(core.ImportSourceFromStored(p.source), p.recordID, p.origin)
}

// with adds the record and the origin as their source means them. Only an imported
// export has a tagged origin: for a backup, the same text is an ID of its own.
func (i playIdentity) with(source core.ImportSource, recordID, origin string) playIdentity {
	switch source {
	case core.ImportSourcePlaybackReporting:
		i.origins = append(i.origins, newOriginRecord(originPlugin, recordID))
	case core.ImportSourceStatisticsBackup:
		if origin != "" {
			i.origins = append(i.origins, newOriginRecord(originReference, origin))
		}
		i.origins = append(i.origins, newOriginRecord(originBackup, recordID))
	case core.ImportSourceJellyfinUserData:
		i.origins = append(i.origins, newOriginRecord(originMark, core.CompactMediaID(recordID)))
	default:
		if recordID != "" {
			i.watchIDs = append(i.watchIDs, recordID)
		}
		if origin != "" {
			i.origins = append(i.origins, parseOrigin(origin))
		}
	}
	return i
}

// playedMark reports whether the play only repeats that the item was played. A watch
// with a playing time is never one, whatever its record says.
func (i playIdentity) playedMark() bool {
	return i.facts.activeSeconds == 0 && slices.ContainsFunc(i.origins, func(origin originRecord) bool {
		return origin.kind == originMark
	})
}

// origin returns the value to keep with a record that a Bloom export brought.
func (i playIdentity) origin() string {
	if len(i.origins) > 0 {
		return i.origins[0].stored()
	}
	if len(i.watchIDs) > 1 {
		return newOriginRecord(originWatch, i.watchIDs[1]).stored()
	}
	return ""
}

// identified reports whether the source record is known. Imported exports of earlier
// versions have none.
func (i playIdentity) identified() bool {
	return slices.ContainsFunc(i.origins, func(origin originRecord) bool { return origin.kind != originWatch })
}

// samePlay reports whether both are certainly one play. Anything less counts as two:
// an operator can see and correct a double count, and not a lost play.
func (i playIdentity) samePlay(other playIdentity) bool {
	return i.sharesRecord(other) ||
		i.imported && other.imported && i.identified() != other.identified() && i.facts.equal(other.facts)
}

// sharesRecord reports whether one record names both.
func (i playIdentity) sharesRecord(other playIdentity) bool {
	for _, id := range i.watchIDs {
		if slices.Contains(other.watchIDs, id) {
			return true
		}
	}
	return i.sharesOrigin(other) || i.startsAtRootOf(other) || other.startsAtRootOf(i)
}

func (i playIdentity) sharesOrigin(other playIdentity) bool {
	apart := i.facts.started.Sub(other.facts.started).Abs()
	for _, mine := range i.origins {
		for _, theirs := range other.origins {
			if !mine.sameID(theirs) {
				continue
			}
			// A second server or a new plugin can use an ID again, so the time counts too.
			if mine.kind == theirs.kind && apart == 0 ||
				(refersTo(mine, theirs) || refersTo(theirs, mine)) && apart <= maxReferenceDistance &&
					!i.facts.contradicts(other.facts) {
				return true
			}
		}
	}
	return false
}

func refersTo(reference, row originRecord) bool {
	return reference.kind == originReference && row.kind == originPlugin
}

// startsAtRootOf reports whether the play is the first watch of a longer chain.
func (i playIdentity) startsAtRootOf(other playIdentity) bool {
	return i.facts.started.Equal(other.facts.started) && slices.ContainsFunc(other.origins, func(origin originRecord) bool {
		return origin.kind == originWatch && slices.ContainsFunc(i.watchIDs, func(id string) bool {
			return origin.sameID(newOriginRecord(originWatch, id))
		})
	})
}

// importOrigin returns the origin to store with a record.
func importOrigin(source core.ImportSource, record core.ImportedWatch) string {
	if source != core.ImportSourceBloomExport {
		return record.OriginRecordID
	}
	return recordIdentity(source, record).origin()
}

// alreadyStored reports whether one of the plays of the same person and item is the
// one of the record.
func alreadyStored(source core.ImportSource, record core.ImportedWatch, plays []storedPlay) bool {
	identity := recordIdentity(source, record)
	if source == core.ImportSourceJellyfinUserData || identity.playedMark() {
		return len(plays) > 0
	}
	return slices.ContainsFunc(plays, func(play storedPlay) bool { return identity.samePlay(play.identity()) })
}

// playedMark reports whether a real watch of the same person and item replaces the play.
func (p storedPlay) playedMark() bool {
	return core.ImportSource(p.source) == core.ImportSourceJellyfinUserData || p.identity().playedMark()
}

// recordedByBloom reports whether Bloom itself recorded a play at the time of the record.
func recordedByBloom(batch core.ImportBatch, record core.ImportedWatch, plays []storedPlay) bool {
	return slices.ContainsFunc(plays, func(play storedPlay) bool {
		return play.source == "" && play.facts.started.Sub(record.StartedAt).Abs() <= batch.ResumeWindow
	})
}

// playKey finds the plays of one person and item, in each spelling of a GUID. The
// identifiers of an import and the stored ones can have any of them, so a query takes
// all: this way it still uses an index.
type playKey struct{ user, item idSpellings }

type idSpellings struct{ asGiven, compact, hyphenated, upperCompact, upperHyphenated string }

func spellingsOf(id string) idSpellings {
	spellings := idSpellings{id, id, id, id, id}
	if core.ValidMediaItemID(id) {
		spellings.compact, spellings.hyphenated = core.CompactMediaID(id), core.CanonicalMediaID(id)
		spellings.upperCompact, spellings.upperHyphenated = strings.ToUpper(spellings.compact), strings.ToUpper(spellings.hyphenated)
	}
	return spellings
}

func (s idSpellings) distinct() []string {
	all := []string{s.asGiven, s.compact, s.hyphenated, s.upperCompact, s.upperHyphenated}
	slices.Sort(all)
	return slices.Compact(all)
}

func newPlayKey(userID, itemID string) playKey {
	return playKey{user: spellingsOf(userID), item: spellingsOf(itemID)}
}

// markOrigin is the stored origin of a played mark of the item.
func (k playKey) markOrigin() string { return newOriginRecord(originMark, k.item.compact).stored() }
