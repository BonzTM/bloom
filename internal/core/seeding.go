package core

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// Seeding is how long a torrent is seeded, and how much of its size it gave to others: what a
// site asks for, or what a torrent has. Zero means nothing.
type Seeding struct {
	Time time.Duration
	// Percent is the ratio in hundredths, so that 150 is a ratio of 1.5.
	Percent int
}

const (
	// maxSeedingTime and maxSeedingPercent are beyond every real rule. A larger number is a mistake
	// of the site.
	maxSeedingTime    = 10 * 365 * 24 * time.Hour
	maxSeedingPercent = 100_000
)

// SeedingWish reads what a site says: the seconds, and the ratio. What is no such number counts
// as nothing. Parts of a minute and of a hundredth are rounded up, so that nobody stops too soon.
func SeedingWish(seconds, ratio string) Seeding {
	minutes := math.Ceil(positive(seconds) / 60)
	percent := math.Ceil(positive(ratio)*100 - 1e-6) // 1.1 is a little more than 110 in binary.
	var wish Seeding
	if minutes <= maxSeedingTime.Minutes() {
		wish.Time = time.Duration(minutes) * time.Minute
	}
	if percent <= maxSeedingPercent {
		wish.Percent = int(percent)
	}
	return wish
}

// SeedingDone is what a client says about a torrent, rounded down.
func SeedingDone(seconds int64, ratio float64) Seeding {
	done := Seeding{Time: time.Duration(min(max(seconds, 0), int64(maxSeedingTime/time.Second))) * time.Second}
	if ratio > 0 { // Also not for NaN.
		done.Percent = int(min(ratio*100+1e-6, maxSeedingPercent))
	}
	return done
}

func positive(text string) float64 {
	number, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil || math.IsNaN(number) || number < 0 {
		return 0
	}
	return number
}
