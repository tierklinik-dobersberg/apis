package cli

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/bufbuild/connect-go"
	"github.com/ghodss/yaml"
	"github.com/spf13/cobra"
	idmv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/idm/v1"
	"github.com/tierklinik-dobersberg/apis/pkg/h2utils"
)

type BaseURLS struct {
	Idm                 string `json:"idm"`
	Calendar            string `json:"calendar"`
	Roster              string `json:"roster"`
	CallService         string `json:"callService"`
	CommentService      string `json:"commentService"`
	CustomerService     string `json:"customerService"`
	TaskService         string `json:"taskService"`
	OfficeHourService   string `json:"officeHourService"`
	EventsService       string `json:"eventsService"`
	OrthancBridge       string `json:"orthancBridge"`
	LongRunning         string `json:"longrunning"`
	PrintService        string `json:"printService"`
	NotificationService string `json:"notificationService"`
}

type Config struct {
	BaseURLS `json:"urls"`
	Debug    bool `json:"debug"`
	Verbose  bool `json:"verbose"`

	TokenPath          string `json:"tokenPath"`
	InsecureSkipVerify bool   `json:"insecure"`
	OutputYAML         bool   `json:"outputYaml"`
	ProtoFieldNames    bool   `json:"useProtoFieldNames"`
	Format             string `json:"-"`
}

type Root struct {
	*cobra.Command `json:"-"`

	ctx    context.Context
	tokens TokenFile

	ConfigurationDirectory string             `json:"-"`
	Configurations         map[string]*Config `json:"configs"`

	activeConfig string

	logger       *slog.Logger
	logLevel     slog.LevelVar
	envTokenOnce sync.Once

	HttpClient connect.HTTPClient `json:"-"`
	Print      OutputFunc         `json:"-"`
	Transport  http.RoundTripper  `json:"-"`
}

func (root *Root) Config() *Config {
	cfg := root.activeConfig
	if cfg == "" {
		cfg = "default"
	}

	c, ok := root.Configurations[cfg]
	if !ok || c == nil {
		// store the configuration so modifications (e.g. from command line
		// flags) are visible to later calls.
		if root.Configurations == nil {
			root.Configurations = make(map[string]*Config)
		}

		c = &Config{}
		root.Configurations[cfg] = c
	}

	return c
}

func (root *Root) Debug() bool              { return root.Config().Debug }
func (root *Root) Verbose() bool            { return root.Config().Verbose }
func (root *Root) TokenPath() string        { return root.Config().TokenPath }
func (root *Root) OutputYAML() bool         { return root.Config().OutputYAML }
func (root *Root) UseProtoFieldNames() bool { return root.Config().ProtoFieldNames }
func (root *Root) Insecure() bool           { return root.Config().InsecureSkipVerify }
func (root *Root) ActiveConfig() string     { return root.activeConfig }
func (root *Root) Tokens() TokenFile        { return root.tokens }

func (root *Root) RoundTrip(req *http.Request) (*http.Response, error) {
	token := root.tokens.AccessToken

	if envToken := os.Getenv("CIS_ACCESS_TOKEN"); envToken != "" {
		root.envTokenOnce.Do(func() {
			root.Logger().Debug("using access token from environment variable CIS_ACCESS_TOKEN")
		})
		token = envToken
	}

	// a RoundTripper must not modify the original request.
	req = req.Clone(req.Context())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	transport := root.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}

	debug := root.Debug()
	verbose := debug && root.Verbose()

	if verbose {
		blob, _ := httputil.DumpRequestOut(req, true)
		_, _ = os.Stderr.Write(blob)
	} else if debug {
		root.Logger().Debug("[http] request", "method", req.Method, "url", req.URL.String())
	}

	res, err := transport.RoundTrip(req)

	if debug {
		switch {
		case err != nil:
			root.Logger().Debug("[http] request failed", "method", req.Method, "url", req.URL.String(), "error", err)
		case verbose:
			blob, _ := httputil.DumpResponse(res, true)
			_, _ = os.Stderr.Write(blob)
		default:
			root.Logger().Debug("[http] response", "method", req.Method, "url", req.URL.String(), "status", res.StatusCode)
		}
	}

	return res, err
}

func (root *Root) Context() context.Context {
	return root.ctx
}

