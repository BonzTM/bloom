package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	httpapi "github.com/BonzTM/bloom/internal/api/http"
)

// serve runs the listener and the shutdown supervisor under one errgroup bound
// to the root context: if either returns, the other observes the cancellation.
func serve(
	ctx context.Context,
	srv *httpapi.Server,
	oidcProvider oidcLifecycle,
	playbackManager playbackLifecycle,
	workers []worker,
	media mediaConnectionCloser,
	pool *sql.DB,
	tp tracerLifecycle,
	logger *slog.Logger,
	grace time.Duration,
	listenerReady func(net.Addr),
	listen func(context.Context, string, string) (net.Listener, error),
) (bool, error) {
	listener, err := listen(ctx, "tcp", srv.Addr())
	if err != nil {
		return false, fmt.Errorf("listen HTTP: %w", err)
	}
	listenerOwned := true
	defer func() {
		if listenerOwned {
			_ = listener.Close()
		}
	}()
	g, gctx := errgroup.WithContext(ctx)
	serving := make(chan struct{})
	startRuntimeWorkers(
		gctx, g, serving, listener, srv, oidcProvider, playbackManager, workers,
		media, pool, tp, logger, grace, listenerReady,
	)
	<-serving
	listenerOwned = false
	if err := g.Wait(); err != nil {
		return true, fmt.Errorf("run: %w", err)
	}
	logger.Info("stopped")
	return true, nil
}

func startRuntimeWorkers(
	ctx context.Context, g *errgroup.Group, serving chan struct{}, listener net.Listener,
	srv *httpapi.Server, oidcProvider oidcLifecycle, playbackManager playbackLifecycle,
	workers []worker,
	media mediaConnectionCloser, pool *sql.DB,
	tp tracerLifecycle, logger *slog.Logger, grace time.Duration, listenerReady func(net.Addr),
) {
	var working sync.WaitGroup
	working.Add(len(workers))
	g.Go(func() error {
		srv.SetReady(true)
		logger.Info("http listening", "addr", listener.Addr().String())
		if listenerReady != nil {
			listenerReady(listener.Addr())
		}
		close(serving)
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http serve: %w", err)
		}
		return nil
	})
	g.Go(func() error {
		<-ctx.Done()
		return shutdown(srv, oidcProvider, playbackManager, &working, media, pool, tp, logger, grace)
	})
	for _, worker := range workers {
		g.Go(func() error {
			defer working.Done()
			<-serving
			return worker.named(worker.run(ctx))
		})
	}
}
