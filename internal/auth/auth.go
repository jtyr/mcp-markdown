// Package auth provides the bearer token verifiers for the HTTP transport.
package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
)

// StaticToken returns a verifier accepting only the given tokens.
func StaticToken(tokens []string) (sdkauth.TokenVerifier, error) {
	var hashes [][32]byte

	for _, t := range tokens {
		if t = strings.TrimSpace(t); t != "" {
			hashes = append(hashes, sha256.Sum256([]byte(t)))
		}
	}

	if len(hashes) == 0 {
		return nil, errors.New("no token configured")
	}

	return func(_ context.Context, token string, _ *http.Request) (*sdkauth.TokenInfo, error) {
		h := sha256.Sum256([]byte(token))

		valid := 0
		for _, expected := range hashes {
			valid |= subtle.ConstantTimeCompare(h[:], expected[:])
		}

		if valid != 1 {
			return nil, fmt.Errorf("%w: unknown token", sdkauth.ErrInvalidToken)
		}

		// Static tokens don't expire but the SDK requires an expiration.
		return &sdkauth.TokenInfo{UserID: "token", Expiration: time.Now().Add(time.Hour)}, nil
	}, nil
}

// OIDCConfig configures the OIDC verifier.
type OIDCConfig struct {
	// IssuerURL is the URL of the OIDC issuer (e.g. https://dex.example.com).
	IssuerURL string
	// Audiences are the accepted values of the "aud" claim. Dex sets it to
	// the client ID. At least one is required.
	Audiences []string
	// UserClaim is the claim used as the user ID (default "email").
	UserClaim string
	// AllowedGroups, if not empty, requires the "groups" claim to contain at
	// least one of the groups.
	AllowedGroups []string
	// HTTPClient used to fetch the discovery document and the keys.
	HTTPClient *http.Client
}

// OIDC returns a verifier validating JWTs issued by the OIDC provider. The
// provider discovery is done lazily on the first request (and retried on
// failure) so the server can start before the provider is reachable.
func OIDC(cfg OIDCConfig) (sdkauth.TokenVerifier, error) {
	if cfg.IssuerURL == "" {
		return nil, errors.New("OIDC issuer URL is required")
	}

	if len(cfg.Audiences) == 0 {
		return nil, errors.New("at least one OIDC audience (client ID) is required")
	}

	if cfg.UserClaim == "" {
		cfg.UserClaim = "email"
	}

	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}

	v := &oidcVerifier{cfg: cfg}

	return v.verify, nil
}

type oidcVerifier struct {
	cfg OIDCConfig

	mu       sync.Mutex
	verifier *oidc.IDTokenVerifier
}

func (v *oidcVerifier) get(ctx context.Context) (*oidc.IDTokenVerifier, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.verifier != nil {
		return v.verifier, nil
	}

	// The discovery must not be bound to the request context as the provider
	// keeps using the context for fetching the keys later.
	pctx := oidc.ClientContext(context.WithoutCancel(ctx), v.cfg.HTTPClient)

	dctx, cancel := context.WithTimeout(pctx, 10*time.Second)
	defer cancel()

	provider, err := oidc.NewProvider(dctx, v.cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("OIDC discovery failed: %w", err)
	}

	keySet := oidc.NewRemoteKeySet(pctx, providerJWKS(provider))

	v.verifier = oidc.NewVerifier(v.cfg.IssuerURL, keySet, &oidc.Config{
		// The audience is checked below to allow multiple client IDs.
		SkipClientIDCheck: true,
	})

	return v.verifier, nil
}

func providerJWKS(p *oidc.Provider) string {
	var claims struct {
		JWKSURI string `json:"jwks_uri"`
	}

	_ = p.Claims(&claims)

	return claims.JWKSURI
}

func (v *oidcVerifier) verify(ctx context.Context, token string, _ *http.Request) (*sdkauth.TokenInfo, error) {
	verifier, err := v.get(ctx)
	if err != nil {
		return nil, err
	}

	idToken, err := verifier.Verify(ctx, token)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", sdkauth.ErrInvalidToken, err)
	}

	if !slices.ContainsFunc(idToken.Audience, func(a string) bool { return slices.Contains(v.cfg.Audiences, a) }) {
		return nil, fmt.Errorf("%w: unexpected audience", sdkauth.ErrInvalidToken)
	}

	var claims map[string]any
	if err := idToken.Claims(&claims); err != nil {
		return nil, fmt.Errorf("%w: %w", sdkauth.ErrInvalidToken, err)
	}

	if len(v.cfg.AllowedGroups) > 0 && !hasGroup(claims["groups"], v.cfg.AllowedGroups) {
		return nil, fmt.Errorf("%w: user is not in any allowed group", sdkauth.ErrInvalidToken)
	}

	user, _ := claims[v.cfg.UserClaim].(string)
	if user == "" {
		user = idToken.Subject
	}

	return &sdkauth.TokenInfo{
		UserID:     user,
		Expiration: idToken.Expiry,
		Scopes:     scopes(claims),
		Extra:      claims,
	}, nil
}

func hasGroup(v any, allowed []string) bool {
	list, ok := v.([]any)
	if !ok {
		return false
	}

	for _, g := range list {
		if s, ok := g.(string); ok && slices.Contains(allowed, s) {
			return true
		}
	}

	return false
}

func scopes(claims map[string]any) []string {
	switch v := claims["scope"].(type) {
	case string:
		return strings.Fields(v)
	case []any:
		var out []string

		for _, s := range v {
			if str, ok := s.(string); ok {
				out = append(out, str)
			}
		}

		return out
	}

	return nil
}
