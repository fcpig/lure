"use client";

import { FormEvent, useEffect, useRef, useState } from "react";

import { difficultyLabel } from "@/components/challenge/labels";
import styles from "@/components/challenge/student-challenge.module.css";
import { ApiError, apiBeacon, apiFetch, arenaEntryHref } from "@/lib/api/client";
import { DESKTOP_ASSISTANT_DOWNLOAD_URL, hideDesktopLureAssistant, openDesktopLureAssistant } from "@/lib/desktop-lure-assistant";
import { arenaFailureText } from "@/lib/arena-errors";
import { FLAG_FORMAT_MESSAGE, isValidFlagFormat } from "@/lib/flag-format";
import type { ArenaInstanceView, ChallengeDetail, ChallengeRevision, SubmissionResponse, TrainingChallengeView } from "@/types/platform";

export type PracticeMode = "solve" | "guide";

const modeLabel: Record<PracticeMode, string> = {
  solve: "自主解题",
  guide: "引导做题",
};

const difficultyClass: Record<ChallengeRevision["difficulty"], string> = {
  easy: styles.easy,
  medium: styles.medium,
  hard: styles.hard,
};

type FeedbackKind = SubmissionResponse["result"];
type PracticeRevision = Pick<ChallengeRevision, "id" | "title" | "description" | "difficulty" | "type" | "accessUrl">;

function errorText(error: unknown) {
  return error instanceof ApiError ? error.message : "操作失败，请稍后重试";
}

function feedbackText(feedback: FeedbackKind) {
  if (feedback === "correct") return "最终 Flag 正确";
  if (feedback === "wrong") return "最终 Flag 不正确，请检查后重试";
  if (feedback === "rate_limited") return "提交过于频繁，请稍后重试";
  return "本题已经完成";
}

function formatRemaining(seconds: number) {
  const safeSeconds = Math.max(0, seconds);
  const hours = Math.floor(safeSeconds / 3600);
  const minutes = Math.floor((safeSeconds % 3600) / 60);
  const remainder = safeSeconds % 60;
  return [hours, minutes, remainder].map((value) => String(value).padStart(2, "0")).join(":");
}

function PassedDialog({
  title,
  profileUpdateQueued,
  inTraining,
  isTeacherTest,
  backLabel,
  onClose,
  onBack,
}: {
  title: string;
  profileUpdateQueued: boolean;
  inTraining: boolean;
  isTeacherTest: boolean;
  backLabel: string;
  onClose: () => void;
  onBack: () => void;
}) {
  const closeButtonRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    closeButtonRef.current?.focus();
    function handleKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") onClose();
    }
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [onClose]);

  return (
    <div aria-labelledby="passed-dialog-title" aria-modal="true" className={styles.passedBackdrop} role="dialog">
      <section className={styles.passedDialog}>
        <div aria-hidden="true" className={styles.passedSignal}>
          <i /><i /><span>✓</span>
        </div>
        <p className={styles.passedEyebrow}>CHALLENGE CLEARED</p>
        <h2 id="passed-dialog-title">通过！</h2>
        <p className={styles.passedTitle}>{title}</p>
        <div className={styles.passedRecord}>
          <span><strong>已解决</strong> {isTeacherTest ? "题目测试" : "题目练习"}</span>
          <span><strong>{profileUpdateQueued ? "更新中" : "已记录"}</strong> {isTeacherTest ? "测试结果" : "个性化学习记录"}</span>
        </div>
        <p className={styles.passedHint}>
          {profileUpdateQueued
            ? "本题表现与本轮 LittleLure 引导中的有效学习表达已进入画像更新队列。"
            : isTeacherTest
              ? "本次测试已确认；不会写入任何学生的答题、成绩、进度或统计数据。"
               : inTraining ? "本题已完成，班级题单进度已更新。" : "本次完成已确认，已记录为自主练习。"}
        </p>
        <div className={styles.passedActions}>
          <button className={styles.passedSecondary} onClick={onBack} type="button">{backLabel}</button>
          <button className={styles.passedPrimary} onClick={onClose} ref={closeButtonRef} type="button">留在本题</button>
        </div>
      </section>
    </div>
  );
}

