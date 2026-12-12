"use client";

import { useCallback, useEffect, useRef, useState } from "react";

import { friendlyAIErrorText } from "@/lib/api/ai-errors";
import { ApiError, apiFetch, apiHref } from "@/lib/api/client";
import { toAIFileContext, type ExtractedFileText } from "@/lib/file-text";
import type { ChatConversationDetail, ChatConversationSummary, ChatMessage, GeneralChatTurn } from "@/types/platform";

const AI_CHAT_REQUEST_TIMEOUT_MS = 80_000;
const CHAT_IMAGE_MAX_BYTES = 7 << 20;
const CHAT_IMAGE_MAX_PIXELS = 24_000_000;

type ChatImage = { fileName: string; dataURL: string; width: number; height: number };

async function readChatImage(file: File): Promise<ChatImage> {
  if (file.type !== "image/png") throw new Error("仅支持 PNG 图片。");
  if (file.size === 0 || file.size > CHAT_IMAGE_MAX_BYTES) throw new Error("图片需为 7 MB 以内的 PNG。");
  const dataURL = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(new Error("图片读取失败，请重试。"));
    reader.onload = () => typeof reader.result === "string" ? resolve(reader.result) : reject(new Error("图片读取失败，请重试。"));
    reader.readAsDataURL(file);
  });
  const image = await new Promise<HTMLImageElement>((resolve, reject) => {
    const element = new Image();
    element.onerror = () => reject(new Error("无法识别该 PNG 图片。"));
    element.onload = () => resolve(element);
    element.src = dataURL;
  });
  if (image.naturalWidth < 1 || image.naturalHeight < 1 || image.naturalWidth * image.naturalHeight > CHAT_IMAGE_MAX_PIXELS) {
    throw new Error("图片像素不能超过 2,400 万。");
  }
  return { fileName: file.name || "image.png", dataURL, width: image.naturalWidth, height: image.naturalHeight };
}

type ActiveConversation = { id: string | null; title: string; channel: "web" | "desktop" };

type ChatStreamEvent =
  | { type: "delta"; delta: string }
  | { type: "done"; turn: GeneralChatTurn }
  | { type: "error"; status?: number; error?: { code?: string; message?: string; requestId?: string } };

