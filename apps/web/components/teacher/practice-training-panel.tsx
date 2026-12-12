"use client";

import type { Dispatch, FormEvent, SetStateAction } from "react";
import { useState } from "react";

import { TrainingChallengeEditor } from "@/components/teacher/training-challenge-editor";
import { formatTrainingDate, trainingStatusLabel } from "@/lib/training-presentation";
import type { ClassAnalytics, TrainingSummary } from "@/types/platform";

export type PracticeTrainingDraft = {
  title: string;
  description: string;
  learningObjective: string;
  openAt: string;
  deadline: string;
  status: "draft" | "published";
};

function deadlineDate(value?: string) {
  if (!value) return { day: "--", monthYear: "" };
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return { day: "--", monthYear: "" };
  return {
    day: String(d.getDate()).padStart(2, "0"),
    monthYear: `${d.getFullYear()}/${String(d.getMonth() + 1).padStart(2, "0")}`,
  };
}

export function PracticeTrainingPanel({
  trainings,
  analytics,
  draft,
  setDraft,
  onCreate,
  onStatusChange,
  onOpenTraining,
  onShowDraftsChange,
  readOnly = false,
  showDrafts,
}: {
  trainings: TrainingSummary[];
  analytics: ClassAnalytics | null;
  draft: PracticeTrainingDraft;
  setDraft: Dispatch<SetStateAction<PracticeTrainingDraft>>;
  onCreate: (event: FormEvent<HTMLFormElement>) => void;
  onStatusChange: (training: TrainingSummary, status: "draft" | "published" | "archived") => void;
  onOpenTraining: (training: TrainingSummary) => void;
  onShowDraftsChange: (show: boolean) => void;
  readOnly?: boolean;
  showDrafts: boolean;
}) {
  const [createOpen, setCreateOpen] = useState(false);

  const drafts = trainings.filter((training) => training.status === "draft");
  const published = trainings.filter((training) => training.status !== "draft");
  // 教学日志按截止日期正序：最早在上，最新在下。
  const rows = [...published].sort((a, b) => {
    const ax = a.deadline ? new Date(a.deadline).getTime() : 0;
    const bx = b.deadline ? new Date(b.deadline).getTime() : 0;
    return ax - bx;
  });

  return (
    <section className="practice-training-panel">
      <div className="panel training-log">
        {showDrafts ? (
          <>
            <div className="training-log__head">
              <button className="back-button" onClick={() => onShowDraftsChange(false)} type="button">← 返回训练题单</button>
              <span className="training-log__head-label">草稿箱</span>
            </div>
            <div className="training-log-list">
              {drafts.map((training) => {
                const date = deadlineDate(training.deadline);
                return (
                  <div className="training-log-row" key={training.id}>
                    <span className="training-log-date"><b>{date.day}</b><small>{date.monthYear}</small></span>
                    <i className="training-log-divider" aria-hidden="true" />
                    <button className="training-log-title" onClick={() => onOpenTraining(training)} type="button">{training.title}</button>
                    <div className="training-log-draft-actions">
                      <button className="secondary-button" onClick={() => onStatusChange(training, "published")} type="button">发布</button>
                      <button className="text-button text-button--danger" onClick={() => onStatusChange(training, "archived")} type="button">归档</button>
                    </div>
                  </div>
                );
              })}
              {drafts.length === 0 ? <p className="muted">暂无草稿。</p> : null}
            </div>
          </>
        ) : (
          <>
            <div className="training-log__head">
              <span className="training-log__head-label">训练题单</span>
              {readOnly ? null : (
                <div className="training-log__actions">
                  <button className="secondary-button" onClick={() => onShowDraftsChange(true)} type="button">草稿箱{drafts.length ? ` (${drafts.length})` : ""}</button>
                  <button className="secondary-button" onClick={() => setCreateOpen(true)} type="button">+ 新建题单</button>
                </div>
              )}
            </div>
            <div className="training-log-list">
              {rows.map((training) => {
                const date = deadlineDate(training.deadline);
                const aggregate = analytics?.trainings.find((item) => item.id === training.id);
                return (
                  <div className="training-log-row" key={training.id}>
                    <span className="training-log-date"><b>{date.day}</b><small>{date.monthYear}</small></span>
                    <i className="training-log-divider" aria-hidden="true" />
                    <button className="training-log-title" onClick={() => onOpenTraining(training)} type="button">{training.title}</button>
                    <span className={`state-chip state-chip--${training.status}`}>{trainingStatusLabel[training.status]}</span>
                    <span className="training-log-rate">
                      <b>{training.status === "draft" ? "未发布" : aggregate && aggregate.expectedCompletions > 0 ? `${aggregate.solvedCount}/${aggregate.expectedCompletions}完成` : "暂无统计条件"}</b>
                    </span>
                    <div className="training-log-actions">
                      <button className="secondary-button" onClick={() => onOpenTraining(training)} type="button">查看</button>
                      <button className="secondary-button" disabled={training.status === "archived"} onClick={() => onStatusChange(training, "archived")} type="button">归档</button>
                    </div>
                  </div>
                );
              })}
              {rows.length === 0 ? <p className="muted">暂无题单，点击右上角“新建题单”。</p> : null}
            </div>
          </>
        )}
      </div>

      {createOpen ? (
        <div aria-labelledby="new-training-title" aria-modal="true" className="dialog-backdrop" onMouseDown={() => setCreateOpen(false)} role="dialog">
          <section className="dialog-card training-create-dialog" onMouseDown={(event) => event.stopPropagation()}>
            <header className="dialog-card__header">
              <div><span className="runtime-dialog__eyebrow">训练题单</span><h2 id="new-training-title">新建题单</h2></div>
              <button aria-label="关闭" className="runtime-dialog__close" onClick={() => setCreateOpen(false)} type="button">×</button>
            </header>
            <form className="task-form" onSubmit={(event) => { onCreate(event); setCreateOpen(false); }}>
              <label className="practice-form-wide"><span>题单名称</span><input maxLength={160} onChange={(event) => setDraft((current) => ({ ...current, title: event.target.value }))} placeholder="例如：Web 安全基础靶场实践" required value={draft.title} /></label>
              <label className="practice-form-wide"><span>实践说明（可选）</span><textarea maxLength={2000} onChange={(event) => setDraft((current) => ({ ...current, description: event.target.value }))} placeholder="说明本次实践要验证的知识点、完成要求或建议顺序。" value={draft.description} /></label>
              <label className="practice-form-wide"><span>学习目标（可选）</span><textarea maxLength={500} onChange={(event) => setDraft((current) => ({ ...current, learningObjective: event.target.value }))} placeholder="例如：能够识别并验证常见的 SQL 注入风险。" value={draft.learningObjective} /></label>
              <label><span>开放时间</span><input onChange={(event) => setDraft((current) => ({ ...current, openAt: event.target.value }))} type="datetime-local" value={draft.openAt} /></label>
              <label><span>截止时间</span><input onChange={(event) => setDraft((current) => ({ ...current, deadline: event.target.value }))} type="datetime-local" value={draft.deadline} /></label>
              <label><span>发布方式</span><select onChange={(event) => setDraft((current) => ({ ...current, status: event.target.value as PracticeTrainingDraft["status"] }))} value={draft.status}><option value="draft">保存为草稿</option><option value="published">创建并发布</option></select></label>
              <button className="primary-button" type="submit">{draft.status === "published" ? "创建并发布题单" : "存为草稿"}</button>
            </form>
          </section>
        </div>
      ) : null}
    </section>
  );
}

