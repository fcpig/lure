"use client";

import { TrainingChallengeList } from "@/components/student/training-challenges";
import { formatTrainingDate, trainingProgress, trainingStatusLabel } from "@/lib/training-presentation";
import type { ClassSummary, TrainingChallengeView, TrainingSummary } from "@/types/platform";

export function StudentClasses({
  classes,
  trainings,
  onOpenChallenge,
  openTrainingId,
  setOpenTrainingId,
}: {
  classes: ClassSummary[];
  trainings: TrainingSummary[];
  onOpenChallenge: (challenge: TrainingChallengeView) => void;
  openTrainingId: string;
  setOpenTrainingId: (id: string) => void;
}) {
  // 学生只会加入一个班级，因此页面直接聚焦该班的实践路径。
  const joinedClass = classes[0];

  if (!joinedClass) {
    return <div className="my-class-page">
      <header className="my-class-page__header">
        <div>
          <span className="my-class-page__eyebrow">智能靶场 · 学习空间</span>
          <h1>我的班级</h1>
          <p>加入班级后，教师发布的题单会在这里汇成你的实战学习路径。</p>
        </div>
      </header>
      <section aria-label="班级状态" className="my-class-empty">
        <span aria-hidden="true">⌁</span>
        <div><h2>等待加入班级</h2><p>请联系教师将你的账号加入班级；题单发布后即可在靶场中开始实践。</p></div>
      </section>
    </div>;
  }

  const rows = trainings.filter((item) => item.classId === joinedClass.id);
  const openTraining = rows.find((item) => item.id === openTrainingId);
  if (openTraining) {
    return <section className="training-log-detail">
      <button className="back-button" onClick={() => setOpenTrainingId("")} type="button">← 返回题单列表</button>
      <header className="training-log-detail__head">
        <div>
          <span className={`state-chip state-chip--${openTraining.status}`}>{trainingStatusLabel[openTraining.status]}</span>
          <h2>{openTraining.title}</h2>
          <p>{openTraining.description || "教师尚未填写任务说明。"}</p>
          {openTraining.learningObjective ? <p><strong>学习目标</strong> {openTraining.learningObjective}</p> : null}
          <dl className="practice-training-card__facts">
            <div><dt>开放时间</dt><dd>{formatTrainingDate(openTraining.openAt)}</dd></div>
            <div><dt>截止时间</dt><dd>{formatTrainingDate(openTraining.deadline)}</dd></div>
            <div><dt>靶场题目</dt><dd>{openTraining.challengeCount} 道</dd></div>
          </dl>
        </div>
      </header>
      <section className="panel practice-progress-summary">
        <div className="panel-title"><div><h2>我的通关进度</h2></div></div>
        <div className="training-log-rate training-log-rate--detail"><b>{openTraining.completedChallenges} / {openTraining.challengeCount}</b><small>已完成题目</small></div>
        <div className="progress-track"><i style={{ width: `${trainingProgress(openTraining)}%` }} /></div>
      </section>
      <section className="panel training-challenge-panel">
        <div className="panel-title"><div><h2>靶场题目</h2></div></div>
        <TrainingChallengeList onOpenChallenge={onOpenChallenge} trainingId={openTraining.id} active={openTraining.status === "active"} />
      </section>
    </section>;
  }

  const deadline = (item: TrainingSummary) => item.deadline ? Date.parse(item.deadline) : Infinity;
  rows.sort((a, b) => deadline(a) - deadline(b));
  const totalChallenges = rows.reduce((total, training) => total + training.challengeCount, 0);
  const currentTraining = rows.find((item) => item.status === "active" && item.completedChallenges < item.challengeCount);
  const others = rows.filter((item) => item !== currentTraining);

  return <div className="my-class-page">
    <header className="my-class-page__header">
      <div>
        <h1>{joinedClass.name}</h1>
        <p>{joinedClass.description || "跟随教师题单，在真实场景中建立安全实践能力。"}</p>
      </div>
    </header>

    <section aria-label="班级信息" className="my-class-info">
      <div className="my-class-info__heading">
        <h2>班级信息</h2>
        <p>班级训练概览</p>
      </div>
      <dl className="my-class-info__stats">
        <div><dt>班级人数</dt><dd>{joinedClass.memberCount}<small>人</small></dd></div>
        <div><dt>训练题单</dt><dd>{rows.length}<small>个</small></dd></div>
        <div><dt>训练题目</dt><dd>{totalChallenges}<small>道</small></dd></div>
      </dl>
    </section>

    {currentTraining ? <section className="my-class-continue">
      <div className="my-class-continue__info">
        <p className="my-class-continue__label">当前学习</p>
        <h2>{currentTraining.title}</h2>
        <p className="my-class-continue__meta">{currentTraining.description || `包含 ${currentTraining.challengeCount} 道靶场题，完成后可查看个人通关进度。`}</p>
      </div>
      <div className="my-class-continue__side">
        <span className="my-class-continue__progress">{currentTraining.completedChallenges}/{currentTraining.challengeCount}</span>
        <button className="my-class-continue__action" onClick={() => setOpenTrainingId(currentTraining.id)} type="button">继续训练 <span aria-hidden="true">→</span></button>
      </div>
    </section> : null}

    {others.length ? <section className="my-class-section" aria-label="训练题单">
      <div className="my-class-section__head"><h2>{currentTraining ? "其他题单" : "训练题单"}</h2></div>
      <div className="my-class-grid">
        {others.map((item) => (
          <button className="my-class-card" key={item.id} onClick={() => setOpenTrainingId(item.id)} type="button">
            <span className={`state-chip state-chip--${item.status}`}>{trainingStatusLabel[item.status]}</span>
            <strong className="my-class-card__name">{item.title}</strong>
            <span className="my-class-card__meta">{item.status === "upcoming"
              ? `${formatTrainingDate(item.openAt)} 开放`
              : item.deadline ? `${formatTrainingDate(item.deadline)} 截止` : "无截止时间"}</span>
            <span className="my-class-card__bar"><i style={{ width: `${trainingProgress(item)}%` }} /></span>
            <span className="my-class-card__foot">
              <small>{item.challengeCount ? `已完成 ${item.completedChallenges} / ${item.challengeCount} 道` : "等待教师添加题目"}</small>
              <em>查看题单 →</em>
            </span>
          </button>
        ))}
      </div>
    </section> : null}
    {!rows.length ? <p className="my-class-section__empty">本班暂未发布题单，可以先到自由练习选题。</p> : null}
  </div>;
}
