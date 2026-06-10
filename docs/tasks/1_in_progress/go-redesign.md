# hyuncello-kg Go 재설계 문서

> 작성일: 2026-06-11
> 갱신일: 2026-06-12
> 상태: Phase 2 완료 (model/store 구현 완료, query 파이프라인 구현 중)

---

## 1. 배경 및 동기

현재 Python 구현(60 .py 파일 / 12,905줄)은 기능적으로 완성되었으나, 다음 한계가 뚜렷하다.

- 3-way 검색이 순차에 가까움 → Python asyncio는 단일 스레드 이벤트 루프 → 고루틴 진짜 병렬
- DuckDB 쿼리 오버헤드 → Python duckdb 바인딩 경유 → go-duckdb 네이티브
- MeCab 콜드스타트 → 매 프로세스 재초기화 → Go 바이너리 내 상주
- 프로세스 기동 시간 → Python 인터프리터 + 임포트 체인 → 정적 바이너리 < 50ms
- 타입 안전성 → Protocol은 런타임 검증 → Go interface 컴파일 타임 검증

**핵심 원칙**: Python은 `__init__.py` + `hermes/provider.py` 얇은 래퍼만 남기고, **나머지 전부 Go 바이너리로 교체**한다. Go 프로젝트는 플러그인 루트에 직접 배치 (`go/` 서브디렉토리 사용 안 함).

---

## 2. 프로젝트 구조

Go 프로젝트는 플러그인 루트(`~/.hermes/plugins/hyuncello_kg/`)에 직접 배치한다.
`go/` 서브디렉토리는 사용하지 않는다 — 전부 갈아엎는 게 목적이므로.

```
~/.hermes/plugins/hyuncello_kg/     # 플러그인 루트 = Go 프로젝트 루트
├── cmd/
│   └── hyuncello-kg/              # 단일 바이너리, Cobra 서브커맨드
│       └── main.go
├── internal/
│   ├── model/                     # 데이터 모델
│   │   ├── node.go               # Node, NodeWithAliases
│   │   ├── edge.go               # Edge
│   │   ├── chunk.go               # Chunk (vdb 레코드)
│   │   ├── result.go             # SearchResult, QueryResult, IngestResult, GraphStats
│   │   └── event.go              # Event, EventType
│   ├── store/                     # DuckDB 스토어
│   │   ├── graph_store.go        # GraphStore interface
│   │   ├── duckdb_graph.go       # DuckDB 그래프 구현
│   │   ├── vector_store.go       # VectorStore interface
│   │   ├── duckdb_vector.go      # DuckDB 벡터 구현
│   │   └── schema.go             # DDL + 인덱스
│   ├── query/                     # KG²RAG 검색 파이프라인
│   │   ├── pipeline.go          # 3-way 병렬 → RRF → 결과
│   │   ├── graph_search.go       # 1-hop/2-hop 탐색
│   │   ├── vector_search.go      # array_cosine_similarity
│   │   ├── keyword_search.go     # MeCab 토큰 + LIKE
│   │   ├── rrf.go               # Reciprocal Rank Fusion + reranking
│   │   └── llm_generator.go     # LLM 답변 생성 (OpenAI compat)
│   ├── ingest/                   # 소스 수집
│   │   ├── collector.go          # Collector interface
│   │   ├── linear.go             # Linear GraphQL 수집
│   │   ├── notion.go             # Notion REST 수집
│   │   ├── slack.go              # Slack Web API 수집
│   │   └── orchestrator.go       # 병렬 수집 오케스트레이터
│   ├── refine/                    # 그래프 정제
│   │   ├── cleaner.go            # 고아 노드/엣지 제거
│   │   ├── annotator.go          # 신뢰도/카테고리 주석
│   │   └── stats.go              # 정제 통계
│   ├── sync/                      # Obsidian 동기화
│   │   ├── kg_to_obsidian.go     # KG → 마크다운 파일
│   │   ├── moc_generator.go      # MOC (Map of Content) 생성
│   │   └── validator.go          # 동기화 검증
│   ├── extract/                   # 엔티티 추출
│   │   ├── mecab.go              # MeCab 외부 명령어 바인딩 (권장)
│   │   ├── llm_extract.go        # LLM 기반 엔티티 추출
│   │   ├── dual.go               # 이중 추출 오케스트레이터 (MeCab → LLM)
│   │   └── korean.go             # 한국어 불용어/조사 패턴
│   ├── eventbus/                  # Write-Behind 이벤트 버스
│   │   ├── bus.go                # 이벤트 큐 + 영속화
│   │   └── writer.go             # Single-Writer 루프
│   └── common/                    # 공통 인프라
│       ├── api_client.go         # 재시도 + rate limit + 페이지네이션
│       ├── embed_client.go       # 임베딩 API 클라이언트
│       └── config.go             # 설정 로더 (YAML + env)
├── config/
│   └── config.go                 # 설정 스키마 + 로더
├── hermes/                       # Python — Hermes 인터페이스 래퍼 (Go 완료 후 축소)
│   └── provider.py               # Go subprocess 래퍼 (~100줄)
├── __init__.py                   # re-export만 (16줄)
├── workspace/                    # DuckDB 데이터 파일
│   └── duckdb_kg.duckdb          # nodes 3216 / edges 4000 / vdb 1319
├── docs/                         # 문서
│   ├── architecture.md
│   └── tasks/
│       ├── go-redesign.md         # ← 이 문서
│       └── duckdb_migration.md
├── bin/                          # 빌드 산출물
│   └── hyuncello-kg              # 컴파일된 바이너리
├── go.mod                        # github.com/hyuncello/kg
├── go.sum
├── Makefile
└── scripts/
    └── mecab_setup.sh            # MeCab 사전 설치 스크립트
```

