package harness

import (
	"context"
	"fmt"
	"os"
	"time"
)

// imagePauses are the waits between the tries to fetch the image. The last try has none.
var imagePauses = []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second}

// FetchImage fetches the PostgreSQL image when this computer does not have it. Call it once
// before the checks: they start many databases at the same time, and each would fetch the
// image by itself, without a second try.
func FetchImage(ctx context.Context) error { return fetchImage(ctx, docker, imagePauses) }

type dockerCommand func(ctx context.Context, limit time.Duration, arguments ...string) (string, error)

func fetchImage(ctx context.Context, docker dockerCommand, pauses []time.Duration) error {
	if _, err := docker(ctx, 10*time.Second, "image", "inspect", postgresImage); err == nil {
		return nil
	}
	for try := 0; ; try++ {
		_, err := docker(ctx, 2*time.Minute, "pull", "-q", postgresImage)
		if err == nil {
			return nil
		}
		if try == len(pauses) {
			return fmt.Errorf("fetch %s: %w", postgresImage, err)
		}
		fmt.Fprintf(os.Stderr, "verify-workers: try %d to fetch %s: %v; the next one is in %s\n", try+1, postgresImage, err, pauses[try])
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pauses[try]):
		}
	}
}
