package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// HTTPOptions configure the HTTP handler.
type HTTPOptions struct {
	// Path of the MCP endpoint (default "/mcp").
	Path string
	// Stateless enables the stateless mode of the Streamable HTTP transport.
	Stateless bool
	// Verifier, if set, requires a bearer token on the MCP endpoint.
	Verifier sdkauth.TokenVerifier
	// OAuth, if set, serves the OAuth Protected Resource Metadata (RFC 9728)
	// and points the clients to it when the token is missing.
	OAuth *OAuthOptions
	// Ready reports whether the server is ready to serve requests.
	Ready  func() bool
	Logger *slog.Logger
}

// OAuthOptions describe the protected resource for the OAuth clients.
type OAuthOptions struct {
	// ResourceURL is the public URL of the MCP endpoint
	// (e.g. https://mcp.example.com/mcp).
	ResourceURL string
	// AuthorizationServers are the issuer URLs of the authorization servers.
	AuthorizationServers []string
	// Scopes advertised to the clients.
	Scopes []string
}

// Handler returns the HTTP handler serving the MCP endpoint, the health
// checks and the metrics.
func (s *Server) Handler(opts HTTPOptions) (http.Handler, error) {
	if opts.Path == "" {
		opts.Path = "/mcp"
	}

	if opts.Logger == nil {
		opts.Logger = s.opts.Logger
	}

	mux := http.NewServeMux()

	var mcpHandler http.Handler = mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return s.mcp },
		&mcp.StreamableHTTPOptions{
			Stateless: opts.Stateless,
			Logger:    opts.Logger,
			// The server runs behind a Kubernetes Service/Ingress so the Host
			// header is usually not localhost even for local connections.
			DisableLocalhostProtection:   true,
			PropagateRequestCancellation: true,
		},
	)

	if opts.Verifier != nil {
		bearerOpts := &sdkauth.RequireBearerTokenOptions{}

		if opts.OAuth != nil {
			metaPath, metaURL, err := resourceMetadataLocation(opts.OAuth.ResourceURL)
			if err != nil {
				return nil, err
			}

			bearerOpts.ResourceMetadataURL = metaURL

			meta := sdkauth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
				Resource:               opts.OAuth.ResourceURL,
				AuthorizationServers:   opts.OAuth.AuthorizationServers,
				ScopesSupported:        opts.OAuth.Scopes,
				BearerMethodsSupported: []string{"header"},
				ResourceName:           s.opts.Title,
			})

			mux.Handle(metaPath, meta)

			// Some clients look for the metadata at the root as well.
			if metaPath != "/.well-known/oauth-protected-resource" {
				mux.Handle("/.well-known/oauth-protected-resource", meta)
			}
		}

		mcpHandler = sdkauth.RequireBearerToken(opts.Verifier, bearerOpts)(mcpHandler)
	}

	mux.Handle(opts.Path, mcpHandler)

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})

	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if opts.Ready != nil && !opts.Ready() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)

			return
		}

		_, _ = w.Write([]byte("ok\n"))
	})

	mux.Handle("GET /metrics", promhttp.Handler())

	return logRequests(opts.Logger, mux), nil
}

// resourceMetadataLocation returns the path and the URL of the protected
// resource metadata for the resource URL as defined by RFC 9728 (the
// well-known prefix is inserted before the path of the resource).
func resourceMetadataLocation(resource string) (string, string, error) {
	u, err := url.Parse(resource)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", "", fmt.Errorf("invalid resource URL %q: must be an absolute URL", resource)
	}

	p := "/.well-known/oauth-protected-resource" + strings.TrimRight(u.Path, "/")

	meta := *u
	meta.Path = p
	meta.RawQuery = ""
	meta.Fragment = ""

	return p, meta.String(), nil
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

		next.ServeHTTP(rec, r)

		level := slog.LevelDebug
		if rec.status >= http.StatusInternalServerError {
			level = slog.LevelWarn
		}

		logger.Log(r.Context(), level, "HTTP request",
			"method", r.Method,
			"path", r.URL.Path,
			"mcpMethod", r.Header.Get("Mcp-Method"),
			"status", rec.status,
			"duration", time.Since(start).String(),
		)
	})
}