### 삭제 예정 Python 파일 (Go 완료 후)

Go Phase 2 완료 시 삭제:
- `hermes/sync_turn.py`, `hermes/prefetch.py`, `hermes/event_bus.py`
- `hermes/kg_client.py`, `hermes/schemas.py`
- `core/` 전체 (common/, query/, index/, ingest/, refine/, sync/)
- `ports/` 전체 (duckdb_*.py)
- `scripts/linear_to_kg.py`
- `config/base.yaml` (Go config/로 이관)

잔존 Python:
- `__init__.py` (re-export, 16줄)
- `hermes/provider.py` (GoBridge subprocess 래퍼, ~100줄)

---

## 3. Go 인터페이스 정의

### 3.1 GraphStore

```go
// internal/store/graph.go

package store

import "github.com/hyuncello/kg/internal/model"

// GraphStore — 노드/엣지 CRUD + 1-hop/2-hop 탐색 + 통계
type GraphStore interface {
    // 단일 읽기
    GetNode(id string) (*model.Node, error)
    GetNeighbors(id string, hops int) ([]model.Node, error)

    // 단일 쓰기
    UpsertNode(n *model.Node) (bool, error)
    UpsertEdge(e *model.Edge) (bool, error)

    // 벌크 쓰기
    BulkInsertNodes(nodes []model.Node) (int, error)
    BulkInsertEdges(edges []model.Edge) (int, error)

    // 그래프 탐색
    Search1Hop(nodeID string, relation string, limit int) ([]model.HopResult, error)
    Search2Hop(nodeID string) ([]model.HopResult, error)

    // 통계
    Stats() (*model.GraphStats, error)

    // 수명 주기
    Close() error
}
```

### 3.2 VectorStore

```go
// internal/store/vector.go

package store

import "github.com/hyuncello/kg/internal/model"

// VectorStore — 벡터 유사도 검색 + CRUD
type VectorStore interface {
    Upsert(chunk *model.Chunk) (bool, error)
    Search(queryEmbedding []float32, topK int) ([]model.ChunkResult, error)
    Delete(ids []string) (bool, error)
    BulkInsert(chunks []model.Chunk, batchSize int) (int, error)
    Stats() (*model.VectorStats, error)
    Close() error
}
```

### 3.3 Collector (Ingest)

```go
// internal/ingest/collector.go

package ingest

import "github.com/hyuncello/kg/internal/model"

// Collector — 소스별 수집기 인터페이스
type Collector interface {
    // 소스 식별자 ("slack" | "linear" | "notion")
    Source() string

    // 전체 수집
    Collect(opts CollectOptions) (*model.IngestResult, error)

    // 증분 수집 (cursor 기반)
    CollectIncremental(since string, opts CollectOptions) (*model.IngestResult, error)

    // 상태 저장 (checkpoint)
    SaveState(state map[string]string) error
    LoadState() (map[string]string, error)
}

type CollectOptions struct {
    Since      string            // ISO 포맷 시작 시각
    Until      string            // ISO 포맷 종료 시각
    Targets    map[string][]string // 소스별 타겟 지정
    DryRun     bool
    ResetState bool
}
```

### 3.4 데이터 모델

```go
// internal/model/node.go

package model

type Node struct {
    ID          string            `json:"id"`
    Type        string            `json:"type"`
    Description string            `json:"description"`
    Source      string            `json:"source"`
    Category    string            `json:"category"`
    Confidence  float64           `json:"confidence"`
    Rank        string            `json:"rank"`
    CreatedBy   string            `json:"created_by"`
    SourceURI   string            `json:"source_uri,omitempty"`
    ValidFrom   *int64            `json:"valid_from,omitempty"`
    ValidTo     int64             `json:"valid_to"`
    Provenance  map[string]any    `json:"provenance,omitempty"`
    Aliases     []string          `json:"aliases,omitempty"`
    MergeCount  int               `json:"merge_count"`
}
```

```go
// internal/model/edge.go

package model

type Edge struct {
    ID               string         `json:"id"`
    SourceID         string         `json:"source_id"`
    TargetID         string         `json:"target_id"`
    Relation         string         `json:"relation"`
    Weight           float64        `json:"weight"`
    Description      string         `json:"description"`
    Source           string         `json:"source"`
    Category         string         `json:"category"`
    Confidence       float64        `json:"confidence"`
    Rank             string         `json:"rank"`
    CreatedBy        string         `json:"created_by"`
    SourceURI        string         `json:"source_uri,omitempty"`
    ValidFrom        *int64         `json:"valid_from,omitempty"`
    ValidTo          int64          `json:"valid_to"`
    Provenance       map[string]any `json:"provenance,omitempty"`
    ConflictResolution string      `json:"conflict_resolution"`
    Competing        map[string]any `json:"competing,omitempty"`
}
```

