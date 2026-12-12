"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";

import { ApiError, apiFetch } from "@/lib/api/client";
import type { CurrentUser } from "@/types/auth";
import type { ClassSummary, ItemResponse, TrainingSummary } from "@/types/platform";

export function TeacherProfile() {
  const router = useRouter();
  const [user, setUser] = useState<CurrentUser | null>(null);
  const [classes, setClasses] = useState<ClassSummary[]>([]);
  const [trainings, setTrainings] = useState<TrainingSummary[]>([]);
  const [loadError, setLoadError] = useState("");

  useEffect(() => {
    let active = true;
    Promise.all([
      apiFetch<CurrentUser>("auth/me"),
      apiFetch<ItemResponse<ClassSummary>>("classes"),
      apiFetch<ItemResponse<TrainingSummary>>("trainings"),
    ])
      .then(([current, classData, trainingData]) => {
        if (!active) return;
        if (current.role !== "teacher") {
          router.replace(`/${current.role}`);
          return;
        }
        setUser(current);
        setClasses(classData.items ?? []);
        setTrainings(trainingData.items ?? []);
      })
      .catch((error: unknown) => { if (active) setLoadError(error instanceof ApiError ? error.message : "教师信息加载失败"); });
    return () => { active = false; };
  }, [router]);

  const activeClasses = classes.filter((item) => !item.archived);
  const studentCount = classes.reduce((sum, item) => sum + item.memberCount, 0);

  return (
    <div className="profile-view">
      <header className="profile-view__header">
        <div>
          <p className="profile-view__eyebrow">ACCOUNT / PROFILE</p>
          <h1>个人信息</h1>
          <p className="profile-view__intro">查看账号身份资料与班级教学的整体情况。</p>
        </div>
      </header>

      <section className="profile-view__identity" aria-labelledby="identity-title">
        <div className="profile-view__identity-main">
          <span className="profile-view__avatar" aria-hidden="true">{user?.username.slice(0, 1).toUpperCase() || "·"}</span>
          <div>
            <p className="profile-view__section-label">身份资料</p>
            <h2 id="identity-title">{user?.username || "正在加载资料…"}</h2>
            {user ? <div className="profile-view__badges"><span className="role-pill role-pill--teacher">教师</span></div> : null}
          </div>
        </div>
        {user ? (
          <dl className="profile-view__fields">
            <div><dt>账号</dt><dd>{user.username}</dd></div>
            <div><dt>邮箱</dt><dd>{user.email}</dd></div>
            <div><dt>角色</dt><dd>教师</dd></div>
          </dl>
        ) : <p className="muted">{loadError || "正在加载资料…"}</p>}
      </section>

      <div className="profile-view__content">
        <section className="profile-view__stats" aria-label="教学概览">
          <p className="profile-view__section-label">教学概览</p>
          <div className="profile-view__stats-grid">
            <div><strong>{activeClasses.length}</strong><span>授课班级</span></div>
            <div><strong>{studentCount}</strong><span>覆盖学生</span></div>
            <div><strong>{trainings.length}</strong><span>创建题单</span></div>
            <div><strong>{classes.length - activeClasses.length}</strong><span>已归档班级</span></div>
          </div>
        </section>

        <section className="profile-view__records" aria-label="班级概览">
          <div className="profile-view__records-head">
            <p className="profile-view__section-label">班级概览</p>
            {classes.length > 0 ? <small>共 {classes.length} 个班级</small> : null}
          </div>
          <div className="profile-view__record-list">
            {classes.map((item) => (
              <div className="profile-view__record" key={item.id}>
                <div className="profile-view__record-main">
                  <strong>{item.name}</strong>
                  <small>{item.memberCount} 名学生 · {trainings.filter((training) => training.classId === item.id).length} 个题单</small>
                </div>
                <div className="profile-view__record-side">
                  <span className={item.archived ? "state-chip" : "state-chip state-chip--active"}>{item.archived ? "已归档" : "教学中"}</span>
                </div>
              </div>
            ))}
            {classes.length === 0 ? <p className="muted">创建班级后，这里会显示你的授课情况。</p> : null}
          </div>
        </section>
      </div>
    </div>
  );
}
