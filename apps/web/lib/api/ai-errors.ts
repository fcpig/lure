import { ApiError } from "@/lib/api/client";

/**
 * Maps network/provider failures of the shared AI endpoints to concise,
 * actionable Chinese messages. Reused by the AI chat page and the teacher
 * question generator so both surfaces explain model errors consistently.
 */
export function friendlyAIErrorText(error: unknown): string {
  if (!(error instanceof ApiError)) return "暂时无法连接 AI 服务，请稍后重试。";
  let message = error.message || "AI 请求失败，请稍后重试。";
  if (error.code === "ai_misconfigured") message = "AI 配置无效，请检查服务器上的 AI_ENABLED、AI_API_BASE_URL、AI_API_KEY 和 AI_MODEL。";
  else if (error.status === 503) message = "AI 功能尚未启用或模型服务尚未配置。";
  else if (error.code === "ai_timeout") message = "AI 服务在 80 秒内未完成响应，请稍后重试。";
  else if (error.code === "ai_provider_network") message = "平台暂时无法连接 AI 服务，请检查网络后重试。";
  else if (error.code === "ai_provider_unavailable") message = "AI 服务暂时繁忙或异常，请稍后重试。";
  else if (error.code === "ai_provider_auth_failed") message = "AI 服务未接受 API 密钥，请联系管理员检查服务器环境变量。";
  else if (error.code === "ai_provider_endpoint_not_found") message = "AI 服务地址不存在，请联系管理员检查完整的 chat/completions 地址。";
  else if (error.code === "ai_provider_invalid_request") message = "AI 服务不接受该模型请求，请联系管理员确认其支持 OpenAI 兼容的 chat/completions 协议。";
  else if (error.code === "ai_provider_rejected") message = "AI 服务拒绝了本次请求，请联系管理员检查服务器环境变量。";
  else if (error.status === 502 || error.status === 0) message = "AI 服务暂时不可用，请稍后重试。";
  else if (error.status === 429) message = "请求过于频繁，请稍等一分钟再继续。";
  else if (error.status === 403) message = "当前账号没有权限使用此 AI 功能。";
  return error.requestId ? `${message}（请求 ID：${error.requestId}）` : message;
}
