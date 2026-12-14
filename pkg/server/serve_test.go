package server

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/http2"
)

func TestCreatePassesOptions(t *testing.T) {
	called := false

	srv := Create(":0", http.NotFoundHandler(), func(s *http.Server) error {
		called = true
		return nil
	})

	require.NotNil(t, srv)
	assert.True(t, called, "Create must apply the provided options")
}

func http1Client() *http.Client {
	return &http.Client{Transport: &http.Transport{}}
}

// h2cClient talks cleartext HTTP/2 with prior knowledge, like the connect
// clients of the services do.
func h2cClient() *http.Client {
	return &http.Client{Transport: &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
}

type result struct {
	body  string
	proto int
	err   error
}

func get(client *http.Client, url string) result {
	res, err := client.Get(url)
	if err != nil {
		return result{err: err}
	}
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	return result{body: string(body), proto: res.ProtoMajor, err: err}
}

// startServe runs ServeWithOptions in the background and returns a function
// to wait for it to return.
func startServe(t *testing.T, ctx context.Context, opts ServeOptions, servers ...*Server) func() (error, time.Duration) {
	t.Helper()

	done := make(chan error, 1)
	go func() { done <- ServeWithOptions(ctx, opts, servers...) }()

	for _, srv := range servers {
		select {
		case <-srv.Listening():
		case <-time.After(5 * time.Second):
			t.Fatal("server did not start listening")
		}
	}

	return func() (error, time.Duration) {
		start := time.Now()
		select {
		case err := <-done:
			return err, time.Since(start)
		case <-time.After(10 * time.Second):
			t.Fatal("Serve did not return")
			return nil, 0
		}
	}
}

func TestShutdownWaitsForInFlightRequests(t *testing.T) {
	clients := map[string]struct {
		client *http.Client
		proto  int
	}{
		"HTTP/1.1": {http1Client(), 1},
		"h2c":      {h2cClient(), 2},
	}

	for name, tc := range clients {
		t.Run(name, func(t *testing.T) {
			started := make(chan struct{})
			srv, err := CreateWithOptions("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(started)
				time.Sleep(500 * time.Millisecond)

				// the request context must not be cancelled by the shutdown
				if err := r.Context().Err(); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}

				_, _ = w.Write([]byte("done"))
			}), WithBaseContext(context.Background()))
			require.NoError(t, err)

			ctx, cancel := context.WithCancel(context.Background())
			wait := startServe(t, ctx, ServeOptions{}, srv)

			res := make(chan result, 1)
			go func() { res <- get(tc.client, "http://"+srv.ListenAddr()) }()

			<-started
			cancel() // e.g. SIGTERM

			err, _ = wait()
			require.NoError(t, err)

			// Serve only returned after the in-flight request completed
			select {
			case r := <-res:
				require.NoError(t, r.err)
				require.Equal(t, "done", r.body)
				require.Equal(t, tc.proto, r.proto)
			default:
				t.Fatal("Serve returned before the in-flight request completed")
			}

			// new connections are refused
			_, err = net.DialTimeout("tcp", srv.ListenAddr(), time.Second)
			require.Error(t, err)
		})
	}
}

func TestRequestContextsAreNotCancelledOnShutdown(t *testing.T) {
	// a base context derived from the context that triggers the shutdown
	ctx, cancel := context.WithCancel(context.Background())

	started := make(chan struct{})
	srv, err := CreateWithOptions("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			http.Error(w, "cancelled", http.StatusInternalServerError)
		case <-time.After(300 * time.Millisecond):
			_, _ = w.Write([]byte("done"))
		}
	}), WithBaseContext(ctx))
	require.NoError(t, err)

	wait := startServe(t, ctx, ServeOptions{}, srv)

	res := make(chan result, 1)
	go func() { res <- get(http1Client(), "http://"+srv.ListenAddr()) }()

	<-started
	cancel()

	err, _ = wait()
	require.NoError(t, err)

	r := <-res
	require.NoError(t, r.err)
	require.Equal(t, "done", r.body)
}

func TestShutdownSendsGoAwayToH2CConnections(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 10)

	srv, err := CreateWithOptions("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		if r.URL.Path == "/slow" {
			<-release
		}
		_, _ = w.Write([]byte("ok"))
	}))
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	wait := startServe(t, ctx, ServeOptions{}, srv)

	client := h2cClient()
	base := "http://" + srv.ListenAddr()

	// keep the connection busy so the server waits for it
	slow := make(chan result, 1)
	go func() { slow <- get(client, base+"/slow") }()
	<-started

	cancel()

	// After GOAWAY the client must not send new requests on the existing
	// connection (and dialing a new one fails since the listener is closed).
	require.Eventually(t, func() bool {
		return get(client, base+"/fast").err != nil
	}, 5*time.Second, 50*time.Millisecond)

	close(release)
	require.NoError(t, (<-slow).err)

	err, _ = wait()
	require.NoError(t, err)
}

func TestShutdownTimeoutClosesConnections(t *testing.T) {
	block := make(chan struct{})
	defer close(block)

	started := make(chan struct{})
	srv, err := CreateWithOptions("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	wait := startServe(t, ctx, ServeOptions{ShutdownTimeout: 300 * time.Millisecond}, srv)

	res := make(chan result, 1)
	go func() { res <- get(http1Client(), "http://"+srv.ListenAddr()) }()
	<-started

	cancel()

	err, took := wait()
	require.NoError(t, err)
	require.Less(t, took, 2*time.Second, "Serve must not wait longer than the shutdown timeout")

	// the hanging request has been aborted
	select {
	case r := <-res:
		require.Error(t, r.err)
	case <-time.After(2 * time.Second):
		t.Fatal("the hanging request was not aborted")
	}
}

func TestBeforeShutdownRunsBeforeServersStop(t *testing.T) {
	srv, err := CreateWithOptions("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	require.NoError(t, err)

	var (
		called            atomic.Bool
		servingDuringHook atomic.Bool
	)

	ctx, cancel := context.WithCancel(context.Background())
	wait := startServe(t, ctx, ServeOptions{
		BeforeShutdown: func(ctx context.Context) {
			called.Store(true)

			// e.g. deregistering from the service catalog: the servers
			// must still accept requests at this point.
			servingDuringHook.Store(get(http1Client(), "http://"+srv.ListenAddr()).err == nil)

			_, hasDeadline := ctx.Deadline()
			assert.True(t, hasDeadline, "BeforeShutdown must get a context with a deadline")
		},
	}, srv)

	cancel()

	err, _ = wait()
	require.NoError(t, err)
	require.True(t, called.Load())
	require.True(t, servingDuringHook.Load())
}

func TestServeReportsListenErrors(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()

	first, err := CreateWithOptions("127.0.0.1:0", http.NotFoundHandler())
	require.NoError(t, err)

	// the address is already in use
	second, err := CreateWithOptions(l.Addr().String(), http.NotFoundHandler())
	require.NoError(t, err)

	beforeShutdown := make(chan struct{})

	done := make(chan error, 1)
	go func() {
		done <- ServeWithOptions(context.Background(), ServeOptions{
			BeforeShutdown: func(context.Context) { close(beforeShutdown) },
		}, first, second)
	}()

	select {
	case err := <-done:
		require.ErrorContains(t, err, l.Addr().String())
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return")
	}

	// e.g. deregistration also happens if serving failed
	select {
	case <-beforeShutdown:
	default:
		t.Fatal("BeforeShutdown was not called")
	}
}
