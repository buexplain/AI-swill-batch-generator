// 密钥设置 + 用量。

import { useEffect, useState } from 'react'
import { api, type KeyItem, type UsageSummary } from '../lib/api'
import { Button, Card, Empty, ErrorMsg, Field, Input, Spinner } from '../components/ui'

export default function Settings() {
  const [keys, setKeys] = useState<KeyItem[] | null>(null)
  const [usage, setUsage] = useState<UsageSummary | null>(null)
  const [provider, setProvider] = useState('deepseek')
  const [baseURL, setBaseURL] = useState('https://api.deepseek.com')
  const [apiKey, setApiKey] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  async function load() {
    try {
      const [k, u] = await Promise.all([
        api<{ items: KeyItem[] }>('GET', '/me/api-keys'),
        api<UsageSummary>('GET', '/me/usage'),
      ])
      setKeys(k.items)
      setUsage(u)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setKeys([])
    }
  }

  useEffect(() => {
    load()
  }, [])

  async function add() {
    setErr(null)
    setBusy(true)
    try {
      await api('POST', '/me/api-keys', { provider, base_url: baseURL.trim(), api_key: apiKey.trim() })
      setApiKey('')
      await load()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  async function del(id: number) {
    if (!window.confirm('删除后使用该密钥的演绎将无法运行，确认删除？')) return
    try {
      await api('DELETE', `/me/api-keys/${id}`)
      await load()
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    }
  }

  const fmt = (n: number) => n.toLocaleString()

  return (
    <div className="mx-auto max-w-2xl space-y-6">
      <h1 className="text-xl font-semibold">密钥与用量</h1>

      {usage && (
        <Card>
          <div className="mb-2 text-sm text-ink-300">我的 Token 用量（BYOK：消耗的是你自己的密钥额度）</div>
          <div className="flex gap-8 font-mono text-2xl">
            <div>
              <div className="text-xs text-ink-500">输入</div>
              <div className="text-ink-100">{fmt(usage.total_tokens_in)}</div>
            </div>
            <div>
              <div className="text-xs text-ink-500">输出</div>
              <div className="text-accent">{fmt(usage.total_tokens_out)}</div>
            </div>
          </div>
        </Card>
      )}

      <Card>
        <div className="mb-3 text-sm font-medium">添加密钥</div>
        <div className="space-y-3">
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label="服务商">
              <Input value={provider} onChange={(e) => setProvider(e.target.value)} />
            </Field>
            <Field label="Base URL（仅允许公网地址）">
              <Input value={baseURL} onChange={(e) => setBaseURL(e.target.value)} />
            </Field>
          </div>
          <Field label="API Key">
            <Input
              type="password"
              value={apiKey}
              onChange={(e) => setApiKey(e.target.value)}
              placeholder="sk-..."
            />
          </Field>
          <ErrorMsg msg={err} />
          <Button variant="primary" disabled={!apiKey.trim() || busy} onClick={add}>
            {busy ? <Spinner /> : '保存（服务端加密存储）'}
          </Button>
        </div>
      </Card>

      <Card>
        <div className="mb-3 text-sm font-medium">已保存的密钥</div>
        {keys === null ? (
          <Spinner />
        ) : keys.length === 0 ? (
          <Empty text="还没有密钥。添加 DeepSeek 密钥后即可开始演绎。" />
        ) : (
          <div className="space-y-2">
            {keys.map((k) => (
              <div key={k.id} className="flex items-center justify-between rounded-md border border-ink-700 px-3 py-2">
                <div className="text-sm">
                  <span className="text-ink-100">{k.provider}</span>
                  <span className="ml-3 font-mono text-ink-300">{k.key_mask}</span>
                  <div className="text-xs text-ink-500">{k.base_url}</div>
                </div>
                <Button variant="danger" onClick={() => del(k.id)}>
                  删除
                </Button>
              </div>
            ))}
          </div>
        )}
      </Card>
    </div>
  )
}
