# hyuncello_kg 단일 리포 통합 계획

## 현황 요약

| 항목 | plugins/hyuncello_kg/ | knowledge-pipeline/ |
|------|----------------------|---------------------|
| 위치 | `~/.hermes/plugins/hyuncello_kg/` | `~/.hermes/knowledge-pipeline/` |
| git | 없음 | 있음 (origin: HyunCello/knowledge-pipeline) |
| 코드 | 1,727줄 (9파일) | 5,454줄 (36파일) |
| 역할 | Hermes MemoryProvider Adapter | KG²RAG 파이프라인 |
| 방향성 | pipeline → plugins 참조 (4곳) | plugins 참조 없음 |

**핵심 문제**: 같은 패키지명(`hyuncello_kg`)이 두 곳에 존재 → `sys.path` 순서에 따라 엉뚱한 쪽이 잡힘

---

## 목표 구조

```
~/.hermes/plugins/hyuncello_kg/        ← git 리포 (유일한 코드 위치)
├── __init__.py          MemoryProvider Adapter + _KGClient + _CircuitBreaker + register()
├── command.py           쓰기 파이프라인 (Extract → Validate → Persist)
├── query_service.py     읽기 파이프라인 (Refine → Retrieve → Merge → Format)
├── schemas.py           툴/설정 JSON 스키마
├── event_bus.py         Write-Behind 큐
├── plugin.yaml          Hermes 플러그인 메타
│
├── ports/               Hexagonal Driven Port 인터페이스
│   ├── __init__.py
│   ├── graph_store.py
│   ├── vector_store.py
│   └── text_store.py
│
├── common/              공통 유틸 (config, api, llm, embed 등)
│   ├── __init__.py
│   ├── config.py        ★ PROJECT_ROOT 수정 필요
│   ├── api.py
│   ├── base_api.py
│   ├── linear_api.py
│   ├── notion_api.py
│   ├── slack_api.py
│   ├── llm.py
│   ├── embed_client.py
│   └── keyword_extractor.py
│
├── query/               검색 모듈
│   ├── __init__.py
│   ├── types.py
│   ├── vector_search.py
│   ├── graph_search.py
│   ├── keyword_search.py
│   ├── llm_generator.py
│   ├── rrf.py
│   ├── triple_query.py
│   └── evaluate.py
│
├── index/               인덱싱 모듈
│   ├── __init__.py
│   ├── full_index.py
│   ├── split_index.py
│   ├── split_books.py
│   ├── slack_index.py
│   ├── linear_index.py
│   └── notion_index.py
│
├── ingest/              수집 모듈
│   ├── __init__.py
│   ├── base.py
│   ├── cli.py
│   ├── orchestrator.py
│   ├── linear_collector.py
│   ├── notion_collector.py
│   └── slack_collector.py
│
├── refine/              정제 모듈
│   ├── __init__.py
│   ├── loader.py        ★ workspace 경로 수정 필요
│   ├── annotator.py
│   ├── cleaner.py
│   └── stats.py
│
├── sync/                동기화 모듈
│   ├── __init__.py
│   ├── kg_to_obsidian.py
│   ├── moc_generator.py
│   └── validator.py
│
├── config/              파이프라인 설정
│   ├── base.yaml
│   ├── models.yaml
│   ├── keywords.yaml
│   ├── pipelines/
│   │   ├── graph.yaml
│   │   ├── ingest.yaml
│   │   └── query.yaml
│   └── sources/
│       ├── slack.yaml
│       ├── linear.yaml
│       └── notion.yaml
│
├── tests/               테스트 (3,722줄)
│   ├── conftest.py
│   ├── test_common.py
│   ├── test_index.py
│   ├── test_ingest.py
│   ├── test_ingest_base.py
│   ├── test_query.py
│   ├── test_refine.py
│   ├── test_annotator.py
│   ├── test_sync.py
│   └── test_cross_integration.py
│
├── docs/                문서
│   ├── architecture.md
│   ├── data-flow.md
│   └── PATTERNS.md
│
├── workspace/           ← 심볼릭 링크 → ~/.hermes/knowledge-pipeline/workspace/
│
├── pyproject.toml       빌드 설정 (entry_points 포함)
├── .gitignore
├── .env.example
└── README.md
```

