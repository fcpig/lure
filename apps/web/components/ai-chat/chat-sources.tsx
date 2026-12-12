"use client";

import { useEffect, useId, useRef } from "react";

import type { ChatMessage } from "@/types/platform";
import styles from "@/components/ai-chat/ai-chat.module.css";

export function SourceBookIcon() {
  return <svg aria-hidden="true" width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round"><path d="M4 5.5A2.5 2.5 0 0 1 6.5 3H20v16H6.5A2.5 2.5 0 0 0 4 21.5v-16Z" /><path d="M4 19a2.5 2.5 0 0 1 2.5-2.5H20M8 7h8M8 11h5" /></svg>;
}

export function ChatSources({ message, open, historical, onOpen, onClose }: {
  message?: ChatMessage;
  open: boolean;
  historical: boolean;
  onOpen: () => void;
  onClose: () => void;
}) {
  const panelId = useId();
  const dockRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  const sources = message?.sources?.filter((source) => source.status !== "searching") ?? [];
  const searching = message?.sources?.some((source) => source.status === "searching");

  useEffect(() => {
    if (!open) return;
    closeRef.current?.focus({ preventScroll: true });
    const onPointerDown = (event: PointerEvent) => {
      if (event.target instanceof Node && !dockRef.current?.contains(event.target)) onClose();
    };
    document.addEventListener("pointerdown", onPointerDown);
    return () => document.removeEventListener("pointerdown", onPointerDown);
  }, [open, onClose]);

  if (!message) return null;
  const close = () => {
    onClose();
    triggerRef.current?.focus({ preventScroll: true });
  };

  return (
    <div className={styles.sourcesDock} ref={dockRef} onKeyDown={(event) => {
      if (event.key === "Escape" && open) { event.preventDefault(); close(); }
    }}>
      {open ? (
        <section aria-label="回答参考来源" className={styles.sourcesPanel} id={panelId}>
          <header className={styles.sourcesPanelHead}>
            <span className={styles.sourcesPanelIcon}><SourceBookIcon /></span>
            <div><strong>参考来源</strong><span>{historical ? "所选回答" : "最新回答"} · {sources.length ? `${sources.length} 段教材摘录` : "知识库参考"}</span></div>
            <button aria-label="关闭参考来源" className={styles.sourcesClose} onClick={close} ref={closeRef} type="button">×</button>
          </header>
          <div className={styles.sourcesPanelBody}>
            {sources.length ? sources.map((source, index) => (
              <article className={styles.sourceCard} key={`${source.name}-${source.locator ?? source.chapter}-${index}`}>
                <div className={styles.sourceBook}><SourceBookIcon /><strong>{source.name}</strong></div>
                {source.chapter ? <p className={styles.sourceChapter}>{source.chapter}</p> : null}
                {source.excerpt ? <blockquote>{source.excerpt}</blockquote> : <p className={styles.sourceEmpty}>这条历史回答未保存原文摘录。</p>}
              </article>
            )) : <p className={styles.sourceEmpty}>{searching ? "正在准备参考资料，回答完成后可查看。" : "这条回答没有可展示的知识库来源。"}</p>}
          </div>
          {sources.length ? <footer className={styles.sourcesPanelFoot}>本轮提供给 AI 的教材参考片段</footer> : null}
        </section>
      ) : null}
      <button aria-controls={open ? panelId : undefined} aria-expanded={open} className={styles.sourcesTrigger} onClick={open ? close : onOpen} ref={triggerRef} type="button">
        <SourceBookIcon /><span>{searching ? "参考资料准备中" : "参考来源"}</span>
        {sources.length ? <b>{sources.length}</b> : null}
        <svg aria-hidden="true" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" className={open ? styles.sourcesChevronOpen : undefined}><path d="m6 15 6-6 6 6" /></svg>
      </button>
    </div>
  );
}
