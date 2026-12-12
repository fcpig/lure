"use client";

import { useCallback, useEffect, useMemo, useState } from "react";

import { ApiError, apiFetch } from "@/lib/api/client";
import { trainingStatusLabel } from "@/lib/training-presentation";
import type { ClassAnalytics, ClassSummary, ItemResponse, SmartClassAnalytics } from "@/types/platform";

function percent(value: number) { return `${Math.round(value * 100)}%`; }
function analyticsStatusLabel(status: string) { return status === "published" ? "已发布" : trainingStatusLabel[status as keyof typeof trainingStatusLabel] ?? status; }

export function PracticeProgressDashboard() {
  const [classes, setClasses] = useState<ClassSummary[]>([]);
  const [classId, setClassId] = useState("");
  const [data, setData] = useState<SmartClassAnalytics | null>(null);
  const [summary, setSummary] = useState<ClassAnalytics | null>(null);
  const [message, setMessage] = useState("正在读取靶场训练进度…");

  const loadProgress = useCallback(async (selectedClassId: string) => {
    if (!selectedClassId) { setData(null); setSummary(null); return; }
    setMessage("正在更新训练进度…");
    try {
      const [analytics, classSummary] = await Promise.all([
        apiFetch<SmartClassAnalytics>(`classes/${selectedClassId}/smart-analytics`),
        apiFetch<ClassAnalytics>(`classes/${selectedClassId}/analytics`),
      ]);
      setData(analytics);
      setSummary(classSummary);
      setMessage("");
    } catch (error) {
      setMessage(error instanceof ApiError ? error.message : "训练进度加载失败");
    }
  }, []);

  useEffect(() => {
    let active = true;
    apiFetch<ItemResponse<ClassSummary>>("classes").then(({ items }) => {
      if (!active) return;
      setClasses(items);
      const firstId = items[0]?.id ?? "";
      setClassId(firstId);
      if (firstId) void loadProgress(firstId);
      else setMessage("请先创建班级并发布靶场题单。 ");
    }).catch(() => { if (active) setMessage("班级列表加载失败"); });
    return () => { active = false; };
  }, [loadProgress]);

  const currentClass = useMemo(() => classes.find((item) => item.id === classId), [classId, classes]);

  return (
    <section className="practice-progress-page">
      <header className="practice-progress-hero">
        <div><p className="eyebrow">实践跟进</p><h1>训练进度</h1><p>查看班级题单完成情况与学生通关表现。</p></div>
        <label className="smart-class-select"><span>选择班级</span><select onChange={(event) => { setClassId(event.target.value); void loadProgress(event.target.value); }} value={classId}>{classes.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}</select></label>
      </header>
      {message ? <p className="notice" role="status">{message}</p> : null}
      {data ? <>
        <div className="practice-progress-metrics" aria-label={`${currentClass?.name ?? "班级"}靶场训练概览`}>
          <div><span>参与学生</span><strong>{data.memberCount}</strong><small>名</small></div>
          <div><span>有效通关</span><strong>{data.solvedCount}</strong><small>次</small></div>
          <div><span>整体完成率</span><strong>{percent(data.completionRate)}</strong><small>按已发布题单</small></div>
          <div><span>错误提交</span><strong>{data.wrongSubmissions}</strong><small>次</small></div>
        </div>

        <div className="practice-progress-content">
          <section className="panel practice-task-progress">
            <div className="panel-title"><div><h2>题单进度</h2><p>已发布的靶场实践任务</p></div></div>
            <div className="practice-task-progress__list">
              {(summary?.trainings ?? []).filter((training) => training.status === "published").map((training) => <article key={training.id}><div><strong>{training.title}</strong><small>{training.challengeCount} 道题目 · {analyticsStatusLabel(training.status)}</small></div><em>{training.solvedCount} / {training.expectedCompletions}</em></article>)}
              {(summary?.trainings ?? []).some((training) => training.status === "published") ? null : <p className="muted">当前班级还没有已发布的题单。</p>}
            </div>
          </section>

          <section className="panel practice-student-progress">
            <div className="panel-title"><div><h2>学生进度</h2><p>按完成题数和错误提交查看表现</p></div><strong>{data.students.length} 人</strong></div>
            <div className="practice-student-progress__list">
              {data.students.map((student) => <article key={student.id}><span className="avatar">{student.username.slice(0, 1).toUpperCase()}</span><div><strong>{student.username}</strong><small>{student.solvedCount} 道完成 · {student.wrongSubmissions} 次错误</small></div></article>)}
              {data.students.length === 0 ? <p className="muted">学生加入班级后，会在这里显示训练进度。</p> : null}
            </div>
          </section>
        </div>
      </> : null}
    </section>
  );
}
