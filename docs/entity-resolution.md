# Entity Resolution 아키텍처

> **상태**: Phase 1 구현 완료, 6차 테스트 검증 (fragmentation 0, false positive 0)
> **작성일**: 2026-06-25
> **최종 수정**: 2026-06-25 (구현 결과 추가)
> **조사 기반**: 21개 시스템 (Graphiti, Mem0, OpenCTI, Wikidata, Keycloak, Atlas, Letta, DBpedia Spotlight, BabelNet, DeepMatcher, Zingg, Dedupe, GraphRAG, Auth0, Okta, HL7 FHIR, Google KG, Snowflake, Databricks, Pinot, Hyper-Extract/OntoMem)

## 1. 문제 정의

### 1.1 현재 상황

Slack 48,862 메시지 / 242 채널 / 126 users를 KG로 ingest한 결과:

| 항목 | 결과 |
|------|------|
| UUID person (post-filter 누수) | 0 ✅ |
| 호칭 person (씨/형/쿤/샘/님) | 0 ✅ |
| NER garbage 노드 | 0 ✅ |
| name 보유율 | 100% ✅ |
| **Person fragmentation** | **115개 ❌** |

**fragmentation 상세** (limit 200 random sample):
- 김유현 → 유현, 유현쌤, 유현이, 유현이형, 유현쿤, 유현샘, 현첼로님 (7개 분할)
- 도현구 → 현구, 현구씨 (3개)
- 천영훈 → 영훈, 영훈씨 (3개)
- 김호정 → 호정, 호정님, 호정쌤 (4개)
- 강기훈 → 기훈, 기훈이형 (3개)
- 기타: 승환/승환쿤, 성중, 해원, 효인, 준희, 원용, 희대, 성민, 소연, 재현, 성훈, 호준, 지윤 등

### 1.2 근본 원인

**Name을 식별자로 사용** → 동명이인 구조적으로 불가능, 이름 변형(성 떼기, 호칭)이 분할 노드 생성.

### 1.3 목표

1. 같은 사람의 분할 노드를 통합 (115개 → 0)
2. 동명이인을 구조적으로 허용 (name은 속성, source_uri가 식별자)
3. 모든 데이터 소스(Slack, Linear, Notion, RSS, Kakao, MCP)에 범용 적용
4. LLM 없이 deterministic하게 동작 (LLM은 optional tiebreaker만)

---

## 2. 조사 결과: 21개 시스템 공통 원칙

### 2.1 10가지 핵심 원칙

| # | 원칙 | 출처 |
|---|------|------|
| 1 | **Name은 식별자가 아니다** (속성일 뿐) | 전원 동의 |
| 2 | **Opaque UUID** — canonical ID는 속성에서 파생하지 않는다 | Google KG (MID), Atlas (GUID), Reltio (Universal ID) |
| 3 | **한국어 동명이인: 이름만으로 해결 불가** — 2개+ 독립 증거 필수 | BabelFy, Reltio FERN, NLP/KG 조사 |
| 4 | **Ambiguous = 새 노드** — 잘못 머지보다 안전 | 전원 (false positive 방지) |
| 5 | **Reversible merge** — source 삭제 안 함, audit trail | HL7 FHIR ($merge + Provenance), Reltio (Unmerger) |
| 6 | **Progressive resolution** — level1에서 시작, 새 증거로 승격 | HL7 FHIR (assurance level1-4), Reltio |
| 7 | **Deterministic 우선** — LLM은 tiebreaker만 | Auth0, Okta, Tamr |
| 8 | **Blocking 필수** — MinHash LSH로 O(n²) 방지 | Zingg, Dedupe |
| 9 | **Source trust score** — 소스별 신뢰도 가중치 | Informatica, Reltio |
| 10 | **Domain-scoped uniqueness** — source 내에서만 unique | Collibra |

### 2.2 시스템별 핵심 패턴