```go
// internal/model/chunk.go

package model

type Chunk struct {
    ChunkID       string    `json:"chunk_id"`
    SourceNodeID  string    `json:"source_node_id,omitempty"`
    Source        string    `json:"source"`
    Content       string    `json:"content"`
    Embedding     []float32 `json:"embedding,omitempty"`
    CreatedAt     int64     `json:"created_at,omitempty"`
    DocID         string    `json:"doc_id,omitempty"`
    ChunkIndex    int       `json:"chunk_index,omitempty"`
}

type ChunkResult struct {
    ChunkID   string  `json:"chunk_id"`
    Source    string  `json:"source"`
    Content   string  `json:"content"`
    DocID     string  `json:"doc_id,omitempty"`
    Similarity float64 `json:"similarity"`
}
```

```go
// internal/model/search.go

package model

type SearchResult struct {
    DocID    string  `json:"doc_id"`
    Content  string  `json:"content"`
    Score    float64 `json:"score"`
    Source   string  `json:"source"` // "vector" | "kg" | "keyword"
    Metadata map[string]any `json:"metadata,omitempty"`
}

type QueryResult struct {
    Answer        string         `json:"answer,omitempty"`
    SearchResults []SearchResult `json:"search_results"`
    VectorCount   int            `json:"vector_count"`
    KGCount       int            `json:"kg_count"`
    KeywordCount  int            `json:"keyword_count"`
    SearchOnly    bool           `json:"search_only"`
}

type IngestResult struct {
    Source       string  `json:"source"`
    Collected    int     `json:"collected"`
    Skipped      int     `json:"skipped"`
    Errors       int     `json:"errors"`
    FilesWritten int     `json:"files_written"`
    DurationSec  float64 `json:"duration_s"`
    Details      map[string]any `json:"details,omitempty"`
}

type HopResult struct {
    NodeID        string  `json:"node_id"`
    Type          string  `json:"type"`
    Description   string  `json:"description"`
    Source        string  `json:"source"`
    Confidence    float64 `json:"confidence"`
    EdgeID        string  `json:"edge_id"`
    EdgeSourceID  string  `json:"edge_source_id"`
    EdgeTargetID  string  `json:"edge_target_id"`
    Relation      string  `json:"relation"`
    Weight        float64 `json:"weight"`
    EdgeDesc      string  `json:"edge_description,omitempty"`
    Hop           int     `json:"hop,omitempty"`
    Hop1Relation  string  `json:"hop1_relation,omitempty"`
    IntermediateID string `json:"intermediate_id,omitempty"`
}

type GraphStats struct {
    Nodes      int               `json:"nodes"`
    Edges      int               `json:"edges"`
    VDB        int               `json:"vdb"`
    SourceDist map[string]map[string]int `json:"source_dist"`
}

type VectorStats struct {
    VDB        int               `json:"vdb"`
    SourceDist map[string]int    `json:"source_dist"`
}
```

---

## 4. CLI 서브커맨드 설계

단일 바이너리 `hyuncello-kg` + Cobra 서브커맨드. 모든 출력은 `--json` 플래그로 JSON stdout.

### 4.1 명령어 트리

```
hyuncello-kg
├── query         # KG²RAG 검색 (3-way 병렬 + RRF)
├── ingest        # 소스 수집 (Linear/Notion/Slack)
├── extract       # 엔티티 추출 (MeCab + LLM)
├── prefetch      # 사전 조회 (prefetch)
├── sync-turn     # Hermes 턴 동기화 (엔티티 추출 + 삽입)
├── refine        # 그래프 정제
├── sync          # Obsidian 동기화
├── stats         # KG 통계
└── version       # 버전 정보
```

### 4.2 상세 명령어

#### `query` — KG²RAG 검색

```
hyuncello-kg query --json "ALICE DAIM 프로젝트 상태"
hyuncello-kg query --json --top-k 20 "SW2-116"
hyuncello-kg query --json --mode graph "의존성 관계"
hyuncello-kg query --json --mode vector "인증 로직"
hyuncello-kg query --json --mode keyword "MeCab"
```

| 플래그 | 타입 | 기본값 | 설명 |
|--------|------|--------|------|
| `--json` | bool | false | JSON stdout 출력 |
| `--top-k` | int | 10 | 최대 결과 수 |
| `--mode` | string | "all" | "all" / "graph" / "vector" / "keyword" |

**JSON 출력 스키마**:
```json
{
  "answer": "optional LLM 답변",
  "search_results": [
    {"doc_id": "...", "content": "...", "score": 0.92, "source": "vector"}
  ],
  "vector_count": 5,
  "kg_count": 8,
  "keyword_count": 3
}
```

