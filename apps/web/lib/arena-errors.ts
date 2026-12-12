import { ApiError } from "@/lib/api/client";

export type ArenaFailureCode =
  | "instance_start_failed"
  | "instance_cleanup_failed"
  | "instance_reservation_timeout"
  | "daily_arena_start_limit";

const messages: Record<ArenaFailureCode, string> = {
  instance_start_failed: "题目环境启动失败，请稍后重试。",
  instance_cleanup_failed: "题目环境正在等待自动清理，系统会继续重试。",
  instance_reservation_timeout: "题目环境启动超时，请重新开始。",
  daily_arena_start_limit: "今天已启动 20 个题目环境，先休息一下，明天再继续吧。",
};

export function arenaFailureText(value: unknown): string {
  const code = value instanceof ApiError ? value.code : typeof value === "string" ? value : "";
  return messages[code as ArenaFailureCode] ?? "题目环境暂时不可用，请稍后重试。";
}

