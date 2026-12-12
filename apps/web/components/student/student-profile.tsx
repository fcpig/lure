"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";

import { ApiError, apiFetch } from "@/lib/api/client";
import type { CurrentUser } from "@/types/auth";
import type { ClassSummary, TrainingSummary } from "@/types/platform";

const roleLabel: Record<CurrentUser["role"], string> = {
  student: "学生",
  teacher: "教师",
  admin: "管理员",
};

const trainingStatusLabel: Partial<Record<TrainingSummary["status"], string>> = {
  upcoming: "未开始",
  active: "进行中",
  closed: "已结束",
};

export function StudentProfile({ classes, trainings }: { classes: ClassSummary[]; trainings: TrainingSummary[] }) {
  const router = useRouter();
  const [user, setUser] = useState<CurrentUser | null>(null);
  const [loadError, setLoadError] = useState("");

  useEffect(() => {
    let active = true;
    apiFetch<CurrentUser>("auth/me")
      .then((current) => {
        if (!active) return;
        if (current.role !== "student") {
          router.replace(`/${current.role}`);
          return;
        }
        setUser(current);
      })
      .catch((error: unknown) => { if (active) setLoadError(error instanceof ApiError ? error.message : "资料加载失败"); });
    return () => { active = false; };
  }, [router]);

  const completed = trainings.reduce((sum, item) => sum + item.completedChallenges, 0);
  const totals = trainings.reduce((sum, item) => sum + item.challengeCount, 0);

  return (
    <div className="profile-view">
      <header className="profile-view__header">
        <div>
          <p className="profile-view__eyebrow">ACCOUNT / PROFILE</p>
          <h1>个人信息</h1>
          <p className="profile-view__intro">查看账号身份资料与靶场学习的整体进展。</p>
        </div>
      </header>

      <section className="profile-view__identity" aria-labelledby="identity-title">
        <div className="profile-view__identity-main">
          <span className="profile-view__avatar" aria-hidden="true">{user?.username.slice(0, 1).toUpperCase() || "·"}</span>
          <div>
            <p className="profile-view__section-label">身份资料</p>
            <h2 id="identity-title">{user?.username || "正在加载资料…"}</h2>
            {user ? <div className="profile-view__badges"><span className="role-pill role-pill--student">{roleLabel[user.role]}</span></div> : null}
          </div>
        </div>
        {user ? (
          <dl className="profile-view__fields">
            <div><dt>账号</dt><dd>{user.username}</dd></div>
            <div><dt>邮箱</dt><dd>{user.email}</dd></div>
            <div><dt>角色</dt><dd>{roleLabel[user.role]}</dd></div>
          </dl>
        ) : <p className="muted">{loadError || "正在加载资料…"}</p>}
      </section>

      <div className="profile-view__content">
        <section className="profile-view__stats" aria-label="学习概览">
          <p className="profile-view__section-label">学习概览</p>
          <div className="profile-view__stats-grid">
            <div><strong>{classes.length}</strong><span>参与班级</span></div>
            <div><strong>{trainings.length}</strong><span>参与训练</span></div>
            <div><strong>{completed}</strong><span>完成题目</span></div>
            <div><strong>{totals > 0 ? `${Math.round((completed / totals) * 100)}%` : "—"}</strong><span>总体完成率</span></div>
          </div>
        </section>

        <section className="profile-view__records" aria-label="训练进度">
          <div className="profile-view__records-head">
            <p className="profile-view__section-label">训练进度</p>
            {trainings.length > 0 ? <small>共 {trainings.length} 个题单</small> : null}
          </div>
          <div className="profile-view__record-list">
            {trainings.map((item) => {
              const percent = item.challengeCount > 0 ? Math.round((item.completedChallenges / item.challengeCount) * 100) : 0;
              return (
                <div className="profile-view__record" key={item.id}>
                  <div className="profile-view__record-main">
                    <strong>{item.title}</strong>
                    <small>{item.className}</small>
                  </div>
                  <div className="profile-view__record-side">
                    {trainingStatusLabel[item.status] ? <span className={`state-chip state-chip--${item.status === "active" ? "active" : "upcoming"}`}>{trainingStatusLabel[item.status]}</span> : null}
                    <span className="profile-view__progress-label">{item.completedChallenges}/{item.challengeCount}</span>
                    <div className="profile-view__progress"><i style={{ width: `${percent}%` }} /></div>
                  </div>
                </div>
              );
            })}
            {trainings.length === 0 ? <p className="muted">加入班级并开始训练后，这里会显示你的训练进度。</p> : null}
          </div>
        </section>
      </div>
    </div>
  );
}
