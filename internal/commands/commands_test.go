package commands

import (
	"path/filepath"
	"testing"

	"github.com/jtyr/mcp-markdown/internal/testutil"
)

func TestParse(t *testing.T) {
	c, err := Parse("pr", []byte("---\ndescription: Create a PR\narguments:\n"+
		"  - name: ticket\n    description: Jira ticket\n    required: true\n  - draft\n---\n\n# Pull request\n\nBody\n"))
	if err != nil {
		t.Fatal(err)
	}

	if c.Description != "Create a PR" || c.Title != "Pull request" || len(c.Arguments) != 2 ||
		c.Arguments[0] != (Argument{Name: "ticket", Description: "Jira ticket", Required: true}) ||
		c.Arguments[1] != (Argument{Name: "draft"}) || c.Body != "# Pull request\n\nBody\n" {
		t.Errorf("unexpected command: %+v", c)
	}

	c, err = Parse("fix", []byte("# Fix issue\n\nFix $ARGUMENTS.\n"))
	if err != nil {
		t.Fatal(err)
	}

	if c.Description != "Fix issue" || len(c.Arguments) != 1 || c.Arguments[0].Name != "arguments" {
		t.Errorf("expected the default argument: %+v", c)
	}

	c, err = Parse("plain", []byte("No heading, no arguments.\n"))
	if err != nil {
		t.Fatal(err)
	}

	if c.Description != "" || len(c.Arguments) != 0 {
		t.Errorf("unexpected command: %+v", c)
	}

	for name, content := range map[string]string{
		"invalid name": "---\narguments:\n  - foo bar\n---\n",
		"duplicate":    "---\narguments:\n  - a\n  - a\n---\n",
		"invalid yaml": "---\narguments: [\n---\n",
		"unclosed":     "---\ndescription: x\n",
	} {
		if _, err := Parse("x", []byte(content)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestRender(t *testing.T) {
	c, err := Parse("pr", []byte("---\narguments:\n  - name: ticket\n    required: true\n  - draft\n---\n"+
		"Ticket: {{ ticket }}/{{ticket}}, draft: {{ draft }}, all: $ARGUMENTS, other: {{ other }} $1\n"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := c.Render(map[string]string{"ticket": "ABC-1", "unknown": "x"})
	if err != nil {
		t.Fatal(err)
	}

	if want := "Ticket: ABC-1/ABC-1, draft: , all: ABC-1, other: {{ other }} $1\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	got, _ = c.Render(map[string]string{"ticket": "ABC-1", "draft": "yes"})
	if want := "Ticket: ABC-1/ABC-1, draft: yes, all: ABC-1 yes, other: {{ other }} $1\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	if _, err := c.Render(nil); err == nil {
		t.Error("expected an error for a missing required argument")
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	testutil.ConfigMapDir(t, dir, map[string]string{
		"commit.md": "# Commit\n",
		"review.md": "# Review\n",
	})
	testutil.WriteFile(t, filepath.Join(dir, "git", "commit.md"), "# Git commit\n")
	testutil.WriteFile(t, filepath.Join(dir, "git-commit.md"), "# Duplicate\n")
	testutil.WriteFile(t, filepath.Join(dir, "broken.md"), "---\narguments: [\n---\n")

	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, c := range s.All() {
		names = append(names, c.Name)
	}

	if len(names) != 3 || names[0] != "commit" || names[1] != "git-commit" || names[2] != "review" {
		t.Errorf("unexpected commands: %v", names)
	}

	if len(s.LoadErrors()) != 2 {
		t.Errorf("expected 2 errors, got %v", s.LoadErrors())
	}

	if _, ok := s.Get("review"); !ok {
		t.Error("command not found")
	}
}
