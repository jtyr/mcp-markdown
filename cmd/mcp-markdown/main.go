// Command mcp-markdown is an MCP server serving Markdown rules and skills
// from a directory.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/log"
	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/jtyr/mcp-markdown/internal/auth"
	"github.com/jtyr/mcp-markdown/internal/commands"
	"github.com/jtyr/mcp-markdown/internal/metrics"
	"github.com/jtyr/mcp-markdown/internal/rules"
	"github.com/jtyr/mcp-markdown/internal/server"
	"github.com/jtyr/mcp-markdown/internal/store"
)

// version is set at build time.
var version = "dev"

const envPrefix = "MCP_MARKDOWN_"

type config struct {
	name             string
	title            string
	rulesDir         string
	commandsDir      string
	transport        string
	listen           string
	path             string
	stateless        bool
	watch            bool
	instructionsFile string
	maxQueryResults  int
	logLevel         string
	logFormat        string

	authMode      string
	authToken     string
	authTokenFile string

	publicURL         string
	oidcIssuer        string
	oidcAudiences     string
	oidcScopes        string
	oidcUserClaim     string
	oidcAllowedGroups string
}

func main() {
	if err := newCommand(run).Execute(); err != nil {
		os.Exit(1)
	}
}

// newCommand creates the root command with all the flags. The runFn is
// called with the parsed configuration.
func newCommand(runFn func(context.Context, *config) error) *cobra.Command {
	c := &config{}

	cmd := &cobra.Command{
		Use:   "mcp-markdown",
		Short: "MCP server serving Markdown rules and commands",
		Long: "MCP server serving Markdown rules and skills as tools and resources, and\n" +
			"Markdown commands as prompts.\n\n" +
			"Every flag can be also set by the " + envPrefix + "<FLAG> environment variable\n" +
			"(e.g. " + envPrefix + "RULES_DIR for --rules-dir). Flags take precedence.",
		Version:       version,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: false,
		PreRunE: func(cmd *cobra.Command, _ []string) error {
			return applyEnv(cmd.Flags())
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runFn(cmd.Context(), c)
		},
	}

	cmd.SetVersionTemplate("{{ .Version }}\n")

	f := cmd.Flags()
	f.SortFlags = false

	f.StringVar(&c.name, "name", "mcp-markdown", "name of the server reported to the clients (e.g. to tell apart multiple instances)")
	f.StringVar(&c.title, "title", "Markdown rules", "human-readable title of the server reported to the clients")
	f.StringVar(&c.rulesDir, "rules-dir", "/rules", "directory with the Markdown rules")
	f.StringVar(&c.commandsDir, "commands-dir", "/commands", "directory with the Markdown commands served as prompts (empty disables the commands)")
	f.StringVar(&c.transport, "transport", "http", "transport: http or stdio")
	f.StringVar(&c.listen, "listen", ":8080", "listen address of the HTTP server")
	f.StringVar(&c.path, "path", "/mcp", "path of the MCP endpoint")
	f.BoolVar(&c.stateless, "stateless", true, "use the stateless Streamable HTTP mode (any replica can serve any request)")
	f.BoolVar(&c.watch, "watch", true, "watch the rules and commands directories and reload on changes")
	f.StringVar(&c.instructionsFile, "instructions-file", "", "file with the instructions sent to the clients (overrides the built-in text)")
	f.IntVar(&c.maxQueryResults, "max-query-results", 3, "maximum number of rules returned by find_rules for the free-text query (0 = unlimited)")
	f.StringVar(&c.logLevel, "log-level", "info", "log level: debug, info, warn or error")
	f.StringVar(&c.logFormat, "log-format", "json", "log format: json, logfmt or text")

	f.StringVar(&c.authMode, "auth", "none", "authentication of the HTTP transport: none, token or oidc")
	f.StringVar(&c.authToken, "auth-token", "", "comma-separated list of accepted bearer tokens (auth=token)")
	f.StringVar(&c.authTokenFile, "auth-token-file", "", "file with the accepted bearer tokens, one per line (auth=token)")

	f.StringVar(&c.publicURL, "public-url", "", "public URL of the MCP endpoint, e.g. https://mcp.example.com/mcp (auth=oidc)")
	f.StringVar(&c.oidcIssuer, "oidc-issuer", "", "OIDC issuer URL, e.g. https://dex.example.com (auth=oidc)")
	f.StringVar(&c.oidcAudiences, "oidc-audiences", "", "comma-separated list of accepted audiences, usually the client IDs (auth=oidc)")
	f.StringVar(&c.oidcScopes, "oidc-scopes", "openid,email,profile,groups,offline_access", "comma-separated list of scopes advertised to the clients (auth=oidc)")
	f.StringVar(&c.oidcUserClaim, "oidc-user-claim", "email", "claim used as the user ID (auth=oidc)")
	f.StringVar(&c.oidcAllowedGroups, "oidc-allowed-groups", "", "comma-separated list of groups allowed to access the server; empty allows everybody (auth=oidc)")

	return cmd
}

