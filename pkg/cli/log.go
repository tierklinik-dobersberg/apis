package cli

import (
	"log/slog"
	"os"
)

// osExit is used by fatal and can be replaced in tests.
var osExit = os.Exit

// newLogger returns a slog.Logger writing human readable records to stderr
// using level as the minimum log level.
func newLogger(level slog.Leveler) *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: level,
	}))
}

// Logger returns the logger used by the CLI. Its level is set to debug when
// debug mode is enabled.
func (root *Root) Logger() *slog.Logger {
	if root.logger == nil {
		root.logger = newLogger(&root.logLevel)
	}

	return root.logger
}

// fatal logs msg at error level and terminates the process. It replaces
// logrus.Fatal.
func (root *Root) fatal(msg string, args ...any) {
	root.Logger().Error(msg, args...)
	osExit(1)
}
