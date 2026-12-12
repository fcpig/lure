import type { ChallengeDifficulty, ChallengeType } from "@/types/platform";

export const challengeTypeLabel: Record<ChallengeType, string> = {
  url: "链接题",
  static_attachment: "附件题",
  static_container: "容器题",
  dynamic_container: "动态容器题",
};

export const challengeCategoryLabel: Record<string, string> = {
  web: "Web 安全",
  pwn: "二进制",
  forensics: "取证分析",
  reverse: "逆向分析",
  crypto: "密码学",
  configuration: "配置审计",
  misc: "综合分析",
};

export function categoryLabel(value: string) {
  return challengeCategoryLabel[value.toLowerCase()] ?? value;
}

export const difficultyLabel: Record<ChallengeDifficulty, string> = {
  easy: "简单",
  medium: "中等",
  hard: "困难",
};
