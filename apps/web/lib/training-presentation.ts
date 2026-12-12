import type { TrainingStatus, TrainingSummary } from "@/types/platform";

/**
 * 题单是课后靶场实践的组织单元，而不是通用作业。这里统一承载双端可见的
 * 状态名称、时间格式和进度计算，避免教师、学生界面出现不同解释。
 */
export const trainingStatusLabel: Record<TrainingStatus, string> = {
  draft: "草稿",
  upcoming: "待开放",
  active: "进行中",
  closed: "已截止",
  archived: "已归档",
};

export function persistedTrainingStatus(training: TrainingSummary) {
  return training.status === "draft" || training.status === "archived" ? training.status : "published";
}

export function formatTrainingDate(value?: string) {
  if (!value) return "不设限制";
  return new Date(value).toLocaleString("zh-CN", {
    month: "numeric",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

export function trainingProgress(training: Pick<TrainingSummary, "challengeCount" | "completedChallenges">) {
  if (training.challengeCount === 0) return 0;
  return Math.min(100, Math.round((training.completedChallenges / training.challengeCount) * 100));
}
