package consuldiscover

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tierklinik-dobersberg/apis/pkg/discovery/noopdiscover"
)

func TestNewFromEnvWithoutConsul(t *testing.T) {
	t.Setenv("CONSUL", "")

	disc, err := NewFromEnv()
	require.NoError(t, err)
	assert.IsType(t, &noopdiscover.NoOpDiscoverer{}, disc)
}

func TestNewFromEnvErrorReturnsUntypedNil(t *testing.T) {
	// an unknown protocol scheme makes the consul client constructor fail.
	t.Setenv("CONSUL", "ftp://localhost:8500")

	disc, err := NewFromEnv()
	if err == nil {
		t.Skip("consul client accepted the address")
	}

	assert.True(t, disc == nil, "expected an untyped nil discoverer, got %#v", disc)
}
