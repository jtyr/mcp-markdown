package rules

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/jtyr/mcp-markdown/internal/mdfs"
)

// Set is an immutable collection of rules.
type Set struct {
	rules  []*Rule
	byName map[string]*Rule
	// Errors contains the files that could not be loaded.
	Errors []error
}

// NewSet creates a set from the given rules.
func NewSet(rules []*Rule) *Set {
	s := &Set{
		byName: make(map[string]*Rule, len(rules)),
	}

	for _, r := range rules {
		s.byName[r.Name] = r
	}

	for _, r := range s.byName {
		s.rules = append(s.rules, r)
	}

	sort.Slice(s.rules, func(i, j int) bool { return s.rules[i].Name < s.rules[j].Name })

	return s
}

// Load reads all rules from the directory (see mdfs.ReadDir). Files that
// cannot be parsed are reported in Set.Errors and skipped.
func Load(dir string) (*Set, error) {
	files, errs, err := mdfs.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var rules []*Rule

	for _, f := range files {
		r, err := Parse(f.Name, f.Content)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f.Path, err))

			continue
		}

		rules = append(rules, r)
	}

	s := NewSet(rules)
	s.Errors = errs

	return s, nil
}

// LoadErrors returns the errors of the files that were skipped.
func (s *Set) LoadErrors() []error {
	return s.Errors
}

// All returns all rules sorted by name.
func (s *Set) All() []*Rule {
	return s.rules
}

// Len returns the number of rules.
func (s *Set) Len() int {
	return len(s.rules)
}

// Get returns the rule by its name. The name can also be given with the .md
// extension.
func (s *Set) Get(name string) (*Rule, bool) {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".md")
	r, ok := s.byName[name]

	return r, ok
}

// Match is a rule found by Find together with the reasons why it matched.
type Match struct {
	Rule    *Rule
	Reasons []string
	score   int
}

// Query is the input of Find.
type Query struct {
	// Paths are file paths (relative or absolute).
	Paths []string
	// Tools are names of CLI tools.
	Tools []string
	// Text is a free-text description of the task.
	Text string
	// MaxTextResults limits the number of rules returned for the text
	// search. Path and tool matches are never limited. Zero means no limit.
	MaxTextResults int
}

// ErrEmptyQuery is returned by Find when the query has no criteria.
var ErrEmptyQuery = errors.New("at least one of paths, tools or query must be given")

// Find returns the rules matching the query. Rules matched by a path or a
// tool come first (sorted by name), followed by the best text matches.
func (s *Set) Find(q Query) ([]Match, error) {
	paths := clean(q.Paths)
	tools := clean(q.Tools)
	words := tokenize(q.Text)

	if len(paths) == 0 && len(tools) == 0 && len(words) == 0 {
		return nil, ErrEmptyQuery
	}

	var exact, text []Match

	for _, r := range s.rules {
		var reasons []string

		for _, p := range paths {
			if pattern, ok := matchPath(r.Paths, p); ok {
				reasons = append(reasons, fmt.Sprintf("path %q matches %q", p, pattern))
			}
		}

		for _, t := range tools {
			if matchTool(r, t) {
				reasons = append(reasons, fmt.Sprintf("tool %q", t))
			}
		}

		if len(reasons) > 0 {
			exact = append(exact, Match{Rule: r, Reasons: reasons})

			continue
		}

		if score, hits := textScore(r, words); score > 0 {
			text = append(text, Match{
				Rule:    r,
				Reasons: []string{"query matches " + strings.Join(hits, ", ")},
				score:   score,
			})
		}
	}

	sort.SliceStable(text, func(i, j int) bool { return text[i].score > text[j].score })

	// Keep only the matches that are reasonably close to the best one.
	if len(text) > 0 {
		n := 0
		for n < len(text) && text[n].score*2 > text[0].score {
			n++
		}

		text = text[:n]
	}

	if q.MaxTextResults > 0 && len(text) > q.MaxTextResults {
		text = text[:q.MaxTextResults]
	}

	return append(exact, text...), nil
}

// matchPath matches the file path against the patterns. The patterns are
// relative to an unknown root (usually the repository root) so the pattern is
// matched against every trailing part of the path. For example the path
// "/home/me/repo/charts/app/Chart.yaml" is matched as
// "home/me/repo/charts/app/Chart.yaml", "me/repo/charts/app/Chart.yaml", ...,
// "Chart.yaml".
func matchPath(patterns []string, p string) (string, bool) {
	p = path.Clean(filepath.ToSlash(strings.TrimSpace(p)))
	p = strings.TrimLeft(p, "/")

	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}

	if p == "" || p == "." {
		return "", false
	}

	parts := strings.Split(p, "/")

	for _, pattern := range patterns {
		pattern = strings.TrimPrefix(pattern, "./")

		for i := range parts {
			if ok, _ := doublestar.Match(pattern, strings.Join(parts[i:], "/")); ok {
				return pattern, true
			}
		}
	}

	return "", false
}

// matchTool matches the tool name against the tools of the rule. If the rule
// doesn't define any tools, the rule name (or its last path element) is used.
func matchTool(r *Rule, tool string) bool {
	tool = strings.ToLower(strings.TrimSpace(tool))

	// Use only the command name (e.g. "terraform plan" -> "terraform").
	if f := strings.Fields(tool); len(f) > 0 {
		tool = path.Base(f[0])
	}

	candidates := r.Tools
	if len(candidates) == 0 {
		candidates = []string{path.Base(r.Name)}
	}

	for _, c := range candidates {
		if strings.EqualFold(c, tool) {
			return true
		}
	}

	return false
}

var stopWords = map[string]bool{
	"a": true, "an": true, "and": true, "any": true, "are": true, "for": true,
	"from": true, "how": true, "into": true, "new": true, "of": true,
	"on": true, "or": true, "the": true, "this": true, "to": true,
	"use": true, "using": true, "want": true, "what": true, "when": true,
	"with": true,
}

func tokenize(s string) []string {
	f := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})

	seen := map[string]bool{}

	var out []string

	for _, w := range f {
		if len(w) < 2 || stopWords[w] || seen[w] {
			continue
		}

		seen[w] = true
		out = append(out, w)
	}

	return out
}

// textScore returns the number of query words found in the metadata of the
// rule. The name, tools and tags weight more than the title and description.
func textScore(r *Rule, words []string) (int, []string) {
	if len(words) == 0 {
		return 0, nil
	}

	strong := tokenize(strings.Join(append(append([]string{r.Name}, r.Tools...), r.Tags...), " "))
	weak := tokenize(r.Title + " " + r.Description)

	score := 0

	var hits []string

	for _, w := range words {
		switch {
		case containsWord(strong, w):
			score += 2
		case containsWord(weak, w):
			score++
		default:
			continue
		}

		hits = append(hits, fmt.Sprintf("%q", w))
	}

	return score, hits
}

// containsWord reports whether the list contains the word. Words of at least
// 4 characters also match by prefix (e.g. "repo" and "repository").
func containsWord(list []string, w string) bool {
	for _, l := range list {
		if l == w {
			return true
		}

		if len(l) >= 4 && len(w) >= 4 && (strings.HasPrefix(l, w) || strings.HasPrefix(w, l)) {
			return true
		}
	}

	return false
}
