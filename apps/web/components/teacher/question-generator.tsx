"use client";

import { FormEvent, useRef, useState } from "react";

import { friendlyAIErrorText } from "@/lib/api/ai-errors";
import { ApiError, apiFetch } from "@/lib/api/client";
import type { QuestionArtifact, QuestionDeploymentResult } from "@/types/platform";

import styles from "./question-generator.module.css";

const GENERATION_DELAY_MS = 8_000;
const UNSUPPORTED_MESSAGE = "该考点题目暂无环境模板，暂时无法生成，正在完善中...";
const templateCases = [
  { title: "资料编号越权访问", requirement: "生成一道通过资料编号验证越权访问的入门动态题", detail: "IDOR · 对象访问控制" },
  { title: "检索框 SQL 注入", requirement: "生成一道通过检索框验证 SQL 注入的入门动态题", detail: "SQL 注入 · 输入验证" },
  { title: "请求方法访问控制", requirement: "生成一道通过请求方法验证访问控制的入门动态题", detail: "HTTP 方法绕过 · 权限边界" },
];

const difficultyText = { easy: "入门", medium: "中等", hard: "较难" } as const;

type IconName = "arrow" | "code" | "download" | "refresh" | "spark" | "stop";

function Icon({ name }: { name: IconName }) {
  const paths = {
    arrow: <><path d="M5 12h14" /><path d="m14 7 5 5-5 5" /></>,
    code: <><path d="m8 9-3 3 3 3" /><path d="m16 9 3 3-3 3" /><path d="m14 5-4 14" /></>,
    download: <><path d="M12 3v12" /><path d="m7 10 5 5 5-5" /><path d="M5 21h14" /></>,
    refresh: <><path d="M20 7v5h-5" /><path d="M4 17v-5h5" /><path d="M6.1 9a7 7 0 0 1 11.5-2L20 9" /><path d="m4 15 2.4 2a7 7 0 0 0 11.5-2" /></>,
    spark: <><path d="m12 3 1.2 3.8L17 8l-3.8 1.2L12 13l-1.2-3.8L7 8l3.8-1.2L12 3Z" /><path d="m18.5 14 .8 2.2 2.2.8-2.2.8-.8 2.2-.8-2.2-2.2-.8 2.2-.8.8-2.2Z" /><path d="m5 14 .7 1.8 1.8.7-1.8.7L5 19l-.7-1.8-1.8-.7 1.8-.7L5 14Z" /></>,
    stop: <rect height="10" rx="1.5" width="10" x="7" y="7" />,
  } as const;
  return <svg aria-hidden="true" fill="none" height="18" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.7" viewBox="0 0 24 24" width="18">{paths[name]}</svg>;
}

type GenerationError = { title: string; message: string };

function errorInfo(error: unknown): GenerationError {
  if (!(error instanceof ApiError)) return { title: "连接没有完成", message: friendlyAIErrorText(error) };
  if (error.status === 429) return { title: "请求过于频繁", message: friendlyAIErrorText(error) };
  return { title: "本次生成没有完成", message: friendlyAIErrorText(error) };
}

function waitForSimulation(signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    const timer = window.setTimeout(resolve, GENERATION_DELAY_MS);
    signal.addEventListener("abort", () => {
      window.clearTimeout(timer);
      reject(new DOMException("Generation cancelled", "AbortError"));
    }, { once: true });
  });
}

