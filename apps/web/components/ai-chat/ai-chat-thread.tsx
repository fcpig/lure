"use client";

import Image from "next/image";
import { createContext, useCallback, useContext, useRef, useState } from "react";

import {
  ActionBarPrimitive,
  AuiIf,
  ComposerPrimitive,
  MessagePrimitive,
  ThreadPrimitive,
  useAui,
  useAuiState,
  type TextMessagePartProps,
} from "@assistant-ui/react";

import type { ChatStore } from "@/components/ai-chat/chat-store";
import type { AIChatAudience } from "@/components/ai-chat/ai-chat-page";
import { ChatSources } from "@/components/ai-chat/chat-sources";
import type { ChatMessage } from "@/types/platform";
import { Markdown } from "@/components/markdown";
import { FILE_TEXT_ACCEPT } from "@/lib/file-text";
import styles from "@/components/ai-chat/ai-chat.module.css";

const ragSuggestions = [
  "结合教材解释 SQL 注入为什么会发生，并给出参数化查询的修复思路。",
  "什么是哈希函数？请用一句话解释。",
  "我在练习中遇到一张可疑图片，如何系统判断是否使用了隐写？",
  "我会上传一份安全事件记录，请帮我还原攻击路径，并区分事实、推断和待补证据。",
] as const;

const audienceContent = {
  student: {
    title: "AI 对话",
    intro: "讲解网络安全通用知识，不读取或解答具体题目；题目问题请使用 Lure 桌面助手。",
    placeholder: "输入问题，例如：为什么参数化查询能防止 SQL 注入？",
    suggestions: ragSuggestions,
  },
  teacher: {
    title: "AI 对话",
    intro: "辅助网络安全教学与安全代码实践，不读取题目资料。",
    placeholder: "输入问题，例如：为什么参数化查询能防止 SQL 注入？",
    suggestions: ragSuggestions,
  },
} as const;

type IconName = "arrow" | "book" | "check" | "copy" | "down" | "file" | "image" | "refresh" | "shield" | "stop" | "thumbDown" | "thumbUp";

function Icon({ name, filled = false }: { name: IconName; filled?: boolean }) {
  const paths = {
    arrow: <><path d="M5 12h13" /><path d="m14 7 5 5-5 5" /></>,
    book: <><path d="M4 5.5A2.5 2.5 0 0 1 6.5 3H20v16H6.5A2.5 2.5 0 0 0 4 21.5v-16Z" /><path d="M4 19a2.5 2.5 0 0 1 2.5-2.5H20" /></>,
    check: <path d="m5 12 4 4 10-10" />,
    copy: <><rect x="8" y="8" width="11" height="11" rx="2" /><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2" /></>,
    down: <path d="m6 9 6 6 6-6" />,
    file: <><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8Z" /><path d="M14 2v6h6" /><path d="M8 13h8M8 17h6" /></>,
    image: <><rect x="3" y="4" width="18" height="16" rx="2" /><circle cx="8.5" cy="9" r="1.5" /><path d="m3 17 5-5 3.5 3.5 2.5-2.5L21 20" /></>,
    refresh: <><path d="M20 7v5h-5" /><path d="M4 17v-5h5" /><path d="M6.1 9a7 7 0 0 1 11.5-2L20 9" /><path d="m4 15 2.4 2a7 7 0 0 0 11.5-2" /></>,
    shield: <path d="M12 21s8-3.5 8-10V5l-8-3-8 3v6c0 6.5 8 10 8 10Z" />,
    stop: <rect x="7" y="7" width="10" height="10" rx="1" />,
    thumbDown: <path d="M7 14H4.5A1.5 1.5 0 0 1 3 12.5v-6A1.5 1.5 0 0 1 4.5 5H7m0 9 3.2 5.1a1.6 1.6 0 0 0 3-.8V14h3.2a2 2 0 0 0 1.9-2.6l-1.5-5A2 2 0 0 0 14.9 5H7v9Z" />,
    thumbUp: <path d="M7 10H4.5A1.5 1.5 0 0 0 3 11.5v6A1.5 1.5 0 0 0 4.5 19H7m0-9 3.2-5.1a1.6 1.6 0 0 1 3 .8V10h3.2a2 2 0 0 1 1.9 2.6l-1.5 5a2 2 0 0 1-1.9 1.4H7v-9Z" />,
  } as const;
  return (
    <svg aria-hidden="true" fill={filled ? "currentColor" : "none"} height="18" viewBox="0 0 24 24" width="18" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.8">
      {paths[name]}
    </svg>
  );
}

