package server

import (
	"context"
	"fmt"
	"reflect"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jtyr/mcp-markdown/internal/commands"
	"github.com/jtyr/mcp-markdown/internal/metrics"
)

// syncPrompts adds, updates and removes the prompts so they match the set of
// commands. The SDK notifies the clients about the changed list.
func (s *Server) syncPrompts(set *commands.Set) {
	s.mu.Lock()
	defer s.mu.Unlock()

	seen := map[string]bool{}

	for _, c := range set.All() {
		seen[c.Name] = true

		if old, ok := s.prompts[c.Name]; ok && reflect.DeepEqual(old, c) {
			continue
		}

		// Only the metadata is part of the prompt list; the handler always
		// renders the current version of the command.
		old, ok := s.prompts[c.Name]
		if !ok || old.Title != c.Title || old.Description != c.Description || !reflect.DeepEqual(old.Arguments, c.Arguments) {
			s.mcp.AddPrompt(newPrompt(c), s.getPrompt)
		}

		s.prompts[c.Name] = c
	}

	var removed []string

	for name := range s.prompts {
		if !seen[name] {
			removed = append(removed, name)
			delete(s.prompts, name)
		}
	}

	if len(removed) > 0 {
		s.mcp.RemovePrompts(removed...)
	}
}

func newPrompt(c *commands.Command) *mcp.Prompt {
	p := &mcp.Prompt{
		Name:        c.Name,
		Title:       c.Title,
		Description: c.Description,
	}

	for _, a := range c.Arguments {
		p.Arguments = append(p.Arguments, &mcp.PromptArgument{
			Name:        a.Name,
			Description: a.Description,
			Required:    a.Required,
		})
	}

	return p
}

func (s *Server) getPrompt(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	c, ok := s.commands.Current().Get(req.Params.Name)
	if !ok {
		return nil, fmt.Errorf("unknown command %q", req.Params.Name)
	}

	text, err := c.Render(req.Params.Arguments)
	if err != nil {
		return nil, err
	}

	metrics.Served.WithLabelValues("command", c.Name).Inc()

	return &mcp.GetPromptResult{
		Description: c.Description,
		Messages: []*mcp.PromptMessage{
			{
				Role:    "user",
				Content: &mcp.TextContent{Text: text},
			},
		},
	}, nil
}
