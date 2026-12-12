import type { ClassAnalytics, SmartClassAnalytics } from "@/types/platform";

function escapeHtml(value: string) {
  return value.replace(/[&<>"]/g, (character) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[character] ?? character);
}

function safeFilePart(value: string) { return value.replace(/[\\/:*?"<>|]/g, "-").trim() || "班级"; }

export function exportFileName(className: string, scope = "班级训练数据", extension = "xlsx") {
  return `${safeFilePart(className)}－${scope}－${new Date().toISOString().slice(0, 10)}.${extension}`;
}

/** A standalone report deliberately uses no remote assets, so it remains usable offline. */
export function downloadClassHtmlReport(analytics: ClassAnalytics, smart: SmartClassAnalytics | null, className: string, action: "download" | "print" = "download") {
  const students = analytics.students.map((student) => `<tr><td>${escapeHtml(student.username)}</td><td>${student.solvedCount}</td><td>${student.wrongSubmissions}</td></tr>`).join("");
  const reportTrainings = analytics.trainings.filter((training) => training.status !== "draft");
  const trainings = reportTrainings.map((training) => `<tr><td>${escapeHtml(training.title)}</td><td>${training.solvedCount} / ${training.expectedCompletions}</td><td>${training.expectedCompletions ? `${Math.round(training.completionRate * 100)}%` : "暂无统计条件"}</td><td>${training.wrongSubmissions}</td></tr>`).join("");
  const bars = reportTrainings.map((training) => `<div class="bar"><span>${escapeHtml(training.title)}</span><i><b style="width:${training.expectedCompletions ? Math.round(training.completionRate * 100) : 0}%"></b></i><strong>${training.expectedCompletions ? `${Math.round(training.completionRate * 100)}% · ${training.solvedCount}/${training.expectedCompletions} 题次` : "暂无统计条件"}</strong></div>`).join("");
  const daily = smart?.dailySolves ?? [];
  const maxDaily = Math.max(1, ...daily.map((item) => item.solvedCount));
  const trend = daily.map((item) => `<div class="day"><i style="height:${Math.max(3, Math.round(item.solvedCount / maxDaily * 90))}px"></i><b>${item.solvedCount}</b><small>${item.date.slice(5)}</small></div>`).join("");
  const html = `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><title>${escapeHtml(className)}｜教学成果报告</title><style>*{box-sizing:border-box}body{margin:0;padding:36px;background:#f4f7f8;color:#17242b;font:14px/1.55 Arial,"Microsoft YaHei",sans-serif}.sheet{max-width:1080px;margin:auto;background:#fff;padding:44px;border-radius:16px}h1{margin:0;font-size:30px}h2{margin:36px 0 12px;font-size:18px}.muted{color:#65727a}.metrics{display:grid;grid-template-columns:repeat(3,1fr);gap:12px;margin:28px 0}.metric{background:#edf7f6;padding:16px;border-radius:10px}.metric b{display:block;font-size:27px;color:#087b75}.bar{display:grid;grid-template-columns:minmax(140px,1fr) 2fr 48px;gap:12px;align-items:center;margin:9px 0}.bar i{height:10px;background:#e5ebed;border-radius:99px;overflow:hidden}.bar b{display:block;height:100%;background:#0d8b84;border-radius:99px}.trend{display:flex;align-items:end;gap:8px;height:130px;padding:18px 0;border-bottom:1px solid #dde5e7}.day{flex:1;min-width:28px;text-align:center}.day i{display:block;margin:auto;background:#63bdb6;border-radius:4px 4px 0 0}.day b,.day small{display:block;font-size:11px}table{width:100%;border-collapse:collapse}th,td{padding:9px;text-align:left;border-bottom:1px solid #e3e9ea}th{color:#516068;background:#f6f8f8}</style><body><main class="sheet"><header><p class="muted">系统训练记录汇总 · 统计范围：当前班级成员 · 导出于 ${new Date().toLocaleString("zh-CN", { hour12: false })}</p><h1>${escapeHtml(className)}｜教学成果报告</h1></header><section class="metrics"><div class="metric">班级人数<b>${analytics.memberCount}</b></div><div class="metric">已发布题单数<b>${analytics.publishedTrainings}</b></div><div class="metric">已完成题次<b>${analytics.solvedCount}</b></div></section><section><h2>各题单完成率</h2>${bars || "<p class=\"muted\">暂无已发布题单</p>"}<p class="muted">题单完成率＝已完成题次 ÷（本题单题目数 × 当前班级学生人数）。成员或题目调整后比例会变化。</p></section><section><h2>最近 14 天完成题次</h2><div class="trend">${trend || "<p class=\"muted\">暂无训练记录</p>"}</div></section><section><h2>学生汇总</h2><table><thead><tr><th>学生</th><th>已完成题次</th><th>错误提交次数</th></tr></thead><tbody>${students || "<tr><td colspan=\"3\">暂无训练记录</td></tr>"}</tbody></table></section><section><h2>题单统计</h2><table><thead><tr><th>题单</th><th>已完成 / 应完成</th><th>完成率</th><th>错误提交次数</th></tr></thead><tbody>${trainings || "<tr><td colspan=\"4\">暂无训练记录</td></tr>"}</tbody></table></section></main></body></html>`;
  const url = URL.createObjectURL(new Blob([html], { type: "text/html;charset=utf-8" }));
  if (action === "print") {
    const reportWindow = window.open(url, "_blank", "noopener,noreferrer");
    reportWindow?.addEventListener("load", () => reportWindow.print(), { once: true });
    window.setTimeout(() => URL.revokeObjectURL(url), 30_000);
    return;
  }
  const anchor = document.createElement("a"); anchor.href = url; anchor.download = exportFileName(className, "教学成果报告", "html"); anchor.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 1_000);
}

export function printClassHtmlReport(analytics: ClassAnalytics, smart: SmartClassAnalytics | null, className: string) {
  downloadClassHtmlReport(analytics, smart, className, "print");
}
