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
	serving, stopped := make(chan struct{}), make(chan error, 1)
	startRuntimeWorkers(
		gctx, g, serving, stopped, listener, srv, oidcProvider, playbackManager, workers,
		media, pool, tp, logger, grace, listenerReady,
	)
	<-serving
	listenerOwned = false
	if err := waitUntilEnded(gctx, g, stopped, logger); err != nil {
		return true, fmt.Errorf("run: %w", err)
	}
	logger.Info("stopped")
	return true, nil
}

// endLimit is the time for the last goroutines after the shutdown, which has waited for the
// workers already.
const endLimit = time.Second

// waitUntilEnded returns when everything has ended, or soon after the shutdown. A worker that
// ignores the end of its context must not keep the process alive.
func waitUntilEnded(ctx context.Context, g *errgroup.Group, stopped <-chan error, logger *slog.Logger) error {
	ended := make(chan error, 1)
	go func() { ended <- g.Wait() }()
	var shutdownErr error
	select {
	case err := <-ended:
		return err
	case shutdownErr = <-stopped:
	}
	select {
	case err := <-ended:
		return err
	case <-time.After(endLimit):
		// The cause is the signal, or the failure of another worker that began the stop.
		logger.Error("workers did not end in time", "error", shutdownErr, "cause", context.Cause(ctx))
		return errors.Join(errors.New("workers did not end in time"), shutdownErr)
	}
}

func startRuntimeWorkers(
	ctx context.Context, g *errgroup.Group, serving chan struct{}, stopped chan<- error, listener net.Listener,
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
		err := shutdown(srv, oidcProvider, playbackManager, &working, media, pool, tp, logger, grace)
		stopped <- err
		return err
	})
	for _, worker := range workers {
		g.Go(func() error {
			defer working.Done()
			<-serving
			return worker.named(worker.run(ctx))
		})
	}
}
