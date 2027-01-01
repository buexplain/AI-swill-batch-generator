import { useEffect, useState } from 'react'
import { HashRouter, Routes, Route, Navigate, Link, useLocation } from 'react-router-dom'
import { getToken, clearToken, api, type UsageSummary } from './lib/api'
import Login from './pages/Login'
import Stories from './pages/Stories'
import Story from './pages/Story'
import Chapter from './pages/Chapter'
import Settings from './pages/Settings'

function Header() {
  const [usage, setUsage] = useState<UsageSummary | null>(null)
  const loc = useLocation()
  const hasToken = getToken() !== null

  useEffect(() => {
    if (!hasToken) return
    api<UsageSummary>('GET', '/me/usage').then(setUsage).catch(() => {})
  }, [loc.pathname, hasToken])

  if (!hasToken) return null
  const fmt = (n: number) => (n >= 10000 ? `${(n / 10000).toFixed(1)}万` : String(n))

  return (
    <header className="sticky top-0 z-40 border-b border-ink-800 bg-ink-950/90 backdrop-blur">
      <div className="mx-auto flex max-w-5xl items-center justify-between px-4 py-2.5">
        <Link to="/" className="flex items-center gap-2 font-serif text-lg tracking-widest text-accent">
          墨妖 · 故事演绎台
        </Link>
        <div className="flex items-center gap-4 text-sm text-ink-300">
          {usage && (
            <span className="hidden sm:inline text-xs">
              Token <span className="text-ink-100">{fmt(usage.total_tokens_in)}</span> 入 /{' '}
              <span className="text-ink-100">{fmt(usage.total_tokens_out)}</span> 出
            </span>
          )}
          <Link to="/settings" className="hover:text-accent">
            密钥设置
          </Link>
          <button
            className="text-ink-500 hover:text-ink-100"
            onClick={() => {
              clearToken()
              location.hash = '#/login'
            }}
          >
            退出
          </button>
        </div>
      </div>
    </header>
  )
}

export default function App() {
  return (
    <HashRouter>
      <div className="flex min-h-full flex-col">
        <Header />
        <main className="mx-auto w-full max-w-5xl flex-1 px-4 py-6">
          <Routes>
            <Route path="/login" element={<Login />} />
            <Route path="/" element={getToken() ? <Stories /> : <Navigate to="/login" replace />} />
            <Route path="/settings" element={getToken() ? <Settings /> : <Navigate to="/login" replace />} />
            <Route path="/stories/:storyId" element={getToken() ? <Story /> : <Navigate to="/login" replace />} />
            <Route
              path="/stories/:storyId/chapters/:chapterId"
              element={getToken() ? <Chapter /> : <Navigate to="/login" replace />}
            />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </main>
      </div>
    </HashRouter>
  )
}
