package server

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

type fakeServer struct {
	stop          chan struct{}
	shutdownErr   error
	shutdownDelay time.Duration
	ctxErr        atomic.Value
}

func (f *fakeServer) ListenAndServe() error {
	<-f.stop
	return http.ErrServerClosed
}

func (f *fakeServer) Shutdown(ctx context.Context) error {
	close(f.stop)

	// simulate draining in-flight requests
	select {
	case <-time.After(f.shutdownDelay):
	case <-ctx.Done():
	}

	if err := ctx.Err(); err != nil {
		f.ctxErr.Store(err)
	}

	return f.shutdownErr
}

func TestServeGracefulShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	servers := []*fakeServer{
		{stop: make(chan struct{}), shutdownDelay: 50 * time.Millisecond},
		{stop: make(chan struct{}), shutdownDelay: 50 * time.Millisecond, shutdownErr: errors.New("ignored")},
	}

	done := make(chan error)
	go func() {
		done <- Serve(ctx, servers[0], servers[1])
	}()

	cancel()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return")
	}

	for idx, s := range servers {
		// the shutdown context must not be cancelled while servers are
		// still draining.
		assert.Nil(t, s.ctxErr.Load(), "server %d: shutdown context was cancelled early", idx)
	}
}
