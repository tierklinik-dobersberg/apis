package events

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/bufbuild/connect-go"
	eventsv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/events/v1"
	"github.com/tierklinik-dobersberg/apis/gen/go/tkd/events/v1/eventsv1connect"
	"github.com/tierklinik-dobersberg/apis/pkg/discovery"
	"github.com/tierklinik-dobersberg/apis/pkg/discovery/consuldiscover"
	"github.com/tierklinik-dobersberg/apis/pkg/discovery/wellknown"
	"golang.org/x/exp/maps"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/anypb"
)

var (
	ErrNotConnected = errors.New("not yet connected")
)

type stream = *connect.BidiStreamForClient[eventsv1.SubscribeRequest, eventsv1.Event]

type Client struct {
	lock         sync.Mutex
	eventsClient stream
	events       map[protoreflect.FullName][]chan<- *eventsv1.Event

	newSubscription chan protoreflect.FullName
	incoming        chan *eventsv1.Event
	startupComplete chan struct{}
	started         bool

	wg            sync.WaitGroup
	clientFactory ClientFactory
}

type ClientFactory func(context.Context) (eventsv1connect.EventServiceClient, error)

func DiscoveredInsecureClient(disc discovery.Discoverer) ClientFactory {
	var discErr error

	if disc == nil {
		disc, discErr = consuldiscover.NewFromEnv()
	}
	return func(ctx context.Context) (eventsv1connect.EventServiceClient, error) {
		if discErr != nil {
			return nil, discErr
		}

		return wellknown.EventService.Create(ctx, disc)
	}
}

func NewClient(ep ClientFactory) *Client {
	cli := &Client{
		events:          make(map[protoreflect.FullName][]chan<- *eventsv1.Event),
		clientFactory:   ep,
		newSubscription: make(chan protoreflect.FullName, 10),
		incoming:        make(chan *eventsv1.Event, 10),
		startupComplete: make(chan struct{}),
	}

	return cli
}

// Start connects to the event service and starts delivering events to
// subscribers. It blocks until the first connection has been established or
// ctx is cancelled.
func (cli *Client) Start(ctx context.Context) error {
	cli.lock.Lock()
	ready := cli.startupComplete
	if ready == nil || cli.started {
		cli.lock.Unlock()

		return errors.New("already started")
	}
	cli.started = true
	cli.lock.Unlock()

	cli.wg.Add(2)
	go cli.receiveLoop(ctx)
	go cli.handleMessages(ctx)

	select {
	case <-ready:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (cli *Client) SubscribeMessage(ctx context.Context, msg proto.Message) (<-chan *eventsv1.Event, error) {
	typeUrl := proto.MessageName(msg)

	return cli.Subscribe(ctx, typeUrl)
}

func (cli *Client) Subscribe(ctx context.Context, typeUrl protoreflect.FullName) (<-chan *eventsv1.Event, error) {
	result := make(chan *eventsv1.Event, 10)

	cli.lock.Lock()
	cli.events[typeUrl] = append(cli.events[typeUrl], result)
	cli.lock.Unlock()

	// if the client is not yet connected the subscription is sent as soon
	// as the connection is established.
	select {
	case cli.newSubscription <- typeUrl:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	return result, nil
}

func (cli *Client) Publish(ctx context.Context, msg proto.Message) error {
	eventsClient, err := cli.clientFactory(ctx)
	if err != nil {
		return err
	}

	pb, err := anypb.New(msg)
	if err != nil {
		return err
	}

	slog.Info("publishing event", slog.Any("typeUrl", pb.TypeUrl))

	_, err = eventsClient.Publish(ctx, connect.NewRequest(&eventsv1.Event{
		Event: pb,
	}))

	return err
}

func (cli *Client) receiveLoop(ctx context.Context) {
	defer cli.wg.Done()

	for {
		if ctx.Err() != nil {
			return
		}

		eventsClient, err := cli.clientFactory(ctx)
		if err != nil {
			slog.Error("failed to get event serivice client", slog.Any("error", err.Error()))

			if !sleepCtx(ctx, reconnectDelay) {
				return
			}

			continue
		}

		stream := eventsClient.Subscribe(ctx)

		// the stream must be visible to handleMessages before Start returns.
		cli.lock.Lock()
		cli.eventsClient = stream
		sub := maps.Keys(cli.events)
		if cli.startupComplete != nil {
			close(cli.startupComplete)
			cli.startupComplete = nil
		}
		cli.lock.Unlock()

		for _, s := range sub {
			select {
			case cli.newSubscription <- s:
			case <-ctx.Done():
				return
			}
		}

		// make sure a blocking Receive returns once ctx is cancelled. The
		// HTTP/2 transport only notices the cancellation after the request
		// body has been closed so close the request side first.
		streamDone := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				_ = stream.CloseRequest()
				_ = stream.CloseResponse()
			case <-streamDone:
			}
		}()

		for {
			msg, err := stream.Receive()
			if err != nil {
				if !errors.Is(err, io.EOF) && ctx.Err() == nil {
					slog.Error("receive side closed unexpectedly", slog.Any("error", err.Error()))
				}
				break
			}

			select {
			case cli.incoming <- msg:
			case <-ctx.Done():
				close(streamDone)
				return
			}
		}

		close(streamDone)

		cli.lock.Lock()
		cli.eventsClient = nil
		cli.lock.Unlock()

		_ = stream.CloseRequest()
		_ = stream.CloseResponse()

		if !sleepCtx(ctx, reconnectDelay) {
			return
		}
	}
}

func (cli *Client) handleMessages(ctx context.Context) {
	defer cli.wg.Done()

	for {
		select {
		case sub := <-cli.newSubscription:
			cli.lock.Lock()
			eventsCli := cli.eventsClient
			cli.lock.Unlock()

			if eventsCli == nil {
				// not connected, all subscriptions are sent again once the
				// connection is (re-)established.
				continue
			}

			err := eventsCli.Send(&eventsv1.SubscribeRequest{
				Kind: &eventsv1.SubscribeRequest_Subscribe{
					Subscribe: string(sub),
				},
			})

			if err != nil {
				slog.Error("failed to send subscription request", slog.Any("error", err.Error()), slog.Any("typeUrl", sub))
			}

		case msg := <-cli.incoming:
			if msg.GetEvent() == nil {
				slog.Warn("received event without payload")

				continue
			}

			typeUrl := trimTypeUrl(msg.GetEvent().GetTypeUrl())

			cli.lock.Lock()
			subscribers := cli.events[typeUrl]
			cli.lock.Unlock()

			if len(subscribers) == 0 {
				slog.Warn("no subscribers found for incoming message", slog.Any("typeUrl", typeUrl))
			}

			for _, ch := range subscribers {
				select {
				case ch <- proto.Clone(msg).(*eventsv1.Event):
				case <-ctx.Done():
					return
				}
			}

		case <-ctx.Done():
			return
		}
	}
}

// reconnectDelay is the time to wait before reconnecting to the event
// service.
var reconnectDelay = time.Second

// sleepCtx waits for d and reports false if ctx has been cancelled before.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func trimTypeUrl(url string) protoreflect.FullName {
	return protoreflect.FullName(strings.TrimPrefix(url, "type.googleapis.com/"))
}
