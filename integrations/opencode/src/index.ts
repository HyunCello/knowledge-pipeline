/**
 * hyuncello-kg OpenCode Plugin
 *
 * Hermes의 provider.py prefetch + sync_turn 패턴을 OpenCode에 그대로 적용.
 * MCP 도구를 수동으로 호출할 필요 없이, 라이프사이클 훅으로 자동 읽기/쓰기.
 *
 * Hooks:
 *   - chat.message: 사용자 메시지 수신 시 get_context 호출 → system prompt에 주입
 *   - event (message.updated, role=assistant, completed): 어시스턴트 응답 완료 시 sync_turn 호출
 *   - experimental.chat.system.transform: system prompt에 KG 컨텍스트 추가
 */

import type { Plugin, Hooks, PluginInput } from "@opencode-ai/plugin"

// ─── 설정 ───────────────────────────────────────────────────────────────────

const MCP_URL = process.env.HYKG_MCP_URL || "http://127.0.0.1:9100/mcp"
const GROUP_ID = process.env.HYKG_GROUP_ID || "opencode"
const TOP_K = 5

// ─── MCP 클라이언트 (Streamable HTTP) ────────────────────────────────────────

let mcpSessionId: string | null = null

async function mcpCall(method: string, params: any = {}): Promise<any> {
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    "Accept": "application/json, text/event-stream",
  }
  if (mcpSessionId) {
    headers["Mcp-Session-Id"] = mcpSessionId
  }

  // initialize (최초 1회)
  if (!mcpSessionId) {
    const initResp = await fetch(MCP_URL, {
      method: "POST",
      headers,
      body: JSON.stringify({
        jsonrpc: "2.0",
        id: 0,
        method: "initialize",
        params: {
          protocolVersion: "2025-03-26",
          capabilities: {},
          clientInfo: { name: "opencode-hyuncello-kg", version: "1.0.0" },
        },
      }),
    })
    mcpSessionId = initResp.headers.get("Mcp-Session-Id")
    if (mcpSessionId) headers["Mcp-Session-Id"] = mcpSessionId
  }

  const resp = await fetch(MCP_URL, {
    method: "POST",
    headers,
    body: JSON.stringify({ jsonrpc: "2.0", id: 1, method, params }),
  })

  const data = await resp.json()
  if (data.error) {
    console.error("[hyuncello-kg] MCP error:", data.error)
    return null
  }
  return data.result
}

// ─── prefetch: get_context 호출 ─────────────────────────────────────────────

async function prefetch(query: string): Promise<string | null> {
  try {
    const result = await mcpCall("tools/call", {
      name: "get_context",
      arguments: { query, top_k: TOP_K, group_id: GROUP_ID, format: "default" },
    })
    if (!result?.content?.[0]?.text) return null
    return result.content[0].text
  } catch (e) {
    console.error("[hyuncello-kg] prefetch failed:", e)
    return null
  }
}

// ─── sync_turn: 대화에서 엔티티/관계 추출 → KG upsert ────────────────────────
//
// Hermes의 on_turn_end → sync_turn 패턴과 동일.
// 매 턴마다 conversation 노드를 생성하는 대신, 대화 내용을 chunk로 저장하여
// VDB + KG 추출 파이프라인으로 처리한다. 이렇게 하면:
//   1. conversation 노드가 KG를 오염시키지 않음
//   2. 대화 내용에서 의미 있는 엔티티/관계만 LLM이 추출
//   3. VDB에도 대화 임베딩이 저장되어 검색 가능

async function syncTurn(userText: string, assistantText: string): Promise<void> {
  try {
    // 대화 내용을 chunk로 저장 (create_chunk 사용)
    // conversation 노드를 직접 생성하지 않음 — 파이프라인이 알아서 추출
    const combined = `User: ${userText}\n\nAssistant: ${assistantText}`
    await mcpCall("tools/call", {
      name: "create_chunk",
      arguments: {
        content: combined,
        source: "opencode",
        group_id: GROUP_ID,
      },
    })
  } catch (e) {
    console.error("[hyuncello-kg] sync_turn failed:", e)
  }
}

// ─── 텍스트 추출 헬퍼 ────────────────────────────────────────────────────────

function extractText(parts: any[]): string {
  return parts
    .filter((p: any) => p.type === "text" && !p.synthetic && !p.ignored)
    .map((p: any) => p.text)
    .join("\n")
}

// ─── 플러그인 ────────────────────────────────────────────────────────────────

let pendingContext: string | null = null
let lastUserText = ""

export const HyuncelloKGPlugin: Plugin = async (input: PluginInput) => {
  const hooks: Hooks = {}

  // ── Hook 1: chat.message — 사용자 메시지 수신 시 prefetch ─────────────────
  // Hermes의 on_turn_start → prefetch(query)와 동일
  hooks["chat.message"] = async (_input, output) => {
    const userText = extractText(output.parts)
    if (!userText.trim()) return

    lastUserText = userText

    // get_context 호출하여 관련 지식 검색
    const context = await prefetch(userText)
    if (context) {
      pendingContext = context
      console.log(`[hyuncello-kg] prefetch: "${userText.slice(0, 60)}..." → ${context.length} chars`)
    }
  }

  // ── Hook 2: experimental.chat.system.transform — system prompt에 KG 주입 ──
  // Hermes의 system_prompt_block()과 동일
  hooks["experimental.chat.system.transform"] = async (_input, output) => {
    if (pendingContext) {
      output.system.push(pendingContext)
      pendingContext = null
    }
  }

  // ── Hook 3: event — message.updated (assistant 완료) 시 sync_turn ─────────
  // Hermes의 on_turn_end → sync_turn(user, assistant)와 동일
  hooks["event"] = async ({ event }) => {
    if (
      event.type === "message.updated" &&
      (event as any).properties?.info?.role === "assistant" &&
      (event as any).properties?.info?.time?.completed
    ) {
      // assistant 메시지의 parts를 SDK client로 조회
      const sessionID = (event as any).properties?.info?.sessionID
      const messageID = (event as any).properties?.info?.id
      if (!sessionID || !messageID) return

      try {
        // SDK의 session.messages()로 세션 전체 메시지 조회 후 해당 messageID의 parts 찾기
        const msgsResult = await input.client.session.messages({
          path: { id: sessionID },
        })
        if (msgsResult.data) {
          const targetMsg = (msgsResult.data as any[]).find(
            (m: any) => m.info?.id === messageID
          )
          if (targetMsg?.parts) {
            const assistantText = extractText(targetMsg.parts as any[])
            if (lastUserText && assistantText) {
              await syncTurn(lastUserText, assistantText)
              console.log(`[hyuncello-kg] sync_turn: "${lastUserText.slice(0, 40)}..." → KG updated`)
              lastUserText = ""
            }
          }
        }
      } catch (e) {
        // message 조회 실패는 non-fatal
        console.error("[hyuncello-kg] message fetch failed:", e)
      }
    }
  }

  return hooks
}

export default HyuncelloKGPlugin