async function readChatStream(
  body: string,
  signal: AbortSignal,
  onText: (text: string) => void,
): Promise<GeneralChatTurn> {
  const response = await fetch(apiHref("ai/chat"), {
    method: "POST",
    credentials: "include",
    headers: { accept: "application/x-ndjson", "content-type": "application/json" },
    body,
    signal,
  });
  if (!response.ok) {
    const payload = (await response.json().catch(() => ({}))) as { code?: string; message?: string; requestId?: string };
    throw new ApiError(payload.message || "请求失败，请稍后重试", response.status, payload.code, payload.requestId);
  }
  if (!response.body) {
    throw new ApiError("浏览器无法读取 AI 流式响应", 0, "stream_unavailable");
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  let completed: GeneralChatTurn | null = null;
  const consumeLine = (line: string) => {
    if (!line.trim()) return;
    let event: ChatStreamEvent;
    try {
      event = JSON.parse(line) as ChatStreamEvent;
    } catch {
      throw new ApiError("AI 服务返回了无法识别的响应，请稍后重试。", 502, "ai_invalid_stream");
    }
    if (event.type === "delta") {
      if (typeof event.delta !== "string") {
        throw new ApiError("AI 服务返回了无效的回答内容，请稍后重试。", 502, "ai_invalid_stream");
      }
      onText(event.delta);
      return;
    }
    if (event.type === "error") {
      throw new ApiError(event.error?.message || "AI 回答失败，请稍后重试", event.status ?? 0, event.error?.code, event.error?.requestId);
    }
    if (event.type === "done") {
      if (!event.turn?.conversationId || !event.turn.userMessage || !event.turn.assistantMessage) {
        throw new ApiError("AI 服务返回了不完整的回答，请稍后重试。", 502, "ai_invalid_stream");
      }
      completed = event.turn;
      return;
    }
    throw new ApiError("AI 服务返回了无法识别的响应，请稍后重试。", 502, "ai_invalid_stream");
  };

  try {
    while (true) {
      const { done, value } = await reader.read();
      buffer += decoder.decode(value, { stream: !done });
      const lines = buffer.split("\n");
      buffer = lines.pop() ?? "";
      for (const line of lines) consumeLine(line);
      if (done) break;
    }
    buffer += decoder.decode();
    if (buffer.trim()) consumeLine(buffer);
  } finally {
    reader.releaseLock();
  }
  if (!completed) throw new ApiError("AI 流式响应意外中断，请稍后重试", 0, "stream_incomplete");
  return completed;
}

export type ChatStore = {
  conversations: ChatConversationSummary[] | null;
  active: ActiveConversation;
  messages: ChatMessage[];
  sendError: string;
  loading: boolean;
  running: boolean;
  file: ExtractedFileText | null;
  fileLoading: boolean;
  fileError: string;
  image: ChatImage | null;
  imageError: string;
  open: (summary: ChatConversationSummary) => void;
  startNew: () => void;
  remove: (summary: ChatConversationSummary) => Promise<void>;
  send: (text: string) => Promise<void>;
  attachFile: (file: File) => Promise<void>;
  clearFile: () => void;
  attachImage: (file: File) => Promise<void>;
  clearImage: () => void;
  cancel: () => void;
  dismissError: () => void;
};

export function useChatConversations(): ChatStore {
  const [conversations, setConversations] = useState<ChatConversationSummary[] | null>(null);
  const [active, setActive] = useState<ActiveConversation>({ id: null, title: "新对话", channel: "web" });
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [loading, setLoading] = useState(false);
  const [running, setRunning] = useState(false);
  const [sendError, setSendError] = useState("");
  const [file, setFile] = useState<ExtractedFileText | null>(null);
  const [fileLoading, setFileLoading] = useState(false);
  const [fileError, setFileError] = useState("");
  const [image, setImage] = useState<ChatImage | null>(null);
  const [imageError, setImageError] = useState("");
  const abortRef = useRef<AbortController | null>(null);
  const fileRequestRef = useRef(0);

  const stopActiveRequest = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    setRunning(false);
    setLoading(false);
  }, []);

  const open = useCallback((summary: ChatConversationSummary) => {
    const controller = new AbortController();
    stopActiveRequest();
    abortRef.current = controller;
    setSendError("");
    fileRequestRef.current += 1;
    setFile(null);
    setFileError("");
    setFileLoading(false);
    setImage(null);
    setImageError("");
    setLoading(true);
    setMessages([]);
    setActive({ id: summary.id, title: summary.title, channel: summary.channel });
    apiFetch<ChatConversationDetail>(`ai/conversations/${summary.id}`, { signal: controller.signal })
      .then((detail) => { if (!controller.signal.aborted) setMessages(detail.messages); })
      .catch((error) => {
        if (!controller.signal.aborted) {
          setMessages([]);
          setSendError(error instanceof ApiError ? error.message : "会话加载失败，请稍后重试。");
        }
      })
      .finally(() => {
        if (abortRef.current === controller) {
          abortRef.current = null;
          setLoading(false);
        }
      });
  }, [stopActiveRequest]);

  const startNew = useCallback(() => {
    stopActiveRequest();
    setSendError("");
    fileRequestRef.current += 1;
    setFile(null);
    setFileError("");
    setFileLoading(false);
    setImage(null);
    setImageError("");
    setMessages([]);
    setLoading(false);
    setActive({ id: null, title: "新对话", channel: "web" });
  }, [stopActiveRequest]);

  useEffect(() => {
    const controller = new AbortController();
    abortRef.current = controller;
    apiFetch<{ items: ChatConversationSummary[] }>("ai/conversations", { signal: controller.signal })
      .then((data) => { if (!controller.signal.aborted) setConversations(data.items); })
      .catch(() => undefined);
    return () => {
      controller.abort();
      abortRef.current?.abort();
      abortRef.current = null;
    };
  }, []);

  const promoteConversation = useCallback((summary: ChatConversationSummary) => {
    setConversations((current) => {
      if (current === null) return current;
      const bumped: ChatConversationSummary = { ...summary, updatedAt: new Date().toISOString() };
      return [bumped, ...current.filter((item) => item.id !== summary.id)];
    });
  }, []);

  const send = useCallback(async (text: string) => {
    if (active.channel === "desktop") {
      setSendError("悬浮球会话可在这里查看，请回到 LittleLure 继续本次引导，或新建网页对话。");
      return;
    }
    setSendError("");
    const controller = new AbortController();
    abortRef.current = controller;
    const localID = Date.now();
    const optimistic: ChatMessage = { id: `local-${localID}`, role: "user", content: text, createdAt: new Date().toISOString() };
    const streamingID = `local-assistant-${localID}`;
    const streamingCreatedAt = new Date(Date.now() + 1).toISOString();
    // ExternalStoreRuntime requires a concrete assistant message while a run
    // is active. Waiting for the first network chunk leaves the message tree
    // temporarily incomplete, which can make the thread error boundary take
    // over the whole page when a provider has a slow first token.
    const streaming: ChatMessage = {
      id: streamingID,
      role: "assistant",
      content: "",
      createdAt: streamingCreatedAt,
      // Give the user an immediate, truthful indication that the answer is
      // being grounded. The server replaces this with its persisted sources
      // in the `done` event, so this status is never stored as a citation.
      sources: [{ name: "正在检索课程知识库", chapter: "回答完成后会列出本轮使用的来源", status: "searching" }],
    };
    let streamingText = "";
    let renderFrame = 0;
    let timedOut = false;
    const renderStreamingText = () => {
      renderFrame = 0;
      const nextMessage: ChatMessage = {
        id: streamingID,
        role: "assistant",
        content: streamingText,
        createdAt: streamingCreatedAt,
        // Keep the visible retrieval state while only the answer text is
        // being replaced by animation-frame updates.
        sources: streaming.sources,
      };
      setMessages((current) => {
        const existingIndex = current.findIndex((message) => message.id === streamingID);
        if (existingIndex < 0) return [...current, nextMessage];
        const next = [...current];
        next[existingIndex] = nextMessage;
        return next;
      });
    };
    const queueStreamingText = (delta: string) => {
      streamingText += delta;
      if (!renderFrame) renderFrame = window.requestAnimationFrame(renderStreamingText);
    };
    setMessages((current) => [...current, optimistic, streaming]);
    setRunning(true);
    const timeout = window.setTimeout(() => {
      timedOut = true;
      controller.abort();
    }, AI_CHAT_REQUEST_TIMEOUT_MS);
    try {
      const turn = await readChatStream(
        JSON.stringify({
          conversationId: active.id ?? "",
          message: text,
          file: file ? toAIFileContext(file) : undefined,
          images: image ? [image.dataURL] : undefined,
        }),
        controller.signal,
        queueStreamingText,
      );
      if (controller.signal.aborted) return;
      if (renderFrame) window.cancelAnimationFrame(renderFrame);
      renderFrame = 0;
      setMessages((current) => [...current.filter((message) => message.id !== optimistic.id && message.id !== streamingID), turn.userMessage, turn.assistantMessage]);
      setFile(null);
      setFileError("");
      setImage(null);
      setImageError("");
      if (active.id === null) {
        const title = turn.userMessage.content.slice(0, 40);
        setActive({ id: turn.conversationId, title, channel: "web" });
        setConversations((current) => [{ id: turn.conversationId, kind: "general", title, channel: "web", updatedAt: new Date().toISOString() }, ...(current ?? [])]);
      } else {
        promoteConversation({ id: active.id, kind: "general", title: active.title, channel: active.channel, updatedAt: new Date().toISOString() });
      }
    } catch (error) {
      if (renderFrame) window.cancelAnimationFrame(renderFrame);
      renderFrame = 0;
      setMessages((current) => current.filter((message) => message.id !== streamingID));
      if (timedOut) setSendError(friendlyAIErrorText(new ApiError("请求超时，请稍后重试", 0, "ai_timeout")));
      else if (!controller.signal.aborted) setSendError(friendlyAIErrorText(error));
    } finally {
      window.clearTimeout(timeout);
      if (renderFrame) window.cancelAnimationFrame(renderFrame);
      if (abortRef.current === controller) {
        abortRef.current = null;
        setRunning(false);
      }
    }
  }, [active, file, image, promoteConversation]);

  const attachFile = useCallback(async (selected: File) => {
    const requestID = fileRequestRef.current + 1;
    fileRequestRef.current = requestID;
    setFile(null);
    setFileError("");
    setFileLoading(true);
    try {
      const { extractFileText } = await import("@/lib/file-text");
      const extracted = await extractFileText(selected);
      if (fileRequestRef.current === requestID) setFile(extracted);
    } catch (error) {
      if (fileRequestRef.current === requestID) {
        setFileError(error instanceof Error ? error.message : "文件解析失败，请换一个文件重试。");
      }
    } finally {
      if (fileRequestRef.current === requestID) setFileLoading(false);
    }
  }, []);

  const clearFile = useCallback(() => {
    fileRequestRef.current += 1;
    setFile(null);
    setFileError("");
    setFileLoading(false);
  }, []);

  const cancel = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    setRunning(false);
    setLoading(false);
    // A cancelled request has no authoritative `done` event. Remove only the
    // transient assistant placeholder, while preserving the user's question.
    setMessages((current) => current.filter((message) => !message.id.startsWith("local-assistant-")));
  }, []);

  const attachImage = useCallback(async (selected: File) => {
    setImage(null);
    setImageError("");
    try {
      setImage(await readChatImage(selected));
    } catch (error) {
      setImageError(error instanceof Error ? error.message : "图片读取失败，请换一个 PNG 重试。");
    }
  }, []);

  const clearImage = useCallback(() => {
    setImage(null);
    setImageError("");
  }, []);
  const dismissError = useCallback(() => setSendError(""), []);

  const remove = useCallback(async (summary: ChatConversationSummary) => {
    await apiFetch<void>(`ai/conversations/${summary.id}`, { method: "DELETE" });
    setConversations((current) => current === null ? current : current.filter((item) => item.id !== summary.id));
    if (active.id === summary.id) startNew();
  }, [active.id, startNew]);

  return {
    conversations, active, messages, sendError, loading, running,
    file, fileLoading, fileError, image, imageError,
    open, startNew, remove, send, attachFile, clearFile, attachImage, clearImage, cancel, dismissError,
  };
}
