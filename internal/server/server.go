// Package server implements the MCP server that serves the rules.
package server

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jtyr/mcp-markdown/internal/commands"
	"github.com/jtyr/mcp-markdown/internal/metrics"
	"github.com/jtyr/mcp-markdown/internal/rules"
	"github.com/jtyr/mcp-markdown/internal/store"
)

const (
	// URIScheme is the scheme of the rule resources.
	URIScheme = "rule://"
	mimeType  = "text/markdown"
)

// Options configure the server.
type Options struct {
	// Name, Title and Version identify the server.
	Name    string
	Title   string
	Version string
	// Instructions sent to the clients. Defaults to DefaultInstructions.
	Instructions string
	// MaxQueryResults limits the number of rules returned by find_rules for
	// the free-text query.
	MaxQueryResults int
	Logger          *slog.Logger
}

// Server wraps the MCP server and keeps its resources in sync with the rules.
type Server struct {
	mcp      *mcp.Server
	store    *store.Store[*rules.Set]
	commands *store.Store[*commands.Set]
	opts     Options

	mu        sync.Mutex
	resources map[string]resourceState
	prompts   map[string]*commands.Command
}

type resourceState struct {
	resource *mcp.Resource
	raw      string
}

// New creates the MCP server serving the rules and the commands. The
// commands store is optional.
func New(rulesStore *store.Store[*rules.Set], commandsStore *store.Store[*commands.Set], opts Options) *Server {
	if opts.Instructions == "" {
		opts.Instructions = DefaultInstructions
	}

	if opts.Name == "" {
		opts.Name = "mcp-markdown"
	}

	if opts.Title == "" {
		opts.Title = "Markdown rules"
	}

	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}

	s := &Server{
		store:     rulesStore,
		commands:  commandsStore,
		opts:      opts,
		resources: map[string]resourceState{},
		prompts:   map[string]*commands.Command{},
	}

	s.mcp = mcp.NewServer(&mcp.Implementation{
		Name:    opts.Name,
		Title:   opts.Title,
		Version: opts.Version,
	}, &mcp.ServerOptions{
		Instructions: opts.Instructions,
		Logger:       opts.Logger,
		// Advertise tools, resources and prompts with change notifications
		// and resource subscriptions. Disable the deprecated logging
		// capability.
		Capabilities: &mcp.ServerCapabilities{
			Tools:     &mcp.ToolCapabilities{ListChanged: true},
			Resources: &mcp.ResourceCapabilities{ListChanged: true, Subscribe: true},
			Prompts:   &mcp.PromptCapabilities{ListChanged: true},
		},
		// The SDK tracks the subscriptions, nothing else is needed.
		SubscribeHandler:   func(context.Context, *mcp.SubscribeRequest) error { return nil },
		UnsubscribeHandler: func(context.Context, *mcp.UnsubscribeRequest) error { return nil },
	})

	s.addTools()

	s.mcp.AddResourceTemplate(&mcp.ResourceTemplate{
		Name:        "rule",
		Title:       "Rule by name",
		Description: "A Markdown rule by its name as returned by list_rules.",
		MIMEType:    mimeType,
		URITemplate: URIScheme + "{+name}",
	}, s.readResource)

	s.syncResources(rulesStore.Current())
	rulesStore.Subscribe(func(_, cur *rules.Set) { s.syncResources(cur) })

	if commandsStore != nil {
		s.syncPrompts(commandsStore.Current())
		commandsStore.Subscribe(func(_, cur *commands.Set) { s.syncPrompts(cur) })
	}

	return s
}

// MCP returns the underlying MCP server.
func (s *Server) MCP() *mcp.Server {
	return s.mcp
}

