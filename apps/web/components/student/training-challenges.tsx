"use client";

import { useEffect, useState } from "react";

import { ApiError, apiFetch } from "@/lib/api/client";
import { categoryLabel, difficultyLabel } from "@/components/challenge/labels";
import type { ItemResponse, TrainingChallengeView } from "@/types/platform";

function errorText(error: unknown) { return error instanceof ApiError ? error.message : "操作失败，请稍后重试"; }


/** 课后靶场题单：只展示教师已编排的挑战，点击后进入统一做题页。 */
export function TrainingChallengeList({ trainingId, active, onOpenChallenge }: {
  trainingId: string;
  active: boolean;
  onOpenChallenge: (challenge: TrainingChallengeView) => void;
}) {
  const [items, setItems] = useState<TrainingChallengeView[] | null>(null);
  const [message, setMessage] = useState("");

  useEffect(() => {
    let alive = true;
    apiFetch<ItemResponse<TrainingChallengeView>>(`trainings/${trainingId}/challenges`)
      .then(({ items: data }) => { if (alive) setItems(data); })
      .catch((error) => { if (alive) setMessage(errorText(error)); });
    return () => { alive = false; };
  }, [trainingId]);

  return (
    <div className="challenge-board">
      {message ? <p className="notice notice--error" role="alert">{message}</p> : null}
      {!items && !message ? <p role="status">正在读取题目…</p> : null}
      {items?.map((item) => {
        const solved = item.myProgress?.status === "solved";
        return (
          <article className={`${solved ? "challenge-card is-solved" : "challenge-card"} challenge-card--list`} key={item.id}>
            <header>
              <div>
                <h3>{item.title}</h3>
                <small>{categoryLabel(item.category)} · {difficultyLabel[item.difficulty]}</small>
              </div>
              <div className="challenge-head-actions">
                <span className="challenge-state">{solved ? "已解决" : "待解决"}</span>
                {active ? <button className="primary-button" onClick={() => onOpenChallenge(item)} type="button">进入靶场 →</button> : null}
              </div>
            </header>
          </article>
        );
      })}
      {items?.length === 0 && !message ? <p className="muted">教师还没有为这个实践题单编排靶场题目。</p> : null}
    </div>
  );
}
