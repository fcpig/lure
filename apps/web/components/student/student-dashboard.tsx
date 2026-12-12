"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { useSearchParams } from "next/navigation";

import { LazyAIChatPage } from "@/components/ai-chat/lazy-ai-chat-page";
import { StudentNotifications } from "@/components/notifications/student-notifications";
import { StudentChallengeBank } from "@/components/challenge/student-challenge-bank";
import { StudentClasses } from "@/components/student/student-classes";
import { StudentLearning } from "@/components/student/student-learning";
import { StudentProfile } from "@/components/student/student-profile";
import { StudentShell, type StudentSection } from "@/components/student/student-shell";
import { StudentSubjectMap } from "@/components/student/student-subject-map";
import { ApiError, apiFetch } from "@/lib/api/client";
import type { ClassSummary, ItemResponse, TrainingChallengeView, TrainingSummary } from "@/types/platform";

function visibleOnly(items: TrainingSummary[]) {
  return items.filter((item) => item.status !== "archived" && item.status !== "draft");
}

function sectionFromQuery(value: string | null): StudentSection {
  return value === "classes" || value === "subjects" || value === "bank" || value === "learning" || value === "notifications" || value === "profile" || value === "ai" ? value : "classes";
}

export function StudentDashboard() {
  const searchParams = useSearchParams();
  const [classes, setClasses] = useState<ClassSummary[]>([]);
  const [trainings, setTrainings] = useState<TrainingSummary[]>([]);
  const [message, setMessage] = useState("正在加载学习空间…");
  const [activeView, setActiveView] = useState<StudentSection>(() => sectionFromQuery(searchParams.get("section")));
  const [openTrainingId, setOpenTrainingId] = useState("");
  const [trainingChallenge, setTrainingChallenge] = useState<TrainingChallengeView | null>(null);

  const openTrainingChallenge = useCallback((challenge: TrainingChallengeView) => {
    setMessage("");
    setOpenTrainingId(challenge.trainingId);
    setTrainingChallenge(challenge);
    setActiveView("bank");
  }, []);

  const openRecommendedChallenge = useCallback(async (trainingId: string, trainingChallengeId: string) => {
    try {
      const { items } = await apiFetch<ItemResponse<TrainingChallengeView>>(`trainings/${trainingId}/challenges`);
      const challenge = items.find((item) => item.id === trainingChallengeId);
      if (!challenge) {
        setMessage("该练习目前不可用，请返回班级任务查看。");
        return;
      }
      openTrainingChallenge(challenge);
    } catch (error) {
      setMessage(error instanceof ApiError ? error.message : "无法打开该练习，请稍后重试");
    }
  }, [openTrainingChallenge]);

  const returnToTraining = useCallback(() => {
    setActiveView("classes");
    setTrainingChallenge(null);
  }, []);

  const reloadTrainings = useCallback(() => {
    apiFetch<ItemResponse<TrainingSummary>>("trainings")
      .then((data) => setTrainings(data.items))
      .catch(() => { /* 保留当前可用数据 */ });
  }, []);

  useEffect(() => {
    let active = true;
    Promise.all([
      apiFetch<ItemResponse<ClassSummary>>("classes"),
      apiFetch<ItemResponse<TrainingSummary>>("trainings"),
    ]).then(([classData, trainingData]) => {
      if (!active) return;
      setClasses(classData.items);
      setTrainings(trainingData.items);
      setMessage("");
    }).catch((error: unknown) => {
      if (active) setMessage(error instanceof ApiError ? error.message : "学习空间加载失败");
    });
    return () => { active = false; };
  }, []);

  useEffect(() => {
    const trainingId = searchParams.get("trainingId");
    const challengeId = searchParams.get("challengeId");
    if (!trainingId || !challengeId) return;
    const controller = new AbortController();
    apiFetch<ItemResponse<TrainingChallengeView>>(`trainings/${encodeURIComponent(trainingId)}/challenges`, { signal: controller.signal })
      .then(({ items }) => {
        if (controller.signal.aborted) return;
        const challenge = items.find((item) => item.id === challengeId);
        if (challenge) openTrainingChallenge(challenge);
        else setMessage("练习已不可用，请返回我的班级。");
      })
      .catch(() => { if (!controller.signal.aborted) setMessage("无法打开练习，请返回我的班级。"); });
    return () => controller.abort();
  }, [openTrainingChallenge, searchParams]);

  const activeClasses = useMemo(() => classes.filter((item) => !item.archived), [classes]);
  const visibleTrainings = useMemo(() => visibleOnly(trainings), [trainings]);

  return (
    <StudentShell activeSection={activeView} onSectionChange={(section) => { setMessage(""); setOpenTrainingId(""); setTrainingChallenge(null); setActiveView(section); }}>
      {message ? <p className="notice">{message}</p> : null}
      <div className={activeView === "ai" ? "workspace-region workspace-region--ai" : "workspace-region"} key={activeView}>
        {activeView === "classes" ? (
          <StudentClasses classes={activeClasses} onOpenChallenge={openTrainingChallenge} trainings={visibleTrainings}
            openTrainingId={openTrainingId} setOpenTrainingId={setOpenTrainingId} />
        ) : null}
        {activeView === "bank" ? <StudentChallengeBank onTrainingPracticeBack={returnToTraining} onTrainingProgressChanged={reloadTrainings} trainingChallenge={trainingChallenge ?? undefined} /> : null}
        {activeView === "learning" ? <StudentLearning onOpenChallenge={openRecommendedChallenge} /> : null}
        {activeView === "subjects" ? <StudentSubjectMap /> : null}
        {activeView === "notifications" ? <StudentNotifications /> : null}
        {activeView === "profile" ? <StudentProfile classes={activeClasses} trainings={visibleTrainings} /> : null}
        {activeView === "ai" ? <LazyAIChatPage audience="student" /> : null}
      </div>
    </StudentShell>
  );
}