export function PracticeTrainingDetail({
  training,
  analytics,
  onBack,
  onChanged,
  onDownload,
  readOnly,
}: {
  training: TrainingSummary;
  analytics: ClassAnalytics | null;
  onBack: () => void;
  onChanged: () => void;
  onDownload: () => void;
  readOnly: boolean;
}) {
  const aggregate = analytics?.trainings.find((item) => item.id === training.id);

  return (
    <section className="training-log-detail">
      <button className="back-button" onClick={onBack} type="button">{training.status === "draft" ? "← 返回草稿箱" : "← 返回训练题单"}</button>
      <header className="training-log-detail__head">
        <div>
          <span className={`state-chip state-chip--${training.status}`}>{trainingStatusLabel[training.status]}</span>
          <h2>{training.title}</h2>
          <p>{training.description || "未填写实践说明。"}</p>
		  {training.learningObjective ? <p><strong>学习目标：</strong>{training.learningObjective}</p> : null}
          <dl className="practice-training-card__facts">
            <div><dt>开放时间</dt><dd>{formatTrainingDate(training.openAt)}</dd></div>
            <div><dt>截止时间</dt><dd>{formatTrainingDate(training.deadline)}</dd></div>
            <div><dt>靶场题目</dt><dd>{training.challengeCount} 道</dd></div>
          </dl>
        </div>
        <button className="export-button" onClick={onDownload} type="button"><svg aria-hidden="true" fill="none" height="16" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="2.2" viewBox="0 0 24 24" width="16"><path d="M12 3v12m0 0 5-5m-5 5-5-5" /><path d="M4 19h16" /></svg>下载题单统计</button>
      </header>

      <section className="panel practice-progress-summary">
        <div className="panel-title"><div><h2>完成情况</h2></div></div>
        <div className="training-log-rate training-log-rate--detail"><b>{training.status === "draft" ? "未发布" : aggregate && aggregate.expectedCompletions > 0 ? `${aggregate.solvedCount}/${aggregate.expectedCompletions}完成` : "暂无统计条件"}</b></div>
      </section>

      {readOnly ? null : <details className="training-editor-disclosure"><summary>编辑题目</summary><TrainingChallengeEditor trainingId={training.id} onChanged={onChanged} /></details>}
    </section>
  );
}
