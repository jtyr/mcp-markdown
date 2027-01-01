package server

import (
	"context"
	"encoding/json"
	"io"

	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jtyr/mcp-markdown/internal/auth"
	"github.com/jtyr/mcp-markdown/internal/commands"
	"github.com/jtyr/mcp-markdown/internal/rules"
	"github.com/jtyr/mcp-markdown/internal/store"
	"github.com/jtyr/mcp-markdown/internal/testutil"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	for name, content := range files {
		testutil.WriteFile(t, filepath.Join(dir, name), content)
	}

	return dir
}

func newStore(t *testing.T, files map[string]string) *store.Store[*rules.Set] {
	t.Helper()

	s := store.New("rules", writeFiles(t, files), rules.NewSet(nil), rules.Load, discard)
	if err := s.Reload(); err != nil {
		t.Fatal(err)
	}

	return s
}

func newCommandsStore(t *testing.T, files map[string]string) *store.Store[*commands.Set] {
	t.Helper()

	s := store.New("commands", writeFiles(t, files), commands.NewSet(nil), commands.Load, discard)
	if err := s.Reload(); err != nil {
		t.Fatal(err)
	}

	return s
}

var testFiles = map[string]string{
	"yaml.md":        "---\npaths:\n  - \"**/*.{yaml,yml}\"\n---\n\n# YAML formatting\n\nUse 2 spaces.\n",
	"terraform.md":   "---\npaths:\n  - \"**/*.tf\"\ndescription: Terraform files and CLI\n---\n# Terraform\n\nRun plan first.\n",
	"github-repo.md": "# GitHub repository\n\nBootstrap steps.\n",
}

func connect(t *testing.T, s *Server, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()

	if _, err := s.MCP().Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}

	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, opts).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = cs.Close() })

	return cs
}

func callText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()

	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}

	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}

	return b.String(), res.IsError
}

func TestTools(t *testing.T) {
	rulesStore := newStore(t, testFiles)
	s := New(rulesStore, nil, Options{Name: "team-rules", Logger: discard, MaxQueryResults: 3})
	cs := connect(t, s, nil)

	if info := cs.InitializeResult().ServerInfo; info.Name != "team-rules" || info.Title != "Markdown rules" {
		t.Errorf("unexpected server info: %+v", info)
	}

	if got := cs.InitializeResult().Instructions; got != DefaultInstructions {
		t.Errorf("unexpected instructions: %q", got)
	}

	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(tools.Tools) != 3 {
		t.Errorf("expected 3 tools, got %d", len(tools.Tools))
	}

	text, isErr := callText(t, cs, "list_rules", nil)
	if isErr || !strings.Contains(text, "- terraform: Terraform files and CLI (files: **/*.tf)") ||
		!strings.Contains(text, "- github-repo: GitHub repository\n") {
		t.Errorf("unexpected list_rules output:\n%s", text)
	}

	text, isErr = callText(t, cs, "get_rule", map[string]any{"name": "yaml"})
	if isErr || !strings.Contains(text, "Use 2 spaces.") || strings.Contains(text, "paths:") {
		t.Errorf("unexpected get_rule output:\n%s", text)
	}

	text, isErr = callText(t, cs, "get_rule", map[string]any{"name": "nope"})
	if !isErr || !strings.Contains(text, "- yaml") {
		t.Errorf("unexpected get_rule error output:\n%s", text)
	}

	text, isErr = callText(t, cs, "find_rules", map[string]any{"paths": []string{"infra/main.tf", "values.yaml"}})
	if isErr || !strings.Contains(text, "Found 2 rule(s): terraform, yaml.") || !strings.Contains(text, "Run plan first.") {
		t.Errorf("unexpected find_rules output:\n%s", text)
	}

	text, _ = callText(t, cs, "find_rules", map[string]any{"query": "create a GitHub repository"})
	if !strings.Contains(text, `<rule name="github-repo"`) || strings.Contains(text, `name="yaml"`) {
		t.Errorf("unexpected find_rules query output:\n%s", text)
	}

	text, isErr = callText(t, cs, "find_rules", map[string]any{"paths": []string{"main.go"}})
	if isErr || !strings.HasPrefix(text, "No rule matched.") || !strings.Contains(text, "- terraform") {
		t.Errorf("unexpected find_rules no-match output:\n%s", text)
	}

	_, isErr = callText(t, cs, "find_rules", map[string]any{})
	if !isErr {
		t.Error("expected an error for an empty find_rules call")
	}
}

