"use client";

import { useEffect, useMemo, useState } from "react";

import { categoryLabel, challengeTypeLabel, difficultyLabel } from "@/components/challenge/labels";
import { StudentStandalonePractice } from "@/components/challenge/student-standalone-practice";
import { ApiError, apiFetch } from "@/lib/api/client";
import type { ArenaRuntimeInstance, ArenaRuntimeSummary, ChallengeSummary, ItemResponse } from "@/types/platform";

function errorText(error: unknown) { return error instanceof ApiError ? error.message : "操作失败，请稍后重试"; }

type Notice = { text: string; tone: "info" | "error" };

const bankRefreshIntervalMs = 3 * 60_000;

function formatStartedAt(value?: string) {
  if (!value) return "启动时间未记录";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "启动时间未记录";
  return new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "short", hour12: false }).format(date);
}

/** 教师端题库：系统题可练习，自建 AI 题可练习或确认后删除。 */
export function TeacherChallengeBank() {
  const [challenges, setChallenges] = useState<ChallengeSummary[]>([]);
  const [runtimeSummary, setRuntimeSummary] = useState<ArenaRuntimeSummary>({ running: 0, overdue: 0, cleanupFailed: 0 });
  const [runtimeInstances, setRuntimeInstances] = useState<ArenaRuntimeInstance[]>([]);
  const [runtimeDialogOpen, setRuntimeDialogOpen] = useState(false);
  const [loadingRuntimeInstances, setLoadingRuntimeInstances] = useState(false);
  const [stoppingInstanceId, setStoppingInstanceId] = useState("");
  const [notice, setNotice] = useState<Notice | null>(null);
  const [filterText, setFilterText] = useState("");
  const [filterCategory, setFilterCategory] = useState("");
  const [filterDifficulty, setFilterDifficulty] = useState("");
  const [filterType, setFilterType] = useState("");
  const [practiceId, setPracticeId] = useState<string | null>(null);
  const [deletingId, setDeletingId] = useState("");
  const runtimeAlert = runtimeSummary.overdue > 0
    ? `有 ${runtimeSummary.overdue} 个容器已超过预计时长，系统正在清理。`
    : runtimeSummary.cleanupFailed > 0
      ? `有 ${runtimeSummary.cleanupFailed} 个容器清理失败，系统将自动重试。`
      : null;

  useEffect(() => {
    let active = true;

    async function loadBank() {
      const [challengeResult, runtimeResult] = await Promise.allSettled([
        apiFetch<ItemResponse<ChallengeSummary>>("challenges"),
        apiFetch<ArenaRuntimeSummary>("arena/instances/summary"),
      ]);
      if (!active) return;
      if (challengeResult.status === "fulfilled") {
        setNotice(null);
        setChallenges(challengeResult.value.items);
      } else {
        setChallenges([]);
        setNotice({ text: errorText(challengeResult.reason), tone: "error" });
      }
      if (runtimeResult.status === "fulfilled") setRuntimeSummary(runtimeResult.value);
    }

    const refreshWhenVisible = () => {
      if (document.visibilityState === "visible") void loadBank();
    };

    void loadBank();
    const refreshTimer = window.setInterval(refreshWhenVisible, bankRefreshIntervalMs);
    document.addEventListener("visibilitychange", refreshWhenVisible);
    return () => {
      active = false;
      window.clearInterval(refreshTimer);
      document.removeEventListener("visibilitychange", refreshWhenVisible);
    };
  }, []);

  const categories = useMemo(() => Array.from(new Set(challenges.map((item) => item.category))).sort((a, b) => a.localeCompare(b, "zh-CN")), [challenges]);
  const filteredChallenges = useMemo(() => {
    const keyword = filterText.trim().toLowerCase();
    return challenges.filter((item) => {
      if (keyword && !`${item.title} ${item.category}`.toLowerCase().includes(keyword)) return false;
      if (filterCategory && item.category !== filterCategory) return false;
      if (filterDifficulty && item.difficulty !== filterDifficulty) return false;
      if (filterType && item.type !== filterType) return false;
      return true;
    });
  }, [challenges, filterText, filterCategory, filterDifficulty, filterType]);

  if (practiceId) {
    return <StudentStandalonePractice challengeId={practiceId} onBack={() => setPracticeId(null)} practiceAudience="teacher" />;
  }

  async function deleteChallenge(item: ChallengeSummary) {
    if (!item.owned || deletingId) return;
    if (!window.confirm(`确认删除「${item.title}」？该操作无法撤销。`)) return;
    setDeletingId(item.id);
    setNotice(null);
    try {
      await apiFetch<void>(`challenges/${item.id}`, { method: "DELETE" });
      setChallenges((current) => current.filter((challenge) => challenge.id !== item.id));
      setNotice({ text: "题目已删除。", tone: "info" });
    } catch (error) {
      setNotice({ text: errorText(error), tone: "error" });
    } finally {
      setDeletingId("");
    }
  }

  async function openRuntimeDialog() {
    setRuntimeDialogOpen(true);
    setLoadingRuntimeInstances(true);
    try {
      const result = await apiFetch<ItemResponse<ArenaRuntimeInstance>>("arena/instances/running");
      setRuntimeInstances(result.items);
    } catch (error) {
      setRuntimeInstances([]);
      setNotice({ text: errorText(error), tone: "error" });
    } finally {
      setLoadingRuntimeInstances(false);
    }
  }

  async function forceStopInstance(instance: ArenaRuntimeInstance) {
    if (stoppingInstanceId) return;
    if (!window.confirm(`确定要强制关机「${instance.studentUsername}」正在使用的容器吗？学生的当前环境将立即关闭。`)) return;
    setStoppingInstanceId(instance.id);
    try {
      // Kubernetes teardown can outlive the default request timeout; give the
      // forced stop the same budget as a student-side environment shutdown.
      await apiFetch<void>(`arena/instances/${instance.id}`, { method: "DELETE", timeoutMs: 55_000 });
      const summary = await apiFetch<ArenaRuntimeSummary>("arena/instances/summary");
      setRuntimeSummary(summary);
      setRuntimeInstances((current) => current.filter((item) => item.id !== instance.id));
      setNotice({ text: "容器已强制关机。", tone: "info" });
    } catch (error) {
      setNotice({ text: errorText(error), tone: "error" });
    } finally {
      setStoppingInstanceId("");
    }
  }

  return (
    <>
      {notice ? <p className={notice.tone === "error" ? "notice notice--error" : "notice"} role={notice.tone === "error" ? "alert" : "status"}>{notice.text}</p> : null}
      <section className="panel challenge-bank-panel challenge-bank-panel--teacher">
        <header className="challenge-bank-management__header">
          <div className="challenge-bank-management__title">
            <div><h2>题库</h2><span className="challenge-bank-management__count">共 {challenges.length} 题</span></div>
            <p>以学生视角测试题目，不记录任何学生的答题数据</p>
          </div>
          <div className="challenge-bank-management__tools">
            <button aria-haspopup="dialog" aria-label={`查看运行中题目容器，共 ${runtimeSummary.running} 个${runtimeAlert ? `，${runtimeAlert}` : ""}`} className={`runtime-status-card${runtimeAlert ? " runtime-status-card--warning" : ""}`} onClick={() => void openRuntimeDialog()} type="button">
              <span aria-hidden="true" className="runtime-status-card__dot" />
              <span><strong>正在运行容器 <b>{runtimeSummary.running}</b> 个</strong>{runtimeAlert ? <small className="runtime-status-card__alert" role="alert">{runtimeAlert}</small> : null}</span>
            </button>
          </div>
        </header>
        <div className="challenge-filters">
          <input className="search-input" onChange={(event) => setFilterText(event.target.value)} placeholder="搜索标题或分类" value={filterText} />
          <select className="search-input" onChange={(event) => setFilterCategory(event.target.value)} value={filterCategory}>
            <option value="">全部分类</option>
            {categories.map((category) => <option key={category} value={category}>{categoryLabel(category)}</option>)}
          </select>
          <select className="search-input" onChange={(event) => setFilterDifficulty(event.target.value)} value={filterDifficulty}>
            <option value="">全部难度</option>
            {Object.entries(difficultyLabel).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>
          <select className="search-input" onChange={(event) => setFilterType(event.target.value)} value={filterType}>
            <option value="">全部类型</option>
            {Object.entries(challengeTypeLabel).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>
        </div>
        <div className="class-list challenge-list">
          {filteredChallenges.map((item) => (
            <div className="class-row challenge-row" key={item.id}>
              <button className="challenge-row__open" onClick={() => setPracticeId(item.id)} type="button">
                <span className="challenge-row__main"><strong>{item.title}</strong><small>{categoryLabel(item.category)} · {difficultyLabel[item.difficulty]}</small></span>
                <span className="challenge-row__meta">
                  <span className="version-badge">v{item.version}</span>
				  <span className="status-pill status-pill--published">{item.owned ? "我的 AI 题目" : "系统内置"}</span>
                  <em className="challenge-row__go">运行测试 →</em>
                </span>
              </button>
              {item.owned ? <button className="challenge-row__delete" disabled={Boolean(deletingId)} onClick={() => void deleteChallenge(item)} type="button">{deletingId === item.id ? "删除中…" : "删除"}</button> : null}
            </div>
          ))}
          {challenges.length === 0 ? <p className="muted">题库暂时没有题目。</p> : filteredChallenges.length === 0 ? <p className="muted">没有符合筛选条件的题目。</p> : null}
        </div>
      </section>
      {runtimeDialogOpen ? <div aria-labelledby="runtime-dialog-title" aria-modal="true" className="dialog-backdrop runtime-dialog-backdrop" onMouseDown={() => setRuntimeDialogOpen(false)} role="dialog">
        <section className="dialog-card runtime-dialog" onMouseDown={(event) => event.stopPropagation()}>
          <header>
            <div><span className="runtime-dialog__eyebrow">容器监督</span><h2 id="runtime-dialog-title">正在运行的容器</h2></div>
            <button aria-label="关闭" className="runtime-dialog__close" onClick={() => setRuntimeDialogOpen(false)} type="button">×</button>
          </header>
          <p>仅展示您创建题目的学生运行环境。</p>
          <div className="runtime-dialog__list" role="status">
            {loadingRuntimeInstances ? <p className="muted">正在读取容器状态…</p> : runtimeInstances.length === 0 ? <p className="muted">当前没有正在运行的容器。</p> : runtimeInstances.map((instance) => <article className="runtime-instance" key={instance.id}>
              <div><strong>{instance.studentUsername}</strong><small>{instance.challengeTitle}</small><time dateTime={instance.startedAt}>开机时间：{formatStartedAt(instance.startedAt)}</time></div>
              <button className="runtime-instance__stop" disabled={Boolean(stoppingInstanceId)} onClick={() => void forceStopInstance(instance)} type="button">{stoppingInstanceId === instance.id ? "关机中…" : "强制关机"}</button>
            </article>)}
          </div>
        </section>
      </div> : null}
    </>
  );
}
