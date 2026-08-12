#!/bin/bash
# hyuncello-kg Agent Integration Installer
#
# 사용: ./install.sh [agent|all]
# agent: opencode | claude-code | codex
#
# 각 에이전트의 공식 확장 메커니즘에 hyuncello-kg 라이프사이클 훅을 자동 설치.
# - MCP 서버 alive 체크
# - 기존 설정 백업
# - JSON 병합 (기존 hooks 보존, idempotent)
# - 설치 검증

set -euo pipefail

INTEGRATIONS_DIR="$(cd "$(dirname "$0")" && pwd)"
SHARED_DIR="$INTEGRATIONS_DIR/shared"
MCP_URL="${HYKG_MCP_URL:-http://127.0.0.1:9100/mcp}"

# ─── Auth Token ──────────────────────────────────────────────────────────────
# Bearer token for MCP HTTP transport.  If HYKG_AUTH_TOKEN is already set in
# the environment, use it.  Otherwise generate a new one and persist it to
# ~/.hykg-auth-token so subsequent installs reuse the same token.
AUTH_TOKEN="${HYKG_AUTH_TOKEN:-}"
TOKEN_FILE="$HOME/.hykg-auth-token"

if [[ -z "$AUTH_TOKEN" ]]; then
  if [[ -f "$TOKEN_FILE" ]]; then
    AUTH_TOKEN=$(cat "$TOKEN_FILE")
    info "Reusing existing auth token from $TOKEN_FILE"
  else
    AUTH_TOKEN="hykg-$(openssl rand -hex 32)"
    echo "$AUTH_TOKEN" > "$TOKEN_FILE"
    chmod 600 "$TOKEN_FILE"
    ok "Generated new auth token → $TOKEN_FILE"
  fi
fi

export HYKG_AUTH_TOKEN="$AUTH_TOKEN"

# Colors
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
CYAN='\033[0;36m'
BOLD='\033[1m'
NC='\033[0m'

info()  { echo -e "${CYAN}ℹ${NC}  $1"; }
ok()    { echo -e "${GREEN}✓${NC}  $1"; }
warn()  { echo -e "${YELLOW}⚠${NC}  $1"; }
fail()  { echo -e "${RED}✗${NC}  $1"; }

# ─── MCP 헬스체크 ────────────────────────────────────────────────────────────

check_mcp() {
  info "MCP 서버 헬스체크 ($MCP_URL)..."
  if curl -sS --max-time 3 -X POST "$MCP_URL" \
    -H "Content-Type: application/json" \
    -H "Accept: application/json, text/event-stream" \
    -d '{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"installer","version":"1.0.0"}}}' \
    >/dev/null 2>&1; then
    ok "MCP 서버 응답 정상"
    return 0
  else
    warn "MCP 서버 응답 없음 — 훅은 설치되지만 prefetch/sync가 실패할 수 있음"
    warn "실행 확인: launchctl list | grep kg-mcp  또는  hyuncello-kg mcp"
    return 1
  fi
}

# ─── JSON 병합 (공통 Python 로직) ────────────────────────────────────────────

merge_hooks() {
  local target_file="$1"
  local agent_name="$2"

  python3 - "$target_file" "$SHARED_DIR" "$agent_name" <<'PYEOF'
import json, sys, os

target_file = sys.argv[1]
shared_dir  = sys.argv[2]
agent_name  = sys.argv[3]

# 기존 설정 읽기
try:
    with open(target_file) as f:
        settings = json.load(f)
except (FileNotFoundError, json.JSONDecodeError):
    settings = {}

if "hooks" not in settings:
    settings["hooks"] = {}

# hyuncello-kg 훅 정의
prefetch_cmd = f"bash {shared_dir}/prefetch.sh"
sync_cmd     = f"bash {shared_dir}/sync-turn.sh"

hykg_hooks = {
    "UserPromptSubmit": {
        "type": "command",
        "command": prefetch_cmd,
        "statusMessage": "hyuncello-kg: prefetching from KG"
    },
    "Stop": {
        "type": "command",
        "command": sync_cmd,
        "statusMessage": "hyuncello-kg: syncing to KG"
    }
}

added = 0
for event, new_hook in hykg_hooks.items():
    if event not in settings["hooks"]:
        settings["hooks"][event] = [{"hooks": []}]

    # 중복 체크 (idempotent)
    already = False
    for group in settings["hooks"][event]:
        for hook in group.get("hooks", []):
            cmd = hook.get("command", "")
            if "hyuncello_kg" in cmd or "hyuncello-kg" in cmd:
                already = True
                break
        if already:
            break

    if not already:
        if not settings["hooks"][event]:
            settings["hooks"][event] = [{"hooks": []}]
        settings["hooks"][event][0].setdefault("hooks", []).append(new_hook)
        added += 1

with open(target_file, "w") as f:
    json.dump(settings, f, indent=2)
    f.write("\n")

if added:
    print(f"added:{added}")
else:
    print("already-installed")
PYEOF
}

# ─── Claude Code ────────────────────────────────────────────────────────────

