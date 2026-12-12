"use client";

import { FormEvent, useCallback, useEffect, useState } from "react";

import { ApiError, apiFetch } from "@/lib/api/client";
import type { ClassSummary, ItemResponse, SentNotification } from "@/types/platform";

export function TeacherNotifications() {
  const [items, setItems] = useState<SentNotification[]>([]);
  const [classes, setClasses] = useState<ClassSummary[]>([]);
  const [form, setForm] = useState({ title: "", content: "", targetType: "all", targetId: "" });
  const [message, setMessage] = useState("");
  const [sending, setSending] = useState(false);

  const load = useCallback(async () => {
    const [notices, classData] = await Promise.all([
      apiFetch<ItemResponse<SentNotification>>("notifications"),
      apiFetch<ItemResponse<ClassSummary>>("classes"),
    ]);
    setItems(notices.items);
    setClasses(classData.items.filter((item) => !item.archived));
  }, []);

  useEffect(() => { Promise.resolve().then(load).catch(() => setMessage("通知数据加载失败")); }, [load]);

  async function send(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSending(true);
    setMessage("");
    try {
      await apiFetch<SentNotification>("notifications", { method: "POST", body: JSON.stringify(form) });
      setForm((current) => ({ ...current, title: "", content: "" }));
      setMessage("通知已发送");
      await load();
    } catch (error) {
      setMessage(error instanceof ApiError ? error.message : "通知发送失败");
    } finally {
      setSending(false);
    }
  }

  async function remove(id: string) {
    if (!window.confirm("确认删除这条已发送通知？学生端的通知也会一并移除。")) return;
    try {
      await apiFetch<void>(`notifications/${id}`, { method: "DELETE" });
      setItems((current) => current.filter((item) => item.id !== id));
    } catch (error) {
      setMessage(error instanceof ApiError ? error.message : "通知删除失败");
    }
  }

  return (
    <section className="notification-page">
      <header className="module-heading"><div><h1>系统通知</h1><p>向全部学生或指定班级发送简要的文字提醒。</p></div></header>
      {message ? <p className="notice" role="status">{message}</p> : null}
      <div className="notification-layout">
        <form className="panel notification-composer" onSubmit={send}>
          <div className="panel-title"><div><h2>新通知</h2></div></div>
          <label><span>通知标题</span><input maxLength={80} onChange={(event) => setForm({ ...form, title: event.target.value })} placeholder="教学通知（可选）" value={form.title} /></label>
          <label><span>接收范围</span><select onChange={(event) => setForm({ ...form, targetType: event.target.value, targetId: "" })} value={form.targetType}><option value="all">全部学生</option><option value="class">指定班级</option></select></label>
          {form.targetType === "class" ? <label><span>选择班级</span><select onChange={(event) => setForm({ ...form, targetId: event.target.value })} required value={form.targetId}><option value="">请选择</option>{classes.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}</select></label> : null}
          <label><span>正文</span><textarea maxLength={1000} onChange={(event) => setForm({ ...form, content: event.target.value })} placeholder="输入需要学生看到的内容…" required rows={8} value={form.content} /></label>
          <div className="composer-footer"><small>{form.content.length}/1000</small><button className="primary-button" disabled={sending} type="submit">{sending ? "发送中…" : "发送通知"}</button></div>
        </form>

        <section className="panel notification-history">
          <div className="panel-title"><div><h2>已发送</h2></div><strong>{items.length}</strong></div>
          <div className="notification-list">
            {items.map((item) => <article key={item.id}><header><div><span>{item.targetName}</span><h3>{item.title}</h3></div><time>{new Date(item.createdAt).toLocaleString("zh-CN", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" })}</time></header><p>{item.content}</p><footer><span>{item.readCount}/{item.recipientCount} 已读</span><button onClick={() => void remove(item.id)} type="button">删除</button></footer></article>)}
            {items.length ? null : <div className="empty-inline notification-empty"><svg aria-hidden="true" fill="none" viewBox="0 0 24 24"><path d="M4 7.5A2.5 2.5 0 0 1 6.5 5h11A2.5 2.5 0 0 1 20 7.5v9a2.5 2.5 0 0 1-2.5 2.5h-11A2.5 2.5 0 0 1 4 16.5v-9Z" /><path d="m5 7 6.1 4.35a1.55 1.55 0 0 0 1.8 0L19 7" /></svg><span>发送后的通知会保存在这里。</span></div>}
          </div>
        </section>
      </div>
    </section>
  );
}
