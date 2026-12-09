package events

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/bufbuild/connect-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	commonv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/common/v1"
	eventsv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/events/v1"
	"github.com/tierklinik-dobersberg/apis/gen/go/tkd/events/v1/eventsv1connect"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/emptypb"
)

type fakeEventService struct {
	eventsv1connect.UnimplementedEventServiceHandler

	mu         sync.Mutex
	subscribed map[string]bool
	subscribe  chan string
	send       chan *eventsv1.Event

	publishCalls int
	publishErr   func(call int) error
}

func newFakeEventService() *fakeEventService {
	return &fakeEventService{
		subscribed: map[string]bool{},
		subscribe:  make(chan string, 100),
		send:       make(chan *eventsv1.Event, 100),
	}
}

func (f *fakeEventService) Subscribe(ctx context.Context, stream *connect.BidiStream[eventsv1.SubscribeRequest, eventsv1.Event]) error {
	go func() {
		for {
			req, err := stream.Receive()
			if err != nil {
				return
			}

			f.mu.Lock()
			f.subscribed[req.GetSubscribe()] = true
			f.mu.Unlock()

			f.subscribe <- req.GetSubscribe()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case evt := <-f.send:
			if err := stream.Send(evt); err != nil {
				return err
			}
		}
	}
}

func (f *fakeEventService) Publish(ctx context.Context, req *connect.Request[eventsv1.Event]) (*connect.Response[emptypb.Empty], error) {
	f.mu.Lock()
	f.publishCalls++
	call := f.publishCalls
	f.mu.Unlock()

	if f.publishErr != nil {
		if err := f.publishErr(call); err != nil {
			return nil, err
		}
	}

	return connect.NewResponse(&emptypb.Empty{}), nil
}

func startFakeServer(t *testing.T, svc *fakeEventService) eventsv1connect.EventServiceClient {
	t.Helper()

	mux := http.NewServeMux()
	mux.Handle(eventsv1connect.NewEventServiceHandler(svc))

	srv := httptest.NewUnstartedServer(mux)
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)

	return eventsv1connect.NewEventServiceClient(srv.Client(), srv.URL)
}

func waitFor[T any](t *testing.T, ch <-chan T) T {
	t.Helper()

	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timeout")
	}

	var zero T
	return zero
}

func TestClientSubscribeBeforeStart(t *testing.T) {
	svc := newFakeEventService()
	evCli := startFakeServer(t, svc)

	cli := NewClient(func(context.Context) (eventsv1connect.EventServiceClient, error) {
		return evCli, nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// subscriptions queued before Start must not cause a nil stream panic.
	ch, err := cli.SubscribeMessage(ctx, &commonv1.View{})
	require.NoError(t, err)

	require.NoError(t, cli.Start(ctx))
	assert.Equal(t, "tkd.common.v1.View", waitFor(t, svc.subscribe))

	evt, err := anypb.New(&commonv1.View{Prune: true})
	require.NoError(t, err)

	// events without payload are ignored.
	svc.send <- &eventsv1.Event{}
	svc.send <- &eventsv1.Event{Event: evt}

	got := waitFor(t, ch)
	var view commonv1.View
	require.NoError(t, got.Event.UnmarshalTo(&view))
	assert.True(t, view.Prune)

	// starting twice is an error
	assert.Error(t, cli.Start(ctx))

	// slow subscribers must not prevent the client from shutting down.
	for range 20 {
		svc.send <- &eventsv1.Event{Event: evt}
	}
	time.Sleep(100 * time.Millisecond)

	cancel()

	done := make(chan struct{})
	go func() {
		cli.wg.Wait()
		close(done)
	}()
	waitFor(t, done)
}

func TestClientStartRespectsContext(t *testing.T) {
	prev := reconnectDelay
	reconnectDelay = 10 * time.Millisecond
	t.Cleanup(func() { reconnectDelay = prev })

	cli := NewClient(func(context.Context) (eventsv1connect.EventServiceClient, error) {
		return nil, errors.New("unavailable")
	})

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	errCh := make(chan error, 1)
	go func() { errCh <- cli.Start(ctx) }()

	err := waitFor(t, errCh)
	assert.ErrorIs(t, err, context.DeadlineExceeded)

	done := make(chan struct{})
	go func() {
		cli.wg.Wait()
		close(done)
	}()
	waitFor(t, done)
}

func TestPublishToRetries(t *testing.T) {
	prevInitial, prevMax := publishInitialBackoff, publishMaxBackoff
	publishInitialBackoff, publishMaxBackoff = time.Millisecond, 2*time.Millisecond
	t.Cleanup(func() { publishInitialBackoff, publishMaxBackoff = prevInitial, prevMax })

	t.Run("transient errors are retried", func(t *testing.T) {
		svc := newFakeEventService()
		svc.publishErr = func(call int) error {
			if call < 3 {
				return connect.NewError(connect.CodeUnavailable, errors.New("try again"))
			}
			return nil
		}

		require.NoError(t, PublishTo(context.Background(), startFakeServer(t, svc), &commonv1.View{}, false))
		assert.Equal(t, 3, svc.publishCalls)
	})

	t.Run("permanent errors are not retried", func(t *testing.T) {
		svc := newFakeEventService()
		svc.publishErr = func(int) error {
			return connect.NewError(connect.CodePermissionDenied, errors.New("nope"))
		}

		err := PublishTo(context.Background(), startFakeServer(t, svc), &commonv1.View{}, false)
		assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
		assert.Equal(t, 1, svc.publishCalls)
	})

	t.Run("gives up after max retries", func(t *testing.T) {
		svc := newFakeEventService()
		svc.publishErr = func(int) error {
			return connect.NewError(connect.CodeUnavailable, errors.New("down"))
		}

		err := PublishTo(context.Background(), startFakeServer(t, svc), &commonv1.View{}, false)
		assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		assert.Equal(t, publishMaxRetries+1, svc.publishCalls)
	})
}