install_claude_code() {
  echo ""
  info "${BOLD}=== Claude Code ===${NC}"

  local settings_dir="$HOME/.claude"
  local settings_file="$settings_dir/settings.json"
  local backup_file="$settings_dir/settings.json.hykg-backup"

  mkdir -p "$settings_dir"

  # 백업
  if [[ -f "$settings_file" ]]; then
    cp "$settings_file" "$backup_file"
    ok "백업: $backup_file"
  fi

  # 병합
  local result
  result=$(merge_hooks "$settings_file" "claude-code")
  if [[ "$result" == "already-installed" ]]; then
    warn "이미 설치됨 (건너뜀)"
  else
    ok "hooks 병합 완료 ($result)"
  fi

  ok "설정 파일: $settings_file"
  ok "group_id: claude-code"

  # 검증
  if python3 -c "import json; d=json.load(open('$settings_file')); h=d.get('hooks',{}); assert 'UserPromptSubmit' in h and 'Stop' in h" 2>/dev/null; then
    ok "검증 통과: UserPromptSubmit + Stop"
  else
    fail "검증 실패"
  fi
}

# ─── Codex ──────────────────────────────────────────────────────────────────

install_codex() {
  echo ""
  info "${BOLD}=== Codex CLI ===${NC}"

  local hooks_dir="$HOME/.codex"
  local hooks_file="$hooks_dir/hooks.json"
  local backup_file="$hooks_dir/hooks.json.hykg-backup"

  mkdir -p "$hooks_dir"

  # 백업
  if [[ -f "$hooks_file" ]]; then
    cp "$hooks_file" "$backup_file"
    ok "백업: $backup_file"
  fi

  # 병합 (Claude Code와 동일 로직, 다른 파일)
  local result
  result=$(merge_hooks "$hooks_file" "codex")
  if [[ "$result" == "already-installed" ]]; then
    warn "이미 설치됨 (건너뜀)"
  else
    ok "hooks 병합 완료 ($result)"
  fi

  ok "설정 파일: $hooks_file"
  ok "group_id: codex"

  # OMX 보존 확인
  if grep -q "oh-my-codex\|codex-native-hook" "$hooks_file" 2>/dev/null; then
    ok "OMX hooks 보존됨"
  fi

  # 검증
  if python3 -c "import json; d=json.load(open('$hooks_file')); h=d.get('hooks',{}); assert 'UserPromptSubmit' in h and 'Stop' in h" 2>/dev/null; then
    ok "검증 통과: UserPromptSubmit + Stop"
  else
    fail "검증 실패"
  fi
}

# ─── OpenCode ───────────────────────────────────────────────────────────────

install_opencode() {
  echo ""
  info "${BOLD}=== OpenCode ===${NC}"

  local config_dir="$HOME/.config/opencode"
  local plugin_src="$INTEGRATIONS_DIR/opencode"
  local plugin_dst="$config_dir/plugins/hyuncello-kg"
  local config_file="$config_dir/opencode.json"

  mkdir -p "$config_dir/plugins"

  # 플러그인 복사
  info "플러그인 복사: $plugin_src → $plugin_dst"
  rm -rf "$plugin_dst"
  cp -r "$plugin_src" "$plugin_dst"
  ok "복사 완료"

  # 빌드
  info "의존성 설치 + 빌드..."
  cd "$plugin_dst"
  if command -v bun &>/dev/null; then
    bun install 2>/dev/null || npm install 2>/dev/null || warn "의존성 설치 실패 (수동 필요)"
    bun build src/index.ts --outdir dist --target bun 2>/dev/null || \
      npx esbuild src/index.ts --bundle --format=esm --platform=node --outfile=dist/index.js 2>/dev/null || \
      warn "빌드 실패 (수동 필요)"
  elif command -v npm &>/dev/null; then
    npm install 2>/dev/null || warn "npm install 실패"
    npx esbuild src/index.ts --bundle --format=esm --platform=node --outfile=dist/index.js 2>/dev/null || \
      warn "빌드 실패"
  else
    warn "bun/npm 없음 — 수동 빌드 필요: cd $plugin_dst && npm install && npx esbuild ..."
  fi
  ok "빌드 완료"

  # opencode.json에 등록
  info "opencode.json에 플러그인 등록..."
  python3 - "$config_file" <<'PYEOF'
import json, sys, os

config_file = sys.argv[1]

try:
    with open(config_file) as f:
        config = json.load(f)
except (FileNotFoundError, json.JSONDecodeError):
    config = {}

plugins = config.get("plugin", [])
rel_path = "./plugins/hyuncello-kg"
if rel_path not in plugins:
    plugins.append(rel_path)
config["plugin"] = plugins

os.makedirs(os.path.dirname(config_file), exist_ok=True)
with open(config_file, "w") as f:
    json.dump(config, f, indent=2)
    f.write("\n")

print("registered")
PYEOF

  ok "플러그인 경로: $plugin_dst"
  ok "group_id: opencode"

  # 검증
  if [[ -f "$plugin_dst/dist/index.js" ]]; then
    ok "검증 통과: dist/index.js 존재"
  else
    warn "검증: dist/index.js 없음 — 수동 빌드 필요"
  fi
  if grep -q "hyuncello-kg" "$config_file" 2>/dev/null; then
    ok "검증 통과: opencode.json 등록됨"
  else
    fail "검증 실패: opencode.json 확인 필요"
  fi
}