| 시스템 | 핵심 패턴 | 우리 적용 |
|--------|----------|----------|
| **HL7 FHIR** | 4단계 assurance level (NIST 기반), reversible $merge, Provenance audit | 링크 신뢰도 + merge_audit |
| **Google KG** | Opaque stable ID (MID), 속성에서 파생 안 함 | canonical UUID |
| **Zingg/Dedupe** | Fellegi-Sunter 가중 확률 매칭 + MinHash LSH blocking | Tier 1-3 scoring + Tier -1 blocking |
| **BabelFy** | Co-occurrence coherence (joint disambiguation) | 동명이인: 같은 context 등장 = 같은 사람 |
| **DBpedia Spotlight** | Context-vector disambiguation (TF-IDF) | 한국어 동명이인: 주변 텍스트로 구분 |
| **Auth0/Okta** | Deterministic only, verification 없이 auto-merge 안 함 | deterministic 우선 원칙 |
| **Reltio** | Tiered auto-merge vs review queue, Unmerger agent | match_confidence + merge_status |
| **Informatica** | Source trust score, attribute-level survivorship | trust_score per source |
| **Collibra** | Domain-scoped uniqueness | source 내 unique 보장 |
| **OntoMem** | MergeStrategy enum (KEEP_EXISTING / LLM.BALANCED) | merge_audit survivorship rule |

### 2.3 GraphRAG 경고

GraphRAG의 name-prefix merging은 한국어에서 **위험**:
- "김민"이 "김민준", "김민지", "김민혁" 전부 매칭 → 전부 다른 사람
- **채택하지 않음**

### 2.4 Hyper-Extract / OntoMem 분석

Hyper-Extract의 핵심 의존성 OntoMem은 "key가 같으면 merge"를 잘 수행하지만, **key가 deterministic하지 않은 상황** (LLM이 "유현"을 추출하지만 canonical key는 "slack://user/U081FQT6ZB5"여야 함)을 해결하지 못함. 우리가 푸는 문제는 그 위의 entity resolution — key를 결정하는 문제.

OntoMem의 MergeStrategy enum 패턴은 merge_audit의 survivorship rule로 차용.

---

## 3. 아키텍처 설계

### 3.1 3-Layer 모델

```
┌─────────────────────────────────────────────────────────────────┐
│  Layer 1: Source Entity (불변, 원본 보존)                          │
│                                                                  │
│  각 소스의 원본 엔티티. 절대 수정/삭제 안 함.                        │
│  trust_score: 소스별 신뢰도 (Linear 0.9 > Slack 0.7 > RSS 0.3)   │
│                                                                  │
│  slack://user/U081FQT6ZB5  (trust=0.7)                          │
│  linear://user/abc123      (trust=0.9)                          │
│  mcp://claude-desktop/conv/123 (trust=0.6)                      │
└──────────────────────┬───────────────────────────────────────────┘
                       │ EntityLink { assurance, type, evidence }
                       ▼
┌──────────────────────────────────────────────────────────────────┐
│  Layer 2: Canonical Entity (opaque UUID, golden record)            │
│                                                                   │
│  ID = UUID (속성에서 파생 안 함)                                    │
│  attributes: name, email, aliases (survivorship 관리)             │
│  links: [{target, assurance, type, evidence, linked_at}]          │
│  merge_audit: [{source_id, target_id, reversible, ts}]            │
└──────────────────────────────────────────────────────────────────┘
```

### 3.2 ResolveContext (소스 무관 인터페이스)

모든 데이터 소스가 동일한 인터페이스로 resolver에 컨텍스트를 전달:

```go
type ResolveContext struct {
    Source     string               // "slack", "linear", "mcp:claude-desktop", ...
    SourceID   string               // channel ID, issue ID, conversation ID
    References map[string]string    // 표시명 → source_uri
}
```

**각 소스의 References 빌드 방식:**

