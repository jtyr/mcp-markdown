package rules

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jtyr/mcp-markdown/internal/testutil"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    Rule
		wantErr bool
	}{
		{
			name:    "no front matter",
			content: "# YAML formatting\n\nUse 2 spaces.\n",
			want:    Rule{Title: "YAML formatting", Body: "# YAML formatting\n\nUse 2 spaces.\n"},
		},
		{
			name: "full front matter",
			content: "---\ntitle: Terraform\ndescription: How to write and apply Terraform\n" +
				"paths:\n  - \"**/*.tf\"\ntools:\n  - terraform\ntags: iac\n---\n\n# Heading\n",
			want: Rule{
				Title:       "Terraform",
				Description: "How to write and apply Terraform",
				Paths:       []string{"**/*.tf"},
				Tools:       []string{"terraform"},
				Tags:        []string{"iac"},
				Body:        "# Heading\n",
			},
		},
		{
			name:    "title from heading",
			content: "---\npaths: \"*.go\"\n---\nIntro\n\n# Go rules\n",
			want:    Rule{Title: "Go rules", Paths: []string{"*.go"}, Body: "Intro\n\n# Go rules\n"},
		},
		{
			name:    "CRLF line endings",
			content: "---\r\ntools: helm\r\n---\r\n# Helm\r\n",
			want:    Rule{Title: "Helm", Tools: []string{"helm"}, Body: "# Helm\n"},
		},
		{
			name:    "empty front matter",
			content: "---\n---\n# Empty\n",
			want:    Rule{Title: "Empty", Body: "# Empty\n"},
		},
		{
			name:    "unclosed front matter",
			content: "---\npaths: foo\n# Heading\n",
			wantErr: true,
		},
		{
			name:    "invalid paths",
			content: "---\npaths:\n  foo: bar\n---\n",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse("test", []byte(tt.content))
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if got.Title != tt.want.Title || got.Description != tt.want.Description || got.Body != tt.want.Body ||
				!slices.Equal(got.Paths, tt.want.Paths) || !slices.Equal(got.Tools, tt.want.Tools) ||
				!slices.Equal(got.Tags, tt.want.Tags) {
				t.Errorf("got %+v, want %+v", *got, tt.want)
			}
		})
	}
}

func testSet(t *testing.T) *Set {
	t.Helper()

	files := map[string]string{
		"yaml":        "---\npaths:\n  - \"**/*.{yaml,yml}\"\n---\n# YAML formatting\n",
		"helm":        "---\npaths:\n  - \"**/Chart.yaml\"\n  - \"**/templates/**\"\n---\n# Helm chart formatting\n",
		"pre-commit":  "---\npaths:\n  - .pre-commit-config.yaml\n---\n# pre-commit\n",
		"terraform":   "---\npaths:\n  - \"**/*.tf\"\n---\n# Terraform formatting\n",
		"github-repo": "# GitHub repository\n\nRules for bootstrapping a new repository.\n",
		"github-actions": "---\npaths:\n  - .github/workflows/*.yaml\n" +
			"description: How to write GitHub workflows and actions\n---\n# GitHub Actions\n",
		"git":  "# Git rules\n",
		"jira": "---\ntools:\n  - acli\n  - jira\ntags:\n  - ticket\n---\n# Jira ticket creation\n",
	}

	var list []*Rule

	for name, content := range files {
		r, err := Parse(name, []byte(content))
		if err != nil {
			t.Fatal(err)
		}

		list = append(list, r)
	}

	return NewSet(list)
}

func names(matches []Match) []string {
	var out []string
	for _, m := range matches {
		out = append(out, m.Rule.Name)
	}

	return out
}

func TestFind(t *testing.T) {
	s := testSet(t)

	tests := []struct {
		name string
		q    Query
		want []string
	}{
		{name: "relative yaml", q: Query{Paths: []string{"foo/bar.yml"}}, want: []string{"yaml"}},
		{name: "absolute chart", q: Query{Paths: []string{"/home/me/repo/charts/app/Chart.yaml"}}, want: []string{"helm", "yaml"}},
		{name: "template", q: Query{Paths: []string{"charts/app/templates/deployment.yaml"}}, want: []string{"helm", "yaml"}},
		{name: "root file", q: Query{Paths: []string{"/repo/.pre-commit-config.yaml"}}, want: []string{"pre-commit", "yaml"}},
		{name: "dot prefix", q: Query{Paths: []string{"./main.tf"}}, want: []string{"terraform"}},
		{name: "workflow", q: Query{Paths: []string{".github/workflows/pr.yaml"}}, want: []string{"github-actions", "yaml"}},
		{name: "no match", q: Query{Paths: []string{"main.go"}}, want: nil},
		{name: "tool by name", q: Query{Tools: []string{"terraform"}}, want: []string{"terraform"}},
		{name: "tool with args", q: Query{Tools: []string{"git commit -m foo"}}, want: []string{"git"}},
		{name: "tool from front matter", q: Query{Tools: []string{"JIRA"}}, want: []string{"jira"}},
		{name: "tools override name", q: Query{Tools: []string{"jira"}}, want: []string{"jira"}},
		{name: "query", q: Query{Text: "create a new GitHub repository"}, want: []string{"github-repo"}},
		{name: "query workflow", q: Query{Text: "write a GitHub workflow"}, want: []string{"github-actions"}},
		{name: "query tag", q: Query{Text: "open a ticket"}, want: []string{"jira"}},
		{name: "query no match", q: Query{Text: "bake a cake"}, want: nil},
		{
			name: "combined",
			q:    Query{Paths: []string{"main.tf"}, Tools: []string{"git"}, Text: "github repository"},
			want: []string{"git", "terraform", "github-repo"},
		},
		{name: "limit", q: Query{Text: "github", MaxTextResults: 1}, want: []string{"github-actions"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.Find(tt.q)
			if err != nil {
				t.Fatal(err)
			}

			if !slices.Equal(names(got), tt.want) {
				t.Errorf("got %v, want %v", names(got), tt.want)
			}
		})
	}

	if _, err := s.Find(Query{Text: "a the"}); !errors.Is(err, ErrEmptyQuery) {
		t.Errorf("expected ErrEmptyQuery, got %v", err)
	}
}

func TestGet(t *testing.T) {
	s := testSet(t)

	for _, n := range []string{"yaml", "yaml.md", " yaml "} {
		if _, ok := s.Get(n); !ok {
			t.Errorf("rule %q not found", n)
		}
	}

	if _, ok := s.Get("nope"); ok {
		t.Error("unexpected rule")
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	testutil.ConfigMapDir(t, dir, map[string]string{
		"yaml.md": "---\npaths: \"*.yaml\"\n---\n# YAML\n",
		"helm.md": "# Helm\n",
	})
	testutil.WriteFile(t, filepath.Join(dir, "broken.md"), "---\npaths: [\n---\n")

	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, r := range s.All() {
		got = append(got, r.Name)
	}

	if want := []string{"helm", "yaml"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	if len(s.LoadErrors()) != 1 {
		t.Errorf("expected 1 error, got %v", s.LoadErrors())
	}
}