// applyEnv sets the flags that were not set on the command line from the
// environment variables.
func applyEnv(fs *pflag.FlagSet) error {
	var err error

	fs.VisitAll(func(f *pflag.Flag) {
		if f.Changed || err != nil || f.Name == "help" || f.Name == "version" {
			return
		}

		name := envPrefix + strings.ToUpper(strings.ReplaceAll(f.Name, "-", "_"))

		if v, ok := os.LookupEnv(name); ok {
			if e := fs.Set(f.Name, v); e != nil {
				err = fmt.Errorf("invalid value of %s: %w", name, e)
			}
		}
	})

	return err
}

// newLogger creates a logger writing into w.
func newLogger(c *config, w io.Writer) (*slog.Logger, error) {
	level, err := log.ParseLevel(c.logLevel)
	if err != nil {
		return nil, fmt.Errorf("invalid log level %q", c.logLevel)
	}

	opts := log.Options{
		Level:           level,
		ReportTimestamp: true,
		TimeFormat:      time.RFC3339,
	}

	switch c.logFormat {
	case "json":
		opts.Formatter = log.JSONFormatter
	case "logfmt":
		opts.Formatter = log.LogfmtFormatter
	case "text":
		opts.Formatter = log.TextFormatter
		opts.TimeFormat = time.DateTime
	default:
		return nil, fmt.Errorf("invalid log format %q", c.logFormat)
	}

	return slog.New(log.NewWithOptions(w, opts)), nil
}

func splitList(s string) []string {
	var out []string

	for _, v := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' }) {
		if v = strings.TrimSpace(v); v != "" && !strings.HasPrefix(v, "#") {
			out = append(out, v)
		}
	}

	return out
}

