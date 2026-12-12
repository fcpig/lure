"use client";

import { useEffect, useRef, useState } from "react";

import {
  AssistantRuntimeProvider,
  useExternalStoreRuntime,
  type AppendMessage,
  type ThreadMessageLike,
} from "@assistant-ui/react";

import { AIChatSidebar } from "@/components/ai-chat/ai-chat-sidebar";
import { AIChatThread } from "@/components/ai-chat/ai-chat-thread";
import { useChatConversations } from "@/components/ai-chat/chat-store";
import styles from "@/components/ai-chat/ai-chat.module.css";
import type { ChatMessage } from "@/types/platform";

export type AIChatAudience = "student" | "teacher";

function convertChatMessage(message: ChatMessage): ThreadMessageLike {
  type MessageParts = Exclude<ThreadMessageLike["content"], string>;
  // A streaming assistant message starts empty. Keep its text part instead
  // of returning an empty content array: assistant-ui needs a concrete part
  // to reconcile the in-progress external message with its running state.
  const content: Array<MessageParts[number]> = [{ type: "text", text: message.content }];
  return {
    id: message.id,
    role: message.role,
    content,
    createdAt: new Date(message.createdAt),
    metadata: { custom: { sources: message.sources ?? [] } },
  };
}

function appendText(message: AppendMessage): string {
  return message.content
    .filter((part): part is { type: "text"; text: string } => part.type === "text")
    .map((part) => part.text)
    .join("\n")
    .trim();
}

export function AIChatPage({ audience }: { audience: AIChatAudience }) {
  const store = useChatConversations();
  // useExternalStoreRuntime is allowed to memoize its handlers; going through
  // a ref guarantees onNew/onCancel always invoke the latest store actions even
  // when the runtime instance is stable across renders.
  const onNewRef = useRef<(message: AppendMessage) => Promise<void> | undefined>(undefined);
  const onCancelRef = useRef<() => Promise<void> | undefined>(undefined);
  useEffect(() => {
    onNewRef.current = async (message) => {
      const text = appendText(message);
      if (text) await store.send(text);
    };
    onCancelRef.current = async () => store.cancel();
  }, [store]);

  const runtime = useExternalStoreRuntime({
    isRunning: store.running,
    messages: store.messages,
    convertMessage: convertChatMessage,
    onNew: async (message) => onNewRef.current?.(message),
    onCancel: async () => onCancelRef.current?.(),
  });

  // 会话切换时通过 key 重建对话区，避免上一会话的滚动位置与输入残留。
  const threadKey = store.active.id ?? "new";

  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);

  return (
    <AssistantRuntimeProvider runtime={runtime}>
      <div className={`${styles.layout} ${sidebarCollapsed ? styles.layoutCollapsed : ""}`}>
        <AIChatThread audience={audience} key={threadKey} store={store} />
        <AIChatSidebar
          activeId={store.active.id}
          conversations={store.conversations}
          onDelete={(summary) => void store.remove(summary)}
          onNew={store.startNew}
          onOpen={store.open}
        />
        <button
          aria-label={sidebarCollapsed ? "展开会话列表" : "收起会话列表"}
          className={styles.collapseToggle}
          onClick={() => setSidebarCollapsed((v) => !v)}
          title={sidebarCollapsed ? "展开会话列表" : "收起会话列表"}
          type="button"
        >
          <svg aria-hidden="true" fill="none" height="20" viewBox="0 0 24 24" width="20" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="2">
            {sidebarCollapsed
              ? <path d="m15 18-6-6 6-6" />
              : <path d="m9 18 6-6-6-6" />}
          </svg>
        </button>
      </div>
    </AssistantRuntimeProvider>
  );
}
