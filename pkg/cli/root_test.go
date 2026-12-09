package cli

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestRoot(t *testing.T) (*Root, string) {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "cis")
	t.Setenv("CIS_CONFIG_DIR", dir)
	t.Setenv("CIS_ACCESS_TOKEN", "")

	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })

	return New("test"), dir
}

func TestConfigWithoutConfigFileKeepsFlags(t *testing.T) {
	root, dir := newTestRoot(t)

	var debugInRun bool
	root.AddCommand(&cobra.Command{
		Use: "run",
		Run: func(cmd *cobra.Command, args []string) {
			debugInRun = root.Debug()
		},
	})

	root.SetArgs([]string{"run", "--debug", "--yaml", "-c", "missing"})
	require.NoError(t, root.Execute())

	assert.True(t, debugInRun, "--debug must be visible after PersistentPreRunE")
	assert.True(t, root.OutputYAML())
	assert.Equal(t, filepath.Join(dir, "missing-tokens.json"), root.TokenPath())
	assert.True(t, root.Logger().Enabled(context.Background(), slog.LevelDebug))
	assert.True(t, slog.Default().Enabled(context.Background(), slog.LevelDebug), "default logger must follow --debug")

	// the configuration directory must have been created.
	stat, err := os.Stat(dir)
	require.NoError(t, err)
	assert.True(t, stat.IsDir())
}

func TestDebugDisabledByDefault(t *testing.T) {
	root, _ := newTestRoot(t)

	root.AddCommand(&cobra.Command{Use: "run", Run: func(*cobra.Command, []string) {}})
	root.SetArgs([]string{"run"})
	require.NoError(t, root.Execute())

	assert.False(t, root.Logger().Enabled(context.Background(), slog.LevelDebug))
	assert.True(t, root.Logger().Enabled(context.Background(), slog.LevelInfo))
}

func TestConfigDirectoryIsAFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0600))
	t.Setenv("CIS_CONFIG_DIR", file)

	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })

	type exitCode int
	osExit = func(c int) { panic(exitCode(c)) }
	t.Cleanup(func() { osExit = os.Exit })

	// the configuration file cannot be opened so New exits.
	assert.PanicsWithValue(t, exitCode(1), func() { New("test") })
}

func TestPreRunFailsIfConfigDirCannotBeCreated(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "readonly")
	require.NoError(t, os.Mkdir(parent, 0500))
	t.Setenv("CIS_CONFIG_DIR", filepath.Join(parent, "cis"))
	t.Setenv("CIS_ACCESS_TOKEN", "")

	if os.Geteuid() == 0 {
		t.Skip("root can write to read-only directories")
	}

	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })

	root := New("test")
	root.AddCommand(&cobra.Command{Use: "run", Run: func(*cobra.Command, []string) {}})
	root.SetArgs([]string{"run"})
	root.SilenceErrors = true
	root.SilenceUsage = true

	assert.ErrorContains(t, root.Execute(), "failed to create configuration directory")
}

func TestRoundTripDoesNotModifyRequest(t *testing.T) {
	var gotAuth []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Values("Authorization")
	}))
	defer srv.Close()

	root := &Root{Configurations: map[string]*Config{}}
	root.tokens.AccessToken = "file-token"
	t.Setenv("CIS_ACCESS_TOKEN", "")

	req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer old")

	// Transport is not set, RoundTrip must fall back to the default transport.
	res, err := root.RoundTrip(req)
	require.NoError(t, err)
	res.Body.Close()

	assert.Equal(t, []string{"Bearer file-token"}, gotAuth)
	assert.Equal(t, "Bearer old", req.Header.Get("Authorization"), "original request must not be modified")

	t.Setenv("CIS_ACCESS_TOKEN", "env-token")
	res, err = root.RoundTrip(req)
	require.NoError(t, err)
	res.Body.Close()
	assert.Equal(t, []string{"Bearer env-token"}, gotAuth)
}

func TestFatalExits(t *testing.T) {
	code := -1
	osExit = func(c int) { code = c }
	t.Cleanup(func() { osExit = os.Exit })

	root := &Root{}
	root.fatal("boom", "error", "x")

	assert.Equal(t, 1, code)
}
