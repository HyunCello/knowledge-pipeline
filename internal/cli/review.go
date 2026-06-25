package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hyuncello/kg/internal/ingest"
	"github.com/spf13/cobra"
)

func NewReviewCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "review",
		Short: "Review and confirm/reject auto-made disambiguation decisions",
		Long: `Review pending entity disambiguation decisions.

During ingest, the resolver may automatically resolve ambiguous names
(e.g., "영훈" → 천영훈 or 이영훈) based on channel activity data.
These decisions are logged as "pending" for user review.

Subcommands:
  review              List pending decisions
  review confirm <id> Confirm a decision (makes it permanent)
  review reject <id>  Reject a decision (next ingest creates separate nodes)
  review stats        Show decision log statistics
`,
	}

	var note string

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List pending disambiguation decisions",
		RunE: func(cmd *cobra.Command, args []string) error {
			dl := loadDecisionLog()
			pending := dl.PendingDecisions()
			if len(pending) == 0 {
				fmt.Println("No pending decisions.")
				return nil
			}
			fmt.Printf("Pending disambiguation decisions (%d):\n\n", len(pending))
			for _, d := range pending {
				fmt.Printf("  ID: %s\n", d.ID)
				fmt.Printf("    Name:      %s\n", d.Name)
				fmt.Printf("    Channel:   %s\n", d.Channel)
				fmt.Printf("    ResolvedTo: %s\n", d.ResolvedTo)
				fmt.Printf("    Method:    %s\n", d.Method)
				fmt.Printf("    Candidates: %v\n", d.Candidates)
				fmt.Printf("    Time:      %s\n\n", d.Timestamp)
			}
			fmt.Println("To confirm: hyuncello-kg review confirm <id>")
			fmt.Println("To reject:  hyuncello-kg review reject <id>")
			return nil
		},
	}

	confirmCmd := &cobra.Command{
		Use:   "confirm <id>",
		Short: "Confirm a pending decision",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dl := loadDecisionLog()
			if err := dl.ConfirmDecision(args[0], note); err != nil {
				return fmt.Errorf("confirm: %w", err)
			}
			fmt.Printf("Decision %s confirmed.\n", args[0])
			return nil
		},
	}

	rejectCmd := &cobra.Command{
		Use:   "reject <id>",
		Short: "Reject a pending decision",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dl := loadDecisionLog()
			if err := dl.RejectDecision(args[0], note); err != nil {
				return fmt.Errorf("reject: %w", err)
			}
			fmt.Printf("Decision %s rejected. Next ingest will create separate nodes.\n", args[0])
			return nil
		},
	}

	statsCmd := &cobra.Command{
		Use:   "stats",
		Short: "Show decision log statistics",
		RunE: func(cmd *cobra.Command, args []string) error {
			dl := loadDecisionLog()
			fmt.Printf("Decision log: %s\n", dl.Stats())
			return nil
		},
	}

	confirmCmd.Flags().StringVarP(&note, "note", "n", "", "Optional review note")
	rejectCmd.Flags().StringVarP(&note, "note", "n", "", "Optional review note")

	cmd.AddCommand(listCmd, confirmCmd, rejectCmd, statsCmd)
	return cmd
}

func loadDecisionLog() *ingest.DecisionLog {
	workspaceDir := filepath.Join(os.Getenv("HOME"), ".hermes/plugins/hyuncello_kg/workspace")
	decisionLogPath := filepath.Join(workspaceDir, "review", "decisions.json")
	return ingest.NewDecisionLog(decisionLogPath)
}

// init ensures the review command is available
var _ = strings.TrimSpace
