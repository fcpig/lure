/**
 * 桌面 Lure 助手的启动入口。
 *
 * 安装 LittleLure 后，Tauri 会注册 littlelure:// 协议。训练题或当前公开
 * 题目版本 ID 仅用于服务端校验并关联题目上下文。题面由服务端直接提供给模型，不经过
 * 浏览器或桌面响应；Flag、答案哈希和教师资料始终排除。
 */
/** Desktop assistant installer download URL. */
export const DESKTOP_ASSISTANT_DOWNLOAD_URL = process.env.NEXT_PUBLIC_ASSISTANT_DOWNLOAD_URL?.trim() || "";

export type DesktopAssistantLaunchResult = "opened" | "unavailable";

// A cold Tauri launch can take a few seconds on managed classroom PCs. Keep
// the fallback bounded, but avoid declaring the installed assistant missing
// before Windows has had a chance to hand it the protocol request.
const DESKTOP_ASSISTANT_LAUNCH_TIMEOUT_MS = 3_500;

export type DesktopAssistantChallengeContext = {
  trainingChallengeId?: string;
  challengeRevisionId?: string;
  title?: string;
};

export function openDesktopLureAssistant(context: DesktopAssistantChallengeContext = {}): Promise<DesktopAssistantLaunchResult> {
  const query = new URLSearchParams({ mode: "guide" });
  if (context.trainingChallengeId) query.set("trainingChallengeId", context.trainingChallengeId);
  else if (context.challengeRevisionId) query.set("challengeRevisionId", context.challengeRevisionId);
  if (context.title?.trim()) query.set("title", context.title.trim());

  return new Promise((resolve) => {
    let settled = false;
    let timer = 0;

    const finish = (result: DesktopAssistantLaunchResult) => {
      if (settled) return;
      settled = true;
      window.clearTimeout(timer);
      window.removeEventListener("blur", handleDesktopTakeover);
      document.removeEventListener("visibilitychange", handleVisibilityChange);
      resolve(result);
    };
    const handleDesktopTakeover = () => finish("opened");
    const handleVisibilityChange = () => {
      if (document.visibilityState === "hidden") finish("opened");
    };

    window.addEventListener("blur", handleDesktopTakeover);
    document.addEventListener("visibilitychange", handleVisibilityChange);
    timer = window.setTimeout(() => finish("unavailable"), DESKTOP_ASSISTANT_LAUNCH_TIMEOUT_MS);
    window.location.href = `littlelure://open?${query.toString()}`;
  });
}

/** Tell an installed LittleLure instance to close the matching solved chat. */
export function hideDesktopLureAssistant(context: DesktopAssistantChallengeContext): void {
  const query = new URLSearchParams();
  if (context.trainingChallengeId) query.set("trainingChallengeId", context.trainingChallengeId);
  else if (context.challengeRevisionId) query.set("challengeRevisionId", context.challengeRevisionId);
  else return;

  window.location.href = `littlelure://hide?${query.toString()}`;
}
