package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	servertiming "github.com/mitchellh/go-server-timing"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
	"golang.org/x/sync/errgroup"
)

// CreateOption can be used to customize the server returned by Create.
type CreateOption func(srv *http.Server) error

// Create creates a new http.Server that uses h2c to support cleartext HTTP/2.
//
// Deprecated: use CreateWithOptions instead.
func Create(addr string, handler http.Handler, opts ...CreateOption) *http.Server {
	srv, err := CreateWithOptions(addr, handler, opts...)
	if err != nil {
		panic(fmt.Sprintf("failed to create server: %s", err))
	}

	return srv
}

// Create creates a new http.Server that uses h2c to support cleartext HTTP/2 and supports server
// customization using CreateOption's.
func CreateWithOptions(addr string, handler http.Handler, opts ...CreateOption) (*http.Server, error) {
	handler = servertiming.Middleware(handler, nil)

	srv := &http.Server{
		Addr:    addr,
		Handler: handler, // h2c.NewHandler(handler, &http2.Server{}),
	}

	for _, opt := range opts {
		if err := opt(srv); err != nil {
			return nil, fmt.Errorf("create option: %w", err)
		}
	}

	// finally, apply h2c middleware
	srv.Handler = h2c.NewHandler(srv.Handler, &http2.Server{})

	return srv, nil
}

type ServeAndShutdown interface {
	ListenAndServe() error
	Shutdown(context.Context) error
}

func Serve(ctx context.Context, servers ...ServeAndShutdown) error {
	errgrp, ctx := errgroup.WithContext(ctx)

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)

		<-ctx.Done()

		timeOutCtx, cancel := context.WithTimeout(
			context.WithoutCancel(ctx),
			time.Minute,
		)
		defer cancel()

		// shutdown all servers in parallel and wait for them to finish
		// before the timeout context is cancelled.
		var wg sync.WaitGroup
		for _, s := range servers {
			wg.Go(func() {
				if err := s.Shutdown(timeOutCtx); err != nil {
					slog.ErrorContext(timeOutCtx, "failed to gracefully shutdown server", "error", err)
				}
			})
		}
		wg.Wait()
	}()

	for idx := range servers {
		s := servers[idx]

		errgrp.Go(func() error {
			err := s.ListenAndServe()
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}

			return nil
		})
	}

	err := errgrp.Wait()

	// ListenAndServe returns as soon as Shutdown is called so wait for the
	// graceful shutdown to complete. If all servers exited on their own,
	// the errgroup context is already cancelled so this does not block.
	<-shutdownDone

	return err
}
