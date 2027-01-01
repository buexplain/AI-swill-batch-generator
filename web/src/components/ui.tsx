// ui.tsx — 手搓的极简 UI 组件（暗色墨韵主题）。

import type { ReactNode, ButtonHTMLAttributes, InputHTMLAttributes, TextareaHTMLAttributes } from 'react'

export function Button({
  variant = 'default',
  className = '',
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: 'default' | 'primary' | 'ghost' | 'danger' }) {
  const base =
    'inline-flex items-center justify-center gap-1.5 rounded-md px-3 py-1.5 text-sm transition-colors disabled:opacity-40 disabled:cursor-not-allowed'
  const variants: Record<string, string> = {
    default: 'bg-ink-800 text-ink-100 hover:bg-ink-700 border border-ink-700',
    primary: 'bg-accent text-ink-950 font-medium hover:bg-accent-soft',
    ghost: 'text-ink-300 hover:text-ink-100 hover:bg-ink-800',
    danger: 'bg-red-900/60 text-red-100 hover:bg-red-800 border border-red-900',
  }
  return <button className={`${base} ${variants[variant]} ${className}`} {...props} />
}

export function Input({ className = '', ...props }: InputHTMLAttributes<HTMLInputElement>) {
  return (
    <input
      className={`w-full rounded-md border border-ink-700 bg-ink-900 px-3 py-1.5 text-sm text-ink-100 placeholder:text-ink-500 outline-none focus:border-accent ${className}`}
      {...props}
    />
  )
}

export function Textarea({ className = '', ...props }: TextareaHTMLAttributes<HTMLTextAreaElement>) {
  return (
    <textarea
      className={`w-full rounded-md border border-ink-700 bg-ink-900 px-3 py-2 text-sm text-ink-100 placeholder:text-ink-500 outline-none focus:border-accent ${className}`}
      {...props}
    />
  )
}

export function Card({ children, className = '' }: { children: ReactNode; className?: string }) {
  return <div className={`rounded-lg border border-ink-700 bg-ink-900/70 p-4 ${className}`}>{children}</div>
}

const STATUS_LABELS: Record<string, string> = {
  init: '初始化中',
  init_failed: '初始化失败',
  planned: '待起草',
  material_generating: '材料生成中',
  material_failed: '材料失败',
  material_ready: '材料就绪',
  simulating: '演绎中',
  paused: '已暂停',
  transcript_done: '流水完成',
  draft_generating: '成文中',
  draft_ready: '已成文',
  narrated: '已成文',
  final: '已定稿',
  finalized: '已定稿',
  error: '异常',
}

const STATUS_COLORS: Record<string, string> = {
  init: 'bg-sky-900/60 text-sky-200',
  init_failed: 'bg-red-900/60 text-red-200',
  planned: 'bg-ink-700 text-ink-300',
  material_generating: 'bg-sky-900/60 text-sky-200',
  material_failed: 'bg-red-900/60 text-red-200',
  material_ready: 'bg-amber-900/50 text-amber-200',
  simulating: 'bg-emerald-900/60 text-emerald-200',
  paused: 'bg-ink-700 text-ink-100',
  transcript_done: 'bg-violet-900/60 text-violet-200',
  draft_generating: 'bg-sky-900/60 text-sky-200',
  draft_ready: 'bg-violet-900/60 text-violet-200',
  narrated: 'bg-violet-900/60 text-violet-200',
  final: 'bg-accent/30 text-accent-soft',
  finalized: 'bg-accent/30 text-accent-soft',
  error: 'bg-red-900/60 text-red-200',
}

export function StatusBadge({ status }: { status: string }) {
  return (
    <span className={`rounded px-2 py-0.5 text-xs ${STATUS_COLORS[status] || 'bg-ink-700 text-ink-300'}`}>
      {STATUS_LABELS[status] || status}
    </span>
  )
}

export function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="block">
      <div className="mb-1 text-xs text-ink-300">{label}</div>
      {children}
    </label>
  )
}

export function Spinner({ className = '' }: { className?: string }) {
  return (
    <span
      className={`inline-block h-4 w-4 animate-spin rounded-full border-2 border-ink-500 border-t-accent ${className}`}
    />
  )
}

export function Empty({ text }: { text: string }) {
  return <div className="py-12 text-center text-sm text-ink-500">{text}</div>
}

export function ErrorMsg({ msg }: { msg: string | null }) {
  if (!msg) return null
  return <div className="rounded-md border border-red-900 bg-red-950/50 px-3 py-2 text-sm text-red-200">{msg}</div>
}

export function Modal({
  open,
  title,
  onClose,
  children,
  wide,
}: {
  open: boolean
  title: string
  onClose: () => void
  children: ReactNode
  wide?: boolean
}) {
  if (!open) return null
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={onClose}>
      <div
        className={`max-h-[90vh] w-full overflow-y-auto rounded-xl border border-ink-700 bg-ink-900 p-5 ${wide ? 'max-w-2xl' : 'max-w-md'}`}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="mb-4 flex items-center justify-between">
          <h2 className="text-lg font-semibold">{title}</h2>
          <button className="text-ink-500 hover:text-ink-100" onClick={onClose}>
            ✕
          </button>
        </div>
        {children}
      </div>
    </div>
  )
}

// 智能体显示名
export function agentLabel(agent: string | undefined): string {
  if (!agent) return '系统'
  const map: Record<string, string> = {
    director: '导演',
    world_builder: '世界引擎',
    world_engine: '世界引擎',
    narrator: '叙事者',
    archivist: '档案官',
    protagonist: '主角',
  }
  if (map[agent]) return map[agent]
  if (agent.startsWith('supporting:')) return `配角 · ${agent.slice(11)}`
  if (agent.startsWith('char-')) return agent.slice(5)
  return agent
}
