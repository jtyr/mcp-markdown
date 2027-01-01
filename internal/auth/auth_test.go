package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
)

func TestStaticToken(t *testing.T) {
	v, err := StaticToken([]string{"one", " two "})
	if err != nil {
		t.Fatal(err)
	}

	for _, tok := range []string{"one", "two"} {
		if _, err := v(context.Background(), tok, nil); err != nil {
			t.Errorf("token %q rejected: %v", tok, err)
		}
	}

	if _, err := v(context.Background(), "three", nil); !errors.Is(err, sdkauth.ErrInvalidToken) {
		t.Errorf("expected ErrInvalidToken, got %v", err)
	}

	if _, err := StaticToken([]string{" "}); err == nil {
		t.Error("expected an error for no tokens")
	}
}

type fakeIssuer struct {
	*httptest.Server
	signer jose.Signer
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}

	f := &fakeIssuer{signer: signer}
	mux := http.NewServeMux()
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)

	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                f.URL,
			"jwks_uri":                              f.URL + "/keys",
			"authorization_endpoint":                f.URL + "/auth",
			"token_endpoint":                        f.URL + "/token",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})

	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"},
		}})
	})

	return f
}

func (f *fakeIssuer) token(t *testing.T, aud string, extra map[string]any) string {
	t.Helper()

	claims := jwt.Claims{
		Issuer:   f.URL,
		Subject:  "user-1",
		Audience: jwt.Audience{aud},
		Expiry:   jwt.NewNumericDate(time.Now().Add(time.Hour)),
		IssuedAt: jwt.NewNumericDate(time.Now()),
	}

	tok, err := jwt.Signed(f.signer).Claims(claims).Claims(extra).Serialize()
	if err != nil {
		t.Fatal(err)
	}

	return tok
}

func TestOIDC(t *testing.T) {
	f := newFakeIssuer(t)

	v, err := OIDC(OIDCConfig{
		IssuerURL:     f.URL,
		Audiences:     []string{"claude-code", "opencode"},
		AllowedGroups: []string{"devs"},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()

	info, err := v(ctx, f.token(t, "opencode", map[string]any{"email": "me@example.com", "groups": []string{"devs"}}), nil)
	if err != nil {
		t.Fatal(err)
	}

	if info.UserID != "me@example.com" || info.Expiration.IsZero() {
		t.Errorf("unexpected token info: %+v", info)
	}

	tests := map[string]string{
		"wrong audience": f.token(t, "other", map[string]any{"groups": []string{"devs"}}),
		"wrong group":    f.token(t, "claude-code", map[string]any{"groups": []string{"ops"}}),
		"no groups":      f.token(t, "claude-code", nil),
		"garbage":        "not-a-jwt",
	}

	for name, tok := range tests {
		if _, err := v(ctx, tok, nil); !errors.Is(err, sdkauth.ErrInvalidToken) {
			t.Errorf("%s: expected ErrInvalidToken, got %v", name, err)
		}
	}
}

func TestOIDCUnreachable(t *testing.T) {
	v, err := OIDC(OIDCConfig{IssuerURL: "http://127.0.0.1:1", Audiences: []string{"x"}})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := v(context.Background(), "token", nil); err == nil || errors.Is(err, sdkauth.ErrInvalidToken) {
		t.Errorf("expected a discovery error, got %v", err)
	}

	if _, err := OIDC(OIDCConfig{IssuerURL: "http://x"}); err == nil {
		t.Error("expected an error for missing audiences")
	}
}
