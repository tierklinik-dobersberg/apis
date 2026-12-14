package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	servertiming "github.com/mitchellh/go-server-timing"
	"github.com/tierklinik-dobersberg/apis/pkg/log"
)

// DefaultShutdownTimeout is the time in-flight requests have to complete
// during a graceful shutdown. It's well below the time container runtimes
// wait before killing the process (10 seconds for docker by default).
const DefaultShutdownTimeout = 5 * time.Second

// CreateOption can be used to customize the server returned by Create.
type CreateOption func(srv *http.Server) error

// Server is an HTTP server supporting HTTP/1.1 and cleartext HTTP/2 (h2c with
// prior knowledge, as used by connect clients) that can be shut down
// gracefully.
//
// Use Serve to run it.
type Server struct {
	*http.Server

	inflight atomic.Int64

	listening  chan struct{}
	listenAddr string
}

// Create creates a new Server that supports cleartext HTTP/2.
//
// Deprecated: use CreateWithOptions instead.
func Create(addr string, handler http.Handler, opts ...CreateOption) *Server {
	srv, err := CreateWithOptions(addr, handler, opts...)
	if err != nil {
		panic(fmt.Sprintf("failed to create server: %s", err))
	}

	return srv
}

// CreateWithOptions creates a new Server that supports cleartext HTTP/2 and
// server customization using CreateOption's.
//
// Cleartext HTTP/2 uses the native support of net/http (prior knowledge, the
// HTTP/1.1 "Upgrade: h2c" mechanism is not supported). Unlike the deprecated
// h2c handler from golang.org/x/net, which hijacks connections, these
// connections are managed by the http.Server so Shutdown sends GOAWAY to
// HTTP/2 clients and waits for their in-flight requests.
func CreateWithOptions(addr string, handler http.Handler, opts ...CreateOption) (*Server, error) {
	srv := &Server{
		Server: &http.Server{
			Addr:    addr,
			Handler: servertiming.Middleware(handler, nil),
		},
		listening: make(chan struct{}),
	}

	for _, opt := range opts {
		if err := opt(srv.Server); err != nil {
			return nil, fmt.Errorf("create option: %w", err)
		}
	}

	if srv.Protocols == nil {
		srv.Protocols = new(http.Protocols)
		srv.Protocols.SetHTTP1(true)
	}
	srv.Protocols.SetUnencryptedHTTP2(true)

	// count in-flight requests so the shutdown can wait for them
	srv.Handler = srv.track(srv.Handler)

	return srv, nil
}

func (srv *Server) track(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.inflight.Add(1)
		defer srv.inflight.Add(-1)

		next.ServeHTTP(w, r)
	})
}

// Listening is closed once the server is listening.
func (srv *Server) Listening() <-chan struct{} {
	return srv.listening
}

// ListenAddr returns the address the server is listening on. It's only valid
// after Listening is closed and differs from Addr if the port is 0.
func (srv *Server) ListenAddr() string {
	return srv.listenAddr
}

// InFlight returns the number of requests being handled.
func (srv *Server) InFlight() int64 {
	return srv.inflight.Load()
}

// shutdown stops accepting new connections and requests and waits until all
// in-flight requests are done or ctx is done. In the latter case all
// remaining connections are closed.
func (srv *Server) shutdown(ctx context.Context) error {
	// Closes the listeners and idle connections, sends GOAWAY to HTTP/2
	// connections and waits for active connections.
	err := srv.Server.Shutdown(ctx)

	// Make sure no request is still being handled.
	if err == nil {
		err = waitUntil(ctx, func() bool { return srv.InFlight() == 0 })
	}

	if err != nil {
		log.L(ctx).Warn("graceful shutdown timed out, closing remaining connections", "addr", srv.Addr, "inflight", srv.InFlight())

		if closeErr := srv.Server.Close(); closeErr != nil {
			return errors.Join(err, closeErr)
		}

		return err
	}

	return nil
}

