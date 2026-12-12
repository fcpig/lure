"use client";

import { useEffect, useState } from "react";

import { ApiError, apiFetch } from "@/lib/api/client";
import type { ItemResponse, ReceivedNotification } from "@/types/platform";

export function StudentNotifications() {
  const [items, setItems] = useState<ReceivedNotification[]>([]);
  const [message, setMessage] = useState("正在读取通知…");

  useEffect(() => {
    let active = true;
    apiFetch<ItemResponse<ReceivedNotification>>("notifications")
      .then((result) => {
        if (!active) return;
        setItems(result.items);
        setMessage("");
      })
      .catch((error: unknown) => {
        if (active) setMessage(error instanceof ApiError ? error.message : "通知加载失败");
      });
    return () => { active = false; };
  }, []);

  async function markRead(item: ReceivedNotification) {
    if (item.readAt) return;
    try {
      await apiFetch<void>(`notifications/${item.id}/read`, { method: "PATCH" });
      const now = new Date().toISOString();
      setItems((current) => current.map((notice) => notice.id === item.id ? { ...notice, readAt: now } : notice));
    } catch (error) {
      setMessage(error instanceof ApiError ? error.message : "已读状态更新失败");
    }
  }

  const unread = items.filter((item) => !item.readAt).length;
  return (
    <section className="notification-page student-notification-page">
      <header className="module-heading"><div><h1>系统通知</h1></div><div className="unread-counter"><strong>{unread}</strong><span>条未读</span></div></header>
      {message ? <p className="notice" role="status">{message}</p> : null}
      <div className="student-notification-list">
        {items.map((item) => <button className={item.readAt ? "is-read" : ""} key={item.id} onClick={() => void markRead(item)} type="button"><span className="notification-state" /><div><header><strong>{item.title}</strong><time>{new Date(item.createdAt).toLocaleString("zh-CN")}</time></header><p>{item.content}</p><small>{item.senderName} · {item.readAt ? "已读" : "未读"}</small></div></button>)}
        {!message && !items.length ? <div className="empty-inline">还没有收到系统通知。</div> : null}
      </div>
    </section>
  );
}