function TextPart({ text }: TextMessagePartProps) {
  // Markdown is intentionally deferred until the assistant turn is complete.
  // While a response is streaming, an unfinished list/fence can make
  // react-markdown replace the DOM tree on every token and cause large height
  // changes (which look like the whole conversation is shaking).
  const isStreaming = useAuiState((state) => state.message.status?.type === "running");
  return (
    <div className={styles.messageText}>
      {isStreaming ? <span className={styles.streamingText}>{text}</span> : <Markdown>{text}</Markdown>}
    </div>
  );
}

const partComponents = { Text: TextPart };

function UserMessage() {
  return (
    <MessagePrimitive.Root className={`${styles.message} ${styles.userMessage}`}>
      <div className={styles.messageMeta}><span>我的问题</span></div>
      <div className={styles.userBubble}><MessagePrimitive.Parts components={partComponents} /></div>
    </MessagePrimitive.Root>
  );
}

function ErrorNotice() {
  const error = useAuiState((state) => {
    const status = state.message.status;
    if (status?.type !== "incomplete" || status.reason !== "error") return "";
    if (typeof status.error === "string") return status.error;
    if (status.error && typeof status.error === "object" && "message" in status.error && typeof status.error.message === "string") {
      return status.error.message;
    }
    return "AI 回答失败，请稍后重试。";
  });
  return error ? <p className={styles.error} role="alert">{error}</p> : null;
}

function AssistantActions() {
  const [feedback, setFeedback] = useState<"up" | "down" | null>(null);

  return (
    <ActionBarPrimitive.Root className={styles.actions} hideWhenRunning>
      <MessagePrimitive.If hasContent>
        <ActionBarPrimitive.Copy aria-label="复制回答" className={styles.actionButton}>
          <MessagePrimitive.If copied><Icon name="check" /><span>已复制</span></MessagePrimitive.If>
          <MessagePrimitive.If copied={false}><Icon name="copy" /><span>复制</span></MessagePrimitive.If>
        </ActionBarPrimitive.Copy>
        <div aria-label="回答反馈" className={styles.feedbackButtons}>
          <button
            aria-label="正赞"
            aria-pressed={feedback === "up"}
            className={`${styles.feedbackButton} ${feedback === "up" ? styles.feedbackButtonSelected : ""}`}
            onClick={() => setFeedback("up")}
            title="正赞"
            type="button"
          >
            <Icon filled={feedback === "up"} name="thumbUp" />
          </button>
          <button
            aria-label="倒赞"
            aria-pressed={feedback === "down"}
            className={`${styles.feedbackButton} ${feedback === "down" ? styles.feedbackButtonSelected : ""}`}
            onClick={() => setFeedback("down")}
            title="倒赞"
            type="button"
          >
            <Icon filled={feedback === "down"} name="thumbDown" />
          </button>
        </div>
      </MessagePrimitive.If>
    </ActionBarPrimitive.Root>
  );
}

const ChatEvidenceContext = createContext<{ store: ChatStore; onOpen: (messageId: string) => void } | null>(null);

function RagEvidence({ sources, onOpen }: { sources: NonNullable<ChatMessage["sources"]>; onOpen: () => void }) {
  const searching = sources.some((source) => source.status === "searching");
  const evidence = sources.filter((source) => source.status !== "searching");
  if (sources.length === 0) return null;

  return (
    <div className={styles.answerSources}>
      {searching ? <span role="status">正在准备参考资料…</span> : (
        <button onClick={onOpen} type="button"><Icon name="book" />{evidence.length} 段参考原文<Icon name="arrow" /></button>
      )}
    </div>
  );
}

function AssistantMessage() {
  // Read citations from the external chat store instead of relying on
  // assistant-ui to preserve arbitrary metadata while it reconciles a
  // streaming message. The store is the authoritative copy for both the
  // completed `done` event and messages loaded from the API.
  const messageID = useAuiState((state) => state.message.id);
  const context = useContext(ChatEvidenceContext);
  if (!context) return null;
  const { store, onOpen } = context;
  const sources = store.messages.find((message) => message.id === messageID)?.sources ?? [];
  return (
    <MessagePrimitive.Root className={`${styles.message} ${styles.assistantMessage}`}>
      <div className={styles.assistantAvatar} aria-hidden="true"><Icon name="shield" /></div>
      <div className={styles.messageMeta}><span>LURE AI 学习助手</span><i>通用知识讲解</i></div>
      <div className={styles.assistantBubble}>
        <div className={styles.answerLead}>
          <span className={styles.answerLeadIcon}><Icon name="book" /></span>
          <span>回答建议</span>
        </div>
        <MessagePrimitive.Parts components={partComponents} />
        <RagEvidence sources={sources} onOpen={() => onOpen(messageID)} />
        <MessagePrimitive.Error><ErrorNotice /></MessagePrimitive.Error>
      </div>
      <AssistantActions />
    </MessagePrimitive.Root>
  );
}