func TestResources(t *testing.T) {
	rulesStore := newStore(t, testFiles)
	s := New(rulesStore, nil, Options{Logger: discard})

	listChanged := make(chan struct{}, 10)
	updated := make(chan string, 10)

	cs := connect(t, s, &mcp.ClientOptions{
		ResourceListChangedHandler: func(context.Context, *mcp.ResourceListChangedRequest) {
			listChanged <- struct{}{}
		},
		ResourceUpdatedHandler: func(_ context.Context, req *mcp.ResourceUpdatedNotificationRequest) {
			updated <- req.Params.URI
		},
	})

	ctx := context.Background()

	res, err := cs.ListResources(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(res.Resources) != 3 || res.Resources[0].URI != "rule://github-repo" {
		t.Fatalf("unexpected resources: %+v", res.Resources)
	}

	templates, err := cs.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(templates.ResourceTemplates) != 1 {
		t.Errorf("unexpected templates: %+v", templates.ResourceTemplates)
	}

	read, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "rule://yaml"})
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(read.Contents[0].Text, "paths:") {
		t.Errorf("expected the raw file content, got %q", read.Contents[0].Text)
	}

	if _, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "rule://nope"}); err == nil {
		t.Error("expected an error for a missing resource")
	}

	if err := cs.Subscribe(ctx, &mcp.SubscribeParams{URI: "rule://yaml"}); err != nil {
		t.Fatal(err)
	}

	// The server registers the subscription asynchronously.
	time.Sleep(200 * time.Millisecond)

	// Change one rule, add one and remove one.
	dir := rulesStore.Dir()
	write := func(name, content string) {
		testutil.WriteFile(t, filepath.Join(dir, name), content)
	}

	write("yaml.md", "# YAML v2\n")
	write("go.md", "# Go\n")

	if err := os.Remove(filepath.Join(dir, "terraform.md")); err != nil {
		t.Fatal(err)
	}

	if err := rulesStore.Reload(); err != nil {
		t.Fatal(err)
	}

	select {
	case uri := <-updated:
		if uri != "rule://yaml" {
			t.Errorf("unexpected updated resource %q", uri)
		}
	case <-time.After(2 * time.Second):
		t.Error("no resource updated notification")
	}

	select {
	case <-listChanged:
	case <-time.After(2 * time.Second):
		t.Error("no resource list changed notification")
	}

	res, err = cs.ListResources(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}

	var uris []string
	for _, r := range res.Resources {
		uris = append(uris, r.URI)
	}

	if strings.Join(uris, ",") != "rule://github-repo,rule://go,rule://yaml" {
		t.Errorf("unexpected resources after reload: %v", uris)
	}
}

func TestHTTPToken(t *testing.T) {
	rulesStore := newStore(t, testFiles)
	s := New(rulesStore, nil, Options{Logger: discard})

	v, err := auth.StaticToken([]string{"secret"})
	if err != nil {
		t.Fatal(err)
	}

	h, err := s.Handler(HTTPOptions{Stateless: true, Verifier: v, Logger: discard})
	if err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(h)
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", resp.StatusCode)
	}

	for _, p := range []string{"/healthz", "/readyz", "/metrics"} {
		resp, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: expected 200, got %d", p, resp.StatusCode)
		}
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint:   ts.URL + "/mcp",
		HTTPClient: &http.Client{Transport: bearer{token: "secret"}},
	}

	cs, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()

	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "find_rules",
		Arguments: map[string]any{"tools": []string{"terraform"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	if text := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, "Run plan first.") {
		t.Errorf("unexpected output: %s", text)
	}
}

