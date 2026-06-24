#!/bin/bash
# hyuncello-kg Agent Integration Uninstaller
#
# 사용: ./uninstall.sh [agent|all]
# agent: opencode | claude-code | codex
#
# install.sh로 설치한 hyuncello-kg 훅을 제거.
# - 기존 설정에서 hyuncello-kg 훅만 선택적 제거
# - 다른 훅(OMX 등)은 보존
# - 백업 파일도 함께 제거

set -euo pipefail

INTEGRATIONS_DIR="$(cd "$(dirname "$0")" && pwd)"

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

# ─── JSON에서 hyuncello-kg 훅 제거 (공통) ────────────────────────────────────

remove_hooks() {
  local target_file="$1"

  python3 - "$target_file" <<'PYEOF'
import json, sys

target_file = sys.argv[1]

try:
    with open(target_file) as f:
        settings = json.load(f)
except (FileNotFoundError, json.JSONDecodeError):
    print("not-found")
    sys.exit(0)

hooks = settings.get("hooks", {})
removed = 0

for event in list(hooks.keys()):
    groups = hooks[event]
    new_groups = []
    for group in groups:
        if "hooks" not in group:
            new_groups.append(group)
            continue
        new_hook_list = []
        for hook in group["hooks"]:
            cmd = hook.get("command", "")
            if "hyuncello_kg" in cmd or "hyuncello-kg" in cmd:
                removed += 1
            else:
                new_hook_list.append(hook)
        group["hooks"] = new_hook_list
        if new_hook_list:
            new_groups.append(group)
    if new_groups:
        hooks[event] = new_groups
    else:
        del hooks[event]

settings["hooks"] = hooks

with open(target_file, "w") as f:
    json.dump(settings, f, indent=2)
    f.write("\n")

if removed:
    print(f"removed:{removed}")
else:
    print("not-found")
PYEOF
}

# ─── Claude Code ────────────────────────────────────────────────────────────

uninstall_claude_code() {
  echo ""
  info "${BOLD}=== Claude Code ===${NC}"

  local settings_file="$HOME/.claude/settings.json"
  local backup_file="$HOME/.claude/settings.json.hykg-backup"

  if [[ ! -f "$settings_file" ]]; then
    warn "설정 파일 없음: $settings_file"
    return
  fi

  local result
  result=$(remove_hooks "$settings_file")
  if [[ "$result" == "not-found" ]]; then
    warn "hyuncello-kg 훅이 없음 (이미 제거됨)"
  else
    ok "훅 제거 완료 ($result)"
  fi

  if [[ -f "$backup_file" ]]; then
    rm -f "$backup_file"
    ok "백업 제거: $backup_file"
  fi

  ok "Claude Code 정리 완료"
}

# ─── Codex ──────────────────────────────────────────────────────────────────

uninstall_codex() {
  echo ""
  info "${BOLD}=== Codex CLI ===${NC}"

  local hooks_file="$HOME/.codex/hooks.json"
  local backup_file="$HOME/.codex/hooks.json.hykg-backup"

  if [[ ! -f "$hooks_file" ]]; then
    warn "설정 파일 없음: $hooks_file"
    return
  fi

  local result
  result=$(remove_hooks "$hooks_file")
  if [[ "$result" == "not-found" ]]; then
    warn "hyuncello-kg 훅이 없음 (이미 제거됨)"
  else
    ok "훅 제거 완료 ($result)"
  fi

  if [[ -f "$backup_file" ]]; then
    rm -f "$backup_file"
    ok "백업 제거: $backup_file"
  fi

  ok "Codex 정리 완료"
}

# ─── OpenCode ───────────────────────────────────────────────────────────────

uninstall_opencode() {
  echo ""
  info "${BOLD}=== OpenCode ===${NC}"

  local config_dir="$HOME/.config/opencode"
  local plugin_dst="$config_dir/plugins/hyuncello-kg"
  local config_file="$config_dir/opencode.json"

  if [[ -d "$plugin_dst" ]]; then
    rm -rf "$plugin_dst"
    ok "플러그인 제거: $plugin_dst"
  else
    warn "플러그인 없음: $plugin_dst"
  fi

  if [[ -f "$config_file" ]]; then
    python3 - "$config_file" <<'PYEOF'
import json, sys

config_file = sys.argv[1]

try:
    with open(config_file) as f:
        config = json.load(f)
except (FileNotFoundError, json.JSONDecodeError):
    print("not-found")
    sys.exit(0)

plugins = config.get("plugin", [])
new_plugins = [p for p in plugins if "hyuncello-kg" not in p]
if len(new_plugins) != len(plugins):
    config["plugin"] = new_plugins
    with open(config_file, "w") as f:
        json.dump(config, f, indent=2)
        f.write("\n")
    print("removed")
else:
    print("not-found")
PYEOF
    ok "opencode.json 등록 해제"
  else
    warn "opencode.json 없음"
  fi

  ok "OpenCode 정리 완료"
}

# ─── 메인 ────────────────────────────────────────────────────────────────────

main() {
  local target="${1:-all}"

  echo ""
  echo -e "${CYAN}╔══════════════════════════════════════════════════╗${NC}"
  echo -e "${CYAN}║  hyuncello-kg Agent Integration Uninstaller     ║${NC}"
  echo -e "${CYAN}╚══════════════════════════════════════════════════╝${NC}"
  echo ""
  info "Target: ${BOLD}$target${NC}"

  case "$target" in
    all)
      uninstall_claude_code
      uninstall_codex
      uninstall_opencode
      ;;
    claude-code|claude)
      uninstall_claude_code
      ;;
    codex)
      uninstall_codex
      ;;
    opencode)
      uninstall_opencode
      ;;
    *)
      echo "사용: $0 [all|claude-code|codex|opencode]"
      exit 1
      ;;
  esac

  echo ""
  ok "${BOLD}제거 완료${NC}"
  echo ""
}

main "$@"