func waitUntil(ctx context.Context, cond func() bool) error {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	for !cond() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}

	return nil
}

// ServeOptions configures ServeWithOptions.
type ServeOptions struct {
	// ShutdownTimeout is the time in-flight requests (and BeforeShutdown) have
	// to complete during the shutdown. Defaults to DefaultShutdownTimeout.
	ShutdownTimeout time.Duration

	// BeforeShutdown is called once the shutdown starts, before the servers
	// stop accepting requests. Use it to deregister from the service catalog
	// (see discovery.Registration.Deregister) so other services stop sending
	// requests to this instance while it's draining.
	BeforeShutdown func(ctx context.Context)
}

// Serve runs all servers until ctx is cancelled (e.g. using
// signal.NotifyContext) or one of them fails to serve, and shuts them down
// gracefully afterwards. See ServeWithOptions.
func Serve(ctx context.Context, servers ...*Server) error {
	return ServeWithOptions(ctx, ServeOptions{}, servers...)
}

// ServeWithOptions runs all servers until ctx is cancelled (e.g. using
// signal.NotifyContext) or one of them fails to serve. Afterwards
// opts.BeforeShutdown is called and all servers are shut down gracefully:
// in-flight requests get up to opts.ShutdownTimeout to complete before
// remaining connections are closed.
//
// Request contexts are not cancelled when the shutdown starts, even if a
// server's BaseContext is derived from ctx, so in-flight requests can
// complete.
//
// ServeWithOptions returns after all servers have been shut down. It returns
// an error if a server failed to serve (e.g. the address is already in use).
func ServeWithOptions(ctx context.Context, opts ServeOptions, servers ...*Server) error {
	if opts.ShutdownTimeout <= 0 {
		opts.ShutdownTimeout = DefaultShutdownTimeout
	}

	logger := log.L(ctx)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		serveWg  sync.WaitGroup
		serveErr = make(chan error, len(servers))
	)

	for _, srv := range servers {
		detachBaseContext(srv.Server)

		// Listen first so an error (e.g. address in use) is reported
		// before reporting the server as running.
		l, err := net.Listen("tcp", srv.Addr)
		if err != nil {
			serveErr <- fmt.Errorf("%s: %w", srv.Addr, err)
			cancel()

			break
		}

		srv.listenAddr = l.Addr().String()
		close(srv.listening)

		serveWg.Add(1)
		go func() {
			defer serveWg.Done()

			if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
				serveErr <- fmt.Errorf("%s: %w", srv.Addr, err)
				cancel()
			}
		}()

		logger.Info("server started", "addr", srv.listenAddr)
	}

	<-runCtx.Done()

	logger.Info("shutting down servers", "timeout", opts.ShutdownTimeout)

	shutdownCtx, cancelShutdown := context.WithTimeout(log.WithLogger(context.Background(), logger), opts.ShutdownTimeout)
	defer cancelShutdown()

	if opts.BeforeShutdown != nil {
		opts.BeforeShutdown(shutdownCtx)
	}

	var shutdownWg sync.WaitGroup
	for _, srv := range servers {
		shutdownWg.Add(1)
		go func() {
			defer shutdownWg.Done()

			if err := srv.shutdown(shutdownCtx); err != nil {
				logger.Error("failed to shut down server gracefully", "addr", srv.Addr, "error", err)
			}
		}()
	}

	shutdownWg.Wait()
	serveWg.Wait()

	close(serveErr)

	var errs []error
	for err := range serveErr {
		errs = append(errs, err)
	}

	if len(errs) == 0 {
		logger.Info("servers shut down")
	}

	return errors.Join(errs...)
}

// detachBaseContext makes sure request contexts are not cancelled when the
// context the base context is derived from is cancelled (e.g. on SIGTERM).
func detachBaseContext(srv *http.Server) {
	base := srv.BaseContext

	srv.BaseContext = func(l net.Listener) context.Context {
		if base == nil {
			return context.Background()
		}

		return context.WithoutCancel(base(l))
	}
}