| 소스 | References 출처 | Tier 0 작동? |
|------|-----------------|-------------|
| Slack | `[author_name]` tag → `slack://user/{id}` | ✅ (90%+ 커버) |
| Linear | assignee/creator name → `linear://user/{id}` | ✅ |
| Notion | page creator → `notion://user/{id}` | ✅ |
| RSS | author field → `rss://author/{name}` | ⚠️ (weak) |
| Kakao | sender nickname → `kakao://user/{id}` | ⚠️ |
| MCP (alembic) | 빈 References (기존 KG person과 매칭 시도) | ❌ → Tier 1-3 처리 |

### 3.3 Resolution Pipeline (4-Tier + Blocking)

```
Tier -1: Blocking (MinHash LSH on jamo-normalized name n-grams + source)
         → 후보 쌍만 생성, O(n²) 방지
         (5K+ 엔티티에서 필수, Zingg/Dedupe 패턴)

Tier 0:  Source URI exact match → assurance=level4
         ctx.References["김유현"] = "slack://user/U081FQT6ZB5"
         → uri_index → UUID
         (100% deterministic, 0 false positive)

Tier 1:  Within-source name + email → Fellegi-Sunter score
         name_index["김유현"] → ["slack://user/U081..."]
         source 필터링 (같은 소스 내에서만)
         auto-merge (≥T_high) / review (T_low~T_high) / reject (<T_low)

Tier 2:  Cross-source strong ID (email, phone) → assurance=level3
         Bipartite Hungarian assignment (1:1 최적 매칭, over-merge 방지)

Tier 2.5: Cross-source workspace membership → assurance=level2
          같은 org + 같은 team + 유사 이름

Tier 3:  Korean normalization + fuzzy + context coherence
         성 떼기 (김유현→유현, 280개 성 리스트)
         호칭 stripping (유현쌤→유현, 접미사: 씨/형/쿤/샘/님/이형/대표님)
         Jamo 분해 (NFD, 자음/모음 단위 비교)
         JaroWinkler ≥ 0.9 (entropy gate: 한국어 길이 ≥ 2)
         ★ 반드시 2개+ 독립 증거 (이름만 금지)
         Co-occurrence: 같은 channel/project 언급 = 추가 증거
         → assurance=level1 (review only, auto-merge 안 함)

Tier 4:  LLM tiebreaker (optional, opt-in)
         Tier 1-3 ambiguous일 때만
         temperature=0, cached
         → assurance=level1

Default: 새 person 노드 (external, source_uri 없음)
```

### 3.4 FHIR Assurance Level 매핑

| Level | 의미 | 우리 매칭 | auto-merge? |
|-------|------|----------|-------------|
| level4 | very high | Tier 0 (source URI exact) | ✅ |
| level3 | high | Tier 2 (email/phone cross-source) | ✅ |
| level2 | some | Tier 2.5 (workspace membership) | ✅ |
| level1 | low | Tier 3 (fuzzy + context), Tier 4 (LLM) | ❌ review only |

### 3.5 Reversible Merge (FHIR + Reltio Unmerger)

```go
type MergeAudit struct {
    MergeID      string    // 이 머지 이벤트의 ID
    SourceID     string    // 흡수된 엔티티
    TargetID     string    // 살아남은 엔티티 (golden record)
    Evidence     string    // 왜 머지했는가
    Assurance    int       // level1-4
    Reversible   bool      // 항상 true
    AffectedRefs []string  // 영향받은 모든 edge/relation
    Timestamp    time.Time
}

// Unmerge: audit trail로 역추적
// 1. source 엔티티 active=true로 복구
// 2. replaced-by/replaces link 제거
// 3. affected refs 복원
// 4. assurance level1로 강등
```

### 3.6 Source Trust Score (Informatica 패턴)

