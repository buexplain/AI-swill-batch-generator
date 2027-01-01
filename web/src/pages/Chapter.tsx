// 章节页：演绎直播（WS 打字机）/ 成文编辑 / 材料修正 / 版本回滚。

import { useCallback, useEffect, useRef, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import {
  api,
  getToken,
  WS_BASE,
  type MaterialsRes,
  type Materials,
  type SimEvent,
} from '../lib/api'
import { agentLabel, Button, Card, Empty, ErrorMsg, Field, Input, Spinner, StatusBadge, Textarea } from '../components/ui'

interface ArchiveVersion {
  version: number
  has_draft: boolean
  archived_at: string
}

// 演绎直播的时间线条目
type Entry =
  | { kind: 'round'; round: number; beat: number }
  | { kind: 'turn'; turnId: string; agent: string; text: string; done: boolean }
  | { kind: 'system'; text: string; bad?: boolean }

export default function Chapter() {
  const { storyId, chapterId } = useParams()
  const [status, setStatus] = useState('')
  const [title, setTitle] = useState('')
  const [mats, setMats] = useState<Materials | null>(null)
  const [draft, setDraft] = useState('')
  const [draftLoading, setDraftLoading] = useState(true)
  const [versions, setVersions] = useState<ArchiveVersion[]>([])
  const [tab, setTab] = useState<'live' | 'draft' | 'materials' | 'versions'>('live')
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  // 演绎直播状态
  const [entries, setEntries] = useState<Entry[]>([])
  const [streaming, setStreaming] = useState(false)
  const wsRef = useRef<WebSocket | null>(null)
  const streamBoxRef = useRef<HTMLDivElement>(null)
  // 材料编辑暂存
  const [editGoal, setEditGoal] = useState('')
  const [editTone, setEditTone] = useState('')
  const [editIntents, setEditIntents] = useState<Record<string, string>>({})
  const [knowsAdd, setKnowsAdd] = useState<Record<string, string>>({})
  const [mustNotAdd, setMustNotAdd] = useState<Record<string, string>>({})

  const loadDraft = useCallback(async () => {
    try {
      const res = await api<{ content: string }>('GET', `/chapters/${chapterId}/draft`)
      setDraft(res.content)
    } catch {
      setDraft('')
    } finally {
      setDraftLoading(false)
    }
  }, [chapterId])

  const loadMaterials = useCallback(async () => {
    const res = await api<MaterialsRes>('GET', `/chapters/${chapterId}/materials`)
    setStatus(res.status)
    setTitle(res.title)
    setMats(res.materials)
    if (res.materials) {
      setEditGoal(res.materials.director_brief.goal)
      setEditTone(res.materials.director_brief.tone)
    }
    return res.status
  }, [chapterId])

  const loadVersions = useCallback(async () => {
    try {
      const res = await api<{ items: ArchiveVersion[] }>('GET', `/chapters/${chapterId}/versions`)
      setVersions(res.items)
    } catch {
      setVersions([])
    }
  }, [chapterId])

  // WS 事件流处理
  const handleEvent = useCallback((ev: SimEvent) => {
    setEntries((prev) => {
      const next = [...prev]
      const last = next[next.length - 1]
      switch (ev.type) {
        case 'round_start':
          next.push({ kind: 'round', round: ev.round || 0, beat: ev.beat || 0 })
          break
        case 'agent_turn_start':
          next.push({ kind: 'turn', turnId: ev.turn_id || '', agent: ev.agent || '', text: '', done: false })
          break
        case 'agent_delta':
          if (last?.kind === 'turn' && !last.done) last.text += ev.delta || ''
          break
        case 'agent_turn_end':
          if (last?.kind === 'turn' && !last.done) last.done = true
          break
        case 'verdict':
          next.push({ kind: 'system', text: `世界引擎裁决：${ev.verdict || ''}${ev.reason ? ' — ' + ev.reason : ''}` })
          break
        case 'round_end':
          next.push({ kind: 'system', text: `—— 第 ${ev.round} 轮收束 ——` })
          break
        case 'chapter_done':
          next.push({ kind: 'system', text: '✦ 本章演绎完成，叙事者已整理成文' })
          break
        case 'paused':
          next.push({ kind: 'system', text: '⏸ 演绎已暂停' })
          break
        case 'error':
          next.push({ kind: 'system', text: `✕ ${ev.message || '演绎出错'}`, bad: true })
          break
      }
      return next
    })
    if (ev.type === 'chapter_done' || ev.type === 'error') {
      wsRef.current?.close()
      setStreaming(false)
      loadDraft()
      loadMaterials()
    }
  }, [loadDraft, loadMaterials])

  // 演绎中自动连 WS；页面离开断开
  useEffect(() => {
    if (!streaming || !chapterId) return
    const url = `${WS_BASE}/chapters/${chapterId}/simulate/stream?token=${encodeURIComponent(getToken() || '')}`
    const ws = new WebSocket(url)
    wsRef.current = ws
    ws.onmessage = (m) => {
      try {
        handleEvent(JSON.parse(m.data) as SimEvent)
      } catch {
        /* 忽略坏帧 */
      }
    }
    ws.onclose = () => setStreaming(false)
    return () => {
      ws.close()
      wsRef.current = null
    }
  }, [streaming, chapterId, handleEvent])

  // 直播区自动滚底
  useEffect(() => {
    const el = streamBoxRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [entries])

  // 初次加载 + 轮询状态
  useEffect(() => {
    loadMaterials()
      .then((st) => {
        if (st === 'simulating') setStreaming(true)
        if (st !== 'material_ready') loadDraft()
      })
      .catch((e) => setErr(e instanceof Error ? e.message : String(e)))
    loadVersions()
  }, [loadMaterials, loadVersions, loadDraft])

  // 演绎中轮询状态刷新（WS 只推事件，状态变化靠轮询兜底）
  useEffect(() => {
    if (status !== 'simulating' && status !== 'paused') return
    const t = setInterval(async () => {
      try {
        const res = await api<MaterialsRes>('GET', `/chapters/${chapterId}/materials`)
        setStatus(res.status)
        if (res.status !== 'simulating') loadDraft()
      } catch {
        /* 轮询失败忽略 */
      }
    }, 5000)
    return () => clearInterval(t)
  }, [status, chapterId, loadDraft])

  async function simAction(action: 'start' | 'pause' | 'stop' | 'resume', body?: unknown) {
    setErr(null)
    setBusy(true)
    try {
      await api(`POST`, `/chapters/${chapterId}/simulate/${action}`, body ?? {})
      if (action === 'start' || action === 'resume') {
        if (action === 'start') setEntries([])
        setStreaming(true)
      }
      await loadMaterials()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  async function saveMaterials() {
    if (!mats) return
    setErr(null)
    setBusy(true)
    try {
      const intent: Record<string, string> = {}
      for (const [k, v] of Object.entries(editIntents)) if (v.trim()) intent[k] = v.trim()
      const knows: Record<string, string[]> = {}
      for (const [k, v] of Object.entries(knowsAdd)) if (v.trim()) knows[k] = v.split(/[,，;；]/).map((s) => s.trim()).filter(Boolean)
      const notKnow: Record<string, string[]> = {}
      for (const [k, v] of Object.entries(mustNotAdd)) if (v.trim()) notKnow[k] = v.split(/[,，;；]/).map((s) => s.trim()).filter(Boolean)
      await api('PATCH', `/chapters/${chapterId}/materials`, {
        goal: editGoal !== mats.director_brief.goal ? editGoal : undefined,
        tone: editTone !== mats.director_brief.tone ? editTone : undefined,
        intent: Object.keys(intent).length ? intent : undefined,
        knows_add: Object.keys(knows).length ? knows : undefined,
        must_not_know_add: Object.keys(notKnow).length ? notKnow : undefined,
      })
      await loadMaterials()
      setKnowsAdd({})
      setMustNotAdd({})
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  async function saveDraft() {
    setErr(null)
    setBusy(true)
    try {
      await api('PATCH', `/chapters/${chapterId}/draft`, { content: draft })
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  async function finalize() {
    if (!window.confirm('定稿后本章进入只读状态，确认定稿？')) return
    setErr(null)
    setBusy(true)
    try {
      await api('POST', `/chapters/${chapterId}/finalize`)
      await loadMaterials()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  async function rollback(version: number) {
    if (!window.confirm(`回滚到版本 v${version}？当前正文将被覆盖。`)) return
    setErr(null)
    setBusy(true)
    try {
      await api('POST', `/chapters/${chapterId}/rollback`, { version })
      await loadMaterials()
      await loadDraft()
      await loadVersions()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const simulating = status === 'simulating'
  const hasDraft = draft !== ''

  return (
    <div>
      <div className="mb-4">
        <Link to={`/stories/${storyId}`} className="text-sm text-ink-500 hover:text-accent">
          ← 返回故事
        </Link>
      </div>
      <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-3">
          <h1 className="font-serif text-2xl text-accent-soft">{title || `第 ? 章`}</h1>
          <StatusBadge status={status} />
        </div>
        <div className="flex gap-2">
          {!simulating && status !== 'paused' && (status === 'material_ready' || status === 'narrated') && (
            <Button variant="primary" disabled={busy} onClick={() => simAction('start')}>
              ▶ 开始演绎
            </Button>
          )}
          {simulating && (
            <>
              <Button disabled={busy} onClick={() => simAction('pause')}>
                ⏸ 暂停
              </Button>
              <Button variant="danger" disabled={busy} onClick={() => simAction('stop')}>
                ■ 停止
              </Button>
            </>
          )}
          {status === 'paused' && (
            <Button variant="primary" disabled={busy} onClick={() => simAction('resume')}>
              ▶ 继续演绎
            </Button>
          )}
        </div>
      </div>

      <ErrorMsg msg={err} />

      <div className="mb-4 flex gap-4 border-b border-ink-800">
        {(
          [
            ['live', '演绎直播'],
            ['draft', '本章成文'],
            ['materials', '演绎材料'],
            ['versions', `版本（${versions.length}）`],
          ] as const
        ).map(([key, label]) => (
          <button
            key={key}
            className={`-mb-px border-b-2 pb-2 text-sm ${tab === key ? 'border-accent text-accent' : 'border-transparent text-ink-300 hover:text-ink-100'}`}
            onClick={() => setTab(key)}
          >
            {label}
          </button>
        ))}
      </div>

      {tab === 'live' && (
        <Card className="p-0">
          <div ref={streamBoxRef} className="max-h-[65vh] min-h-[300px] overflow-y-auto p-4">
            {entries.length === 0 ? (
              <Empty text={simulating ? '正在装配材料、等待智能体入场……' : '点击「开始演绎」观看五个智能体实时对戏'} />
            ) : (
              <div className="space-y-3">
                {entries.map((en, i) => {
                  if (en.kind === 'round')
                    return (
                      <div key={i} className="flex items-center gap-2 py-1 text-xs text-accent">
                        <span className="h-px flex-1 bg-ink-700" />
                        第 {en.round} 轮 · 节拍 {en.beat}
                        <span className="h-px flex-1 bg-ink-700" />
                      </div>
                    )
                  if (en.kind === 'system')
                    return (
                      <div key={i} className={`text-center text-xs ${en.bad ? 'text-red-300' : 'text-ink-500'}`}>
                        {en.text}
                      </div>
                    )
                  return (
                    <div key={i}>
                      <div className="mb-0.5 text-xs font-medium text-accent-soft">{agentLabel(en.agent)}</div>
                      <div className="whitespace-pre-wrap border-l-2 border-ink-700 pl-3 text-sm leading-relaxed text-ink-100">
                        {en.text}
                        {!en.done && <span className="cursor-blink" />}
                      </div>
                    </div>
                  )
                })}
                {simulating && entries.length > 0 && <Spinner className="ml-1" />}
              </div>
            )}
          </div>
        </Card>
      )}

      {tab === 'draft' && (
        <div className="space-y-3">
          {draftLoading ? (
            <Spinner />
          ) : hasDraft ? (
            <>
              {status === 'finalized' ? (
                <div className="whitespace-pre-wrap rounded-lg border border-ink-700 bg-ink-900/70 p-6 font-serif text-base leading-loose text-ink-50">
                  {draft}
                </div>
              ) : (
                <Textarea rows={20} className="font-serif text-base leading-loose" value={draft} onChange={(e) => setDraft(e.target.value)} />
              )}
              <div className="flex gap-2">
                {status !== 'finalized' && (
                  <>
                    <Button variant="primary" disabled={busy} onClick={saveDraft}>
                      保存修改
                    </Button>
                    <Button disabled={busy} onClick={finalize}>
                      ✓ 审核定稿
                    </Button>
                  </>
                )}
              </div>
            </>
          ) : (
            <Empty text="本章尚未成文。演绎完成后，叙事者会把流水整理成正文。" />
          )}
        </div>
      )}

      {tab === 'materials' && (
        <div className="space-y-4">
          {!mats ? (
            <Empty text="材料未就绪" />
          ) : (
            <>
              <Card>
                <div className="mb-2 text-sm font-medium text-accent">导演指令</div>
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label="本章目标">
                    <Textarea rows={2} value={editGoal} onChange={(e) => setEditGoal(e.target.value)} />
                  </Field>
                  <Field label="基调">
                    <Textarea rows={2} value={editTone} onChange={(e) => setEditTone(e.target.value)} />
                  </Field>
                </div>
                {mats.director_brief.beats.length > 0 && (
                  <div className="mt-2 text-xs text-ink-300">
                    节拍：{mats.director_brief.beats.map((b, i) => `${i + 1}. ${b}`).join('　')}
                  </div>
                )}
              </Card>

              {mats.scenes.length > 0 && (
                <Card>
                  <div className="mb-2 text-sm font-medium text-accent">场景卡</div>
                  <div className="grid gap-2 sm:grid-cols-2">
                    {mats.scenes.map((s) => (
                      <div key={s.id} className="rounded-md border border-ink-700 p-2 text-xs text-ink-300">
                        <div className="text-ink-100">
                          {s.location} · {s.time}
                        </div>
                        <div className="mt-1">{s.environment}</div>
                        <div>氛围：{s.atmosphere}</div>
                      </div>
                    ))}
                  </div>
                </Card>
              )}

              <Card>
                <div className="mb-2 text-sm font-medium text-accent">角色计划（防全知清单）</div>
                <div className="space-y-3">
                  {mats.character_plans.map((p) => (
                    <div key={p.char_id} className="rounded-md border border-ink-700 p-3 text-sm">
                      <div className="flex items-center gap-2">
                        <span className="font-medium text-ink-50">{agentLabel(p.char_id)}</span>
                        <span className="rounded bg-ink-800 px-1.5 py-0.5 text-xs text-ink-300">
                          {p.role === 'protagonist' ? '主角' : '配角'}
                        </span>
                        <span className="text-xs text-ink-500">场景：{p.scene}</span>
                      </div>
                      <div className="mt-2 grid gap-2 sm:grid-cols-2">
                        <Field label="行动意图">
                          <Input
                            value={editIntents[p.char_id] ?? p.intent}
                            onChange={(e) => setEditIntents({ ...editIntents, [p.char_id]: e.target.value })}
                          />
                        </Field>
                        <Field label="追加知情（逗号分隔，写入 knows）">
                          <Input
                            value={knowsAdd[p.char_id] ?? ''}
                            onChange={(e) => setKnowsAdd({ ...knowsAdd, [p.char_id]: e.target.value })}
                            placeholder="例如：更夫口供与时辰不符"
                          />
                        </Field>
                      </div>
                      <div className="mt-2 flex flex-wrap gap-x-6 gap-y-1 text-xs">
                        <div>
                          <span className="text-emerald-300">knows：</span>
                          {p.knows.length ? p.knows.join('；') : '（无）'}
                        </div>
                        <div>
                          <span className="text-red-300">must_not_know：</span>
                          {p.must_not_know.length ? p.must_not_know.join('；') : '（无）'}
                        </div>
                      </div>
                      <div className="mt-2">
                        <Field label="追加禁知（逗号分隔，写入 must_not_know）">
                          <Input
                            value={mustNotAdd[p.char_id] ?? ''}
                            onChange={(e) => setMustNotAdd({ ...mustNotAdd, [p.char_id]: e.target.value })}
                            placeholder="例如：幕后主使的真实身份"
                          />
                        </Field>
                      </div>
                    </div>
                  ))}
                </div>
              </Card>

              {mats.supporting_cast.length > 0 && (
                <Card>
                  <div className="mb-2 text-sm font-medium text-accent">动态配角</div>
                  <div className="space-y-1 text-xs text-ink-300">
                    {mats.supporting_cast.map((s) => (
                      <div key={s.char_id}>
                        <span className="text-ink-100">{agentLabel(s.char_id)}</span> — {s.card_summary}（知情：{s.knows}）
                      </div>
                    ))}
                  </div>
                </Card>
              )}

              {mats.user_edits && mats.user_edits.length > 0 && (
                <Card>
                  <div className="mb-2 text-sm font-medium text-accent">我的修正记录（diff）</div>
                  <div className="space-y-1 text-xs">
                    {mats.user_edits.map((u, i) => (
                      <div key={i} className="text-ink-300">
                        <span className="text-ink-500">{u.field}</span>：<span className="text-red-300 line-through">{u.original}</span>{' '}
                        → <span className="text-emerald-300">{u.revised}</span>
                      </div>
                    ))}
                  </div>
                </Card>
              )}

              {status === 'material_ready' && (
                <Button variant="primary" disabled={busy} onClick={saveMaterials}>
                  保存材料修正（重演前生效）
                </Button>
              )}
            </>
          )}
        </div>
      )}

      {tab === 'versions' && (
        <div className="space-y-2">
          {versions.length === 0 ? (
            <Empty text="暂无归档版本。每次重演会自动归档旧版（保留最近 3 版）。" />
          ) : (
            versions.map((v) => (
              <Card key={v.version} className="flex items-center justify-between">
                <div className="text-sm">
                  <span className="font-mono text-accent">v{v.version}</span>
                  <span className="ml-3 text-ink-500">{v.archived_at.replace('T', ' ').slice(0, 19)}</span>
                  {v.has_draft && <span className="ml-3 text-xs text-ink-300">含成文</span>}
                </div>
                {status !== 'finalized' && (
                  <Button disabled={busy} onClick={() => rollback(v.version)}>
                    回滚到此版
                  </Button>
                )}
              </Card>
            ))
          )}
        </div>
      )}
    </div>
  )
}