/** 两种做题模式共用的题目页；引导模式仅增加桌面助手入口。 */
export function StudentStandalonePractice({
  challengeId,
  trainingChallenge,
  initialMode = "solve",
  practiceAudience = "student",
  onBack,
  onProgressChanged,
}: {
  challengeId?: string;
  trainingChallenge?: TrainingChallengeView;
  initialMode?: PracticeMode;
  practiceAudience?: "student" | "teacher";
  onBack: () => void;
  onProgressChanged?: () => void;
}) {
  const [detail, setDetail] = useState<ChallengeDetail | null>(null);
  const [solved, setSolved] = useState(trainingChallenge?.myProgress?.status === "solved");
  const [submitting, setSubmitting] = useState(false);
  const [message, setMessage] = useState<{ text: string; tone: "info" | "error" } | null>(null);
  const [flagValue, setFlagValue] = useState("");
  const [feedback, setFeedback] = useState<FeedbackKind | null>(null);
  const [passedResult, setPassedResult] = useState<SubmissionResponse | null>(null);
	const [instance, setInstance] = useState<ArenaInstanceView | null>(null);
	const [launching, setLaunching] = useState(false);
	const [destroying, setDestroying] = useState(false);
	const [entryUnlockAtMs, setEntryUnlockAtMs] = useState<number | null>(null);
  const [clockNowMs, setClockNowMs] = useState(() => Date.now());
  const [assistantLaunchFailed, setAssistantLaunchFailed] = useState(false);
  const launchRequestRef = useRef<AbortController | null>(null);
  const backLabel = trainingChallenge ? "返回题单" : "返回题库";
  const isTeacherTest = practiceAudience === "teacher";
  const expiresAtMs = instance?.expiresAt && instance.status === "running"
    ? Date.parse(instance.expiresAt)
    : null;
  const remainingSeconds = expiresAtMs === null || Number.isNaN(expiresAtMs)
    ? null
    : Math.max(0, Math.ceil((expiresAtMs - clockNowMs) / 1000));
  const entryUnlockRemainingSeconds = entryUnlockAtMs === null
    ? 0
    : Math.max(0, Math.ceil((entryUnlockAtMs - clockNowMs) / 1000));
  const entryUnlocked = entryUnlockAtMs === null || entryUnlockRemainingSeconds === 0;

  const revision: PracticeRevision | undefined = trainingChallenge
    ? {
      id: trainingChallenge.challengeRevisionId,
      title: trainingChallenge.title,
      description: trainingChallenge.description ?? "",
      difficulty: trainingChallenge.difficulty,
		type: trainingChallenge.type,
      accessUrl: trainingChallenge.accessUrl,
    }
    : detail
      ? detail.revisions.find((item) => item.id === detail.currentRevisionId) ?? detail.revisions.at(-1)
      : undefined;

  useEffect(() => {
    if (trainingChallenge || !challengeId) return;
    let active = true;
    apiFetch<ChallengeDetail>(`challenges/${challengeId}`)
      .then((data) => {
        if (active) setDetail(data);
      })
      .catch((error: unknown) => {
        if (active) setMessage({ text: errorText(error), tone: "error" });
      });
    return () => {
      active = false;
    };
  }, [challengeId, trainingChallenge]);

  useEffect(() => () => launchRequestRef.current?.abort(), []);

  useEffect(() => {
    if (expiresAtMs === null || Number.isNaN(expiresAtMs)) return;

    let expiredMessageShown = false;
    const update = () => {
      const nowMs = Date.now();
      setClockNowMs(nowMs);
      if (nowMs >= expiresAtMs && !expiredMessageShown) {
        expiredMessageShown = true;
        setMessage({ text: "题目环境已到期，请重新启动后继续。", tone: "error" });
      }
    };
    const timer = window.setInterval(update, 1000);
    return () => window.clearInterval(timer);
  }, [expiresAtMs]);

  useEffect(() => {
    if (entryUnlockAtMs === null || entryUnlockAtMs <= Date.now()) return;

    const timer = window.setInterval(() => {
      const nowMs = Date.now();
      setClockNowMs(nowMs);
      setEntryUnlockAtMs((unlockAtMs) => unlockAtMs !== null && nowMs >= unlockAtMs ? null : unlockAtMs);
    }, 250);
    return () => window.clearInterval(timer);
  }, [entryUnlockAtMs]);

  // pagehide is the last lifecycle signal browsers reliably provide before a
  // tab/window disappears. It is only a best-effort hint; the server persists
  // the deletion and its reconciler remains the final cleanup guarantee.
  useEffect(() => {
    if (!instance?.id || instance.status !== "running") return;
    const instanceId = instance.id;
    const handlePageHide = (event: PageTransitionEvent) => {
      if (!event.persisted) apiBeacon(`arena/instances/${instanceId}/release`);
    };
    window.addEventListener("pagehide", handlePageHide);
    return () => window.removeEventListener("pagehide", handlePageHide);
  }, [instance?.id, instance?.status]);

	async function launchInstance() {
		if (!revision || launching) return;
		const controller = new AbortController();
		launchRequestRef.current = controller;
		setLaunching(true);
		setMessage(null);
		try {
			const view = await apiFetch<ArenaInstanceView>(isTeacherTest ? "arena/test-instances" : "arena/instances", {
				method: "POST",
				body: JSON.stringify(trainingChallenge
          ? { trainingChallengeId: trainingChallenge.id }
          : { challengeId, revisionId: revision.id }),
				signal: controller.signal,
				timeoutMs: 55_000,
			});
			setClockNowMs(Date.now());
			setInstance(view);
			setEntryUnlockAtMs(view.entryUrl ? Date.now() + 3000 : null);
			setMessage({ text: view.entryUrl ? "题目环境已经启动。" : "题目环境正在准备，请稍后重试。", tone: "info" });
		} catch (error) {
			if (!controller.signal.aborted) setMessage({ text: arenaFailureText(error), tone: "error" });
		} finally {
			if (launchRequestRef.current === controller) {
				launchRequestRef.current = null;
				setLaunching(false);
			}
		}
	}

	async function destroyInstance() {
		if (!instance || destroying) return;
		if (!window.confirm("确认关闭当前题目环境？未提交的操作会丢失。")) return;
		setDestroying(true);
		setMessage({ text: "正在关闭题目环境，容器回收可能需要一点时间，请稍候…", tone: "info" });
		try {
			// The server keeps cleaning up even if this request is cut short, but
			// match the launch budget so slow Kubernetes teardowns are not misread
			// as timeouts while the container is still being terminated.
			await apiFetch(`arena/instances/${instance.id}`, { method: "DELETE", timeoutMs: 55_000 });
			setInstance(null);
			setEntryUnlockAtMs(null);
			setMessage({ text: "题目环境已关闭。", tone: "info" });
		} catch (error) {
			setMessage({ text: arenaFailureText(error), tone: "error" });
		} finally {
			setDestroying(false);
		}
	}

  async function leavePractice() {
    if ((instance || launching) && !window.confirm(instance ? "离开题目会同时关闭当前环境，确认继续？" : "题目环境仍在启动，离开会取消启动。确认继续？")) return;
    launchRequestRef.current?.abort();
    if (instance) {
      // Leaving must not hang on slow Kubernetes teardown; the server finishes
      // the cleanup regardless and the expiry sweeper is the final safety net.
      try { await apiFetch(`arena/instances/${instance.id}`, { method: "DELETE", timeoutMs: 10_000 }); }
      catch { /* The server expiry cleanup remains the final safety net. */ }
    }
    onBack();
  }

  async function submitFlag(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = flagValue.trim();
    if (!revision || !value || (revision.type === "dynamic_container" && instance?.status !== "running")) return;
    if (!isValidFlagFormat(value)) {
      setFeedback(null);
      setMessage({ text: FLAG_FORMAT_MESSAGE, tone: "error" });
      return;
    }

    setSubmitting(true);
    setMessage(null);

    try {
      const data = await apiFetch<SubmissionResponse>("submissions", {
        method: "POST",
        body: JSON.stringify({
          ...(trainingChallenge
            ? { trainingChallengeId: trainingChallenge.id }
            : revision.type === "dynamic_container"
              ? { instanceId: instance?.id }
              : { challengeRevisionId: revision.id }),
          flag: value,
        }),
      });

      setFlagValue("");
      setFeedback(data.result);

      if (data.result === "correct" && data.challengeSolved) {
        setSolved(true);
		setInstance(null);
		setEntryUnlockAtMs(null);
        setPassedResult(data);
        onProgressChanged?.();
        hideDesktopLureAssistant(
          trainingChallenge
            ? { trainingChallengeId: trainingChallenge.id }
            : { challengeRevisionId: revision.id },
        );
      }

      setMessage({
        text: data.result === "correct"
          ? trainingChallenge ? "本题已解决。" : "本题已解决；已记录为自主练习。"
          : data.result === "wrong"
            ? "Flag 不正确，请检查后重试。"
            : data.result === "rate_limited"
              ? "提交过于频繁，请一分钟后再试。"
              : "本题已经完成，无需重复提交。",
        tone: data.result === "correct" || data.result === "duplicate" ? "info" : "error",
      });
    } catch (error) {
      setMessage({ text: errorText(error), tone: "error" });
    } finally {
      setSubmitting(false);
    }
  }

  async function launchDesktopAssistant() {
    setAssistantLaunchFailed(false);
    const result = await openDesktopLureAssistant(
      trainingChallenge?.id ?? detail?.trainingChallengeId
        ? { trainingChallengeId: trainingChallenge?.id ?? detail?.trainingChallengeId, title: revision?.title }
        : { challengeRevisionId: revision?.id, title: revision?.title },
    );
    if (result === "unavailable") setAssistantLaunchFailed(true);
  }

  if (!revision) {
    return (
      <section className={styles.loading}>
        <div className={styles.loadingHeader}>
          <button className={styles.backButton} onClick={() => void leavePractice()} type="button">← {backLabel}</button>
        </div>
        <p role={message?.tone === "error" ? "alert" : "status"}>{message?.text ?? "正在加载题目…"}</p>
      </section>
    );
  }

  const feedbackClassName = feedback === "correct"
    ? `${styles.feedback} ${styles.feedbackCorrect}`
    : feedback === "wrong"
      ? `${styles.feedback} ${styles.feedbackWrong}`
      : styles.feedback;

  return (
    <main className={styles.practicePage} data-mode={initialMode}>
      <div className={styles.practiceToolbar}>
        <button className={styles.backButton} onClick={() => void leavePractice()} type="button">← {backLabel}</button>
        <span className={styles.modeChip}>{isTeacherTest ? "测试作答 · 不记录数据" : modeLabel[initialMode]}</span>
      </div>

      <header className={styles.practiceHeader}>
        <h1>{revision.title}</h1>
        <div className={styles.practiceMeta}>
          <span className={`${styles.statusChip} ${solved ? styles.statusPassed : styles.statusPending}`}>
            {solved ? "已通过" : "未通过"}
          </span>
          <span className={`${styles.chip} ${difficultyClass[revision.difficulty]}`}>
            {difficultyLabel[revision.difficulty]}
          </span>
        </div>
      </header>

      <div className={styles.practiceBody}>
        <section className={`${styles.practiceSection} ${styles.accessSection}`} aria-labelledby="challenge-link-label">
          <span className={styles.sectionLabel} id="challenge-link-label">开始解题</span>
          <div className={styles.actionStep}>
            <span aria-hidden="true" className={styles.stepNumber}>1</span>
            <div className={styles.actionCopy}>
              <strong>打开题目环境</strong>
              <p>{revision.type === "dynamic_container" ? (instance?.entryUrl ? "环境已就绪。请进入环境完成题目，再回到这里提交 Flag。" : "先启动你自己的题目环境；环境就绪后再进入完成题目。") : revision.accessUrl ? "在新窗口中完成题目；找到 Flag 后回到本页提交。" : "该题目暂未配置访问地址。"}</p>
              {revision.type !== "dynamic_container" && revision.accessUrl ? <code className={styles.accessAddress}>{revision.accessUrl}</code> : null}
            </div>
			<div className={styles.accessActions}>
			  {remainingSeconds !== null ? (
			    <div className={`${styles.countdown} ${remainingSeconds <= 180 ? styles.countdownUrgent : remainingSeconds <= 600 ? styles.countdownWarning : ""}`} role="status">
			      <span>剩余时间</span>
			      <time dateTime={instance?.expiresAt} aria-label={`题目环境剩余 ${formatRemaining(remainingSeconds)}`}>{formatRemaining(remainingSeconds)}</time>
			    </div>
			  ) : null}
              {revision.type === "dynamic_container" && instance?.entryUrl && !entryUnlocked ? (
                <span aria-live="polite" className={`${styles.openLink} ${styles.openLinkDisabled}`}>
                  环境稳定中（{entryUnlockRemainingSeconds} 秒后进入）
                </span>
              ) : revision.type === "dynamic_container" && instance?.entryUrl ? (
                destroying ? (
                  <span aria-live="polite" className={`${styles.openLink} ${styles.openLinkDisabled}`}>正在关闭环境…</span>
                ) : (
                  <>
                    <a className={styles.openLink} href={arenaEntryHref(instance.entryUrl)} rel="noreferrer" target="_blank">进入题目环境 <span aria-hidden="true">↗</span></a>
                    <button className={styles.closeEnvironmentButton} onClick={() => void destroyInstance()} type="button">关闭环境</button>
                  </>
                )
              ) : revision.type === "dynamic_container" ? (
                <button className={styles.openLink} disabled={launching || solved} onClick={() => void launchInstance()} type="button">{launching ? "正在启动环境…" : solved ? "题目已完成" : "启动题目环境"}</button>
              ) : revision.accessUrl ? (
                <a className={styles.openLink} href={revision.accessUrl} rel="noreferrer" target="_blank">打开题目链接 <span aria-hidden="true">↗</span></a>
              ) : (
                <span aria-disabled="true" className={`${styles.openLink} ${styles.openLinkDisabled}`}>暂无题目链接</span>
              )}
            </div>
          </div>
        </section>

        {initialMode === "guide" ? (
          <section className={styles.practiceSection} aria-label="Lure 引导助手">
            <div className={styles.assistantRow}>
              <div className={styles.assistantCopy}>
                <strong>桌面 Lure 助手</strong>
                <p>打开后自动载入本题，由 LittleLure 一步一步陪你验证。</p>
                {assistantLaunchFailed ? (
                  <p className={styles.assistantDownloadPrompt} role="alert">
                    未能打开 LittleLure。请先{DESKTOP_ASSISTANT_DOWNLOAD_URL ? <a href={DESKTOP_ASSISTANT_DOWNLOAD_URL}>下载桌面助手</a> : "联系管理员获取桌面助手"}，安装后再试。
                  </p>
                ) : null}
              </div>
              <button className={styles.assistantButton} onClick={() => void launchDesktopAssistant()} type="button">
                打开并开始本题引导
              </button>
            </div>
          </section>
        ) : null}

        <section className={`${styles.practiceSection} ${styles.flagSection}`} aria-labelledby="challenge-flag-label">
          <div className={styles.flagHeading}>
            <span aria-hidden="true" className={styles.stepNumber}>2</span>
            <div>
              <label className={styles.flagLabel} htmlFor="challenge-final-flag" id="challenge-flag-label">提交最终 Flag</label>
              <p>在题目环境中找到 Flag 后，粘贴到这里并提交验证。</p>
            </div>
          </div>
          <form className={styles.flagForm} onSubmit={(event) => void submitFlag(event)}>
            <input
              aria-label="最终 Flag"
              autoComplete="off"
              className={styles.flagInput}
              disabled={submitting || solved || remainingSeconds === 0 || (revision.type === "dynamic_container" && instance?.status !== "running")}
              id="challenge-final-flag"
              maxLength={255}
              onChange={(event) => setFlagValue(event.target.value)}
              placeholder={remainingSeconds === 0 ? "题目环境已到期" : revision.type === "dynamic_container" && instance?.status !== "running" ? "请先启动题目环境" : "flag{...}"}
              spellCheck={false}
              value={flagValue}
            />
            <button className={styles.primaryButton} disabled={submitting || solved || remainingSeconds === 0 || !flagValue.trim() || (revision.type === "dynamic_container" && instance?.status !== "running")} type="submit">
              {submitting ? "提交中…" : solved ? "已通过" : "提交最终 Flag"}
            </button>
            {feedback ? <span className={feedbackClassName}>{feedbackText(feedback)}</span> : null}
          </form>
        </section>
      </div>

      {message ? (
        <p
          className={`${styles.notice} ${styles.practiceNotice}${message.tone === "error" ? ` ${styles.noticeError}` : ""}`}
          role={message.tone === "error" ? "alert" : "status"}
        >
          {message.text}
        </p>
      ) : null}
      {passedResult ? (
        <PassedDialog
          backLabel={backLabel}
          onBack={() => void leavePractice()}
          onClose={() => setPassedResult(null)}
          profileUpdateQueued={passedResult.profileUpdateQueued}
          inTraining={Boolean(trainingChallenge)}
          isTeacherTest={isTeacherTest}
          title={revision.title}
        />
      ) : null}
    </main>
  );
}
