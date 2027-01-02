package harness

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Docker Hub sometimes answers 502 in the middle of a download.
func TestFetchImageTriesAgain(t *testing.T) {
	t.Parallel()
	badGateway := errors.New("502 Bad Gateway")
	for name, test := range map[string]struct {
		present  bool
		failures int
		pulls    int
		want     error
	}{
		"the image is there":    {present: true},
		"the first try works":   {pulls: 1},
		"two failures":          {failures: 2, pulls: 3},
		"Docker Hub stays away": {failures: 99, pulls: 4, want: badGateway},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pulls := 0
			err := fetchImage(t.Context(), func(_ context.Context, _ time.Duration, arguments ...string) (string, error) {
				if arguments[0] == "image" {
					if test.present {
						return "", nil
					}
					return "", errors.New("no such image")
				}
				pulls++
				if pulls <= test.failures {
					return "", badGateway
				}
				return "", nil
			}, make([]time.Duration, len(imagePauses)))
			if !errors.Is(err, test.want) || pulls != test.pulls {
				t.Errorf("%d downloads and %v, want %d and %v", pulls, err, test.pulls, test.want)
			}
		})
	}
}

// Somebody interrupts the run while it waits for the next try.
func TestFetchImageEndsWithTheRun(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	err := fetchImage(ctx, func(context.Context, time.Duration, ...string) (string, error) {
		cancel()
		return "", errors.New("502 Bad Gateway")
	}, []time.Duration{time.Hour})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
}