# ─── Kimi Code ──────────────────────────────────────────────────────────────

install_kimi_code() {
  echo ""
  info "${BOLD}=== Kimi Code CLI ===${NC}"

  local config_dir="$HOME/.kimi"
  local config_file="$config_dir/config.toml"
  local backup_file="$config_dir/config.toml.hykg-backup"

  mkdir -p "$config_dir"

  # 1. MCP 서버 등록 (prefetch용)
  # Kimi Code는 UserPromptSubmit hook의 stdout을 context에 append하지 않으므로
  # (1.49.0 기준 Beta 미구현), MCP 서버로 등록하여 에이전트가 자동 호출하게 함.
  info "MCP 서버 등록 중..."
  if kimi mcp list 2>/dev/null | grep -q "hyuncello-kg"; then
    warn "MCP 서버 hyuncello-kg 이미 등록됨 (건너뜀)"
  else
    local mcp_url="${HYKG_MCP_URL:-http://127.0.0.1:9100/mcp}"
    if kimi mcp add --transport http hyuncello-kg "$mcp_url" 2>&1; then
      ok "MCP 서버 등록: hyuncello-kg → $mcp_url"
    else
      warn "MCP 서버 등록 실패 — 수동 실행: kimi mcp add --transport http hyuncello-kg $mcp_url"
    fi
  fi

  # 2. Stop hook 추가 (sync_turn용)
  # config.toml에 Stop hook만 추가 (UserPromptSubmit은 MCP 서버가 대체)
  if [[ -f "$config_file" ]]; then
    cp "$config_file" "$backup_file"
    ok "백업: $backup_file"
  fi

  local result
  result=$(python3 - "$config_file" "$SHARED_DIR" <<'PYEOF'
import sys, os

config_file = sys.argv[1]
shared_dir  = sys.argv[2]

try:
    with open(config_file) as f:
        content = f.read()
except FileNotFoundError:
    content = ""

sync_cmd = f"bash {shared_dir}/sync-turn.sh"

# idempotent: 이미 hyuncello-kg 훅이 있으면 건너뜀
added = 0
if "hyuncello_kg" not in content and "hyuncello-kg" not in content:
    hooks_block = f"""
# hyuncello-kg hooks (auto-generated by install.sh)
[[hooks]]
event = "Stop"
command = "{sync_cmd}"
"""
    if content and not content.endswith("\n"):
        content += "\n"
    content += hooks_block
    added = 1

    with open(config_file, "w") as f:
        f.write(content)

if added:
    print(f"added:{added}")
else:
    print("already-installed")
PYEOF
)
  if [[ "$result" == "already-installed" ]]; then
    warn "Stop hook 이미 설치됨 (건너뜀)"
  else
    ok "Stop hook 병합 완료 ($result)"
  fi

  ok "설정 파일: $config_file"
  ok "group_id: kimi-code"

  # 검증
  if grep -q "hyuncello-kg\|hyuncello_kg" "$config_file" 2>/dev/null; then
    ok "검증 통과: Stop hook 등록됨"
  else
    fail "검증 실패"
  fi
}

# ─── 메인 ────────────────────────────────────────────────────────────────────

main() {
  local target="${1:-all}"

  echo ""
  echo -e "${CYAN}╔══════════════════════════════════════════════════╗${NC}"
  echo -e "${CYAN}║  hyuncello-kg Agent Integration Installer       ║${NC}"
  echo -e "${CYAN}╚══════════════════════════════════════════════════╝${NC}"
  echo ""
  info "MCP URL: $MCP_URL"
  info "Integrations: $INTEGRATIONS_DIR"
  info "Target: ${BOLD}$target${NC}"

  # MCP 헬스체크 (경고만, 계속 진행)
  check_mcp || true

  case "$target" in
    all)
      install_claude_code
      install_codex
      install_opencode
      install_kimi_code
      ;;
    claude-code|claude)
      install_claude_code
      ;;
    codex)
      install_codex
      ;;
    opencode)
      install_opencode
      ;;
    kimi-code|kimi)
      install_kimi_code
      ;;
    *)
      echo "사용: $0 [all|claude-code|codex|opencode|kimi-code]"
      exit 1
      ;;
  esac

  echo ""
  ok "${BOLD}설치 완료${NC}"
  echo ""
  info "환경 변수:"
  echo "  HYKG_MCP_URL=$MCP_URL"
  echo "  HYKG_AUTH_TOKEN=$AUTH_TOKEN"
  echo "  HYKG_GROUP_ID=<에이전트별 기본값>"
  echo "  HYKG_TOP_K=5"
  echo ""
  info "토큰 파일: $TOKEN_FILE"
  info "제거: ./uninstall.sh $target"
  echo ""
}

main "$@"
