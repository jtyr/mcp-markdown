// Package metrics defines the Prometheus metrics of the server.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// Loaded is the number of currently loaded items per kind (rules or
	// commands).
	Loaded = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "mcp_markdown_loaded",
		Help: "Number of currently loaded items.",
	}, []string{"kind"})

	// LoadErrors is the number of files skipped in the last reload.
	LoadErrors = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "mcp_markdown_load_errors",
		Help: "Number of files that failed to load in the last reload.",
	}, []string{"kind"})

	// Reloads counts the reloads of the directories.
	Reloads = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "mcp_markdown_reloads_total",
		Help: "Number of reloads of the directories.",
	}, []string{"kind", "result"})

	// ToolCalls counts the tool calls.
	ToolCalls = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "mcp_markdown_tool_calls_total",
		Help: "Number of tool calls.",
	}, []string{"tool"})

	// Served counts how many times each rule or command was returned to a
	// client.
	Served = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "mcp_markdown_served_total",
		Help: "Number of times a rule or a command was returned to a client.",
	}, []string{"kind", "name"})
)