| 소스 | trust_score | 근거 |
|------|------------|------|
| Linear | 0.9 | 회사 시스템, 이메일/이름 신뢰 |
| Notion | 0.8 | 회사 위키, 프로필 정보 |
| Slack | 0.7 | 실시간, display name 변동 |
| MCP (에이전트) | 0.6 | 대화 기반, 모델 추출 |
| KakaoTalk | 0.5 | 개인 메신저, nickname |
| RSS | 0.3 | 외부, author field 부정확 |

**Survivorship**: 각 속성(name, email)에서 가장 높은 trust_score 소스의 값이 승리.

### 3.7 MergeStrategy (OntoMem 패턴)

```go
type MergeStrategy int
const (
    KeepExisting    MergeStrategy = iota  // 기존 값 유지
    KeepIncoming                          // 새 값으로 교체
    MergeField                            // None 필드만 채우기
    LLMBalanced                           // LLM이 두 description 합병
)
```

---

## 4. MCP 소스 통합

### 4.1 MCP 프로토콜의 클라이언트 식별

MCP `initialize` 요청에 `clientInfo`가 포함된다:

```json
{
  "method": "initialize",
  "params": {
    "protocolVersion": "2024-11-05",
    "clientInfo": {
      "name": "claude-desktop",
      "version": "1.0.0"
    }
  }
}
```

mcp-go 라이브러리가 이를 세션에 저장하며, tool 핸들러에서 context로 접근 가능:

```go
func handler(ctx context.Context, req mcp.CallToolRequest) {
    session := server.ClientSessionFromContext(ctx)
    if session != nil {
        if ci, ok := session.(server.SessionWithClientInfo); ok {
            info := ci.GetClientInfo()
            agentName := info.Name  // "claude-desktop"
        }
    }
}
```

### 4.2 MCP 소스 식별 체계

| MCP 클라이언트 | `clientInfo.name` | source | source_uri 패턴 | trust |
|----------------|-------------------|--------|----------------|-------|
| Claude Desktop | `claude-desktop` | `mcp:claude-desktop` | `mcp://claude-desktop/conv/{id}` | 0.6 |
| OpenCode | `opencode` | `mcp:opencode` | `mcp://opencode/conv/{id}` | 0.6 |
| Codex CLI | `codex` | `mcp:codex` | `mcp://codex/conv/{id}` | 0.6 |
| Hermes | `hermes` | `mcp:hermes` | `mcp://hermes/conv/{id}` | 0.6 |
| Cursor | `cursor` | `mcp:cursor` | `mcp://cursor/conv/{id}` | 0.6 |

### 4.3 모델 정보 수집

MCP tool 파라미터로 `model` 필드를 추가하여, 호출하는 에이전트의 사용 모델을 수집:

```go
mcp.WithString("model", mcp.Description("Model name used for this extraction (e.g. claude-sonnet-4, gpt-4o)"))
```

이 정보는 provenance에 기록되어, 엔티티 추출의 신뢰도 추적에 활용:

```go
node := &model.Node{
    Source:    fmt.Sprintf("mcp:%s", agentName),
    SourceURI: fmt.Sprintf("mcp://%s/conv/%s", agentName, convID),
    CreatedBy: agentName,
    Provenance: fmt.Sprintf(`{"model":"%s","agent":"%s"}`, model, agentName),
}
```

**model 정보의 활용:**
- provenance 추적: 어떤 모델이 이 엔티티를 추출했는가
- 신뢰도 가중치: 모델별 추출 품질 차이 반영 가능
- 디버깅: 잘못된 추출 추적

### 4.4 MCP alembic 흐름

