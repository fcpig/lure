"use client";

import { useState } from "react";

import styles from "@/components/ai-chat/ai-chat.module.css";
import type { ChatConversationSummary } from "@/types/platform";

function relativeTime(iso: string): string {
  const time = new Date(iso).getTime();
  if (Number.isNaN(time)) return "";
  const diff = Date.now() - time;
  const minutes = Math.floor(diff / 60_000);
  if (minutes < 1) return "刚刚";
  if (minutes < 60) return `${minutes} 分钟前`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} 小时前`;
  const days = Math.floor(hours / 24);
  if (days < 7) return `${days} 天前`;
  return new Date(time).toLocaleDateString("zh-CN", { month: "numeric", day: "numeric" });
}

export function AIChatSidebar({
  conversations,
  activeId,
  onOpen,
  onNew,
  onDelete,
}: {
  conversations: ChatConversationSummary[] | null;
  activeId: string | null;
  onOpen: (summary: ChatConversationSummary) => void;
  onNew: () => void;
  onDelete: (summary: ChatConversationSummary) => void;
}) {
  const [confirmingId, setConfirmingId] = useState("");

  async function remove(summary: ChatConversationSummary) {
    if (confirmingId !== summary.id) {
      setConfirmingId(summary.id);
      return;
    }
    setConfirmingId("");
    onDelete(summary);
  }

  return (
    <aside aria-label="会话列表" className={styles.sidebar}>
      <div className={styles.sidebarHead}>
        <span>AI 对话</span>
        <button className={styles.newButton} onClick={onNew} type="button">＋ 新对话</button>
      </div>
      <p className={styles.sidebarCaption}>最近会话</p>
      <div className={styles.sidebarList}>
        {conversations === null ? (
          <div className={styles.sidebarEmpty} role="status"><i /><span>正在加载会话…</span></div>
        ) : conversations.length === 0 ? (
          <div className={styles.sidebarEmpty}><span>还没有历史对话</span><p>发送第一个问题后会自动保存在这里。</p></div>
        ) : (
          conversations.map((summary) => {
            const isActive = summary.id === activeId;
            return (
              <div
                aria-current={isActive ? "true" : undefined}
                className={`${styles.sidebarItem} ${isActive ? styles.sidebarItemActive : ""}`}
                key={summary.id}
              >
                <button className={styles.sidebarItemMain} onClick={() => onOpen(summary)} type="button">
                  <span className={styles.sidebarTagGeneral}>{summary.channel === "desktop" ? "悬浮球" : "网页"}</span>
                  <strong>{summary.title}</strong>
                  <small>
                    {relativeTime(summary.updatedAt)}
                  </small>
                </button>
                <button
                  aria-label={confirmingId === summary.id ? "确认删除会话" : "删除会话"}
                  className={`${styles.sidebarDelete} ${confirmingId === summary.id ? styles.sidebarDeleteConfirm : ""}`}
                  onClick={() => void remove(summary)}
                  title={confirmingId === summary.id ? "再次点击确认删除" : "删除会话"}
                  type="button"
                >
                  {confirmingId === summary.id ? "确认" : "×"}
                </button>
              </div>
            );
          })
        )}
      </div>
    </aside>
  );
}
