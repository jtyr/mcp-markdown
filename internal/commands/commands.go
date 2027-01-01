// Package commands loads custom slash commands written in Markdown. The
// commands are served as MCP prompts.
package commands

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/jtyr/mcp-markdown/internal/mdfs"
)

// ArgumentsPlaceholder is replaced by the values of all arguments.
const ArgumentsPlaceholder = "$ARGUMENTS"

// defaultArgument is declared automatically if the command doesn't declare
// any argument but uses the $ARGUMENTS placeholder.
var defaultArgument = Argument{
	Name:        "arguments",
	Description: "Arguments of the command",
}

// Argument is an argument of a command.
type Argument struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Required    bool   `yaml:"required"`
}

// UnmarshalYAML accepts the argument as a mapping or as a plain name.
func (a *Argument) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		a.Name = value.Value

		return nil
	}

	type plain Argument

	return value.Decode((*plain)(a))
}

// Command is a single command.
type Command struct {
	// Name is the name of the command derived from the file path ("/" is
	// replaced by "-", e.g. "git/commit" becomes "git-commit").
	Name string
	// Title is the title from the front matter or the first heading.
	Title string
	// Description is shown to the user when selecting the command.
	Description string
	// Arguments of the command in the order they are passed.
	Arguments []Argument
	// Body is the Markdown template without the front matter.
	Body string
}

type frontMatter struct {
	Title       string     `yaml:"title"`
	Description string     `yaml:"description"`
	Arguments   []Argument `yaml:"arguments"`
}

var (
	headingRe  = regexp.MustCompile(`(?m)^#\s+(.+?)\s*#*\s*$`)
	argNameRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
	nameCharRe = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)
)

// NameFromPath converts the file name (without the extension) to the name
// of the command.
func NameFromPath(p string) string {
	return strings.Trim(nameCharRe.ReplaceAllString(p, "-"), "-")
}

// Parse parses the content of a command file. The front matter is optional.
func Parse(name string, content []byte) (*Command, error) {
	fm, body, err := mdfs.SplitFrontMatter(content)
	if err != nil {
		return nil, err
	}

	c := &Command{
		Name: name,
		Body: strings.Trim(string(body), "\n") + "\n",
	}

	if fm != nil {
		var meta frontMatter
		if err := yaml.Unmarshal(fm, &meta); err != nil {
			return nil, fmt.Errorf("invalid front matter: %w", err)
		}

		c.Title = strings.TrimSpace(meta.Title)
		c.Description = strings.TrimSpace(meta.Description)

		seen := map[string]bool{}

		for _, a := range meta.Arguments {
			a.Name = strings.TrimSpace(a.Name)
			a.Description = strings.TrimSpace(a.Description)

			if !argNameRe.MatchString(a.Name) {
				return nil, fmt.Errorf("invalid argument name %q", a.Name)
			}

			if seen[a.Name] {
				return nil, fmt.Errorf("duplicate argument %q", a.Name)
			}

			seen[a.Name] = true
			c.Arguments = append(c.Arguments, a)
		}
	}

	if len(c.Arguments) == 0 && strings.Contains(c.Body, ArgumentsPlaceholder) {
		c.Arguments = []Argument{defaultArgument}
	}

	if c.Title == "" {
		if m := headingRe.FindStringSubmatch(c.Body); m != nil {
			c.Title = m[1]
		}
	}

	if c.Description == "" {
		c.Description = c.Title
	}

	return c, nil
}

// Render returns the body with the placeholders replaced by the argument
// values:
//
//   - {{ name }} (or {{name}}) is replaced by the value of the declared
//     argument "name" (empty if not given);
//   - $ARGUMENTS is replaced by the values of all declared arguments in their
//     order, separated by a space.
//
// Missing required arguments are reported as an error.
func (c *Command) Render(args map[string]string) (string, error) {
	var (
		all     []string
		missing []string
		pairs   []string
	)

	for _, a := range c.Arguments {
		v := strings.TrimSpace(args[a.Name])

		if v == "" && a.Required {
			missing = append(missing, a.Name)
		}

		if v != "" {
			all = append(all, v)
		}

		pairs = append(pairs, "{{ "+a.Name+" }}", v, "{{"+a.Name+"}}", v)
	}

	if len(missing) > 0 {
		return "", fmt.Errorf("missing required argument(s): %s", strings.Join(missing, ", "))
	}

	pairs = append(pairs, ArgumentsPlaceholder, strings.Join(all, " "))

	return strings.NewReplacer(pairs...).Replace(c.Body), nil
}

// Set is an immutable collection of commands.
type Set struct {
	commands []*Command
	byName   map[string]*Command
	// Errors contains the files that could not be loaded.
	Errors []error
}

// NewSet creates a set from the given commands.
func NewSet(commands []*Command) *Set {
	s := &Set{byName: make(map[string]*Command, len(commands))}

	for _, c := range commands {
		s.byName[c.Name] = c
	}

	for _, c := range s.byName {
		s.commands = append(s.commands, c)
	}

	sort.Slice(s.commands, func(i, j int) bool { return s.commands[i].Name < s.commands[j].Name })

	return s
}

// Load reads all commands from the directory (see mdfs.ReadDir). Files that
// cannot be parsed or whose name collides with another command are reported
// in Set.Errors and skipped.
func Load(dir string) (*Set, error) {
	files, errs, err := mdfs.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var (
		list []*Command
		seen = map[string]string{}
	)

	for _, f := range files {
		name := NameFromPath(f.Name)

		if prev, ok := seen[name]; ok {
			errs = append(errs, fmt.Errorf("%s: command %q is already defined by %s", f.Path, name, prev))

			continue
		}

		c, err := Parse(name, f.Content)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f.Path, err))

			continue
		}

		seen[name] = f.Path
		list = append(list, c)
	}

	s := NewSet(list)
	s.Errors = errs

	return s, nil
}

// All returns all commands sorted by name.
func (s *Set) All() []*Command {
	return s.commands
}

// Len returns the number of commands.
func (s *Set) Len() int {
	return len(s.commands)
}

// LoadErrors returns the errors of the files that were skipped.
func (s *Set) LoadErrors() []error {
	return s.Errors
}

// Get returns the command by its name.
func (s *Set) Get(name string) (*Command, bool) {
	c, ok := s.byName[name]

	return c, ok
}