```
Claude Desktop (model: claude-sonnet-4)이 alembic 호출:
  "김유현이 도현구한테 SLAM 리뷰해달라고 했어"

1. MCP initialize → clientInfo.name = "claude-desktop"
2. alembic 도구 호출:
   text = "김유현이 도현구한테 SLAM 리뷰해달라고 했어"
   model = "claude-sonnet-4"  (tool 파라미터)
3. source = "mcp:claude-desktop"
   source_uri = "mcp://claude-desktop/conv/{conv_id}"
4. LLM 추출 → entities: ["김유현", "도현구"]
5. resolver.Resolve("김유현", ctx)
   ctx = {Source: "mcp:claude-desktop", References: {}}
   
   Tier 0: References 없음 (MCP는 structured person 없음) → 실패
   Tier 1: name_index["김유현"] → ["slack://user/U081FQT6ZB5"]
           source="mcp:claude-desktop" → 소스 필터링 없음 (모든 소스 검색)
           1개 → 매칭 ✅ → UUID 34748ee1-...
   
   → 기존 Slack person으로 resolve됨
   → 새 노드 안 만들어짐, fragmentation 없음

6. upsert (resolved UUID 사용, provenance에 model+agent 기록)
```

### 4.5 MCP 도구 개선

**현재 MCP 도구:**
- `search`, `get_node`, `hop`, `stats` (읽기 전용)
- `create_node`, `create_edge`, `add_observation` (쓰기, resolver 미사용)

**개선:**
- 모든 쓰기 도구에 resolver 적용
- `alembic` 도구 MCP 등록 (NER+LLM hybrid 추출 + resolver)
- 모든 쓰기 도구에 `model` 파라미터 추가
- `clientInfo`에서 agentName 자동 추출

---

## 5. 구현 계획

### 5.1 파일 구조

```
internal/
├── model/
│   ├── node.go              ← Name 필드 ✅, provenance 확장 필요
│   ├── chunk.go             ← References 필드 추가 필요
│   └── edge.go
├── chunk/
│   └── source_chunker.go    ← SourceDoc.Meta에 references 전달
├── ingest/
│   ├── entity_resolver.go    ← 핵심 확장: ResolveContext, 4-tier, assurance
│   ├── resolve_context.go    ← 신규: ResolveContext 타입
│   ├── korean_normalizer.go  ← 신규: 성 떼기, 호칭 stripping, jamo
│   ├── fuzzy_matcher.go      ← 신규: JaroWinkler + entropy gate
│   ├── blocking.go           ← 신규: MinHash LSH (scale용)
│   ├── fellegi_sunter.go     ← 신규: 가중 확률 매칭
│   ├── source_linker.go      ← 신규: cross-source + bipartite
│   ├── merge_audit.go        ← 신규: reversible merge + audit trail
│   ├── extractor_adapter.go  ← 수정: Resolve(name, ctx) 호출
│   ├── hybrid_adapter.go     ← 수정: 동일
│   ├── pipeline.go           ← 수정: chunk → ctx 추출 → resolver 전달
│   └── [source]/
│       ├── slack/ingest.go   ← 수정: References 빌드
│       ├── linear/ingest.go  ← 수정: References 빌드
│       ├── notion/ingest.go  ← 수정: References 빌드
│       ├── rss/ingest.go     ← 수정: References 빌드
│       └── kakao/ingest.go   ← 수정: References 빌드
├── cli/
│   ├── alembic.go            ← 수정: resolver 사용, SourceDoc 경유, model 파라미터
│   └── ingest.go
└── mcpserver/
    ├── server.go             ← 수정: alembic 도구 등록
    └── write.go              ← 수정: clientInfo 추출, resolver 적용, model 파라미터
```

### 5.2 구현 순서

#### Phase 1: Fragmentation 해결 (🔴 최우선)

목표: 115개 분할 노드를 기존 structured person으로 통합