#### `ingest` — 소스 수집

```
hyuncello-kg ingest --json --source linear --since 2026-06-01
hyuncello-kg ingest --json --source slack,notion --dry-run
hyuncello-kg ingest --json --all
```

| 플래그 | 타입 | 기본값 | 설명 |
|--------|------|--------|------|
| `--source` | string | "" | 쉼표 구분 소스 목록 |
| `--all` | bool | false | 모든 소스 수집 |
| `--since` | string | "" | ISO 포맷 시작 시각 |
| `--until` | string | "" | ISO 포맷 종료 시각 |
| `--dry-run` | bool | false | 수집 시뮬레이션만 |
| `--reset` | string | "" | 상태 리셋할 소스 |

#### `refine` — 그래프 정제

```
hyuncello-kg refine --json --clean --annotate
hyuncello-kg refine --json --stats-only
```

#### `sync` — Obsidian 동기화

```
hyuncello-kg sync --json --vault ~/obsidian/vault
```

#### `sync-turn` — Hermes 턴 동기화

```
hyuncello-kg sync-turn --json --conversation '...'
```

stdin으로 JSON 입력도 지원:
```bash
echo '{"conversation": "...", "turn_number": 5}' | hyuncello-kg sync-turn --json --stdin
```

| 플래그 | 타입 | 기본값 | 설명 |
|--------|------|--------|------|
| `--conversation` | string | "" | 대화 내용 |
| `--stdin` | bool | false | stdin에서 JSON 읽기 |
| `--turn-number` | int | 0 | 턴 번호 |

#### `extract` — 엔티티 추출

```
hyuncello-kg extract --json --text "ALICE DAIM은 SW2-116에 할당됨"
hyuncello-kg extract --json --mode mecab "텍스트"
hyuncello-kg extract --json --mode llm "긴 대화 내용"
```

| 플래그 | 타입 | 기본값 | 설명 |
|--------|------|--------|------|
| `--text` | string | "" | 추출할 텍스트 |
| `--stdin` | bool | false | stdin에서 텍스트 읽기 |
| `--mode` | string | "dual" | "mecab" / "llm" / "dual" |

#### `prefetch` — 사전 조회

```
hyuncello-kg prefetch --json "ALICE DAIM"
```

#### `stats` — KG 통계

```
hyuncello-kg stats --json
```

**JSON 출력 스키마**:
```json
{
  "nodes": 3067,
  "edges": 3773,
  "vdb": 15000,
  "source_dist": {
    "nodes": {"linear": 1200, "slack": 800, "notion": 1067},
    "edges": {"linear": 1500, "slack": 1273, "notion": 1000}
  }
}
```

---

## 5. Python 래퍼 수정안

Hermes 플러그인 인터페이스(`provider.py`)는 Python을 유지하되, 내부 로직을 Go 바이너리 호출로 교체.

### 5.1 수정 원칙

- `provider.py`는 얇은 래퍼 역할만 수행
- 모든 핵심 로직은 `hyuncello-kg` 바이너리에 위임
- 통신: `subprocess.run()` + JSON stdout (CGI 패턴)
- 에러 처리: exit code + stderr 파싱

### 5.2 수정 매핑

| Python 메서드 | Go 명령어 | 비고 |
|---------------|-----------|------|
| `activate()` | `which hyuncello-kg` | 바이너리 존재 확인 |
| `on_memory_read(query)` | `hyuncello-kg query --json "query"` | 3-way 병렬 검색 |
| `on_memory_write(content)` | `hyuncello-kg extract --json --text "content"` | 이중 추출 |
| `sync_turn(conversation, turn)` | `hyuncello-kg sync-turn --json --conversation '...'` | 턴 동기화 |
| `prefetch(query)` | `hyuncello-kg prefetch --json "query"` | 사전 조회 |
| `search(query, top_k)` | `hyuncello-kg query --json --top-k N "query"` | 검색 |
| `insert_entity(name, ...)` | `hyuncello-kg extract --json --mode llm "name: description"` | 엔티티 삽입 |
| `stats()` | `hyuncello-kg stats --json` | 통계 |

### 5.3 래퍼 코드 예시