func New(name string) *Root {
	defaultConfigDirectory := filepath.Join(
		os.Getenv("HOME"),
		".config",
		"cis",
	)

	configDir := os.Getenv("CIS_CONFIG_DIR")
	if configDir == "" {
		configDir = defaultConfigDirectory
	}

	root := &Root{
		ctx:                    context.Background(),
		ConfigurationDirectory: configDir,
	}

	// commands built on top of Root may use the default slog logger so make
	// it respect the --debug flag as well.
	slog.SetDefault(root.Logger())

	// try to read the configuration file
	configFile := filepath.Join(configDir, "config.yml")
	configFileContent, err := os.ReadFile(configFile)
	if err == nil {
		configFileContent, err = yaml.YAMLToJSON(configFileContent)
		if err != nil {
			root.fatal("failed to read YAML configuration", "path", configFile, "error", err)
		}

		if err := json.Unmarshal(configFileContent, &root.Configurations); err != nil {
			root.fatal("failed to parse configuration", "path", configFile, "error", err)
		}
	} else if !os.IsNotExist(err) {
		root.fatal("failed to open configuration file", "path", configFile, "error", err)
	}

	root.Print = root.defaultPrintFunc

	var flagConfig Config

	root.Command = &cobra.Command{
		Use: name,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			cfg := root.Config()
			if cfg.TokenPath == "" {
				cfg.TokenPath = filepath.Join(
					configDir,
					root.activeConfig+"-tokens.json",
				)
			}

			// apply overwrites from command line flags
			if cmd.Flag("debug").Changed {
				cfg.Debug = flagConfig.Debug
			}
			if cmd.Flag("verbose").Changed {
				cfg.Verbose = flagConfig.Verbose
			}
			if cmd.Flag("insecure").Changed {
				cfg.InsecureSkipVerify = flagConfig.InsecureSkipVerify
			}
			if cmd.Flag("yaml").Changed {
				cfg.OutputYAML = flagConfig.OutputYAML
			}
			if cmd.Flag("proto-field-names").Changed {
				cfg.ProtoFieldNames = flagConfig.ProtoFieldNames
			}

			if cmd.Flag("format").Changed {
				cfg.Format = flagConfig.Format
			}

			if cfg.Debug {
				root.logLevel.Set(slog.LevelDebug)
			} else {
				root.logLevel.Set(slog.LevelInfo)
			}

			dirStat, err := os.Stat(configDir)
			switch {
			case os.IsNotExist(err):
				if err := os.MkdirAll(configDir, 0700); err != nil {
					return fmt.Errorf("failed to create configuration directory %q: %w", configDir, err)
				}

			case err != nil:
				return fmt.Errorf("failed to access configuration directory %q: %w", configDir, err)

			case !dirStat.IsDir():
				return fmt.Errorf("expected %q to be a directory but found a file", configDir)

			default:
				if err := root.readTokenFile(); err != nil && !errors.Is(err, os.ErrNotExist) {
					root.Logger().Warn("failed to read token file", "error", err)
				}
			}

			// if we have an access token we wrap the default transport
			// in a custom round-tripper that adds the authentication header
			root.Transport = &http.Transport{
				Proxy: http.ProxyFromEnvironment,
				DialContext: (&net.Dialer{
					Timeout:   30 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				ForceAttemptHTTP2:     true,
				MaxIdleConns:          100,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   10 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
				TLSClientConfig: &tls.Config{
					InsecureSkipVerify: cfg.InsecureSkipVerify,
				},
			}

			if cfg.InsecureSkipVerify {
				root.Logger().Warn("TLS certificate validation is disabled")
			}

			root.HttpClient = &http.Client{
				Transport: root,
			}

			if root.tokens.AccessToken != "" {
				_, err := root.Auth().Introspect(root.Context(), connect.NewRequest(&idmv1.IntrospectRequest{}))
				if err != nil {
					var cerr *connect.Error
					if errors.As(err, &cerr) && cerr.Code() == connect.CodeUnauthenticated {
						if err := root.refreshToken(); err != nil {
							root.Logger().Warn("access token expired and refreshing failed", "error", err)
						} else {
							root.Logger().Debug("access token expired and has been refreshed successfully")
						}
					} else {
						root.Logger().Warn("failed to introspect access token", "error", err)
					}
				}
			}

			return nil
		},
	}

	flags := root.PersistentFlags()
	{
		flags.BoolVar(&flagConfig.InsecureSkipVerify, "insecure", false, "Do not validate TLS certificates")
		flags.BoolVar(&flagConfig.OutputYAML, "yaml", false, "Display YAML output instead of JSON")
		flags.BoolVar(&flagConfig.Debug, "debug", false, "Enable debug mode")
		flags.BoolVar(&flagConfig.Verbose, "verbose", false, "Enable verbose output mode")
		flags.StringVarP(&root.activeConfig, "configuration", "c", "default", "Which configuration to use.")
		flags.StringVar(&flagConfig.Format, "format", "", "Use go text/template for output formatting")
		flags.BoolVar(&flagConfig.ProtoFieldNames, "proto-field-names", false, "Use protobuf field names instead of camelCase field names")
	}

	return root
}

func NewInsecureHttp2Client() *http.Client {
	return h2utils.NewInsecureHttp2Client()
}