**`~/.hermes/knowledge-pipeline/`** → workspace/ 보관소 + .venv만 남김

---

## 수정이 필요한 파일 (7개)

### 1. `common/config.py` — PROJECT_ROOT 변경
```python
# BEFORE (3단계 위 = knowledge-pipeline/)
PROJECT_ROOT = Path(__file__).resolve().parent.parent.parent

# AFTER (2단계 위 = plugins/hyuncello_kg/)
PROJECT_ROOT = Path(__file__).resolve().parent.parent
```
**이유**: hyuncello_kg/가 이제 리포 루트이므로 common/에서 2단계만 올라가면 됨

### 2. `refine/loader.py` — workspace 경로
```python
# BEFORE (하드코딩)
workspace = os.path.expanduser("~/.hermes/knowledge-pipeline/workspace")

# AFTER (config 기반)
workspace = os.path.expanduser("~/.hermes/plugins/hyuncello_kg/workspace")
# 또는 config에서 읽기
```

### 3. `plugins/__init__.py` — sys.path 조작 제거
```python
# BEFORE (L142)
_kp = os.path.expanduser("~/.hermes/knowledge-pipeline")
if _kp not in sys.path:
    sys.path.insert(0, _kp)

# AFTER — 삭제. 같은 패키지 내 상대 import로 대체
```
**이유**: pipeline 코드가 같은 패키지 안에 있으므로 `from hyuncello_kg.query.triple_query`가 그대로 작동

### 4. `plugins/__init__.py` — _workspace_path()
```python
# BEFORE
def _workspace_path(self) -> Path:
    return Path(os.path.expanduser("~/.hermes/knowledge-pipeline/workspace"))

# AFTER
def _workspace_path(self) -> Path:
    return Path(os.path.expanduser("~/.hermes/plugins/hyuncello_kg/workspace"))
```

### 5. `plugins/command.py` — LLM import 경로 (불변)
```python
from hyuncello_kg.common.api import load_llm_credentials
```
**그대로 작동** — 같은 패키지 내이므로

### 6. `pyproject.toml` — 경로 수정
```toml
# 변경 없음 — 패키지명 hyuncello-kg 유지
# [project.scripts]도 동일하게 작동
```

### 7. `tests/conftest.py` — PROJECT_ROOT fixture
```python
# BEFORE: knowledge-pipeline 루트를 가리키던 fixture
# AFTER: plugins/hyuncello_kg/ 루트로 자동 감지 (config.py 수정으로 전파)
```

---

## 실행 단계

### Step 0: 백업
```bash
# 현재 양쪽 상태 저장
cp -r ~/.hermes/plugins/hyuncello_kg ~/.hermes/plugins/hyuncello_kg.bak.pre_merge
cd ~/.hermes/knowledge-pipeline && git stash  # 변경사항 있으면
```

### Step 1: plugins/hyuncello_kg에 git 초기화
```bash
cd ~/.hermes/plugins/hyuncello_kg
git init
git remote add origin git@github.com:HyunCello/knowledge-pipeline.git
git fetch origin
```

### Step 2: knowledge-pipeline 히스토리 병합
```bash
# knowledge-pipeline의 main 브랜치를 병합하되, plugins 코드는 ours 유지
git checkout -b main
git add -A
git commit -m "feat: Phase 1 리팩토링 — 모노리스 1498줄 → 9파일 1727줄 분할"

# knowledge-pipeline 코드를 allow-unrelated-histories로 병합
git merge origin/main --allow-unrelated-histories --no-edit
# 충돌 시: plugins 쪽 파일(__init__.py, command.py 등)은 ours 유지
#          pipeline 쪽 파일(common/, query/, index/ 등)은 theirs 유지
```

