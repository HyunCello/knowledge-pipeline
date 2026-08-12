# Kimi Code Integration

Hermes의 `provider.py` prefetch + sync_turn 패턴을 Kimi Code CLI에 적용.

## 작동 방식

```
prefetch:  Kimi Code MCP 서버로 hyuncello-kg 등록 → 에이전트가 get_context 도구 자동 호출
sync_turn: Stop hook → session_id로 context.jsonl 찾기 → 마지막 user+assistant 추출 → create_chunk MCP 호출 → KG 저장
```

## 설치

```bash
./install.sh kimi-code
```

또는 수동 설치:

### 1. MCP 서버 등록 (prefetch용)

```bash
kimi mcp add --transport http hyuncello-kg http://127.0.0.1:9100/mcp
```

원격(tunnel) 사용 시:
```bash
kimi mcp add --transport http hyuncello-kg https://kg-mcp.hyuncello.com/mcp \
  --header "Authorization: Bearer <token>"
```

### 2. Stop hook 추가 (sync_turn용)

`~/.kimi/config.toml`:

```toml
[[hooks]]
event = "Stop"
command = "bash ~/.hermes/plugins/hyuncello_kg/integrations/shared/sync-turn.sh"
```

### 3. 환경 변수 (선택)

| 변수 | 기본값 | 설명 |
|------|--------|------|
| `HYKG_MCP_URL` | `http://127.0.0.1:9100/mcp` | MCP 서버 URL |
| `HYKG_GROUP_ID` | `kimi-code` | KG 네임스페이스 |
| `HYKG_TOP_K` | `5` | 검색 결과 수 |

## 설계 결정: prefetch를 hook이 아닌 MCP 도구로

Kimi Code 1.49.0의 `UserPromptSubmit` hook은 stdout을 context에 append하지 않는다
(문서에는 "returned text is appended to context"라고 되어 있으나, 코드에서는
block 여부만 확인하고 stdout을 무시한다 — Beta 기능 미구현).

따라서 Claude Code/Codex와 달리, prefetch를 hook이 아닌 **MCP 서버 등록**으로 처리한다:
- `kimi mcp add`로 hyuncello-kg MCP 서버를 등록
- 에이전트가 `get_context`, `search`, `who_knows` 등의 도구를 자동 호출
- Stop hook은 sync_turn만 담당 (session_id → context.jsonl → create_chunk)

## Kimi Code vs Claude Code 차이점

| 항목 | Claude Code | Kimi Code |
|------|------------|-----------|
| Config 포맷 | JSON (`~/.claude/settings.json`) | TOML (`~/.kimi/config.toml`) |
| prefetch 방식 | UserPromptSubmit hook → additionalContext | MCP 서버 등록 → 에이전트 자동 호출 |
| sync_turn 방식 | Stop hook → transcript_path | Stop hook → session_id + cwd로 context.jsonl |
| Stop stdin | `{transcript_path, session_id}` | `{session_id, cwd, stop_hook_active}` |
| Stop anti-loop | 없음 | 1회만 재트리거 (`stop_hook_active` 필드) |

## 세션 파일 경로

Kimi Code는 work directory의 MD5 해시로 세션 디렉토리를 분리:

```
~/.kimi/sessions/
  └── {md5(work_dir)}/
      └── {session_id}/
          ├── context.jsonl    ← 대화 기록 (JSONL, kosong Message 포맷)
          ├── wire.jsonl       ← wire protocol 로그
          └── state.json       ← 세션 상태
```

`sync-turn.sh`는 `session_id`와 `cwd`를 받아서:
1. `cwd`의 MD5 해시 계산
2. `~/.kimi/sessions/{hash}/{session_id}/context.jsonl` 찾기
3. 마지막 user + assistant 메시지 추출 (kosong Message 포맷: `{role, content: [{type, text}]}`)
4. `create_chunk` MCP 호출로 KG에 저장
