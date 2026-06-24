package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/hyuncello/kg/config"
	"github.com/hyuncello/kg/internal/chunk"
	"github.com/hyuncello/kg/internal/ingest/kakao"
	"github.com/hyuncello/kg/internal/storeinit"
)

func ingestKakao(ctx context.Context, chatIDs []string, dryRun bool, limit int, dbPath string, incremental bool) error {
	// Resolve auth from KakaoTalk local DBs
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("get home dir: %w", err)
	}

	fmt.Printf("Ingest source: kakao\n")
	fmt.Printf("  Resolving KakaoTalk auth...\n")

	userID, uuid, dbFiles, err := kakao.ResolveAuth(homeDir)
	if err != nil {
		return fmt.Errorf("kakao auth: %w\n\nInstall KakaoTalk Mac app and log in first: https://www.kakao.com/talk/mac", err)
	}

	if len(chatIDs) > 0 {
		fmt.Printf("  chats:   %s\n", strings.Join(chatIDs, ", "))
	} else {
		fmt.Printf("  chats:   all (default)\n")
	}
	fmt.Printf("  dry-run: %v\n", dryRun)
	fmt.Printf("  incremental: %v\n", incremental)
	fmt.Printf("  limit:   %d\n", limit)
	fmt.Printf("  DB files: %d\n", len(dbFiles))
	fmt.Println()

	ingester := kakao.NewKakaoIngester(userID, uuid, dbFiles, chatIDs, limit, dryRun)

	// For incremental mode, open GraphStore early
	if incremental && !dryRun {
		cfg, err := config.Load("")
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		effectiveDBPath := dbPath
		if effectiveDBPath == "" {
			effectiveDBPath = cfg.DBPath
		}
		gs, cleanup, err := storeinit.OpenGraphStoreOnly(cfg, effectiveDBPath)
		if err != nil {
			return fmt.Errorf("open graph store for watermark: %w", err)
		}
		defer cleanup()
		ingester.SetIncremental(gs)
	}

	if dryRun {
		result, err := ingester.Ingest(ctx, nil)
		if err != nil {
			return fmt.Errorf("kakao ingest: %w", err)
		}
		printKakaoIngestResult(result)
		return nil
	}

	pipeline, cleanup, err := NewPipeline(dbPath, chunk.NewKakaoChunker())
	if err != nil {
		return err
	}
	defer cleanup()

	result, err := ingester.Ingest(ctx, pipeline)
	if err != nil {
		return fmt.Errorf("kakao ingest: %w", err)
	}
	printKakaoIngestResult(result)

	return nil
}

func printKakaoIngestResult(r *kakao.KakaoIngestResult) {
	fmt.Println()
	fmt.Printf("Ingest complete:\n")
	fmt.Printf("  Chats:    %d\n", r.ChatsFetched)
	fmt.Printf("  Messages: %d\n", r.MessagesFetched)
	fmt.Printf("  Users:    %d\n", r.UsersFetched)
	fmt.Printf("  Nodes upserted:  %d\n", r.NodesUpserted)
	fmt.Printf("  Edges upserted:  %d\n", r.EdgesUpserted)
}
