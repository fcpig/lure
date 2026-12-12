"use client";

import { useCallback, useEffect, useMemo, useState } from "react";

import { categoryLabel, challengeTypeLabel, difficultyLabel } from "@/components/challenge/labels";
import { ApiError, apiFetch } from "@/lib/api/client";
import { subjectSlugs, subjectTitles } from "@/lib/student-subjects";
import type { ChallengeSummary, ItemResponse, TrainingChallengeView } from "@/types/platform";

function errorText(error: unknown) { return error instanceof ApiError ? error.message : "操作失败，请稍后重试"; }

export function TrainingChallengeEditor({ trainingId, onChanged }: { trainingId: string; onChanged?: () => void }) {
  const [items, setItems] = useState<TrainingChallengeView[]>([]);
  const [library, setLibrary] = useState<ChallengeSummary[]>([]);
  const [message, setMessage] = useState("");
  const [dragIndex, setDragIndex] = useState<number | null>(null);
  const [overIndex, setOverIndex] = useState<number | null>(null);
  const [filterText, setFilterText] = useState("");
  const [filterCategory, setFilterCategory] = useState("");
  const [filterDifficulty, setFilterDifficulty] = useState("");
  const [filterType, setFilterType] = useState("");

  const load = useCallback(async () => {
    const [challengeData, libraryData] = await Promise.all([
      apiFetch<ItemResponse<TrainingChallengeView>>(`trainings/${trainingId}/challenges`),
      apiFetch<ItemResponse<ChallengeSummary>>("challenges"),
    ]);
    setItems(challengeData.items);
    setLibrary(libraryData.items);
  }, [trainingId]);

  useEffect(() => {
    let active = true;
    Promise.all([
      apiFetch<ItemResponse<TrainingChallengeView>>(`trainings/${trainingId}/challenges`),
      apiFetch<ItemResponse<ChallengeSummary>>("challenges"),
    ]).then(([challengeData, libraryData]) => {
      if (!active) return;
      setItems(challengeData.items);
      setLibrary(libraryData.items);
    }).catch((error) => { if (active) setMessage(errorText(error)); });
    return () => { active = false; };
  }, [trainingId]);

  const categories = useMemo(() => Array.from(new Set(library.map((item) => item.category))).sort((a, b) => a.localeCompare(b, "zh-CN")), [library]);
  const filteredLibrary = useMemo(() => {
    const keyword = filterText.trim().toLowerCase();
    return library.filter((item) => {
      if (keyword && !`${item.title} ${item.category}`.toLowerCase().includes(keyword)) return false;
      if (filterCategory && item.category !== filterCategory) return false;
      if (filterDifficulty && item.difficulty !== filterDifficulty) return false;
      if (filterType && item.type !== filterType) return false;
      return true;
    });
  }, [library, filterText, filterCategory, filterDifficulty, filterType]);

  const showLibrary = Boolean(filterText.trim() || filterCategory || filterDifficulty || filterType);

  async function run(action: () => Promise<void>, success: string) {
    setMessage("");
    try { await action(); await load(); onChanged?.(); setMessage(success); }
    catch (error) { setMessage(errorText(error)); }
  }

  function addLibraryItem(challenge: ChallengeSummary) {
    void run(async () => {
      await apiFetch(`trainings/${trainingId}/challenges`, { method: "POST", body: JSON.stringify({ challengeId: challenge.id }) });
    }, "题目已加入训练");
  }

  function handleDrop(targetIndex: number) {
    if (dragIndex === null || dragIndex === targetIndex) { setDragIndex(null); setOverIndex(null); return; }
    const from = dragIndex;
    const moved = items[from];
    const positions: number[] = [];
    if (targetIndex > from) {
      for (let k = from; k < targetIndex; k++) positions.push(items[k + 1].position);
    } else {
      for (let k = from; k > targetIndex; k--) positions.push(items[k - 1].position);
    }
    setItems((current) => {
      const next = [...current];
      const [movedRow] = next.splice(from, 1);
      next.splice(targetIndex, 0, movedRow);
      return next;
    });
    setDragIndex(null);
    setOverIndex(null);
    if (!moved || positions.length === 0) return;
    void run(async () => {
      for (const position of positions) {
        await apiFetch<void>(`trainings/${trainingId}/challenges/${moved.id}`, { method: "PATCH", body: JSON.stringify({ position }) });
      }
    }, "顺序已调整");
  }

  function updateKnowledgePoints(item: TrainingChallengeView, selected: HTMLSelectElement) {
    const knowledgePointIds = Array.from(selected.selectedOptions, (option) => option.value);
    void run(async () => {
      await apiFetch<void>(`trainings/${trainingId}/challenges/${item.id}`, { method: "PATCH", body: JSON.stringify({ knowledgePointIds }) });
    }, "知识点关联已更新");
  }

  function remove(item: TrainingChallengeView) {
    if (!window.confirm(`确认将「${item.title}」移出题单？已有学习记录会保留。`)) return;
    void run(async () => {
      await apiFetch<void>(`trainings/${trainingId}/challenges/${item.id}`, { method: "DELETE" });
    }, "题目已移出训练");
  }

  return (
    <div className="orchestrate-panel">
      {message ? <p className="notice" role="status">{message}</p> : null}
      <section className="orchestrate-block">
        <div className="orchestrate-block__head"><span>已有题目</span><small>{items.length} 道</small></div>
        <div className="orchestrate-list">
        {items.map((item, index) => (
          <article
            className={`orchestrate-row ${dragIndex === index ? "orchestrate-row--dragging" : ""} ${overIndex === index && dragIndex !== null && dragIndex !== index ? "orchestrate-row--over" : ""}`}
            key={item.id}
            onDragLeave={() => { if (overIndex === index) setOverIndex(null); }}
            onDragOver={(event) => { event.preventDefault(); if (dragIndex !== null && dragIndex !== index) setOverIndex(index); }}
            onDrop={(event) => { event.preventDefault(); handleDrop(index); }}
          >
            <span aria-label="按住拖动排序" className="orchestrate-drag" draggable onDragEnd={() => { setDragIndex(null); setOverIndex(null); }} onDragStart={(event) => { setDragIndex(index); event.dataTransfer.effectAllowed = "move"; event.dataTransfer.setData("text/plain", String(item.id)); }}>⠿</span>
            <span className="orchestrate-order">{String(index + 1).padStart(2, "0")}</span>
            <p>
              <strong>{item.title}</strong>
              <small>{categoryLabel(item.category)} · {difficultyLabel[item.difficulty]}{item.stats ? ` · ${item.stats.solvedCount} 人完成 / ${item.stats.attemptedCount} 人尝试` : ""}</small>
            </p>
			<label className="orchestrate-knowledge">
			  <span>知识点</span>
			  <select aria-label={`${item.title}关联知识点`} multiple onChange={(event) => updateKnowledgePoints(item, event.currentTarget)} value={item.knowledgePointIds}>
				{subjectSlugs.map((slug) => <option key={slug} value={slug}>{subjectTitles[slug] ?? slug}</option>)}
			  </select>
			</label>
            <div className="row-actions"><button onClick={() => remove(item)} type="button">移除</button></div>
          </article>
        ))}
        {items.length === 0 ? <p className="muted">训练还没有题目，从下方题库中添加。</p> : null}
        </div>
      </section>

      <section className="orchestrate-block">
        <div className="orchestrate-block__head"><span>添加题目</span></div>
        <div className="orchestrate-filters">
          <input onChange={(event) => setFilterText(event.target.value)} placeholder="搜索题目或分类" value={filterText} />
          <select onChange={(event) => setFilterCategory(event.target.value)} value={filterCategory}>
            <option value="">全部分类</option>
            {categories.map((category) => <option key={category} value={category}>{categoryLabel(category)}</option>)}
          </select>
          <select onChange={(event) => setFilterDifficulty(event.target.value)} value={filterDifficulty}>
            <option value="">全部难度</option>
            {Object.entries(difficultyLabel).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>
          <select onChange={(event) => setFilterType(event.target.value)} value={filterType}>
            <option value="">全部类型</option>
            {Object.entries(challengeTypeLabel).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>
        </div>
        {showLibrary ? <div className="orchestrate-library">
          {filteredLibrary.map((challenge) => (
            <div className="orchestrate-library__row" key={challenge.id}>
              <p><strong>{challenge.title}</strong><small>{categoryLabel(challenge.category)} · {difficultyLabel[challenge.difficulty]} · v{challenge.version}</small></p>
              <button className="secondary-button" onClick={() => addLibraryItem(challenge)} type="button">添加</button>
            </div>
          ))}
          {filteredLibrary.length === 0 ? <p className="muted">没有匹配的题目。</p> : null}
        </div> : null}
      </section>
    </div>
  );
}
