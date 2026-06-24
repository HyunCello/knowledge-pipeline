package mcpserver

import (
	"github.com/spf13/cobra"
)

func NewMCPCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Start MCP server (stdio or http transport) exposing KG tools to AI agents",
		Long: `Start a Model Context Protocol (MCP) server.

Exposes the following tools to MCP clients (e.g. Hermes, Claude Desktop):
  - search:    KG²RAG search (graph + vector + keyword → RRF)
  - get_node:  Retrieve a node by ID or description
  - hop:       1-hop or 2-hop graph traversal
  - stats:     Knowledge graph statistics

Transports:
  stdio (default):  For local clients that spawn the binary as a subprocess
  http:              For remote clients — listens on --addr (default :9100)
                     Endpoint: http://<addr>/mcp

Configuration is loaded from the same config.yaml / env vars as the rest of the CLI.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			t, _ := cmd.Flags().GetString("transport")
			addr, _ := cmd.Flags().GetString("addr")
			return RunMCP(MCPTransport(t), addr)
		},
	}
	cmd.Flags().String("transport", "stdio", "Transport: stdio or http")
	cmd.Flags().String("addr", ":9100", "Listen address for http transport (e.g. :9100 or 127.0.0.1:9100)")

	return cmd
}