// syncResources adds, updates and removes the resources so they match the
// set of rules and notifies the subscribers about changed content.
func (s *Server) syncResources(set *rules.Set) {
	s.mu.Lock()
	defer s.mu.Unlock()

	seen := map[string]bool{}

	var updated []string

	for _, r := range set.All() {
		uri := URIScheme + r.Name
		seen[uri] = true

		res := &mcp.Resource{
			URI:         uri,
			Name:        r.Name,
			Title:       r.Title,
			Description: resourceDescription(r),
			MIMEType:    mimeType,
			Size:        int64(len(r.Raw)),
		}

		old, ok := s.resources[uri]
		if ok && old.raw == r.Raw {
			continue
		}

		if !ok || !sameResource(old.resource, res) {
			s.mcp.AddResource(res, s.readResource)
		}

		if ok {
			updated = append(updated, uri)
		}

		s.resources[uri] = resourceState{resource: res, raw: r.Raw}
	}

	var removed []string

	for uri := range s.resources {
		if !seen[uri] {
			removed = append(removed, uri)
			delete(s.resources, uri)
		}
	}

	if len(removed) > 0 {
		s.mcp.RemoveResources(removed...)
	}

	for _, uri := range updated {
		if err := s.mcp.ResourceUpdated(context.Background(), &mcp.ResourceUpdatedNotificationParams{URI: uri}); err != nil {
			s.opts.Logger.Warn("Failed to notify about updated resource", "uri", uri, "error", err)
		}
	}
}

func sameResource(a, b *mcp.Resource) bool {
	return a.Name == b.Name && a.Title == b.Title && a.Description == b.Description && a.Size == b.Size
}

func resourceDescription(r *rules.Rule) string {
	var parts []string

	if r.Description != "" {
		parts = append(parts, r.Description)
	}

	if len(r.Paths) > 0 {
		parts = append(parts, "Files: "+strings.Join(r.Paths, ", "))
	}

	if len(r.Tools) > 0 {
		parts = append(parts, "Tools: "+strings.Join(r.Tools, ", "))
	}

	return strings.Join(parts, ". ")
}

func (s *Server) readResource(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	uri := req.Params.URI

	r, ok := s.store.Current().Get(strings.TrimPrefix(uri, URIScheme))
	if !ok || !strings.HasPrefix(uri, URIScheme) {
		return nil, mcp.ResourceNotFoundError(uri)
	}

	metrics.Served.WithLabelValues("rule", r.Name).Inc()

	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{
			{
				URI:      uri,
				MIMEType: mimeType,
				Text:     r.Raw,
			},
		},
	}, nil
}

// ListRulesInput is the input of the list_rules tool.
type ListRulesInput struct{}

// GetRuleInput is the input of the get_rule tool.
type GetRuleInput struct {
	Name string `json:"name" jsonschema:"Name of the rule as returned by list_rules (e.g. yaml)."`
}

// FindRulesInput is the input of the find_rules tool.
type FindRulesInput struct {
	Paths []string `json:"paths,omitempty" jsonschema:"Paths of the files you are going to create or edit (relative to the repository root or absolute)."`
	Tools []string `json:"tools,omitempty" jsonschema:"Names of the CLI tools you are going to run (e.g. terraform, helm, gh)."`
	Query string   `json:"query,omitempty" jsonschema:"Short description of the task (e.g. create a GitHub repository)."`
}

func (s *Server) addTools() {
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: new(false)}

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:  "find_rules",
		Title: "Find rules",
		Description: "Find the rules for the files you are going to create or edit, the CLI tools you are going to run " +
			"or the task you are going to do, and return their full content. Call it before you create or edit a " +
			"file, run a CLI tool (e.g. terraform, helm, gh, git) or start a task (e.g. creating a Helm chart or a " +
			"GitHub repository), and follow every rule it returns. Give at least one of paths, tools or query. If " +
			"nothing matches, the list of all available rules is returned.",
		Annotations: readOnly,
	}, s.findRules)

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "list_rules",
		Title:       "List rules",
		Description: "List all available rules with their descriptions and the files and tools they apply to.",
		Annotations: readOnly,
	}, s.listRules)

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "get_rule",
		Title:       "Get rule",
		Description: "Return the full Markdown content of a rule by its name as returned by list_rules.",
		Annotations: readOnly,
	}, s.getRule)
}

