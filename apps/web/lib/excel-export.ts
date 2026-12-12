import { exportFileName } from "@/lib/class-report-export";
import type { ClassAnalytics, SmartClassAnalytics } from "@/types/platform";

type ExcelCell = string | number;

type TrainingSheet = ClassAnalytics["trainings"][number];

const TRAINING_STATUS_LABEL: Record<string, string> = {
  draft: "草稿",
  published: "已发布",
  archived: "已归档",
};

function percent(value: number): string {
  return `${(value * 100).toFixed(1)}%`;
}

/**
 * Excel is an auxiliary teacher workflow, so its writer is loaded only when
 * the user exports. This keeps spreadsheet code out of the normal page bundle.
 * The workbook contains three sheets: class overview, per-training stats and
 * per-student results.
 */
export async function downloadAnalyticsExcel(analytics: ClassAnalytics, className: string, smart?: SmartClassAnalytics | null, options?: { trainingOnly?: boolean }): Promise<void> {
  const overview: ExcelCell[][] = [
    [options?.trainingOnly ? "题单统计" : "班级教学成果数据"],
    ["班级名称", className.trim() || "班级"],
    ["导出时间", new Date().toLocaleString("zh-CN", { hour12: false })],
    [],
    ["指标", "数值"],
    ["班级人数", analytics.memberCount],
    ["训练题单总数", analytics.trainingCount],
    ["已发布题单数", analytics.publishedTrainings],
    ...(options?.trainingOnly ? [] : [["已完成题次", analytics.solvedCount], ["错误提交总次数", analytics.wrongSubmissions]] as ExcelCell[][]),
  ];

  const trainings: ExcelCell[][] = [
    ["题单名称", "状态", "题目数", "预期完成人次", "完成题数", "完成率", "错误提交数"],
    ...analytics.trainings.map((training: TrainingSheet) => [
      training.title,
      TRAINING_STATUS_LABEL[training.status] ?? training.status,
      training.challengeCount,
      training.expectedCompletions,
      training.solvedCount,
      training.status === "draft" ? "未发布" : training.expectedCompletions > 0 ? percent(training.completionRate) : "暂无统计条件",
      training.wrongSubmissions,
    ]),
  ];

  const students: ExcelCell[][] = [
    ["序号", "用户名", "已完成题次", "错误提交数"],
    ...[...analytics.students]
      .sort((a, b) => b.solvedCount - a.solvedCount || a.username.localeCompare(b.username))
      .map((student, index) => [
        index + 1,
        student.username,
        student.solvedCount,
        student.wrongSubmissions,
      ]),
  ];
  const details: ExcelCell[][] = [
    ["学生", "题目", "知识分类", "完成时间", "完成状态", "提交次数"],
    ...(smart?.students ?? []).flatMap((student) => student.completedChallenges.map((challenge) => [
      student.username, challenge.title, challenge.category,
      new Date(challenge.solvedAt).toLocaleString("zh-CN", { hour12: false }), "已完成", challenge.submissionCount,
    ])),
  ];

  const { default: writeExcelFile } = await import("write-excel-file/browser");
  await writeExcelFile(
    options?.trainingOnly ? [
      { sheet: "题单统计", data: trainings, columns: [{ width: 34 }, { width: 10 }, { width: 10 }, { width: 14 }, { width: 12 }, { width: 12 }, { width: 12 }] },
    ] : [
      { sheet: "班级概览", data: overview, columns: [{ width: 26 }, { width: 26 }] },
      {
        sheet: "训练统计",
        data: trainings,
        columns: [{ width: 34 }, { width: 10 }, { width: 10 }, { width: 14 }, { width: 12 }, { width: 12 }, { width: 12 }],
      },
      {
        sheet: "学生数据",
        data: students,
        columns: [{ width: 8 }, { width: 24 }, { width: 12 }, { width: 12 }],
      },
      { sheet: "做题明细", data: details, columns: [{ width: 22 }, { width: 36 }, { width: 18 }, { width: 24 }, { width: 12 }, { width: 12 }] },
    ],
  ).toFile(exportFileName(className, options?.trainingOnly ? "题单统计" : "教学成果数据"));
}