| 단계 | 파일 | 내용 | 의존성 |
|------|------|------|--------|
| 1 | `resolve_context.go` | ResolveContext struct 정의 | 없음 |
| 2 | `korean_normalizer.go` | 성 떼기 (280개 성 리스트), 호칭 stripping (씨/형/쿤/샘/님/이형/대표님), jamo 분해 (NFD) | 없음 |
| 3 | `fuzzy_matcher.go` | JaroWinkler (xrash/smetrics), ShannonEntropy gate (한국어 길이 ≥ 2) | #2 |
| 4 | `entity_resolver.go` | `Resolve(name, ctx)` 확장: name_index `map[string][]string` (복수 매핑), uri_index, 4-tier 로직, assurance level | #1, #2, #3 |
| 5 | `extractor_adapter.go` | `Extract(ctx, text, source)` → `Resolve(name, ctx)` 호출 | #4 |
| 6 | `hybrid_adapter.go` | 동일 | #4 |
| 7 | `pipeline.go` | chunk에서 ResolveContext 추출 → adapter에 전달 | #5, #6 |
| 8 | `slack/ingest.go` | SourceDoc.Meta에 author→source_uri References 빌드 | #7 |

**검증**: limit 200 random ingest 후 fragmentation 115개 → 0 확인

#### Phase 2: MCP 통합 (🟡 차순위)

목표: MCP 에이전트(Claude, OpenCode, Codex, Hermes)의 데이터를 resolver 적용하여 KG에 통합

| 단계 | 파일 | 내용 | 의존성 |
|------|------|------|--------|
| 9 | `cli/alembic.go` | resolver 사용, SourceDoc 경유, `--model` 플래그 추가 | Phase 1 |
| 10 | `mcpserver/write.go` | `clientInfo` 추출, resolver 적용, `model` 파라미터 추가 | #9 |
| 11 | `mcpserver/server.go` | `alembic` MCP 도구 등록 | #10 |
| 12 | `model/node.go` | provenance에 model, agent 정보 포함 | #10 |

**검증**: Claude Desktop에서 alembic 호출 → 기존 KG person으로 resolve 확인

#### Phase 3: 고도화 (🟢 이후)

목표: scale, cross-source linking, reversible merge

| 단계 | 파일 | 내용 | 의존성 |
|------|------|------|--------|
| 13 | `blocking.go` | MinHash LSH — 5K+ 엔티티 시 O(n²) 방지 | Phase 1 |
| 14 | `fellegi_sunter.go` | 가중 확률 매칭 — boolean 룰 대체 | Phase 1 |
| 15 | `source_linker.go` | Cross-source linking + bipartite Hungarian | Phase 1 |
| 16 | `merge_audit.go` | Reversible merge + audit trail (FHIR 패턴) | Phase 1 |
| 17 | `linear/ingest.go` | References 빌드 | Phase 1 |
| 18 | `notion/ingest.go` | References 빌드 | Phase 1 |
| 19 | `rss/ingest.go` | References 빌드 | Phase 1 |
| 20 | `kakao/ingest.go` | References 빌드 | Phase 1 |

### 5.3 의존성 추가

| 패키지 | 용도 | 크기 |
|--------|------|------|
| `github.com/xrash/smetrics` | JaroWinkler | 작음 |
| `github.com/yourbasic/graph` | Connected components | 작음 |
| 직접 구현 (~500 LOC) | MinHash LSH, Fellegi-Sunter, Hungarian, merge_audit | — |

### 5.4 한국어 정규화 상세

**성 떼기 (280개 성 리스트):**
```
김, 이, 박, 최, 정, 강, 조, 윤, 장, 임, 한, 오, 서, 신, 권, 황, 안, 송, 전, 홍, ...
→ 김유현 → 유현
→ 박시형 → 시형
→ 도현구 → 도현구 (도씨는 성이지만 흔하지 않아, 성 리스트에 있으면 떼기)
```

**호칭 stripping:**
```
접미사: 씨, 형, 쿤, 샘, 님, 이형, 대표님, 선생님, 팀장님, 과장님
→ 유현쌤 → 유현
→ 기훈이형 → 기훈
→ 엄대표님 → 엄 (이건 post-filter에서 잡아야 할 수도)
```

