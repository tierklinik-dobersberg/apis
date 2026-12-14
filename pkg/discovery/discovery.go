package discovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"
)

const (
	MetaKeyTransport = "transport"
	MetaKeyHTTPPath  = "http:path"
)

const (
	TransportHTTP              = "http" // default if unset
	TransportH2C               = "h2c"
	TransportHTTPS             = "https"
	TransportHTTPSWithInsecure = "https+insecure"
)

type ServiceInstance struct {
	// Name is the name of the service
	Name string

	// Instance is a unique instance id used to differentiate between
	// multiple instances of the same service
	Instance string

	// Meta may hold additional service metadata.
	Meta map[string]string

	// Address its the address at which the service can be reached.
	Address string
}

type Discoverer interface {
	// Register registers a new service instance at the service registry.
	Register(ctx context.Context, instance ServiceInstance) error

	// Deregister removes a service instance registration from the service
	// registry.
	Deregister(ctx context.Context, instance ServiceInstance) error

	// MarkHealth marks a service instance as healthy.
	// Discoverer implementations should ensure a service is marked as unhealthy if
	// MarkHealthy is not called within 10 seconds.
	MarkHealthy(ctx context.Context, instance ServiceInstance) error

	// Discover
	Discover(ctx context.Context, name string) ([]ServiceInstance, error)
}

// healthInterval is the interval at which registered service instances are
// marked as healthy (see Discoverer.MarkHealthy).
const healthInterval = 5 * time.Second

// Registration is a set of service instances registered at a service catalog
// using Register.
type Registration struct {
	discoverer Discoverer
	instances  []ServiceInstance

	stop chan struct{}
	done chan struct{}

	deregisterOnce sync.Once
	deregisterErr  error
}

// Register registers one or more service instances using discoverer and marks
// them as healthy every 5 seconds until Deregister is called on the returned
// Registration.
//
// The instance address must be in the format <host>:<port>. If the host is
// empty, the hostname is used. If the instance ID is empty, it's set to the
// hostname. Both changes are applied to the passed instances.
//
// Call Deregister before the process exits, e.g. using
// server.ServeOptions.BeforeShutdown, so the instances are removed from the
// catalog right away instead of being marked as unhealthy after a while.
func Register(ctx context.Context, discoverer Discoverer, instances ...*ServiceInstance) (*Registration, error) {
	hostname, err := os.Hostname()
	if err != nil {
		return nil, fmt.Errorf("failed to get hostname: %w", err)
	}

	reg := &Registration{
		discoverer: discoverer,
		stop:       make(chan struct{}),
		done:       make(chan struct{}),
	}

	for _, instance := range instances {
		host, port, err := net.SplitHostPort(instance.Address)
		if err != nil {
			reg.deregisterAll(ctx)
			return nil, fmt.Errorf("%s: expected ServiceInstance.Address to be <host>:<port>: %w", instance.Instance, err)
		}

		if host == "" {
			host = hostname
		}

		// Ensure there's a valid instance-ID
		if instance.Instance == "" {
			instance.Instance = hostname
		}

		instance.Address = net.JoinHostPort(host, port)

		if err := discoverer.Register(ctx, *instance); err != nil {
			reg.deregisterAll(ctx)
			return nil, fmt.Errorf("%s: failed to register service instance: %w", instance.Instance, err)
		}

		reg.instances = append(reg.instances, *instance)
	}

	go reg.markHealthy()

	return reg, nil
}

func (reg *Registration) markHealthy() {
	defer close(reg.done)

	ticker := time.NewTicker(healthInterval)
	defer ticker.Stop()

	for {
		for _, instance := range reg.instances {
			ctx, cancel := context.WithTimeout(context.Background(), healthInterval)
			if err := reg.discoverer.MarkHealthy(ctx, instance); err != nil {
				slog.Error("failed to mark service instance as healthy", "error", err, "instance", instance.Instance)
			}
			cancel()
		}

		select {
		case <-reg.stop:
			return
		case <-ticker.C:
		}
	}
}

// Deregister stops marking the service instances as healthy and removes them
// from the service catalog. It returns once all instances have been
// deregistered (or ctx is done) and may be called multiple times.
func (reg *Registration) Deregister(ctx context.Context) error {
	reg.deregisterOnce.Do(func() {
		close(reg.stop)

		select {
		case <-reg.done:
		case <-ctx.Done():
		}

		reg.deregisterErr = reg.deregisterAll(ctx)
	})

	return reg.deregisterErr
}

func (reg *Registration) deregisterAll(ctx context.Context) error {
	var errs []error

	for _, instance := range reg.instances {
		if err := reg.discoverer.Deregister(ctx, instance); err != nil {
			errs = append(errs, fmt.Errorf("%s: failed to deregister service instance: %w", instance.Instance, err))
		}
	}

	return errors.Join(errs...)
}