function SendErrorBanner({ store }: { store: ChatStore }) {
  if (!store.sendError) return null;
  return (
    <div className={styles.sendError} role="alert">
      <strong>本轮发送失败</strong>
      <span>{store.sendError}</span>
      <button onClick={store.dismissError} type="button">知道了</button>
    </div>
  );
}

function Welcome({ audience }: { audience: AIChatAudience }) {
  const content = audienceContent[audience];
  return (
    <ThreadPrimitive.Empty>
      <section className={styles.welcome}>
        <div>
          <h2>你想先学习什么？</h2>
          <div className={styles.suggestions}>
            {content.suggestions.map((suggestion) => (
              <ThreadPrimitive.Suggestion clearComposer key={suggestion} prompt={suggestion}>
                <span>{suggestion}</span><Icon name="arrow" />
              </ThreadPrimitive.Suggestion>
            ))}
          </div>
        </div>
      </section>
    </ThreadPrimitive.Empty>
  );
}

function Composer({ audience, store, sourceMessage, sourcesOpen, historicalSource, onOpenSources, onCloseSources }: {
  audience: AIChatAudience; store: ChatStore; sourceMessage?: ChatMessage; sourcesOpen: boolean;
  historicalSource: boolean; onOpenSources: () => void; onCloseSources: () => void;
}) {
  const placeholder = audienceContent[audience].placeholder;
  const desktopHistory = store.active.channel === "desktop";
  const fileInputRef = useRef<HTMLInputElement>(null);
  const imageInputRef = useRef<HTMLInputElement>(null);
  return (
    <ThreadPrimitive.ViewportFooter className={styles.viewportFooter}>
      <ThreadPrimitive.ScrollToBottom aria-label="滚动到最新消息" className={styles.scrollButton} behavior="smooth"><Icon name="down" /></ThreadPrimitive.ScrollToBottom>
      <ChatSources historical={historicalSource} message={sourceMessage} open={sourcesOpen} onOpen={onOpenSources} onClose={onCloseSources} />
      <ComposerPrimitive.Root className={styles.composer}>
        {store.file || store.fileLoading || store.fileError ? (
          <div className={styles.attachmentBar} role={store.fileError ? "alert" : "status"}>
            <div className={styles.fileAttachment}>
              <span className={styles.fileAttachmentIcon}><Icon name="file" /></span>
              <span className={styles.fileAttachmentText}>
                <strong>{store.file?.fileName ?? (store.fileLoading ? "正在提取文字…" : "文件解析失败")}</strong>
                <small>
                  {store.fileError || (store.file
                    ? `${store.file.characterCount.toLocaleString("zh-CN")} 字${store.file.pageCount ? ` · ${store.file.pageCount} 页` : ""}${store.file.truncated ? " · 已截断" : ""}`
                    : "仅提取文本，不上传原文件")}
                </small>
              </span>
              <button aria-label="移除文件" onClick={store.clearFile} type="button">×</button>
            </div>
          </div>
        ) : null}
        {store.image || store.imageError ? (
          <div className={styles.attachmentBar} role={store.imageError ? "alert" : "status"}>
            {store.image ? <div className={styles.attachmentThumb}><Image width={58} height={58} unoptimized alt={`待发送图片：${store.image.fileName}`} src={store.image.dataURL} /><button aria-label="移除图片" onClick={store.clearImage} type="button">×</button></div> : null}
            {store.imageError ? <div className={styles.fileAttachment}><span className={styles.fileAttachmentIcon}><Icon name="image" /></span><span className={styles.fileAttachmentText}><strong>图片未添加</strong><small>{store.imageError}</small></span><button aria-label="关闭图片提示" onClick={store.clearImage} type="button">×</button></div> : null}
          </div>
        ) : null}
        <ComposerPrimitive.Input
          aria-label="输入 AI 问题"
          className={styles.composerInput}
          maxLength={2000}
          placeholder={desktopHistory ? "请回到 LittleLure 继续这次引导" : placeholder}
          rows={2}
          submitMode="enter"
          disabled={desktopHistory}
        />
        <div className={styles.composerBar}>
          <div className={styles.composerMeta}>
            <span>{desktopHistory ? "这是悬浮球保存的只读记录" : "文件仅提取文字；图片仅本轮发送，限 1 张 PNG"}</span>
          </div>
          <div className={styles.composerTools}>
            <input
              accept={FILE_TEXT_ACCEPT}
              hidden
              onChange={(event) => {
                const selected = event.target.files?.[0];
                event.target.value = "";
                if (selected) void store.attachFile(selected);
              }}
              ref={fileInputRef}
              type="file"
            />
            <input
              accept="image/png"
              hidden
              onChange={(event) => {
                const selected = event.target.files?.[0];
                event.target.value = "";
                if (selected) void store.attachImage(selected);
              }}
              ref={imageInputRef}
              type="file"
            />
            <button
              aria-label="添加文本、代码、DOCX 或 PPTX 文件"
              className={styles.attachButton}
              disabled={desktopHistory || store.running || store.fileLoading}
              onClick={() => fileInputRef.current?.click()}
              type="button"
            >
              <Icon name="file" />文件
            </button>
            <button aria-label="添加 PNG 图片" className={styles.attachButton} disabled={desktopHistory || store.running} onClick={() => imageInputRef.current?.click()} type="button"><Icon name="image" />图片</button>
            <AuiIf condition={(state) => !state.thread.isRunning}>
              <ComposerPrimitive.Send className={styles.sendButton} disabled={desktopHistory || store.fileLoading}>发送<Icon name="arrow" /></ComposerPrimitive.Send>
            </AuiIf>
            <AuiIf condition={(state) => state.thread.isRunning}>
              <ComposerPrimitive.Cancel className={styles.stopButton}><Icon name="stop" />停止</ComposerPrimitive.Cancel>
            </AuiIf>
          </div>
        </div>
      </ComposerPrimitive.Root>
    </ThreadPrimitive.ViewportFooter>
  );
}

