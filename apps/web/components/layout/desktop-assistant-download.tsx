"use client";

import { useCallback, useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";

import { DESKTOP_ASSISTANT_DOWNLOAD_URL } from "@/lib/desktop-lure-assistant";

type DesktopAssistantDownloadProps = {
  className?: string;
  children: React.ReactNode;
  title?: string;
};

const IFRAME_CLEANUP_DELAY_MS = 60_000;

/**
 * 桌面助手下载入口：点击按钮弹出确认框，确认后开始下载。
 *
 * 对话框必须通过 createPortal 挂到 document.body 下，不能内联渲染在按钮
 * 所在的 DOM 里：首页 .landing 带 overflow:clip，工作台 .teacher-nav 是
 * position:sticky（自成层叠上下文）且 overflow:hidden，任何一种都会让
 * fixed 定位的遮罩被裁剪或被主内容盖住，出现只露一角甚至完全不可见。
 */
export function DesktopAssistantDownload({
  className,
  children,
  title = "下载桌面助手",
}: DesktopAssistantDownloadProps) {
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const dialogRef = useRef<HTMLDivElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  const titleId = useId();

  const close = useCallback((restoreFocus: boolean) => {
    setOpen(false);
    if (restoreFocus) triggerRef.current?.focus();
  }, []);

  useEffect(() => {
    if (!open) return;

    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    closeRef.current?.focus();

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        close(true);
        return;
      }
      if (event.key !== "Tab") return;
      const focusables = dialogRef.current
        ? Array.from(dialogRef.current.querySelectorAll<HTMLElement>("button:not([disabled])"))
        : [];
      if (focusables.length === 0) return;
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    };

    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      document.body.style.overflow = previousOverflow;
    };
  }, [open, close]);

  const startDownload = useCallback(() => {
    // 用隐藏 iframe 触发下载，保证当前页面绝不被导航走；浏览器对
    // 可执行文件响应会直接弹出下载，iframe 仅作为下载通道。
    const iframe = document.createElement("iframe");
    iframe.setAttribute("aria-hidden", "true");
    iframe.style.display = "none";
    iframe.src = DESKTOP_ASSISTANT_DOWNLOAD_URL;
    document.body.appendChild(iframe);
    window.setTimeout(() => iframe.remove(), IFRAME_CLEANUP_DELAY_MS);
    close(true);
  }, [close]);

  if (!DESKTOP_ASSISTANT_DOWNLOAD_URL) return null;

  return (
    <>
      <button
        aria-expanded={open}
        aria-haspopup="dialog"
        className={className}
        onClick={() => setOpen(true)}
        ref={triggerRef}
        title={title}
        type="button"
      >
        {children}
      </button>
      {open
        ? createPortal(
            <div
              aria-labelledby={titleId}
              aria-modal="true"
              className="desktop-download-dialog"
              onMouseDown={(event) => {
                if (event.target === event.currentTarget) close(true);
              }}
              ref={dialogRef}
              role="dialog"
            >
              <div className="desktop-download-dialog__card">
                <div className="desktop-download-dialog__header">
                  <span className="desktop-download-dialog__icon" aria-hidden="true">↓</span>
                  <button
                    aria-label="关闭下载提示"
                    className="desktop-download-dialog__close"
                    onClick={() => close(true)}
                    ref={closeRef}
                    type="button"
                  >
                    ×
                  </button>
                </div>
                <h2 id={titleId}>下载 Lure 助手</h2>
                <p>安装后，你可以在练习中获得实时的分步引导。</p>
                <div className="desktop-download-dialog__detail">
                  <span>下载内容</span>
                  <strong>LittleLure · Windows 安装程序</strong>
                </div>
                <div className="desktop-download-dialog__actions">
                  <button className="desktop-download-dialog__confirm" onClick={startDownload} type="button">
                    开始下载
                  </button>
                  <button className="desktop-download-dialog__cancel" onClick={() => close(true)} type="button">
                    取消
                  </button>
                </div>
                <p className="desktop-download-dialog__note">仅支持 Windows</p>
              </div>
            </div>,
            document.body
          )
        : null}
    </>
  );
}
