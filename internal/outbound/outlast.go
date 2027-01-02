package outbound

import (
	"context"
	"time"
)

// Outlast returns a context that ends after limit, and not together with ctx: it then has
// afterStop left.
func Outlast(ctx context.Context, limit, afterStop time.Duration) (context.Context, context.CancelFunc) {
	longer, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
	forget := context.AfterFunc(ctx, func() {
		select {
		case <-time.After(afterStop):
			cancel()
		case <-longer.Done():
		}
	})
	return longer, func() {
		forget()
		cancel()
	}
}
