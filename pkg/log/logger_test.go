package log

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoggerFallsBackToDefault(t *testing.T) {
	var buf bytes.Buffer

	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })

	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))

	L(context.Background()).Info("hello")
	assert.Contains(t, buf.String(), "msg=hello")
}

func TestLoggerFromContext(t *testing.T) {
	var buf bytes.Buffer

	l := slog.New(slog.NewTextHandler(&buf, nil)).With("key", "value")
	ctx := WithLogger(context.Background(), l)

	L(ctx).Info("hello")
	assert.Contains(t, buf.String(), "key=value")
}
