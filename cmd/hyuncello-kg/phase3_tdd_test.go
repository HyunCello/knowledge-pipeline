package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Phase 3 TDD: reindex 패키지 삭제 후 검증
//
// 테스트 케이스:
// 1. internal/reindex 디렉토리가 존재하지 않아야 함
// 2. cmd/hyuncello-kg/reindex.go 파일이 존재하지 않아야 함
// 3. 어떤 Go 파일도 "internal/reindex"을 import하지 않아야 함
// 4. main.go의 AddCommand 호출에 newReindexCmd가 없어야 함
// 5. "reindex" 서브커맨드가 rootCmd에 등록되지 않아야 함

func TestReindexDirRemoved(t *testing.T) {
	reindexPath := filepath.Join("..", "..", "internal", "reindex")
	if _, err := os.Stat(reindexPath); !os.IsNotExist(err) {
		t.Errorf("internal/reindex directory should not exist")
	}
}

func TestReindexGoFileRemoved(t *testing.T) {
	reindexFile := filepath.Join(".", "reindex.go")
	if _, err := os.Stat(reindexFile); !os.IsNotExist(err) {
		t.Errorf("cmd/hyuncello-kg/reindex.go should not exist")
	}
}

func TestNoReindexImports(t *testing.T) {
	// 모든 .go 파일에서 "internal/reindex" import 검색
	var found []string
	err := filepath.WalkDir(filepath.Join("..", ".."), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if strings.Contains(string(data), `"github.com/hyuncello/kg/internal/reindex"`) {
			// skip this test file itself (it contains the string in test assertions)
			if strings.HasSuffix(path, "phase3_tdd_test.go") {
				return nil
			}
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk error: %v", err)
	}
	if len(found) > 0 {
		t.Errorf("files still importing internal/reindex: %v", found)
	}
}

func TestNoNewReindexCmd(t *testing.T) {
	// main.go에서 newReindexCmd 참조 제거 확인
	data, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	content := string(data)
	if strings.Contains(content, "newReindexCmd") {
		t.Errorf("main.go still references newReindexCmd")
	}
	if strings.Contains(content, "newReindexCmd()") {
		t.Errorf("main.go still calls newReindexCmd()")
	}
}

func TestNoReindexSubcommand(t *testing.T) {
	data, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	content := string(data)
	// "reindex" 키워드가 서브커맨드로 남아있는지 확인
	// (주석이나 다른 문맥에서는 허용)
	lines := strings.Split(content, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.Contains(trimmed, "reindex") && !strings.HasPrefix(trimmed, "//") {
			t.Errorf("main.go still has 'reindex' reference: %s", trimmed)
		}
	}
}
