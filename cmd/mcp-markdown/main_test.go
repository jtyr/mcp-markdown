package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// parse parses the arguments and the environment without running the server.
func parse(t *testing.T, args ...string) (*config, error) {
	t.Helper()

	var parsed *config

	cmd := newCommand(func(_ context.Context, c *config) error {
		parsed = c

		return nil
	})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)

	if err := cmd.Execute(); err != nil {
		return nil, err
	}

	return parsed, nil
}

func TestFlagsAndEnv(t *testing.T) {
	t.Setenv("MCP_MARKDOWN_NAME", "from-env")
	t.Setenv("MCP_MARKDOWN_RULES_DIR", "/env/rules")
	t.Setenv("MCP_MARKDOWN_WATCH", "false")

	c, err := parse(t, "--rules-dir=/flag/rules", "--max-query-results=5")
	if err != nil {
		t.Fatal(err)
	}

	if c.name != "from-env" {
		t.Errorf("name = %q, want the value from the environment", c.name)
	}

	if c.rulesDir != "/flag/rules" {
		t.Errorf("rulesDir = %q, want the flag to take precedence", c.rulesDir)
	}

	if c.watch {
		t.Error("watch = true, want false from the environment")
	}

	if c.maxQueryResults != 5 {
		t.Errorf("maxQueryResults = %d, want 5", c.maxQueryResults)
	}
}

func TestInvalidEnv(t *testing.T) {
	t.Setenv("MCP_MARKDOWN_MAX_QUERY_RESULTS", "many")

	if _, err := parse(t); err == nil || !strings.Contains(err.Error(), "MCP_MARKDOWN_MAX_QUERY_RESULTS") {
		t.Fatalf("err = %v, want an error naming the variable", err)
	}
}

func TestUnknownArgs(t *testing.T) {
	if _, err := parse(t, "extra"); err == nil {
		t.Fatal("want an error for positional arguments")
	}
}

func TestLogger(t *testing.T) {
	var buf bytes.Buffer

	logger, err := newLogger(&config{logLevel: "info", logFormat: "json"}, &buf)
	if err != nil {
		t.Fatal(err)
	}

	logger.Debug("hidden")
	logger.Info("Hello", "kind", "rules")

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("not a single JSON line: %q: %v", buf.String(), err)
	}

	if entry["msg"] != "Hello" || entry["kind"] != "rules" || entry["level"] != "info" {
		t.Errorf("unexpected entry %v", entry)
	}

	for _, format := range []string{"logfmt", "text"} {
		if _, err := newLogger(&config{logLevel: "debug", logFormat: format}, &buf); err != nil {
			t.Errorf("format %s: %v", format, err)
		}
	}

	if _, err := newLogger(&config{logLevel: "loud", logFormat: "json"}, &buf); err == nil {
		t.Error("want an error for an invalid level")
	}

	if _, err := newLogger(&config{logLevel: "info", logFormat: "xml"}, &buf); err == nil {
		t.Error("want an error for an invalid format")
	}
}
