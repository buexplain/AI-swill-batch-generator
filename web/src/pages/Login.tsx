// 登录页：邮箱 + 验证码（开发模式验证码打印在服务端日志）。

import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api, setToken } from '../lib/api'
import { Button, Card, Field, Input, ErrorMsg, Spinner } from '../components/ui'

export default function Login() {
  const nav = useNavigate()
  const [email, setEmail] = useState('')
  const [code, setCode] = useState('')
  const [sent, setSent] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  async function sendCode() {
    setErr(null)
    setBusy(true)
    try {
      await api('POST', '/auth/code', { email: email.trim() })
      setSent(true)
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  async function login(codeArg?: string) {
    const finalCode = codeArg ?? code
    if (finalCode.length !== 6) {
      setErr('请输入完整的 6 位数字验证码')
      return
    }
    setErr(null)
    setBusy(true)
    try {
      const res = await api<{ token: string }>('POST', '/auth/login', {
        email: email.trim(),
        code: finalCode.trim(),
      })
      setToken(res.token)
      nav('/')
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex items-center justify-center py-16">
      <Card className="w-full max-w-sm">
        <h1 className="mb-1 text-center font-serif text-2xl tracking-widest text-accent">故事演绎台</h1>
        <p className="mb-6 text-center text-xs text-ink-500">多智能体自动演绎你的小说 · 消耗你自己的 Token</p>
        <div className="space-y-4">
          <Field label="邮箱">
            <Input
              type="email"
              placeholder="you@example.com"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              onKeyDown={(e) => e.key === 'Enter' && email && !sent && sendCode()}
            />
          </Field>
          {!sent ? (
            <Button variant="primary" className="w-full" disabled={!email.includes('@') || busy} onClick={sendCode}>
              {busy ? <Spinner /> : '发送验证码'}
            </Button>
          ) : (
            <>
              <Field label="验证码（输入 6 位数字后自动登录）">
                <Input
                  inputMode="numeric"
                  placeholder="000000"
                  value={code}
                  onChange={(e) => {
                    // 防呆：只保留数字，最多 6 位
                    const digits = e.target.value.replace(/\D/g, '').slice(0, 6)
                    setCode(digits)
                    if (digits.length === 6) login(digits)
                  }}
                  onKeyDown={(e) => e.key === 'Enter' && code.length === 6 && login()}
                />
              </Field>
              <p className="text-xs text-ink-500">
                验证码已发送到 {email}，10 分钟内有效；输满 6 位数字自动提交。
              </p>
              <div className="flex gap-2">
                <Button className="flex-1" onClick={() => setSent(false)}>
                  换邮箱
                </Button>
                <Button variant="primary" className="flex-1" disabled={busy} onClick={() => login()}>
                  {busy ? <Spinner /> : '登录'}
                </Button>
              </div>
            </>
          )}
          <ErrorMsg msg={err} />
        </div>
      </Card>
    </div>
  )
}
