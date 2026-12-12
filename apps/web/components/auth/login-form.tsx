"use client";

import { FormEvent, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";

import { ApiError, apiFetch } from "@/lib/api/client";
import { notifySessionChange, rememberTabUser } from "@/lib/auth/session-sync";
import type { LoginResponse } from "@/types/auth";

const demoAccounts = [
  { username: "student01", label: "学生" },
  { username: "teacher01", label: "教师" },
] as const;

export function LoginForm() {
  const router = useRouter();
  const [login, setLogin] = useState("student01");
  const [password, setPassword] = useState("");
  const [message, setMessage] = useState("");
  const [submitting, setSubmitting] = useState(false);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setMessage("");
    setSubmitting(true);
    try {
      const response = await apiFetch<LoginResponse>("auth/login", {
        method: "POST",
        body: JSON.stringify({ login, password }),
      });
      rememberTabUser(response.user.id);
      notifySessionChange();
      router.replace(`/${response.user.role}`);
    } catch (error) {
      setMessage(error instanceof ApiError ? error.message : "登录失败，请稍后重试");
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="auth-card">
      <Link className="auth-back" href="/">← 返回首页</Link>
      <h1>账号登录</h1>
      <p className="auth-intro">选择演示身份，或使用已经配置好的账号继续。</p>

      <div className="demo-grid" aria-label="选择演示账号">
        {demoAccounts.map((account) => (
          <button
            className={login === account.username ? "demo-account demo-account--active" : "demo-account"}
            key={account.username}
            onClick={() => setLogin(account.username)}
            type="button"
          >
            <span>{account.label}</span>
            <small>{account.username}</small>
          </button>
        ))}
      </div>

      <form className="auth-form" onSubmit={submit}>
        <label className="field-label">
          <span>账号或邮箱</span>
          <input
            autoComplete="username"
            className="auth-input"
            maxLength={255}
            onChange={(event) => setLogin(event.target.value)}
            required
            value={login}
          />
        </label>
        <label className="field-label">
          <span>密码</span>
          <input
            autoComplete="current-password"
            className="auth-input"
            maxLength={72}
            minLength={10}
            onChange={(event) => setPassword(event.target.value)}
            required
            type="password"
            value={password}
          />
        </label>

        <div aria-live="polite" className="form-message" role="status">
          {message}
        </div>
        <button className="auth-submit" disabled={submitting} type="submit">
          <span>{submitting ? "正在登录…" : "登录"}</span>
          <span aria-hidden="true">→</span>
        </button>
      </form>

      <p className="auth-help">请使用管理员分配的账号和密码登录。</p>
    </div>
  );
}
