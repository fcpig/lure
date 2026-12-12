"use client";

import { useEffect, useMemo, useState } from "react";

import { categoryLabel, challengeTypeLabel, difficultyLabel } from "@/components/challenge/labels";
import styles from "@/components/challenge/student-challenge.module.css";
import { StudentStandalonePractice, type PracticeMode } from "@/components/challenge/student-standalone-practice";
import { ApiError, apiFetch } from "@/lib/api/client";
import type { ChallengeSummary, ItemResponse, TrainingChallengeView } from "@/types/platform";

type ModePickerChallenge = Pick<ChallengeSummary, "title" | "category" | "type" | "difficulty">;
type PracticeSelection = { challengeId: string; mode: PracticeMode };
type Notice = { text: string; tone: "info" | "error" };

const difficultyClass: Record<ChallengeSummary["difficulty"], string> = {
  easy: styles.easy,
  medium: styles.medium,
  hard: styles.hard,
};

function errorText(error: unknown) {
  return error instanceof ApiError ? error.message : "操作失败，请稍后重试";
}

function categoryInitial(category: string) {
  return category.trim().charAt(0).toUpperCase() || "题";
}

/** 学生端题库：选择模式后，两种模式进入同一套题目页。 */
export function StudentChallengeBank({
  trainingChallenge,
  onTrainingPracticeBack,
  onTrainingProgressChanged,
}: {
  trainingChallenge?: TrainingChallengeView;
  onTrainingPracticeBack?: () => void;
  onTrainingProgressChanged?: () => void;
}) {
  const [challenges, setChallenges] = useState<ChallengeSummary[]>([]);
  const [notice, setNotice] = useState<Notice | null>(null);
  const [practice, setPractice] = useState<PracticeSelection | null>(null);
  const [trainingMode, setTrainingMode] = useState<PracticeMode | null>(null);
  const [modePickerFor, setModePickerFor] = useState<ChallengeSummary | null>(null);
  const [filterText, setFilterText] = useState("");
  const [filterCategory, setFilterCategory] = useState("");
  const [filterDifficulty, setFilterDifficulty] = useState("");
  const [filterType, setFilterType] = useState("");

  useEffect(() => {
    if (trainingChallenge) return;
    let active = true;
    apiFetch<ItemResponse<ChallengeSummary>>("challenges")
      .then(({ items }) => {
        if (!active) return;
        setChallenges(items);
        setNotice(null);
      })
      .catch((error: unknown) => {
        if (!active) return;
        setChallenges([]);
        setNotice({ text: errorText(error), tone: "error" });
      });
    return () => {
      active = false;
    };
  }, [trainingChallenge]);

  const categories = useMemo(
    () => Array.from(new Set(challenges.map((item) => item.category))).sort((a, b) => a.localeCompare(b, "zh-CN")),
    [challenges],
  );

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

  if (trainingChallenge) {
    if (!trainingMode) {
      return (
        <PracticeModePicker
          challenge={trainingChallenge}
          onClose={onTrainingPracticeBack ?? (() => undefined)}
          onPick={setTrainingMode}
        />
      );
    }

    return (
      <StudentStandalonePractice
        key={`training-${trainingChallenge.id}-${trainingMode}`}
        initialMode={trainingMode}
        onBack={onTrainingPracticeBack ?? (() => undefined)}
        onProgressChanged={onTrainingProgressChanged}
        trainingChallenge={trainingChallenge}
      />
    );
  }

  if (practice) {
    return (
      <StudentStandalonePractice
        key={`${practice.challengeId}-${practice.mode}`}
        challengeId={practice.challengeId}
        initialMode={practice.mode}
        onBack={() => setPractice(null)}
      />
    );
  }

  function resetFilters() {
    setFilterText("");
    setFilterCategory("");
    setFilterDifficulty("");
    setFilterType("");
  }

  function enterPractice(mode: PracticeMode) {
    if (!modePickerFor) return;
    setPractice({ challengeId: modePickerFor.id, mode });
    setModePickerFor(null);
  }

  return (
    <>
      {notice ? (
        <p className={`${styles.notice}${notice.tone === "error" ? ` ${styles.noticeError}` : ""}`} role={notice.tone === "error" ? "alert" : "status"}>
          {notice.text}
        </p>
      ) : null}

      <section className={styles.bank}>
        <header className={styles.bankHeader}>
          <div>
            <h1>题库</h1>
            <p>选择题目后，可独立完成，也可使用不透露答案的引导模式。</p>
          </div>
          <span className={styles.bankCount}>{filteredChallenges.length} 道题目</span>
        </header>

        <div className={styles.filters}>
          <input
            aria-label="搜索题目"
            className={styles.filterControl}
            onChange={(event) => setFilterText(event.target.value)}
            placeholder="搜索标题或分类"
            value={filterText}
          />
          <select aria-label="筛选分类" className={styles.filterControl} onChange={(event) => setFilterCategory(event.target.value)} value={filterCategory}>
            <option value="">全部分类</option>
            {categories.map((category) => <option key={category} value={category}>{categoryLabel(category)}</option>)}
          </select>
          <select aria-label="筛选难度" className={styles.filterControl} onChange={(event) => setFilterDifficulty(event.target.value)} value={filterDifficulty}>
            <option value="">全部难度</option>
            {Object.entries(difficultyLabel).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>
          <select aria-label="筛选类型" className={styles.filterControl} onChange={(event) => setFilterType(event.target.value)} value={filterType}>
            <option value="">全部类型</option>
            {Object.entries(challengeTypeLabel).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>
        </div>

        <div className={styles.challengeList}>
          {filteredChallenges.map((item) => (
            <button className={styles.challengeRow} key={item.id} onClick={() => setModePickerFor(item)} type="button">
              <span aria-hidden="true" className={styles.categoryMark}>{categoryInitial(item.category)}</span>
              <span className={styles.challengeMain}>
                <strong>{item.title}</strong>
                <small>{categoryLabel(item.category)}</small>
              </span>
              <span className={styles.challengeMeta}>
                <span className={styles.chip}>{categoryLabel(item.category)}</span>
                <span className={`${styles.chip} ${difficultyClass[item.difficulty]}`}>{difficultyLabel[item.difficulty]}</span>
                <span className={styles.rowAction}>选择模式 →</span>
              </span>
            </button>
          ))}
          {challenges.length === 0 ? (
            <p className={styles.emptyState}>题库暂时没有题目。</p>
          ) : filteredChallenges.length === 0 ? (
            <div className={styles.emptyState}>
              <p>没有符合筛选条件的题目。</p>
              <button className={styles.quietButton} onClick={resetFilters} type="button">清除筛选</button>
            </div>
          ) : null}
        </div>
      </section>

      {modePickerFor ? (
        <PracticeModePicker challenge={modePickerFor} onClose={() => setModePickerFor(null)} onPick={enterPractice} />
      ) : null}
    </>
  );
}

function PracticeModePicker({
  challenge,
  onPick,
  onClose,
}: {
  challenge: ModePickerChallenge;
  onPick: (mode: PracticeMode) => void;
  onClose: () => void;
}) {
  return (
    <div
      aria-labelledby="practice-mode-title"
      aria-modal="true"
      className={styles.modeBackdrop}
      onClick={onClose}
      role="dialog"
    >
      <div className={styles.modeDialog} onClick={(event) => event.stopPropagation()}>
        <header className={styles.modeDialogHeader}>
          <h2 id="practice-mode-title">{challenge.title}</h2>
          <p>{categoryLabel(challenge.category)} · {difficultyLabel[challenge.difficulty]}</p>
        </header>

        <div className={styles.modeOptions}>
          <button className={styles.modeOption} onClick={() => onPick("solve")} type="button">
            <span aria-hidden="true" className={styles.modeIcon}>
              <svg fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.8" viewBox="0 0 24 24">
                <path d="M13 21h8" />
                <path d="M21.2 6.8a1 1 0 0 0-4-4L3.8 16.2a2 2 0 0 0-.5.8L2 21.4a.5.5 0 0 0 .6.6L7 20.7a2 2 0 0 0 .8-.5Z" />
              </svg>
            </span>
            <span className={styles.modeCopy}>
              <strong>自主解题</strong>
              <small>独立分析并提交最终 Flag，AI 不提供解题思路或提示。</small>
            </span>
            <span aria-hidden="true" className={styles.modeArrow}>→</span>
          </button>

          <button className={styles.modeOption} onClick={() => onPick("guide")} type="button">
            <span aria-hidden="true" className={`${styles.modeIcon} ${styles.guideIcon}`}>
              <svg fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.8" viewBox="0 0 24 24">
                <path d="M8 9h8M8 13h5" />
                <path d="M18 18.5a8 8 0 1 0-3.5 2.1L21 22Z" />
              </svg>
            </span>
            <span className={styles.modeCopy}>
              <strong>引导做题</strong>
              <small>通过桌面 Lure 助手获得分步引导，但不会直接透露答案。</small>
            </span>
            <span aria-hidden="true" className={styles.modeArrow}>→</span>
          </button>
        </div>

        <footer className={styles.modeDialogFooter}>
          <p>两种模式使用同一题目与判题结果。</p>
          <button className={styles.quietButton} onClick={onClose} type="button">取消</button>
        </footer>
      </div>
    </div>
  );
}