func textResult(text string, isError bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
		IsError: isError,
	}
}

func (s *Server) listRules(_ context.Context, _ *mcp.CallToolRequest, _ ListRulesInput) (*mcp.CallToolResult, any, error) {
	metrics.ToolCalls.WithLabelValues("list_rules").Inc()

	set := s.store.Current()
	if set.Len() == 0 {
		return textResult("No rules are available.", false), nil, nil
	}

	return textResult(formatList(set), false), nil, nil
}

func (s *Server) getRule(_ context.Context, _ *mcp.CallToolRequest, in GetRuleInput) (*mcp.CallToolResult, any, error) {
	metrics.ToolCalls.WithLabelValues("get_rule").Inc()

	set := s.store.Current()

	r, ok := set.Get(in.Name)
	if !ok {
		return textResult(fmt.Sprintf("Rule %q doesn't exist. Available rules:\n\n%s", in.Name, formatList(set)), true), nil, nil
	}

	metrics.Served.WithLabelValues("rule", r.Name).Inc()

	return textResult(formatRule(r, nil), false), nil, nil
}

func (s *Server) findRules(_ context.Context, _ *mcp.CallToolRequest, in FindRulesInput) (*mcp.CallToolResult, any, error) {
	metrics.ToolCalls.WithLabelValues("find_rules").Inc()

	set := s.store.Current()

	matches, err := set.Find(rules.Query{
		Paths:          in.Paths,
		Tools:          in.Tools,
		Text:           in.Query,
		MaxTextResults: s.opts.MaxQueryResults,
	})
	if err != nil {
		return textResult(err.Error(), true), nil, nil
	}

	if len(matches) == 0 {
		if set.Len() == 0 {
			return textResult("No rule matched. No rules are available.", false), nil, nil
		}

		return textResult("No rule matched. If one of the following rules is relevant, read it with get_rule, "+
			"otherwise continue without a rule.\n\n"+formatList(set), false), nil, nil
	}

	var b strings.Builder

	names := make([]string, 0, len(matches))
	for _, m := range matches {
		names = append(names, m.Rule.Name)
	}

	fmt.Fprintf(&b, "Found %d rule(s): %s. Follow them while working on the matched files, tools or tasks.\n",
		len(matches), strings.Join(names, ", "))

	for _, m := range matches {
		metrics.Served.WithLabelValues("rule", m.Rule.Name).Inc()

		b.WriteString("\n")
		b.WriteString(formatRule(m.Rule, m.Reasons))
	}

	return textResult(b.String(), false), nil, nil
}

func formatList(set *rules.Set) string {
	var b strings.Builder

	for _, r := range set.All() {
		fmt.Fprintf(&b, "- %s", r.Name)

		if sum := r.Summary(); sum != "" {
			fmt.Fprintf(&b, ": %s", sum)
		}

		var extra []string

		if len(r.Paths) > 0 {
			extra = append(extra, "files: "+strings.Join(r.Paths, ", "))
		}

		if len(r.Tools) > 0 {
			extra = append(extra, "tools: "+strings.Join(r.Tools, ", "))
		}

		if len(r.Tags) > 0 {
			extra = append(extra, "tags: "+strings.Join(r.Tags, ", "))
		}

		if len(extra) > 0 {
			fmt.Fprintf(&b, " (%s)", strings.Join(extra, "; "))
		}

		b.WriteString("\n")
	}

	return b.String()
}

func formatRule(r *rules.Rule, reasons []string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "<rule name=%q uri=%q>\n", r.Name, URIScheme+r.Name)

	if len(reasons) > 0 {
		fmt.Fprintf(&b, "Matched by: %s\n\n", strings.Join(slices.Compact(reasons), "; "))
	}

	b.WriteString(strings.TrimRight(r.Body, "\n"))
	b.WriteString("\n</rule>\n")

	return b.String()
}
