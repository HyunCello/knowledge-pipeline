package main

import (
	"os"

	"github.com/hyuncello/kg/internal/cli"
	"github.com/hyuncello/kg/internal/mcpserver"
	"github.com/spf13/cobra"
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "hyuncello-kg",
		Short: "hyuncello-kg — Knowledge Graph CLI powered by Go + DuckDB",
		Long: `hyuncello-kg is a high-performance knowledge graph CLI tool.
It provides 3-way parallel search (graph + vector + keyword),
DuckDB-native storage, and LLM-powered entity extraction.`,
	}

	rootCmd.AddCommand(
		cli.NewVersionCmd(),
		cli.NewQueryCmd(),
		cli.NewStatsCmd(),
		cli.NewHopCmd(),
		cli.NewGetNodeCmd(),
		cli.NewExtractCmd(),
		cli.NewInsertCmd(),
		cli.NewIngestCmd(),
		cli.NewAlembicCmd(),
		cli.NewCommunityCmd(),
		cli.NewReviewCmd(),
		mcpserver.NewMCPCmd(),
		cli.NewMigrateCmd(),
		cli.NewDefragCmd(),
		cli.NewProcessQueuedCmd(),
	)

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}