### Step 3: 파이프라인 코드 이동 (충돌 해결 후)
```bash
# knowledge-pipeline/hyuncello_kg/ → plugins/hyuncello_kg/ 아래로
# 이미 merge로 가져와졌을 것. 디렉토리 구조 확인
ls common/ query/ index/ ingest/ refine/ sync/
```

### Step 4: 7개 파일 수정
- `common/config.py`: PROJECT_ROOT = parent.parent (2단계)
- `refine/loader.py`: workspace 경로 변경
- `__init__.py`: sys.path 조작 제거, _workspace_path() 수정
- `tests/conftest.py`: fixture 경로 수정
- `.gitignore`: workspace/ 추가
- `README.md`: 통합 구조 설명으로 갱신

### Step 5: workspace 심볼릭 링크
```bash
cd ~/.hermes/plugins/hyuncello_kg
ln -s ~/.hermes/knowledge-pipeline/workspace workspace
```

### Step 6: 전체 검증
```bash
# 1) Python import 테스트
cd ~/.hermes && source hermes-agent/venv/bin/activate
python -c "from plugins.memory import load_memory_provider; p = load_memory_provider('hyuncello_kg'); p.initialize(...)"

# 2) Hermes 실제 로드 테스트 (gateway 재시작)
# 3) 테스트 스위트 실행
cd ~/.hermes/plugins/hyuncello_kg
source ~/.hermes/knowledge-pipeline/.venv/bin/activate
pytest tests/ -v

# 4) KG 검색 기능 검증
# kg_search, kg_factcheck, prefetch, sync_turn 전체 lifecycle
```

### Step 7: knowledge-pipeline 정리
```bash
# 코드 파일 제거 (workspace, .venv만 유지)
cd ~/.hermes/knowledge-pipeline
rm -rf hyuncello_kg/ config/ docs/ tests/ pyproject.toml config.yaml run_slack_index.py wiki/ scripts/
# README.md 추가
echo "# Data Store\n\nworkspace/ 데이터만 보관. 코드는 ~/.hermes/plugins/hyuncello_kg/" > README.md
```

### Step 8: Git push
```bash
cd ~/.hermes/plugins/hyuncello_kg
git add -A
git commit -m "feat: 단일 리포 통합 — plugins + pipeline 병합"
git push origin main --force-with-lease
```

---

## 리스크 & 대응

| 리스크 | 영향 | 대응 |
|--------|------|------|
| git merge 충돌 (hyuncello_kg/__init__.py) | 중 | plugins ours 유지, pipeline theirs 선택 |
| PROJECT_ROOT 변경 후 config/ 로딩 실패 | 중 | Step 4에서 config.py 수정 후 pytest로 검증 |
| workspace 심볼릭 링크 끊김 | 저 | 실제 데이터는 knowledge-pipeline/workspace/에 그대로 |
| Hermes 로더가 .pyc 캐시로 구버전 사용 | 저 | _invalidate_module_cache()가 이미 처리 |
| 테스트 3,722줄 import 경로 불일치 | 중 | conftest.py PROJECT_ROOT 수정으로 전파 |
| CLI entry_points (hyuncello-kg-query) 경로 변경 | 저 | pyproject.toml 경로 동일, pip install -e 로 재설치 |

---

## 완료 기준

- [ ] `from hyuncello_kg.query.triple_query import triple_query_sync` 작동
- [ ] `from hyuncello_kg.common.api import load_llm_credentials` 작동
- [ ] `pytest tests/` 전부 통과
- [ ] Hermes gateway 재시작 후 KG 검색 정상
- [ ] `git log`에 기존 히스토리 + Phase 1 커밋 모두 보임
- [ ] knowledge-pipeline/에는 workspace/ 데이터만 남음