export function QuestionGenerator() {
  const generationRef = useRef<AbortController | null>(null);
  const [requirement, setRequirement] = useState("");
  const [submittedRequirement, setSubmittedRequirement] = useState("");
  const [running, setRunning] = useState(false);
  const [error, setError] = useState<GenerationError | null>(null);
  const [artifact, setArtifact] = useState<QuestionArtifact | null>(null);
  const [deploymentId, setDeploymentId] = useState("");
  const [deploying, setDeploying] = useState(false);
  const [deployed, setDeployed] = useState<QuestionDeploymentResult | null>(null);
  const [deploymentNotice, setDeploymentNotice] = useState<{ text: string; tone: "success" | "error" } | null>(null);

  async function runGeneration(text: string) {
    if (!text || running) return;
    const controller = new AbortController();
    generationRef.current = controller;
    setSubmittedRequirement(text);
    setArtifact(null);
    setError(null);
    setDeploymentNotice(null);
    setDeployed(null);
    setRunning(true);
    try {
      const [result] = await Promise.all([
        apiFetch<QuestionArtifact>("ai/questions/generate", {
          method: "POST",
          body: JSON.stringify({ requirement: text }),
          signal: controller.signal,
        }),
        waitForSimulation(controller.signal),
      ]);
      setArtifact(result.status === "unsupported" ? { status: "unsupported", message: result.message || UNSUPPORTED_MESSAGE } : result);
      setDeploymentId(result.status === "generated" ? crypto.randomUUID() : "");
    } catch (caught) {
      if (!controller.signal.aborted) setError(errorInfo(caught));
    } finally {
      if (generationRef.current === controller) {
        generationRef.current = null;
        setRunning(false);
      }
    }
  }

  function generate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    void runGeneration(requirement.trim());
  }

  function stopGeneration() {
    generationRef.current?.abort();
    generationRef.current = null;
    setRunning(false);
  }

  function downloadArtifact() {
    if (!artifact || artifact.status !== "generated") return;
    const url = URL.createObjectURL(new Blob([artifact.content], { type: "application/json;charset=utf-8" }));
    const link = document.createElement("a");
    link.href = url;
    link.download = artifact.fileName;
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 0);
  }

  async function deployGeneratedArtifact(generated: Extract<QuestionArtifact, { status: "generated" }>, targetDeploymentId: string) {
    setDeploying(true);
    setDeploymentNotice(null);
    try {
      const result = await apiFetch<QuestionDeploymentResult>("ai/questions/deploy", {
        method: "POST",
        body: JSON.stringify({
          deploymentId: targetDeploymentId,
          title: generated.title,
          fileName: generated.fileName,
          language: generated.language,
          summary: generated.summary,
          requirement: submittedRequirement,
          content: generated.content,
          deployment: generated.deployment,
        }),
      });
      setDeployed(result);
      setDeploymentNotice({ text: "已发布到题库。学生现在可以启动自己的练习环境。", tone: "success" });
    } catch (caught) {
      setDeploymentNotice({ text: `发布未完成：${errorInfo(caught).message}`, tone: "error" });
    } finally {
      setDeploying(false);
    }
  }

  function startNew() {
    stopGeneration();
    setRequirement("");
    setSubmittedRequirement("");
    setArtifact(null);
    setError(null);
    setDeploymentId("");
    setDeploymentNotice(null);
    setDeployed(null);
  }

  const hasConversation = Boolean(submittedRequirement || running || artifact || error);

  return (
    <section className={styles.page}>
      <header className={styles.header}>
        <div><span className={styles.aiMark}><Icon name="spark" /></span><strong>题目生成</strong></div>
        <button className={styles.newButton} onClick={startNew} type="button">新建生成</button>
      </header>

      <div className={styles.viewport}>
        {!hasConversation ? (
          <div className={styles.welcome}>
            <div className={styles.welcomeCopy}>
              <h1>从可运行的环境开始出题</h1>
              <p>选择一个内置案例，或描述你的考点。系统只会向已验证的动态环境模板注入题面内容，确保生成后可以直接使用。</p>
              <p>系统会根据已有环境模板生成题目；暂未覆盖的考点会明确提示，不会生成不可运行的题目。</p>
            </div>
            <div className={styles.suggestions} aria-label="内置环境案例">
              {templateCases.map((item) => (
                <button disabled={running} key={item.title} onClick={() => void runGeneration(item.requirement)} type="button">
                  <span><strong>{item.title}</strong><small>{item.detail}</small></span><Icon name="arrow" />
                </button>
              ))}
            </div>
          </div>
        ) : (
          <div className={styles.thread}>
            {submittedRequirement ? <article className={styles.userTurn}><div><p>{submittedRequirement}</p></div></article> : null}
            {running ? (
              <article className={styles.assistantTurn} aria-live="polite">
                <span className={styles.assistantAvatar}><Icon name="spark" /></span>
                <div className={styles.thinking}><i /><i /><i /></div>
              </article>
            ) : null}
            {error ? (
              <article className={styles.assistantTurn} role="alert">
                <span className={styles.assistantAvatar}><Icon name="spark" /></span>
                <div className={styles.errorCard}><strong>{error.title}</strong><p>{error.message}</p><button onClick={() => void runGeneration(submittedRequirement)} type="button"><Icon name="refresh" />重试</button></div>
              </article>
            ) : null}
            {artifact?.status === "unsupported" ? (
              <article className={styles.assistantTurn}>
                <span className={styles.assistantAvatar}><Icon name="spark" /></span>
                <div className={styles.unsupported}><Icon name="code" /><p>{artifact.message || UNSUPPORTED_MESSAGE}</p><span>当前可生成：越权访问、SQL 注入、HTTP 方法绕过、弱口令、调试信息泄露、备份文件泄露和前端遮罩绕过。</span></div>
              </article>
            ) : null}
            {artifact?.status === "generated" ? (
              <article className={styles.assistantTurn}>
                <span className={styles.assistantAvatar}><Icon name="spark" /></span>
                <div className={styles.artifactResponse}><div className={styles.artifactCard}>
                  <div className={styles.aiGeneratedNote}>已注入固定环境模板 · 可下载审核，确认后发布到题库</div>
                  <div className={styles.artifactHeader}>
                    <span className={styles.fileBadge}><Icon name="code" /></span>
                    <div><h2>{artifact.title}</h2><p>{artifact.summary}</p></div>
                    <div className={styles.artifactActions}>
                      <button className={styles.downloadButton} onClick={downloadArtifact} type="button"><Icon name="download" />下载配置</button>
                      <button className={styles.deployButton} disabled={deploying || Boolean(deployed)} onClick={() => void deployGeneratedArtifact(artifact, deploymentId)} type="button"><Icon name="spark" />{deploying ? "正在发布…" : deployed ? "已发布到题库" : "确认发布到题库"}</button>
                    </div>
                  </div>
                  <div className={styles.deploymentPlan}>
                    <strong>预计资源</strong><span>{difficultyText[artifact.deployment.difficulty]}</span><span>每位学生独立</span><span>可用约 {artifact.deployment.runtimeDurationMinutes} 分钟</span><span>固定动态环境模板</span><span>资源：{(artifact.deployment.cpuDeciCores / 10).toFixed(1)} 核 / {artifact.deployment.memoryMb} MB</span><span className={deployed ? styles.readyStatus : styles.pendingStatus}>{deployed ? "已进入题库" : deploying ? "正在发布" : "待教师确认"}</span>
                    <small>{deployed ? "学生点击启动时，系统才会创建独立练习环境。" : "可先下载配置审核；点击发布后学生即可在题库中看到它。"}</small>
                  </div>
                  {deploymentNotice ? <p className={`${styles.deploymentNotice}${deploymentNotice.tone === "error" ? ` ${styles.deploymentNoticeError}` : ""}`} role={deploymentNotice.tone === "error" ? "alert" : "status"}>{deploymentNotice.text}</p> : null}
                </div></div>
              </article>
            ) : null}
          </div>
        )}
      </div>

      <form className={styles.composerWrap} onSubmit={generate}>
        <div className={styles.composer}>
          <textarea aria-label="输入题目生成要求" maxLength={2000} onChange={(event) => setRequirement(event.target.value)} onKeyDown={(event) => {
            if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
              event.preventDefault();
              event.currentTarget.form?.requestSubmit();
            }
          }} placeholder="例如：生成一道通过检索框验证 SQL 注入的入门题…" rows={2} value={requirement} />
          <div className={styles.composerBar}>
            <span className={styles.composerHint}>仅限已有环境模板</span>
            {running ? <button className={styles.stopButton} onClick={stopGeneration} type="button"><Icon name="stop" />停止生成</button> : <button className={styles.generateButton} disabled={!requirement.trim() || deploying} type="submit">生成题目<Icon name="arrow" /></button>}
          </div>
        </div>
      </form>
    </section>
  );
}