func run(ctx context.Context, c *config) error {
	// Logs go always to stderr so they don't interfere with the stdio
	// transport.
	logger, err := newLogger(c, os.Stderr)
	if err != nil {
		return err
	}

	slog.SetDefault(logger)

	instructions := ""

	if c.instructionsFile != "" {
		b, err := os.ReadFile(c.instructionsFile)
		if err != nil {
			return fmt.Errorf("failed to read the instructions file: %w", err)
		}

		instructions = strings.TrimSpace(string(b))
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	// A missing directory is not fatal as it can appear later (e.g. a volume
	// mounted with a delay); the server is not ready until the rules are
	// loaded.
	rulesStore := store.New("rules", c.rulesDir, rules.NewSet(nil), rules.Load, logger)
	rulesStore.OnReload = reloadMetrics[*rules.Set]("rules")
	_ = rulesStore.Reload()

	var commandsStore *store.Store[*commands.Set]

	if c.commandsDir != "" {
		commandsStore = store.New("commands", c.commandsDir, commands.NewSet(nil), commands.Load, logger)
		commandsStore.OnReload = reloadMetrics[*commands.Set]("commands")

		if _, err := os.Stat(c.commandsDir); err == nil {
			_ = commandsStore.Reload()
		} else {
			logger.Warn("Commands directory doesn't exist (yet)", "dir", c.commandsDir)
		}
	}

	srv := server.New(rulesStore, commandsStore, server.Options{
		Name:            c.name,
		Title:           c.title,
		Version:         version,
		Instructions:    instructions,
		MaxQueryResults: c.maxQueryResults,
		Logger:          logger,
	})

	if c.watch {
		go rulesStore.Run(ctx, 5*time.Second)

		if commandsStore != nil {
			go commandsStore.Run(ctx, 5*time.Second)
		}
	}

	logger.Info("Starting mcp-markdown", "name", c.name, "version", version, "transport", c.transport, "rulesDir", c.rulesDir, "commandsDir", c.commandsDir)

	switch c.transport {
	case "stdio":
		return srv.MCP().Run(ctx, &mcp.StdioTransport{})
	case "http":
		return serveHTTP(ctx, c, srv, rulesStore, logger)
	default:
		return fmt.Errorf("invalid transport %q", c.transport)
	}
}

func reloadMetrics[C store.Collection](kind string) func(C, error) {
	return func(c C, err error) {
		if err != nil {
			metrics.Reloads.WithLabelValues(kind, "error").Inc()

			return
		}

		metrics.Reloads.WithLabelValues(kind, "success").Inc()
		metrics.Loaded.WithLabelValues(kind).Set(float64(c.Len()))
		metrics.LoadErrors.WithLabelValues(kind).Set(float64(len(c.LoadErrors())))
	}
}

func verifier(c *config) (sdkauth.TokenVerifier, *server.OAuthOptions, error) {
	switch c.authMode {
	case "none":
		return nil, nil, nil
	case "token":
		tokens := splitList(c.authToken)

		if c.authTokenFile != "" {
			b, err := os.ReadFile(c.authTokenFile)
			if err != nil {
				return nil, nil, fmt.Errorf("failed to read the token file: %w", err)
			}

			tokens = append(tokens, splitList(string(b))...)
		}

		v, err := auth.StaticToken(tokens)

		return v, nil, err
	case "oidc":
		if c.publicURL == "" {
			return nil, nil, errors.New("--public-url is required for auth=oidc")
		}

		v, err := auth.OIDC(auth.OIDCConfig{
			IssuerURL:     c.oidcIssuer,
			Audiences:     splitList(c.oidcAudiences),
			UserClaim:     c.oidcUserClaim,
			AllowedGroups: splitList(c.oidcAllowedGroups),
		})
		if err != nil {
			return nil, nil, err
		}

		return v, &server.OAuthOptions{
			ResourceURL:          c.publicURL,
			AuthorizationServers: []string{c.oidcIssuer},
			Scopes:               splitList(c.oidcScopes),
		}, nil
	default:
		return nil, nil, fmt.Errorf("invalid auth mode %q", c.authMode)
	}
}

func serveHTTP(ctx context.Context, c *config, srv *server.Server, rulesStore *store.Store[*rules.Set], logger *slog.Logger) error {
	v, oauth, err := verifier(c)
	if err != nil {
		return err
	}

	ready := rulesStore.Loaded

	handler, err := srv.Handler(server.HTTPOptions{
		Path:      c.path,
		Stateless: c.stateless,
		Verifier:  v,
		OAuth:     oauth,
		Ready:     ready,
		Logger:    logger,
	})
	if err != nil {
		return err
	}

	httpServer := &http.Server{
		Addr:              c.listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)

	go func() {
		logger.Info("Listening", "address", c.listen, "path", c.path, "auth", c.authMode, "stateless", strconv.FormatBool(c.stateless))
		errCh <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	logger.Info("Shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	return httpServer.Shutdown(shutdownCtx)
}
