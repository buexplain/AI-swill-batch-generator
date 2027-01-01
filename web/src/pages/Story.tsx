// 故事详情：章节列表 + 设定库 + 导出。初始化未完成时自动轮询。

import { useCallback, useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { api, type ChapterView, type StoryItem } from '../lib/api'
import { Button, Card, Empty, ErrorMsg, Spinner, StatusBadge } from '../components/ui'

interface BibleDoc {
  name: string
  content: string
}

const BIBLE_LABELS: Record<string, string> = {
  world: '世界观',
  outline: '卷纲',
  'events-ledger': '大事记',
}

let pollCount = 0

export default function Story() {
  const { storyId } = useParams()
  const [story, setStory] = useState<StoryItem | null>(null)
  const [chapters, setChapters] = useState<ChapterView[]>([])
  const [bible, setBible] = useState<BibleDoc[]>([])
  const [tab, setTab] = useState<'chapters' | 'bible'>('chapters')
  const [err, setErr] = useState<string | null>(null)
  const [exporting, setExporting] = useState(false)
  const [drafting, setDrafting] = useState(false)

  const load = useCallback(async () => {
    try {
      const res = await api<{ story: StoryItem; chapters: ChapterView[] }>('GET', `/stories/${storyId}`)
      setStory(res.story)
      setChapters(res.chapters)
      // 初始化/演绎/材料生成期间轮询；章节为空也轮询兜底（上限 60 次 ≈ 5 分钟）。
      const generating = res.chapters.some((c) => c.status === 'material_generating')
      if (
        res.story.status === 'init' ||
        res.story.status === 'simulating' ||
        generating ||
        res.chapters.length === 0
      ) {
        if (pollCount < 60) {
          pollCount++
          setTimeout(load, 5000)
        }
      } else {
        pollCount = 0
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    }
  }, [storyId])

  useEffect(() => {
    load()
  }, [load])

  useEffect(() => {
    if (tab === 'bible' && bible.length === 0) {
      api<{ items: BibleDoc[] }>('GET', `/stories/${storyId}/bible`)
        .then((r) => setBible(r.items))
        .catch((e) => setErr(e instanceof Error ? e.message : String(e)))
    }
  }, [tab, bible.length, storyId])

  async function doExport() {
    setExporting(true)
    try {
      const res = await api<{ file: string }>('POST', `/stories/${storyId}/export`)
      window.open(`/exports/${res.file}`, '_blank')
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setExporting(false)
    }
  }

  // 最后一章已定稿且没有「可继续」的下一章时，展示写下一章入口。
  const last = chapters.length > 0 ? chapters[chapters.length - 1] : null
  const showDraftNext =
    last !== null &&
    (last.status === 'final' || last.status === 'material_failed')

  async function draftNext() {
    setErr(null)
    setDrafting(true)
    try {
      await api<{ chapter_id: number }>('POST', `/stories/${storyId}/chapters/draft-next`)
      pollCount = 0
      load()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setDrafting(false)
    }
  }

  if (!story) {
    return err ? (
      <ErrorMsg msg={err} />
    ) : (
      <div className="py-16 text-center">
        <Spinner className="h-6 w-6" />
      </div>
    )
  }

  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-3">
          <h1 className="font-serif text-2xl text-accent-soft">{story.title}</h1>
          <StatusBadge status={story.status} />
        </div>
        <Button onClick={doExport} disabled={exporting}>
          {exporting ? <Spinner /> : '导出全文 Markdown'}
        </Button>
      </div>
      <div className="mb-5 text-sm text-ink-500">
        {story.genre} · {story.style_guide}
      </div>

      <ErrorMsg msg={err} />

      {story.status === 'init' && (
        <Card className="mb-5 border-accent/40">
          <div className="flex items-center gap-3 text-sm text-accent-soft">
            <Spinner /> 世界引擎正在构建世界观，导演正在起草卷纲与第一章材料……
          </div>
          <div className="mt-2 text-xs text-ink-500">
            强模型带深度思考，通常需要 1~3 分钟；完成后本页会自动刷新，无需手动操作。
          </div>
        </Card>
      )}
      {story.status === 'init_failed' && (
        <Card className="mb-5 border-red-900">
          <div className="text-sm text-red-200">初始化失败，请检查密钥额度后重新创建故事。</div>
        </Card>
      )}

      <div className="mb-4 flex gap-4 border-b border-ink-800">
        {(
          [
            ['chapters', `章节（${chapters.length}）`],
            ['bible', '设定库'],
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

      {tab === 'chapters' ? (
        <div className="space-y-3">
          {chapters.length === 0 ? (
            <Empty text="章节生成中……" />
          ) : (
            <>
              {chapters.map((c) => (
                <div key={c.id}>
                  {c.status === 'material_generating' ? (
                    <Card className="flex items-center justify-between border-accent/40">
                      <div className="flex items-center gap-3 text-sm text-accent-soft">
                        <Spinner /> 导演正在规划第 {c.num} 章材料（强模型，约 1~3 分钟）……
                      </div>
                    </Card>
                  ) : c.status === 'material_failed' ? (
                    <Card className="flex items-center justify-between border-red-900">
                      <div>
                        <span className="mr-3 font-mono text-xs text-ink-500">第 {c.num} 章</span>
                        <span className="font-serif text-lg text-ink-50">{c.title}</span>
                      </div>
                      <span className="text-sm text-red-200">材料起草失败，可点击下方按钮重试</span>
                    </Card>
                  ) : (
                    <Link to={`/stories/${storyId}/chapters/${c.id}`}>
                      <Card className="flex items-center justify-between transition-colors hover:border-accent">
                        <div>
                          <span className="mr-3 font-mono text-xs text-ink-500">第 {c.num} 章</span>
                          <span className="font-serif text-lg text-ink-50">{c.title}</span>
                        </div>
                        <StatusBadge status={c.status} />
                      </Card>
                    </Link>
                  )}
                </div>
              ))}
              {showDraftNext && (
                <div className="pt-2">
                  <Button onClick={draftNext} disabled={drafting}>
                    {drafting ? (
                      <>
                        <Spinner /> 起草中……
                      </>
                    ) : last?.status === 'final' ? (
                      '✍ 写下一章'
                    ) : (
                      '↻ 重试起草下一章'
                    )}
                  </Button>
                </div>
              )}
            </>
          )}
        </div>
      ) : (
        <div className="space-y-4">
          {bible.length === 0 ? (
            <Empty text="设定库为空" />
          ) : (
            bible.map((d) => (
              <Card key={d.name}>
                <div className="mb-2 text-sm font-medium text-accent">{BIBLE_LABELS[d.name] || d.name}</div>
                <div className="whitespace-pre-wrap text-sm leading-relaxed text-ink-100">{d.content}</div>
              </Card>
            ))
          )}
        </div>
      )}
    </div>
  )
}