```python
# hermes/provider.py (수정안)

import json
import logging
import subprocess
import shutil
from pathlib import Path
from typing import Any

logger = logging.getLogger("hermes.memory.hyuncello_kg")

GO_BINARY = "hyuncello-kg"

class GoBridge:
    """Go 바이너리 래퍴 — subprocess + JSON stdout"""

    def __init__(self, binary_path: str | None = None):
        self._binary = binary_path or shutil.which(GO_BINARY)
        if not self._binary:
            raise RuntimeError(f"{GO_BINARY} 바이너리를 찾을 수 없습니다")

    def _run(self, args: list[str], stdin_data: str | None = None, timeout: float = 30.0) -> dict:
        """Go 바이너리 실행 + JSON 파싱"""
        cmd = [self._binary] + args
        try:
            result = subprocess.run(
                cmd,
                input=stdin_data,
                capture_output=True,
                text=True,
                timeout=timeout,
            )
            if result.returncode != 0:
                logger.error(f"Go 오류 (exit {result.returncode}): {result.stderr}")
                return {"error": result.stderr.strip(), "success": False}
            return json.loads(result.stdout)
        except subprocess.TimeoutExpired:
            logger.error(f"Go 타임아웃: {cmd}")
            return {"error": "timeout", "success": False}
        except json.JSONDecodeError as e:
            logger.error(f"Go JSON 파싱 오류: {e}")
            return {"error": f"json_parse_error: {e}", "success": False}

    def query(self, query: str, top_k: int = 10) -> dict:
        return self._run(["query", "--json", "--top-k", str(top_k), query])

    def extract(self, text: str, mode: str = "dual") -> dict:
        return self._run(["extract", "--json", "--mode", mode, text])

    def sync_turn(self, conversation: str, turn_number: int = 0) -> dict:
        return self._run(
            ["sync-turn", "--json", "--turn-number", str(turn_number), conversation],
            timeout=60.0,
        )

    def prefetch(self, query: str) -> dict:
        return self._run(["prefetch", "--json", query])

    def stats(self) -> dict:
        return self._run(["stats", "--json"])

    def ingest(self, sources: list[str], since: str = "") -> dict:
        args = ["ingest", "--json", "--source", ",".join(sources)]
        if since:
            args += ["--since", since]
        return self._run(args, timeout=300.0)
```

### 5.4 Provider 클래스 수정

```python
class MemoryProvider:
    """Hermes MemoryProvider — Go 래퍼"""

    def __init__(self):
        self._go: GoBridge | None = None
        self._circuit_breaker = _CircuitBreaker()

    def activate(self) -> bool:
        try:
            self._go = GoBridge()
            return True
        except RuntimeError:
            logger.warning("Go 바이너리 없음 — Python 폴백 모드")
            return False

    def on_memory_read(self, query: str) -> str:
        if self._circuit_breaker.is_open():
            return ""
        result = self._go.query(query)
        if result.get("error"):
            self._circuit_breaker.record_failure()
            return ""
        self._circuit_breaker.record_success()
        # 결과 포맷팅
        return self._format_results(result)

    def on_memory_write(self, content: str) -> None:
        self._go.extract(content)

    def sync_turn(self, conversation: str, turn_number: int) -> None:
        self._go.sync_turn(conversation, turn_number)
```

---

## 6. 한국어 처리 전략

### 6.1 MeCab 바인딩

두 가지 방식을 지원하며, 설정으로 전환 가능.

#### 옵션 A: 외부 mecab 명령어 호출 (권장)

```go
// internal/extract/mecab.go

type MeCabExtractor struct {
    binPath  string    // "mecab" 또는 절대 경로
    dictPath string    // mecab-dict 경로
    timeout  time.Duration
}

func (m *MeCabExtractor) Extract(text string) ([]Token, error) {
    cmd := exec.Command(m.binPath, "-d", m.dictPath)
    cmd.Stdin = strings.NewReader(text)
    output, err := cmd.Output()
    // ... 파싱
}
```

**장점**: 크로스 컴파일 문제 없음, MeCab 버전 독립
**단점**: 프로세스 기동 오버헤드 (~5ms/호출)

#### 옵션 B: CGo 바인딩

```go
// internal/extract/mecab_cgo.go  (build tag: cgo)

// #cgo LDFLAGS: -lmecab -lstdc++
// #include <mecab.h>
import "C"
```

**장점**: 한 번 로드 후 ~0.1ms/호출
**단점**: 크로스 컴파일 어려움, C 의존성

### 6.2 불용어 및 조사 패턴

Python `keyword_extractor.py`의 불용어 세트를 Go로 직접 이식.

```go
// internal/extract/korean.go

var stopWords = map[string]bool{
    // 조사
    "은": true, "는": true, "이": true, "가": true, "을": true, "를": true,
    "에": true, "의": true, "와": true, "과": true, "도": true, "만": true,
    // 어미
    "하다": true, "되다": true, "있다": true, "없다": true,
    // ... 전체 이식
}

var targetTags = map[string]bool{
    "NNG": true, // 일반 명사
    "NNP": true, // 고유 명사
    "SL":  true, // 외국어
    "SN":  true, // 숫자
}

func isStopWord(word string) bool {
    return stopWords[word]
}

func isTargetTag(tag string) bool {
    return targetTags[tag]
}
```

### 6.3 사용자 사전

`config/keywords.yaml`과 동일 포맷 지원.

```go
// internal/extract/korean.go

type UserWord struct {
    Word  string `yaml:"word"`
    Tag   string `yaml:"tag"`
    Score int    `yaml:"score"`
}

func LoadUserWords(path string) ([]UserWord, error) {
    data, err := os.ReadFile(path)
    if err != nil {
        return nil, err
    }
    var cfg struct {
        UserWords []UserWord `yaml:"user_words"`
    }
    err = yaml.Unmarshal(data, &cfg)
    return cfg.UserWords, err
}
```

---

## 7. 3-way 병렬 검색 파이프라인