func TestHTTPOAuthMetadata(t *testing.T) {
	rulesStore := newStore(t, testFiles)
	s := New(rulesStore, nil, Options{Logger: discard})

	v, err := auth.OIDC(auth.OIDCConfig{IssuerURL: "http://127.0.0.1:1/dex", Audiences: []string{"mcp"}})
	if err != nil {
		t.Fatal(err)
	}

	h, err := s.Handler(HTTPOptions{
		Verifier: v,
		OAuth: &OAuthOptions{
			ResourceURL:          "https://mcp.example.com/mcp",
			AuthorizationServers: []string{"https://dex.example.com"},
			Scopes:               []string{"openid"},
		},
		Logger: discard,
	})
	if err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(h)
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	want := `resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource/mcp"`
	if got := resp.Header.Get("WWW-Authenticate"); resp.StatusCode != http.StatusUnauthorized || !strings.Contains(got, want) {
		t.Errorf("unexpected response %d with WWW-Authenticate %q", resp.StatusCode, got)
	}

	for _, p := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource"} {
		resp, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}

		var meta map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()

		if meta["resource"] != "https://mcp.example.com/mcp" {
			t.Errorf("%s: unexpected metadata %v", p, meta)
		}
	}
}

type bearer struct {
	token string
}

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)

	return http.DefaultTransport.RoundTrip(req)
}

func TestPrompts(t *testing.T) {
	commandsStore := newCommandsStore(t, map[string]string{
		"pr.md": "---\ndescription: Create a pull request\narguments:\n  - name: ticket\n    required: true\n---\n" +
			"Create a PR for {{ ticket }}.\n",
		"review.md": "# Review the code\n\nReview $ARGUMENTS.\n",
	})
	s := New(newStore(t, testFiles), commandsStore, Options{Logger: discard})

	listChanged := make(chan struct{}, 10)
	cs := connect(t, s, &mcp.ClientOptions{
		PromptListChangedHandler: func(context.Context, *mcp.PromptListChangedRequest) {
			listChanged <- struct{}{}
		},
	})

	ctx := context.Background()

	prompts, err := cs.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(prompts.Prompts) != 2 || prompts.Prompts[0].Name != "pr" || !prompts.Prompts[0].Arguments[0].Required ||
		prompts.Prompts[1].Description != "Review the code" || prompts.Prompts[1].Arguments[0].Name != "arguments" {
		t.Fatalf("unexpected prompts: %+v", prompts.Prompts)
	}

	res, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: "pr", Arguments: map[string]string{"ticket": "ABC-1"}})
	if err != nil {
		t.Fatal(err)
	}

	if text := res.Messages[0].Content.(*mcp.TextContent).Text; text != "Create a PR for ABC-1.\n" || res.Messages[0].Role != "user" {
		t.Errorf("unexpected prompt: %q", text)
	}

	if _, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: "pr"}); err == nil {
		t.Error("expected an error for a missing required argument")
	}

	if _, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: "nope"}); err == nil {
		t.Error("expected an error for an unknown prompt")
	}

	// Change the body only (no list change), add and remove a command.
	dir := commandsStore.Dir()
	testutil.WriteFile(t, filepath.Join(dir, "review.md"), "# Review the code\n\nReview $ARGUMENTS carefully.\n")
	testutil.WriteFile(t, filepath.Join(dir, "commit.md"), "# Commit\n")

	if err := os.Remove(filepath.Join(dir, "pr.md")); err != nil {
		t.Fatal(err)
	}

	if err := commandsStore.Reload(); err != nil {
		t.Fatal(err)
	}

	select {
	case <-listChanged:
	case <-time.After(2 * time.Second):
		t.Error("no prompt list changed notification")
	}

	prompts, err = cs.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(prompts.Prompts) != 2 || prompts.Prompts[0].Name != "commit" || prompts.Prompts[1].Name != "review" {
		t.Errorf("unexpected prompts after reload: %+v", prompts.Prompts)
	}

	res, err = cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: "review", Arguments: map[string]string{"arguments": "main.go"}})
	if err != nil {
		t.Fatal(err)
	}

	if text := res.Messages[0].Content.(*mcp.TextContent).Text; !strings.Contains(text, "Review main.go carefully.") {
		t.Errorf("unexpected prompt after reload: %q", text)
	}
}
