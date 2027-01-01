// 故事列表 + 创建。

import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, type StoryItem } from '../lib/api'
import { Button, Card, Empty, ErrorMsg, Field, Input, Modal, Spinner, StatusBadge, Textarea } from '../components/ui'

interface SupportingRow {
  name: string
  persona: string
  goal: string
}

export default function Stories() {
  const [items, setItems] = useState<StoryItem[] | null>(null)
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [form, setForm] = useState({
    title: '',
    genre: '',
    style_guide: '',
    protagonist: { name: '', persona: '', goal: '' },
    supporting: [] as SupportingRow[],
    bible_input: '',
  })

  async function load() {
    try {
      const res = await api<{ items: StoryItem[] }>('GET', '/stories')
      setItems(res.items)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setItems([])
    }
  }

  useEffect(() => {
    load()
  }, [])

  async function create() {
    setErr(null)
    setBusy(true)
    try {
      const res = await api<{ id: number }>('POST', '/stories', {
        title: form.title.trim(),
        genre: form.genre.trim(),
        style_guide: form.style_guide.trim(),
        bible_input: form.bible_input.trim(),
        protagonist: form.protagonist,
        supporting: form.supporting.filter((s) => s.name.trim() !== ''),
      })
      setOpen(false)
      location.hash = `#/stories/${res.id}`
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const canCreate = form.title.trim() !== '' && form.protagonist.name.trim() !== ''

  return (
    <div>
      <div className="mb-5 flex items-center justify-between">
        <h1 className="text-xl font-semibold">我的故事</h1>
        <Button variant="primary" onClick={() => setOpen(true)}>
          ＋ 新建故事
        </Button>
      </div>

      {items === null ? (
        <div className="py-16 text-center">
          <Spinner className="h-6 w-6" />
        </div>
      ) : items.length === 0 ? (
        <Empty text="还没有故事。点击「新建故事」，写下主角，剩下的交给五个智能体。" />
      ) : (
        <div className="grid gap-3 sm:grid-cols-2">
          {items.map((s) => (
            <Link key={s.id} to={`/stories/${s.id}`}>
              <Card className="transition-colors hover:border-accent">
                <div className="flex items-start justify-between gap-2">
                  <h2 className="font-serif text-lg text-accent-soft">{s.title}</h2>
                  <StatusBadge status={s.status} />
                </div>
                <div className="mt-2 flex gap-3 text-xs text-ink-500">
                  <span>{s.genre || '未分类'}</span>
                  <span>第 {s.current_chapter} 章</span>
                  <span>{s.mode === 'auto' ? '自动演绎' : s.mode}</span>
                </div>
              </Card>
            </Link>
          ))}
        </div>
      )}

      <Modal open={open} title="新建故事" onClose={() => setOpen(false)} wide>
        <div className="space-y-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label="书名 *">
              <Input value={form.title} onChange={(e) => setForm({ ...form, title: e.target.value })} placeholder="长安漕银案" />
            </Field>
            <Field label="题材">
              <Input value={form.genre} onChange={(e) => setForm({ ...form, genre: e.target.value })} placeholder="古风悬疑" />
            </Field>
          </div>
          <Field label="文风指令">
            <Input
              value={form.style_guide}
              onChange={(e) => setForm({ ...form, style_guide: e.target.value })}
              placeholder="节奏紧凑，画面感强，对白精炼"
            />
          </Field>
          <div className="rounded-md border border-ink-700 bg-ink-950/50 p-3">
            <div className="mb-3 text-sm font-medium text-accent">主角</div>
            <div className="grid gap-3 sm:grid-cols-3">
              <Field label="名字 *">
                <Input
                  value={form.protagonist.name}
                  onChange={(e) => setForm({ ...form, protagonist: { ...form.protagonist, name: e.target.value } })}
                  placeholder="沈砚"
                />
              </Field>
              <Field label="人设">
                <Input
                  value={form.protagonist.persona}
                  onChange={(e) => setForm({ ...form, protagonist: { ...form.protagonist, persona: e.target.value } })}
                  placeholder="表面账房先生，实为朝廷密探"
                />
              </Field>
              <Field label="目标">
                <Input
                  value={form.protagonist.goal}
                  onChange={(e) => setForm({ ...form, protagonist: { ...form.protagonist, goal: e.target.value } })}
                  placeholder="查清漕银失踪案"
                />
              </Field>
            </div>
          </div>

          {form.supporting.map((s, i) => (
            <div key={i} className="rounded-md border border-ink-700 bg-ink-950/50 p-3">
              <div className="mb-3 flex items-center justify-between">
                <span className="text-sm font-medium text-ink-300">配角 {i + 1}</span>
                <button
                  className="text-xs text-red-300 hover:text-red-200"
                  onClick={() => setForm({ ...form, supporting: form.supporting.filter((_, j) => j !== i) })}
                >
                  删除
                </button>
              </div>
              <div className="grid gap-3 sm:grid-cols-3">
                <Field label="名字">
                  <Input
                    value={s.name}
                    onChange={(e) => {
                      const next = [...form.supporting]
                      next[i] = { ...s, name: e.target.value }
                      setForm({ ...form, supporting: next })
                    }}
                  />
                </Field>
                <Field label="人设">
                  <Input
                    value={s.persona}
                    onChange={(e) => {
                      const next = [...form.supporting]
                      next[i] = { ...s, persona: e.target.value }
                      setForm({ ...form, supporting: next })
                    }}
                  />
                </Field>
                <Field label="目标">
                  <Input
                    value={s.goal}
                    onChange={(e) => {
                      const next = [...form.supporting]
                      next[i] = { ...s, goal: e.target.value }
                      setForm({ ...form, supporting: next })
                    }}
                  />
                </Field>
              </div>
            </div>
          ))}

          <Button className="w-full" onClick={() => setForm({ ...form, supporting: [...form.supporting, { name: '', persona: '', goal: '' }] })}>
            ＋ 添加配角
          </Button>

          <Field label="世界观补充（可选，交给世界引擎扩写）">
            <Textarea
              rows={3}
              value={form.bible_input}
              onChange={(e) => setForm({ ...form, bible_input: e.target.value })}
              placeholder="例如：故事发生在明朝漕运鼎盛期，江湖门派围绕漕帮与盐帮展开……"
            />
          </Field>

          <ErrorMsg msg={err} />
          <Button variant="primary" className="w-full" disabled={!canCreate || busy} onClick={create}>
            {busy ? <Spinner /> : '创建并启动世界观生成'}
          </Button>
          <p className="text-center text-xs text-ink-500">创建后将自动生成世界观、卷纲与第一章演绎材料（约 1-2 分钟）</p>
        </div>
      </Modal>
    </div>
  )
}