**Jamo 분해 (NFD):**
```
김유현 → 김 유현
→ 자모 단위 JaroWinkler로 오타 잡기 (민쥰/민준)
```

### 5.5 ER 관점에서 MCP 소스의 동작

MCP 소스는 structured person이 없다. 하지만 기존 KG에 이미 Slack/Linear에서 만들어진 person이 있다.

```
Claude Desktop이 "김유현이 도현구한테 리뷰해달라고 했어" 입력

1. MCP initialize → clientInfo.name = "claude-desktop"
2. alembic 도구 호출, model = "claude-sonnet-4"
3. source = "mcp:claude-desktop"
4. LLM 추출 → "김유현", "도현구"
5. resolver.Resolve("김유현", ctx)
   ctx = {Source: "mcp:claude-desktop", References: {}}
   
   Tier 0: References 없음 → 실패
   Tier 1: name_index["김유현"] → ["slack://user/U081FQT6ZB5"]
           source="mcp:claude-desktop" → 소스 필터링 없음
           1개 → 매칭 ✅ → UUID 34748ee1-...
   
   → 기존 Slack person으로 resolve됨
   → fragmentation 없음
```

**핵심: MCP 소스는 Tier 0가 안 되지만 Tier 1이 기존 KG person을 잡는다.**
모든 소스의 person이 같은 name_index에 들어있으므로, MCP 입력도 자동으로 기존 person과 연결된다.

---

## 6. 검증 계획

### 6.1 Phase 1 검증

```bash
# 빌드
go build -o bin/hyuncello-kg ./cmd/hyuncello-kg

# limit 200 random ingest
./bin/hyuncello-kg ingest --source=slack --from-raw=latest --limit=200

# Neo4j에서 fragmentation 확인
python3 -c "
import json, urllib.request, base64
# ... (기존 검증 쿼리)
# 기대: source_uri 없는 person 115개 → 0개 (또는 외부 인물만 남음)
"
```

### 6.2 Phase 2 검증

```bash
# MCP 서버 시작
./bin/hyuncello-kg mcp --transport=http --addr=:9100

# Claude Desktop에서 alembic 도구 호출
# → 기존 KG person으로 resolve 확인
# → provenance에 model, agent 정보 포함 확인
```

### 6.3 풀 ingest 검증

```bash
# 무제한 ingest (15-20분)
./bin/hyuncello-kg ingest --source=slack --from-raw=latest

# 기대 결과:
# - fragmentation 0 (또는 외부 인물만)
# - 모든 LLM 추출 person이 structured person으로 resolve
# - merge_count > 0 (resolver가 canonical UUID로 교체한 수)
```

---

## 7. 결정 기록

| 결정 | 근거 | 대안 |
|------|------|------|
| Opaque UUID (속성 파생 안 함) | Google KG, Atlas, Reltio | name hash ID (OpenCTI) — 동명이인 불가 |
| 4-tier + blocking | Zingg, Dedupe, Graphiti | 단일 fuzzy match — scale 불가 |
| 한국어 2개+ 증거 필수 | BabelFy, Reltio FERN | 이름만 fuzzy — 동명이인 false positive |
| Ambiguous = 새 노드 | 전원 동의 | auto-merge — 잘못 머지 위험 |
| Reversible merge | HL7 FHIR, Reltio | hard merge — unmerge 불가 |
| MCP clientInfo로 에이전트 식별 | MCP 프로토콜 표준 | 하드코딩 — 확장성 없음 |
| MCP model 파라미터 | provenance 정확도 | model 미수집 — 추출 품질 추적 불가 |
| LLM은 Tier 4 tiebreaker만 | Auth0, Okta, Tamr | LLM 기반 ER — non-deterministic |
| Source trust score | Informatica, Reltio | 동일 가중치 — 신뢰도 차이 무시 |
| GraphRAG name-prefix 안 씀 | 한국어 위험 | 채택 시 동명이인 false merge |