Python의 순차적 asyncio를 Go 고루틴으로 진짜 병렬화.

```go
// internal/query/pipeline.go

func (p *Pipeline) Query(ctx context.Context, query string, topK int) (*model.QueryResult, error) {
    var (
        graphResults   []model.SearchResult
        vectorResults  []model.SearchResult
        keywordResults []model.SearchResult
        graphErr, vectorErr, keywordErr error
    )

    var wg sync.WaitGroup
    wg.Add(3)

    // 1) 그래프 검색 (고루틴)
    go func() {
        defer wg.Done()
        graphResults, graphErr = p.graphSearch.Search(ctx, query, topK)
    }()

    // 2) 벡터 검색 (고루틴)
    go func() {
        defer wg.Done()
        vectorResults, vectorErr = p.vectorSearch.Search(ctx, query, topK)
    }()

    // 3) 키워드 검색 (고루틴)
    go func() {
        defer wg.Done()
        keywordResults, keywordErr = p.keywordSearch.Search(ctx, query, topK)
    }()

    wg.Wait()

    // 에러 처리: 일부 실패 허용
    rankedLists := [][]model.SearchResult{}
    for _, results := range [][]model.SearchResult{
        vectorResults, graphResults, keywordResults,
    } {
        if len(results) > 0 {
            rankedLists = append(rankedLists, results)
        }
    }

    // RRF 병합
    merged := rrf.Merge(rankedLists, 60, query, p.graphDegrees)

    return &model.QueryResult{
        SearchResults: merged,
        VectorCount:  len(vectorResults),
        KGCount:     len(graphResults),
        KeywordCount: len(keywordResults),
    }, nil
}
```

---

## 8. API 클라이언트 인프라

Python `BaseAPIClient`의 재시도 + rate limit + 페이지네이션을 Go로 이식.

```go
// internal/common/api_client.go

type APIClient struct {
    baseURL      string
    headers      map[string]string
    httpClient   *http.Client
    rateBuffer   time.Duration
    lastRequest  time.Time
    mu           sync.Mutex
}

type RequestOption func(*http.Request)

func (c *APIClient) Request(
    ctx context.Context,
    method, path string,
    body io.Reader,
    maxRetries int,
    opts ...RequestOption,
) (*http.Response, error) {
    var lastErr error
    for attempt := 0; attempt < maxRetries; attempt++ {
        c.rateLimitWait()

        req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
        if err != nil {
            return nil, err
        }
        for k, v := range c.headers {
            req.Header.Set(k, v)
        }
        for _, opt := range opts {
            opt(req)
        }

        resp, err := c.httpClient.Do(req)
        if err != nil {
            lastErr = err
            continue
        }

        // Rate limit 429
        if resp.StatusCode == 429 {
            retryAfter := resp.Header.Get("Retry-After")
            wait := parseRetryAfter(retryAfter)
            time.Sleep(wait)
            continue
        }

        // 5xx 재시도
        if resp.StatusCode >= 500 {
            lastErr = fmt.Errorf("server error: %d", resp.StatusCode)
            backoff := time.Duration(math.Pow(2, float64(attempt))) * time.Second
            time.Sleep(backoff)
            continue
        }

        return resp, nil
    }
    return nil, fmt.Errorf("max retries exceeded: %w", lastErr)
}
```

---

## 9. 마이그레이션 계획

### Phase 0: 준비 ✅ 완료

- [x] Go 설치 (1.26.4 darwin/amd64 via brew)
- [x] DuckDB C 라이브러리 설치 (1.5.3 via brew)
- [x] Go 모듈 초기화 (`go mod init github.com/hyuncello/kg`)
- [x] 의존성 추가: cobra v1.10.2, viper v1.21.0, go-duckdb v1.8.5
- [x] 기본 CLI 빌드 성공: `bin/hyuncello-kg version` → 0.1.0, go 1.26.4
- [x] 프로젝트 디렉토리 구조 생성 (cmd/, internal/model/, internal/store/, internal/query/, config/)
- [ ] Makefile 작성 (build, test, lint, install)
- [ ] CI 파이프라인 설정

### Phase 1: 스토어 레이어 ✅ 완료

- [x] `internal/model/node.go` — Node (15필드+ProvenanceJSON)
- [x] `internal/model/edge.go` — Edge (16필드+ProvenanceJSON)
- [x] `internal/model/chunk.go` — Chunk (4필드, 임베딩 []float32)
- [x] `internal/model/result.go` — SearchResult, QueryResult, HopResult, GraphStats
- [x] `internal/store/graph_store.go` — GraphStore interface
- [x] `internal/store/duckdb_graph.go` — DuckDB 그래프 구현 (SQL 컬럼명 매핑)
- [x] `internal/store/vector_store.go` — VectorStore interface
- [x] `internal/store/duckdb_vector.go` — DuckDB 벡터 구현
- [x] `internal/query/graph_search.go` — 그래프 1-hop 검색 (SQL 업데이트됨)
- [x] `internal/query/keyword_search.go` — 키워드 검색 (metadata LIKE)
- [x] 전체 프로젝트 빌드 성공: `CGO_ENABLED=1 go build ./...`
- [ ] 단위 테스트: 기존 `duckdb_kg.duckdb` 파일로 읽기 테스트
- [ ] **검증**: Go 구현체가 기존 Python DuckDB 파일을 그대로 읽을 수 있는지 확인

