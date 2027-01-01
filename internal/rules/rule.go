// Package rules loads Markdown rules from a directory and finds the rules
// relevant to file paths, tools or tasks.
package rules

import (
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/jtyr/mcp-markdown/internal/mdfs"
)

// Rule is a single Markdown rule.
type Rule struct {
	// Name is the path of the file relative to the rules directory without
	// the .md extension (e.g. "yaml" or "github/actions").
	Name string `json:"name"`
	// Title is the title from the front matter or the first heading.
	Title string `json:"title,omitempty"`
	// Description is a one-line description of the rule.
	Description string `json:"description,omitempty"`
	// Paths are glob patterns of the files the rule applies to.
	Paths []string `json:"paths,omitempty"`
	// Tools are the names of the CLI tools the rule applies to.
	Tools []string `json:"tools,omitempty"`
	// Tags are additional keywords used when searching.
	Tags []string `json:"tags,omitempty"`
	// Body is the Markdown content without the front matter.
	Body string `json:"-"`
	// Raw is the full content of the file.
	Raw string `json:"-"`
}

type frontMatter struct {
	Title       string      `yaml:"title"`
	Description string      `yaml:"description"`
	Paths       stringOrSeq `yaml:"paths"`
	Tools       stringOrSeq `yaml:"tools"`
	Tags        stringOrSeq `yaml:"tags"`
}

// stringOrSeq accepts a single string or a list of strings.
type stringOrSeq []string

func (s *stringOrSeq) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		*s = []string{value.Value}

		return nil
	case yaml.SequenceNode:
		var list []string
		if err := value.Decode(&list); err != nil {
			return err
		}

		*s = list

		return nil
	default:
		return fmt.Errorf("line %d: expected a string or a list of strings", value.Line)
	}
}

var headingRe = regexp.MustCompile(`(?m)^#\s+(.+?)\s*#*\s*$`)

// Parse parses the content of a rule file. The front matter is optional.
func Parse(name string, content []byte) (*Rule, error) {
	r := &Rule{
		Name: name,
		Raw:  string(content),
	}

	fm, body, err := mdfs.SplitFrontMatter(content)
	if err != nil {
		return nil, err
	}

	if fm != nil {
		var meta frontMatter
		if err := yaml.Unmarshal(fm, &meta); err != nil {
			return nil, fmt.Errorf("invalid front matter: %w", err)
		}

		r.Title = strings.TrimSpace(meta.Title)
		r.Description = strings.TrimSpace(meta.Description)
		r.Paths = clean(meta.Paths)
		r.Tools = clean(meta.Tools)
		r.Tags = clean(meta.Tags)
	}

	r.Body = strings.TrimLeft(string(body), "\n")

	if r.Title == "" {
		if m := headingRe.FindStringSubmatch(r.Body); m != nil {
			r.Title = m[1]
		}
	}

	return r, nil
}

// Summary returns the description or, if empty, the title of the rule.
func (r *Rule) Summary() string {
	if r.Description != "" {
		return r.Description
	}

	return r.Title
}

func clean(list []string) []string {
	var out []string

	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}

	return out
}
