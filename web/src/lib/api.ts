// api.ts — 统一 API 客户端：JWT 存取、{code,data} 解包、401 处理。

export const TOKEN_KEY = 'story_token'

export function getToken(): string | null {
  return localStorage.getItem(TOKEN_KEY)
}

export function setToken(t: string) {
  localStorage.setItem(TOKEN_KEY, t)
}

export function clearToken() {
  localStorage.removeItem(TOKEN_KEY)
}

export class ApiError extends Error {
  status: number
  constructor(status: number, msg: string) {
    super(msg)
    this.status = status
  }
}

// 开发态走 vite 代理前缀 /api；生产态由 Go 服务端同源托管，直接用根路径。
const BASE = import.meta.env.DEV ? '/api' : ''

export async function api<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {}
  const token = getToken()
  if (token) headers['Authorization'] = `Bearer ${token}`
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  const res = await fetch(BASE + path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  let payload: { code: number; data?: T; msg?: string }
  try {
    payload = await res.json()
  } catch {
    throw new ApiError(res.status, `响应解析失败（HTTP ${res.status}）`)
  }
  if (res.status === 401) {
    clearToken()
    if (location.hash !== '#/login') location.hash = '#/login'
    throw new ApiError(401, '登录已过期，请重新登录')
  }
  if (!res.ok || payload.code !== 0) {
    throw new ApiError(res.status, payload.msg || `请求失败（HTTP ${res.status}）`)
  }
  return payload.data as T
}

// 生产态由服务端同源托管，直接根路径；开发态走代理。
export const WS_BASE = import.meta.env.DEV
  ? `ws://${location.host}/ws`
  : `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}`

// ---- 类型定义（与后端结构一一对应）----

export interface StoryItem {
  id: number
  title: string
  genre: string
  style_guide: string
  status: string
  mode: string
  current_chapter: number
}

export interface ChapterView {
  id: number
  story_id: number
  num: number
  title: string
  status: string
}

export interface Scene {
  id: string
  location: string
  time: string
  environment: string
  atmosphere: string
}

export interface CharacterPlan {
  char_id: string
  role: string
  scene: string
  intent: string
  behavior_tendency: string
  knows: string[]
  must_not_know: string[]
}

export interface SupportingCast {
  char_id: string
  spawn_scene: string
  card_summary: string
  knows: string
}

export interface StoryEvent {
  id: string
  trigger: string
  expected_outcome: string
  branches: string[]
}

export interface UserEdit {
  field: string
  original: string
  revised: string
  edited_at: string
}

export interface Materials {
  chapter: number
  chapter_title: string
  director_brief: { goal: string; beats: string[]; tone: string }
  scenes: Scene[]
  character_plans: CharacterPlan[]
  supporting_cast: SupportingCast[]
  events: StoryEvent[]
  user_edits?: UserEdit[]
}

export interface MaterialsRes {
  status: string
  title: string
  materials: Materials | null
}

export interface KeyItem {
  id: number
  provider: string
  base_url: string
  key_mask: string
}

export interface UsageSummary {
  total_tokens_in: number
  total_tokens_out: number
}

// WS 演绎事件（engine.Event）
export interface SimEvent {
  type: string // round_start / agent_turn_start / agent_delta / agent_turn_end / verdict / round_end / chapter_done / paused / error
  round?: number
  beat?: number
  agent?: string
  turn_id?: string
  delta?: string
  content?: string
  verdict?: string
  reason?: string
  code?: string
  message?: string
}
