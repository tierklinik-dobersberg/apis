package discovery

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeDiscoverer struct {
	mu           sync.Mutex
	failRegister string
	registered   []ServiceInstance
	healthy      int
	deregistered []ServiceInstance
}

func (f *fakeDiscoverer) Register(_ context.Context, i ServiceInstance) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i.Name == f.failRegister {
		return errors.New("register failed")
	}
	f.registered = append(f.registered, i)
	return nil
}

func (f *fakeDiscoverer) Deregister(_ context.Context, i ServiceInstance) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deregistered = append(f.deregistered, i)
	return nil
}

func (f *fakeDiscoverer) MarkHealthy(context.Context, ServiceInstance) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.healthy++
	return nil
}

func (f *fakeDiscoverer) Discover(context.Context, string) ([]ServiceInstance, error) {
	return nil, nil
}

func (f *fakeDiscoverer) healthyCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.healthy
}

func TestRegisterAndDeregister(t *testing.T) {
	d := &fakeDiscoverer{}

	hostname, err := os.Hostname()
	require.NoError(t, err)

	instances := []*ServiceInstance{
		{Name: "a", Address: ":8081"},
		{Name: "b", Instance: "b-1", Address: "10.0.0.1:8082"},
	}

	reg, err := Register(context.Background(), d, instances...)
	require.NoError(t, err)

	expected := []ServiceInstance{
		{Name: "a", Instance: hostname, Address: hostname + ":8081"},
		{Name: "b", Instance: "b-1", Address: "10.0.0.1:8082"},
	}

	require.Equal(t, expected, d.registered)

	// the defaults are applied to the passed instances
	require.Equal(t, expected[0], *instances[0])

	// the instances are marked healthy right away
	require.Eventually(t, func() bool { return d.healthyCount() >= 2 }, time.Second, 10*time.Millisecond)

	require.NoError(t, reg.Deregister(context.Background()))
	require.Equal(t, expected, d.deregistered)

	// health updates stopped
	healthy := d.healthyCount()
	time.Sleep(healthInterval + 500*time.Millisecond)
	require.Equal(t, healthy, d.healthyCount())

	// deregistering again is a no-op
	require.NoError(t, reg.Deregister(context.Background()))
	require.Len(t, d.deregistered, 2)
}

func TestRegisterCleansUpOnFailure(t *testing.T) {
	d := &fakeDiscoverer{failRegister: "b"}

	_, err := Register(context.Background(), d,
		&ServiceInstance{Name: "a", Instance: "a-1", Address: "host:1"},
		&ServiceInstance{Name: "b", Instance: "b-1", Address: "host:2"},
	)
	require.Error(t, err)

	// the already registered instance has been removed again
	require.Equal(t, d.registered, d.deregistered)
}

func TestRegisterRejectsInvalidAddress(t *testing.T) {
	_, err := Register(context.Background(), &fakeDiscoverer{}, &ServiceInstance{Name: "a", Address: "no-port"})
	require.Error(t, err)
}
