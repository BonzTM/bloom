package stats

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

type cacheKey struct {
	startUnixNano int64
	endUnixNano   int64
	server        string
	library       string
	zone          string
	kind          string
}

type cacheEntry struct {
	key       cacheKey
	value     core.StatsResult
	expiresAt time.Time
	previous  *cacheEntry
	next      *cacheEntry
}

type resultCache struct {
	mu         sync.Mutex
	clock      core.Clock
	capacity   int
	ttl        time.Duration
	entries    map[cacheKey]*cacheEntry
	generation map[string]uint64
	newest     *cacheEntry
	oldest     *cacheEntry
}

func newResultCache(clock core.Clock, capacity int, ttl time.Duration) *resultCache {
	return &resultCache{
		clock: clock, capacity: capacity, ttl: ttl,
		entries: make(map[cacheKey]*cacheEntry, capacity), generation: make(map[string]uint64),
	}
}

func resultCacheKey(query core.StatsQuery) cacheKey {
	kind := string(query.Report)
	if query.Report == core.StatsReportTitles {
		kind += ":" + string(query.TitleKind) + ":" + string(query.TitleOrder)
	}
	if query.Report == core.StatsReportUser {
		kind += fmt.Sprintf(":%s:%s", query.UserServerID, query.MediaUserID)
	}
	return cacheKey{
		startUnixNano: query.Window.Start.UnixNano(), endUnixNano: query.Window.End.UnixNano(),
		server:  query.Window.MediaServerID,
		library: query.LibraryID,
		zone:    query.Window.Zone, kind: kind,
	}
}

func (c *resultCache) get(key cacheKey) (core.StatsResult, uint64, bool) {
	if c.ttl == 0 {
		return core.StatsResult{}, 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	generation := c.generation[key.server]
	entry := c.entries[key]
	if entry == nil {
		return core.StatsResult{}, generation, false
	}
	if !c.clock.Now().Before(entry.expiresAt) {
		c.remove(entry)
		return core.StatsResult{}, generation, false
	}
	c.touch(entry)
	return cloneResult(entry.value), generation, true
}

func (c *resultCache) put(key cacheKey, value core.StatsResult, generation uint64) {
	if c.ttl == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generation[key.server] != generation {
		return
	}
	if existing := c.entries[key]; existing != nil {
		existing.value, existing.expiresAt = cloneResult(value), c.clock.Now().Add(c.ttl)
		c.touch(existing)
		return
	}
	entry := &cacheEntry{key: key, value: cloneResult(value), expiresAt: c.clock.Now().Add(c.ttl)}
	c.entries[key] = entry
	c.linkNewest(entry)
	if len(c.entries) > c.capacity {
		c.remove(c.oldest)
	}
}

func (c *resultCache) touch(entry *cacheEntry) {
	if entry == c.newest {
		return
	}
	c.detach(entry)
	c.linkNewest(entry)
}

func (c *resultCache) linkNewest(entry *cacheEntry) {
	entry.next = c.newest
	if c.newest != nil {
		c.newest.previous = entry
	} else {
		c.oldest = entry
	}
	c.newest = entry
}

func (c *resultCache) detach(entry *cacheEntry) {
	if entry.previous != nil {
		entry.previous.next = entry.next
	} else {
		c.newest = entry.next
	}
	if entry.next != nil {
		entry.next.previous = entry.previous
	} else {
		c.oldest = entry.previous
	}
}

func (c *resultCache) remove(entry *cacheEntry) {
	delete(c.entries, entry.key)
	c.detach(entry)
}

func (c *resultCache) clear(serverID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation[serverID]++
	if serverID != "" {
		c.generation[""]++
	}
	for key, entry := range c.entries {
		if key.server == serverID || key.server == "" {
			c.remove(entry)
		}
	}
}

func cloneResult(value core.StatsResult) core.StatsResult {
	value.Titles = append([]core.StatsTitle(nil), value.Titles...)
	value.Users = append([]core.StatsUser(nil), value.Users...)
	value.Libraries = append([]core.StatsLibrary(nil), value.Libraries...)
	value.Clients = append([]core.StatsBreakdown(nil), value.Clients...)
	value.Devices = append([]core.StatsBreakdown(nil), value.Devices...)
	value.PlayMethods = append([]core.StatsBreakdown(nil), value.PlayMethods...)
	value.Daily = append([]core.StatsDailyBucket(nil), value.Daily...)
	value.Weekdays = append([]core.StatsWeekdayBucket(nil), value.Weekdays...)
	value.Hours = append([]core.StatsHourBucket(nil), value.Hours...)
	value.TranscodeReasons = append([]core.StatsBreakdown(nil), value.TranscodeReasons...)
	value.Concurrency = append([]core.StatsConcurrencyBucket(nil), value.Concurrency...)
	value.Watches = clonePlaybackWatches(value.Watches)
	return value
}

func clonePlaybackWatches(values []core.PlaybackWatch) []core.PlaybackWatch {
	result := append([]core.PlaybackWatch(nil), values...)
	for index := range result {
		result[index].Runtime = cloneCacheDuration(result[index].Runtime)
		if result[index].Stream == nil {
			continue
		}
		stream := *result[index].Stream
		stream.IsVideoDirect = cloneCacheBool(stream.IsVideoDirect)
		stream.IsAudioDirect = cloneCacheBool(stream.IsAudioDirect)
		stream.TranscodeReasons = slices.Clone(stream.TranscodeReasons)
		result[index].Stream = &stream
	}
	return result
}

func cloneCacheDuration(value *time.Duration) *time.Duration {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneCacheBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
