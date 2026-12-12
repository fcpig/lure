"use client";

import { AIChatPage, type AIChatAudience } from "@/components/ai-chat/ai-chat-page";

export function LazyAIChatPage({ audience }: { audience: AIChatAudience }) {
  return <AIChatPage audience={audience} />;
}
