package cli

import (
	"fmt"

	"github.com/hyuncello/kg/internal/app"
	"github.com/spf13/cobra"
)

var (
	version   = "0.1.0"
	buildDate = "unknown"
	gitCommit = "unknown"
)

func NewVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("hyuncello-kg %s\n", version)
			fmt.Printf("  commit:  %s\n", gitCommit)
			fmt.Printf("  built:   %s\n", buildDate)
			fmt.Printf("  go:      %s\n", app.GoVersion())
		},
	}
}
