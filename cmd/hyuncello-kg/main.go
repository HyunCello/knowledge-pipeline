package main

import (
	"os"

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
		newVersionCmd(),
		newQueryCmd(),
		newStatsCmd(),
		newHopCmd(),
		newGetNodeCmd(),
		newExtractCmd(),
		newInsertCmd(),
		newIngestCmd(),
		newAlembicCmd(),
		newCommunityCmd(),
		newMCPCmd(),
		newMigrateCmd(),
	)

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}