### Phase 2: 쿼리 파이프라인 🔄 진행 중

- [ ] `internal/query/pipeline.go` — 3-way 병렬 → RRF → 결과 (고루틴)
- [ ] `internal/query/vector_search.go` — array_cosine_similarity
- [ ] `internal/query/rrf.go` — Reciprocal Rank Fusion + reranking
- [ ] `internal/extract/mecab.go` — MeCab 외부 명령어 바인딩
- [ ] `internal/extract/korean.go` — 한국어 불용어 + 조사 패턴
- [ ] `internal/extract/llm_extract.go` — LLM 기반 엔티티 추출
- [ ] `internal/extract/dual.go` — 이중 추출 오케스트레이터
- [ ] `cmd/hyuncello-kg/main.go` — query, extract, stats 서브커맨드 완성
- [ ] `hermes/provider.py` — GoBridge subprocess 래퍼로 교체
- [ ] **검증**: Python 검색 결과와 Go 검색 결과 A/B 테스트
- [ ] **검증**: 전체 E2E 테스트 + Python 폴백 동작 확인
- [ ] **Go 완료 후 Python 삭제**: core/, ports/, hermes/sync_turn.py 등 제거

### Phase 3: 전체 기능 (2주)

- [ ] `internal/ingest/` — Collector interface + Linear/Notion/Slack
- [ ] `internal/refine/` — 그래프 정제
- [ ] `internal/sync/` — Obsidian 동기화
- [ ] `internal/eventbus/` — Write-Behind 이벤트 버스
- [ ] `internal/common/` — API 클라이언트 인프라
- [ ] 전체 CLI 서브커맨드 구현 (ingest, refine, sync, prefetch, sync-turn)
- [ ] **검증**: 전체 E2E 테스트

### Phase 4: 최적화 + 전환 (1주)

- [ ] 벤치마크: Python vs Go 성능 비교
- [ ] MeCab CGo 바인딩 옵션 구현 (선택)
- [ ] 크로스 컴파일 설정 (macOS ARM64 + Linux AMD64)
- [ ] 홈브rew / apt 배포 스크립트
- [ ] Python 레거시 코드 deprecation 마킹
- [ ] 문서화 (README, 아키텍처 다이어그램)

### go/ → 루트 이동 (Phase 2 시작 전)

현재 Go 파일이 `go/` 서브디렉토리에 있음. Phase 2 시작 전에 루트로 이동 필요:
- `go/cmd/` → `cmd/`
- `go/internal/` → `internal/`
- `go/config/` → `config/`
- `go/go.mod` → `go.mod`
- `go/go.sum` → `go.sum`
- `go/bin/` → `bin/`
- Python core/hermes/ports 삭제 (provider.py만 잔존)

---

## 10. 성능 예상치

| 작업 | Python (현재) | Go (예상) | 개선 비율 |
|------|--------------|-----------|----------|
| DuckDB 쿼리 (1-hop) | ~15ms | ~5ms | 3x |
| 3-way 검색 (전체) | ~900ms | ~300ms | 3x |
| 벡터 검색 | ~50ms | ~30ms | 1.7x |
| 키워드 검색 (MeCab) | ~2ms | ~2ms | 1x (I/O 동일) |
| 임베딩 API 호출 | ~200ms | ~200ms | 1x (I/O 바운드) |
| LLM 엔티티 추출 | ~1.5s | ~1.5s | 1x (API 바운드) |
| 프로세스 기동 | ~500ms | ~20ms | 25x |
| 벌크 노드 삽입 (1000개) | ~100ms | ~40ms | 2.5x |
| 이벤트 버스 처리량 | ~1000 events/s | ~5000 events/s | 5x |

**주의**: 임베딩 API와 LLM 추출은 네트워크 I/O가 병목이므로 언어 전환의 효과가 제한적이다. 핵심 개선은 3-way 병렬 검색과 DuckDB 쿼리에서 발생한다.

---

## 11. 리스크와 대안

### 리스크 1: go-duckdb 안정성

**문제**: go-duckdb는 Python duckdb 대비 성숙도가 낮음. 특히 큰 데이터셋에서 메모리 누수 보고 존재.

**대안**:
- (A) go-duckdb 사용 + 메모리 프로파일링 필수
- (B) DuckDB C API 직접 CGo 바인딩
- (C) 검색 전용 REST API 서버 (DuckDB Python 서버 + Go 클라이언트)

### 리스크 2: MeCab CGo 크로스 컴파일

**문제**: CGo 바인딩은 타겟 플랫폼에 맞는 C 툴체인 필요. macOS ↔ Linux 크로스 컴파일 복잡.

**대안**:
- (A) 외부 `mecab` 명령어 호출 (권장, ~5ms 오버헤드)
- (B) 빌드 태그로 CGo/비CGo 분리 (`//go:build cgo`)
- (C) Kiwi 대안 검토 (Rust FFI 가능하나 복잡도 증가)