export function AIChatThread({ audience, store }: { audience: AIChatAudience; store: ChatStore }) {
  const aui = useAui();
  const empty = useAuiState((state) => state.thread.isEmpty);
  const hasStreamingReply = store.running && store.messages.at(-1)?.role === "assistant";
  const [selectedSourceId, setSelectedSourceId] = useState<string | null>(null);
  const [sourcesOpen, setSourcesOpen] = useState(false);
  const latestReply = store.messages.findLast((message) => message.role === "assistant");
  const sourceMessage = store.messages.find((message) => message.id === selectedSourceId) ?? latestReply;
  const openSources = useCallback((messageId: string) => {
    setSelectedSourceId(messageId);
    setSourcesOpen(true);
  }, []);
  const closeSources = useCallback(() => {
    setSourcesOpen(false);
    setSelectedSourceId(null);
  }, []);

  const isNewGeneral = store.active.id === null;
  const headerTitle = isNewGeneral ? "" : store.active.title;

  return (
    <ChatEvidenceContext.Provider value={{ store, onOpen: openSources }}>
      <ThreadPrimitive.Root className={styles.page}>
        <header className={styles.header}>
          <small className={styles.headerDisclosure}>AI 生成内容仅供教学参考</small>
          <span className={styles.headerTitle}>{headerTitle}</span>
          <div className={styles.headerTools}>
            {store.running ? <div className={styles.serviceState} role="status"><i /><strong>正在回复</strong></div> : null}
            {store.active.id !== null ? (
              <button
                className={styles.clearButton}
                disabled={empty}
                onClick={() => { if (window.confirm("清空当前会话的全部问答？此操作无法撤销。")) { aui.thread.reset(); store.startNew(); } }}
                type="button"
              >
                清空会话
              </button>
            ) : null}
          </div>
        </header>

        <ThreadPrimitive.Viewport
          className={styles.viewport}
          scrollToBottomOnInitialize={false}
          scrollToBottomOnThreadSwitch={false}
        >
          <Welcome audience={audience} />
          {store.loading ? <div className={styles.thinking} role="status"><i /><span>正在加载会话记录…</span></div> : null}
          <div className={styles.timeline}>
            <ThreadPrimitive.Messages components={{ UserMessage, AssistantMessage }} />
            {!hasStreamingReply ? <ThreadPrimitive.If running><div className={styles.thinking} role="status"><i /><span>正在分析问题</span><b><em /><em /><em /></b></div></ThreadPrimitive.If> : null}
          </div>
          <SendErrorBanner store={store} />
          <Composer audience={audience} store={store} sourceMessage={sourceMessage} sourcesOpen={sourcesOpen}
            historicalSource={sourceMessage?.id !== latestReply?.id} onOpenSources={() => setSourcesOpen(true)} onCloseSources={closeSources} />
        </ThreadPrimitive.Viewport>
      </ThreadPrimitive.Root>
    </ChatEvidenceContext.Provider>
  );
}
