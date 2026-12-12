"use client";

import { useCallback, useEffect, useRef, useState } from "react";

import { categoryLabel as label, difficultyLabel } from "@/components/challenge/labels";
import { Markdown } from "@/components/markdown";
import { ApiError, apiFetch } from "@/lib/api/client";
import type { AIReport, StudentLearningOverview } from "@/types/platform";

function rate(solved: number, attempted: number) { return attempted ? solved / attempted : 0; }
function date(value: string) { return new Date(value).toLocaleDateString("zh-CN", { month: "long", day: "numeric" }); }

export function StudentLearning({ onOpenChallenge }: { onOpenChallenge: (trainingId: string, trainingChallengeId: string) => void }) {
  const [overview, setOverview] = useState<StudentLearningOverview | null>(null);
  const [message, setMessage] = useState("正在形成你的学习视图…");
  const [goalDraft, setGoalDraft] = useState("");
  const [savingGoal, setSavingGoal] = useState(false);
  const [showReason, setShowReason] = useState(false);
  const [generating, setGenerating] = useState(false);
  const [planTimedOut, setPlanTimedOut] = useState(false);
  const [review, setReview] = useState<{ progressId: string; report: AIReport } | null>(null);
  const [reviewTimedOut, setReviewTimedOut] = useState(false);
  const trailRef = useRef<HTMLDetailsElement>(null);
  const goalInputRef = useRef<HTMLInputElement>(null);

  const load = useCallback(async () => {
    const data = await apiFetch<StudentLearningOverview>("learning/overview");
    setOverview(data);
    setMessage("");
  }, []);

  useEffect(() => { Promise.resolve().then(load).catch((error) => setMessage(error instanceof ApiError ? error.message : "学习数据加载失败")); }, [load]);

  useEffect(() => {
    const reportId = overview?.todayPlan?.id;
    const status = overview?.todayPlan?.status;
    if (!reportId || (status !== "pending" && status !== "running")) return;
    let active = true;
    let timer: number | undefined;
    const timeout = window.setTimeout(() => setPlanTimedOut(true), 80_000);
    const poll = async () => {
      try {
        const report = await apiFetch<AIReport>(`ai/reports/${reportId}`);
        if (!active) return;
        if (report.status === "pending" || report.status === "running") {
          setOverview((current) => current?.todayPlan?.id === report.id ? { ...current, todayPlan: report } : current);
        } else {
          await load();
        }
      } catch { /* Retry while this view is active. */ }
      if (active) timer = window.setTimeout(() => void poll(), 5_000);
    };
    timer = window.setTimeout(() => void poll(), 5_000);
    return () => { active = false; if (timer !== undefined) window.clearTimeout(timer); window.clearTimeout(timeout); };
  }, [load, overview?.todayPlan?.id, overview?.todayPlan?.status]);

  useEffect(() => {
    const reportId = review?.report.id;
    const status = review?.report.status;
    if (!reportId || (status !== "pending" && status !== "running")) return;
    let active = true;
    let timer: number | undefined;
    const timeout = window.setTimeout(() => setReviewTimedOut(true), 80_000);
    const poll = async () => {
      try {
        const report = await apiFetch<AIReport>(`ai/reports/${reportId}`);
        if (!active) return;
        setReview((current) => current?.report.id === report.id ? { ...current, report } : current);
      } catch { /* Retry while this view is active. */ }
      if (active) timer = window.setTimeout(() => void poll(), 5_000);
    };
    timer = window.setTimeout(() => void poll(), 5_000);
    return () => { active = false; if (timer !== undefined) window.clearTimeout(timer); window.clearTimeout(timeout); };
  }, [review?.report.id, review?.report.status]);

  function openGoalEditor() {
    setGoalDraft(overview?.profile?.goals[0] ?? "");
    if (trailRef.current) trailRef.current.open = true;
    goalInputRef.current?.focus();
  }

  async function saveGoal(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setSavingGoal(true);
    setMessage("");
    try {
      await apiFetch("learning/profile", { method: "PATCH", body: JSON.stringify({ goal: goalDraft }), timeoutMs: 20_000 });
      setShowReason(false);
      await load();
      setMessage("学习目标已保存，画像摘要会在后台更新。");
    } catch (error) {
      setMessage(error instanceof ApiError ? error.message : "学习目标保存失败");
    } finally {
      setSavingGoal(false);
    }
  }

  async function generatePlan() {
    setGenerating(true);
    setPlanTimedOut(false);
    setMessage("");
    try {
      const report = await apiFetch<AIReport>("ai/learning-plans", { method: "POST", body: "{}", timeoutMs: 20_000 });
      setOverview((current) => current ? { ...current, todayPlan: report, canGeneratePlan: false } : current);
    } catch (error) {
      setMessage(error instanceof ApiError ? error.message : "学习建议生成失败");
    } finally {
      setGenerating(false);
    }
  }

  async function requestReview(progressId: string) {
    setMessage("");
    setReviewTimedOut(false);
    try {
      const force = review?.progressId === progressId && review.report.status === "failed";
      const report = await apiFetch<AIReport>("ai/reviews", { method: "POST", body: JSON.stringify({ progressId, force }), timeoutMs: 20_000 });
      setReview({ progressId, report });
    } catch (error) {
      setMessage(error instanceof ApiError ? error.message : "练后复盘生成失败");
    }
  }

  const recommendation = overview?.recommendedChallenge;
  const profile = overview?.profile;
  const goal = profile?.goals[0];
  const plan = overview?.todayPlan;
  const alternatives = (overview?.nextChallenges ?? [])
    .filter((item) => item.trainingChallengeId !== recommendation?.trainingChallengeId)
    .slice(0, 3);

  return (
    <section className="smart-learning-page learning-command-center">
      <header className="learning-command-center__header">
        <div><p className="learning-command-center__eyebrow">LEARNING MISSION</p><h1>智能学习</h1><p>{goal ? `当前目标：${goal}` : "从一次练习开始，逐步建立属于你的学习路径。"}</p></div>
        {overview ? <div className="learning-command-center__count"><strong>{overview.solvedCount}</strong><span>道题已完成</span></div> : null}
      </header>

      {message ? <div className="notice" role="status"><span>{message}</span><button className="text-button" onClick={() => void load().catch((error) => setMessage(error instanceof ApiError ? error.message : "学习数据加载失败"))} type="button">重新读取</button></div> : null}

      {overview ? <>
        <section className="learning-mission" aria-labelledby="learning-mission-title">
          {recommendation ? <>
            <p className="learning-mission__label">下一步靶场练习</p>
            <h2 id="learning-mission-title">{recommendation.title}</h2>
            <p className="learning-mission__description">{overview.recommendationReason}</p>
            <div className="learning-mission__meta"><span>{label(recommendation.category)}</span><span>{difficultyLabel[recommendation.difficulty as keyof typeof difficultyLabel] ?? recommendation.difficulty}</span><span>班级任务</span></div>
            <div className="learning-mission__actions">
              <button className="primary-button" onClick={() => onOpenChallenge(recommendation.trainingId, recommendation.trainingChallengeId)} type="button">开始练习 <span aria-hidden="true">→</span></button>
              <button aria-expanded={showReason} className="text-button" onClick={() => setShowReason((current) => !current)} type="button">为什么推荐</button>
            </div>
            {showReason ? <div className="learning-mission__reason"><strong>推荐依据</strong><p>{overview.recommendationReason}</p><p>系统只从你的学习目标、已完成记录和当前开放任务中筛选；不会根据错误答案或未经验证的能力结论推荐。</p></div> : null}
          </> : <>
            <p className="learning-mission__label">建立学习路径</p>
            <h2 id="learning-mission-title">暂时没有可开始的班级任务</h2>
            <p className="learning-mission__description">先设置一个目标，或到自由练习完成一道基础题。开放的新任务会优先显示在这里。</p>
            <div className="learning-mission__actions"><button className="primary-button" onClick={openGoalEditor} type="button">设置学习目标</button></div>
          </>}
          {alternatives.length ? <div className="learning-mission__more"><p>换一题</p>{alternatives.map((item) => <button key={item.trainingChallengeId} onClick={() => onOpenChallenge(item.trainingId, item.trainingChallengeId)} type="button"><span>{label(item.category)} · {difficultyLabel[item.difficulty as keyof typeof difficultyLabel] ?? item.difficulty}</span><strong>{item.title}</strong><i aria-hidden="true">→</i></button>)}</div> : null}
        </section>

        <div className="learning-command-center__ai">
          <section className="daily-plan-card learning-plan" aria-labelledby="learning-plan-title">
            <header><div><p>AI GUIDANCE</p><h2 id="learning-plan-title">今日学习建议</h2><span>只在你主动生成时调用 AI，并基于当前画像版本复用结果。</span></div><button className="primary-button" disabled={!overview.canGeneratePlan || generating} onClick={() => void generatePlan()} type="button">{generating ? "提交中…" : overview.canGeneratePlan ? "生成学习建议" : plan ? "建议已生成" : "等待画像更新"}</button></header>
            <p className="learning-plan__context">{profile?.summary || "还没有画像摘要。设置目标并完成练习后，AI 会基于你的记录逐步形成。"}</p>
            {plan?.status === "completed" && plan.content ? <div className="daily-plan-content"><Markdown>{plan.content}</Markdown></div> : null}
            {plan?.status === "pending" || plan?.status === "running" ? <div className="plan-generating" role="status">{planTimedOut ? <><p>方案暂未生成。</p><button className="text-button" onClick={() => { setPlanTimedOut(false); void load(); }} type="button">重新读取</button></> : <p>正在生成方案…</p>}</div> : null}
            {plan?.status === "failed" ? <p className="learning-plan__error">学习建议未能生成。请稍后重新读取，或先补充目标和新的练习记录。</p> : null}
          </section>

          <section className="learning-footprints" aria-labelledby="learning-footprints-title">
            <div className="learning-footprints__heading"><div><p>RECENT LEARNING</p><h2 id="learning-footprints-title">最近学习</h2></div><span>{overview.independentSolvedCount ? `含 ${overview.independentSolvedCount} 道自由练习` : ""}</span></div>
            <div>{overview.recentSolves.map((item) => <article key={item.progressId}><div><strong>{item.title}</strong><small>{label(item.category)} · {date(item.solvedAt)}</small></div><button className="text-button" onClick={() => void requestReview(item.progressId)} type="button">练后复盘</button>{review?.progressId === item.progressId ? <div className="learning-review" role="status">{review.report.status === "completed" && review.report.content ? <Markdown>{review.report.content}</Markdown> : review.report.status === "failed" ? <p>复盘未能生成，完成新练习后可以再次尝试。</p> : reviewTimedOut ? <p>复盘仍在生成，可稍后重新打开此页查看。</p> : <p>正在根据本次练习的确定性记录生成复盘…</p>}</div> : null}</article>)}{overview.recentSolves.length ? null : <p className="muted">还没有完成记录。</p>}</div>
          </section>
        </div>

        <details className="learning-trail" ref={trailRef}>
          <summary><span>学习轨迹 · 目标、画像与分类证据</span><small>默认收起，需要时展开</small></summary>
          <div className="learning-trail__body">
            <form className="learning-goal-editor" onSubmit={saveGoal}>
              <label htmlFor="learning-goal">当前学习目标</label>
              <input autoFocus id="learning-goal" maxLength={60} onChange={(event) => setGoalDraft(event.currentTarget.value)} placeholder="例如：掌握 Web 访问控制" required value={goalDraft} />
              <p>保存后立即影响任务匹配；画像摘要会异步更新。</p>
              <div><button className="primary-button" disabled={savingGoal} type="submit">{savingGoal ? "保存中…" : "保存目标"}</button></div>
            </form>
            <section className="learning-evidence" aria-labelledby="learning-evidence-title">
              <div className="learning-evidence__heading"><div><p>KNOWLEDGE EVIDENCE</p><h2 id="learning-evidence-title">与你的目标相关</h2></div><span>基于练习记录</span></div>
              <div className="learning-evidence__list">{overview.categories.map((category) => { const ownRate = rate(category.solvedCount, category.attemptedCount); const state = category.attemptedCount === 0 ? "待建立证据" : ownRate >= 0.8 ? "已有完成证据" : "建议继续验证"; return <div key={category.category}><strong>{label(category.category)}</strong><span>{state}</span><small>{category.solvedCount}/{category.attemptedCount} 完成</small></div>; })}{overview.categories.length ? null : <p className="muted">完成一项班级任务后，这里会显示相应方向的学习证据。</p>}</div>
            </section>
            <section className="learning-profile-detail" aria-labelledby="learning-profile-title">
              <div className="learning-evidence__heading"><div><p>PERSONAL CONTEXT</p><h2 id="learning-profile-title">我的学习画像</h2></div><span>{profile?.updatedAt ? `更新于 ${date(profile.updatedAt)}` : ""}</span></div>
              {profile ? <dl className="learning-profile__facts"><div><dt>正在关注</dt><dd>{profile.focusAreas.length ? profile.focusAreas.join(" · ") : "待建立证据"}</dd></div><div><dt>当前目标</dt><dd>{profile.goals.length ? profile.goals.join("；") : "尚未设置"}</dd></div><div><dt>引导偏好</dt><dd>{profile.preferences.length ? profile.preferences.join("；") : "可在 AI 对话中说明"}</dd></div></dl> : <p className="muted">还没有足够的学习证据。设置目标后，推荐会先从开放任务中为你匹配方向。</p>}
            </section>
          </div>
        </details>
      </> : null}
    </section>
  );
}