### 리스크 3: LightRAG Python 전용

**문제**: LightRAG은 Python 전용. Go에서 직접 사용 불가.

**대안**:
- (A) Go에서 Python subprocess 호출 (CGI 패턴) — 단순하지만 프로세스 오버헤드
- (B) LightRAG 기능을 DuckDB 직접 인덱싱으로 대체 (장기)
- (C) LightRAG을 별도 Python 서비스로 분리 + gRPC 통신

### 리스크 4: Python ↔ Go 통신 오버헤드

**문제**: subprocess 기반 통신은 프로세스 기동 + JSON 직렬화 오버헤드 발생.

**대안**:
- (A) 장기 실행 Go 서버 모드 + Unix socket 통신 (`hyuncello-kg serve`)
- (B) gRPC / protobuf (성능은 좋으나 복잡도 증가)
- (C) 공유 메모리 + mmap (저수준, 디버깅 어려움)

**현재 선택**: subprocess + JSON stdout (가장 단순, Phase 1~3)
**향후 고도화**: 장기 실행 서버 모드 (Phase 4 이후, 필요 시)

### 리스크 5: 기존 데이터 호환성

**문제**: 기존 `duckdb_kg.duckdb` 파일이 Go에서 정상 읽기/쓰기 되어야 함.

**대안**:
- (A) 동일 스키마 보장 + 읽기 테스트로 검증 (필수)
- (B) 스키마 마이그레이션 도구 제공 (스키마 변경 시)
- (C) 백업 후 마이그레이션 (안전장치)

---

## 12. 의존성 관리

### Go 모듈

```
require (
    github.com/duckdb/duckdb-go      v0.10+  // DuckDB Go 바인딩
    github.com/spf13/cobra            v1.8+   // CLI 프레임워크
    github.com/spf13/viper            v1.18+  // 설정 관리
    github.com/go-yaml/yaml           v3      // YAML 파싱
    github.com/openai/openai-go       v0.x    // OpenAI API (임베딩/LLM)
)
```

### 시스템 의존성

| 의존 | 용도 | 설치 |
|------|------|------|
| DuckDB C lib | go-duckdb 링크 | `brew install duckdb` / `apt install libduckdb-dev` |
| MeCab + 사전 | 한국어 형태소 분석 | `brew install mecab mecab-ipadic` / 스크립트 |
| CGO 활성화 | go-duckdb, MeCab CGo | `CGO_ENABLED=1` |

---

## 13. 테스트 전략

### 단위 테스트

- `internal/store/` — DuckDB CRUD + 탐색 (임베이언트 DuckDB)
- `internal/query/rrf.go` — RRF 병합 로직
- `internal/extract/korean.go` — 불용어 필터링
- `internal/common/api_client.go` — 재시도 / rate limit 로직

### 통합 테스트

- 기존 `duckdb_kg.duckdb` 파일로 읽기/검색 테스트
- Python 결과 vs Go 결과 비교 테스트
- CLI 서브커맨드 E2E 테스트

### 벤치마크

```go
func BenchmarkQuery(b *testing.B) {
    // ...
    b.Run("3way-parallel", func(b *testing.B) {
        for i := 0; i < b.N; i++ {
            pipeline.Query(ctx, "ALICE DAIM", 10)
        }
    })
}
```

---

## 14. 요약

Go 재설계의 핵심은 **Python의 단일 스레드 한계를 고루틴으로 돌파**하는 것이다. 특히:

1. **3-way 병렬 검색**: Python asyncio(순차) → Go 고루틴(진짜 병렬) → **3배 향상**
2. **DuckDB 네이티브**: go-duckdb 직접 호출 → **2~3배 향상**
3. **단일 바이너리**: Python 임포트 체인 없이 < 50ms 기동
4. **타입 안전**: Go interface로 컴파일 타임 검증
5. **Python은 provider.py 래퍼만 잔존**: core/, ports/, hermes/ 내 Python 로직은 전부 Go로 교체

### 현재 진행 상태 (2026-06-12)

- **Phase 0**: ✅ 완료 (Go 1.26.4, DuckDB 1.5.3, 모듈 초기화, 기본 CLI 빌드)
- **Phase 1**: ✅ 완료 (model 4파일, store 4파일, query 2파일, 전체 빌드 성공)
- **Phase 2**: 🔄 진행 중 (pipeline.go, vector_search.go, rrf.go, extract/, provider.py 래퍼)
- **Phase 3~4**: 대기

### 즉시 필요 작업

1. **go/ → 루트 이동**: 현재 `go/` 서브디렉토리에 있는 Go 파일을 플러그인 루트로 이동
2. **Python core/hermes/ports 삭제**: Go 교체 완료 후
3. **provider.py → GoBridge 래퍼**: subprocess 기반 Go 바이너리 호출

리스크는 go-duckdb 안정성, MeCab CGo 크로스 컴파일, LightRAG Python 전용 의존성이며, 각각에 대안을 마련했다.
