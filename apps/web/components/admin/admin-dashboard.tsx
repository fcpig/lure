"use client";

import { Activity, useEffect, useState } from "react";
import { SidebarShell } from "@/components/layout/sidebar-shell";
import { apiFetch, apiHref } from "@/lib/api/client";
import { AdminAccounts } from "./admin-accounts";
import { downloadFile, errorMessage } from "./utils";
import styles from "./admin.module.css";

const sections = [
  { id: "overview", label: "全校做题数据", path: "M4 20V10h4v10m4 0V4h4v16m4 0V7" },
  { id: "accounts", label: "师生账号管理", path: "M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2m20 0v-2a4 4 0 0 0-3-4M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8m8-8a4 4 0 0 1 0 8" },
  { id: "backup", label: "数据库备份", path: "M4 5c0-4 16-4 16 0s-16 4-16 0v14c0 4 16 4 16 0V5M4 12c0 4 16 4 16 0" },
  { id: "contact", label: "问题反馈", path: "M3 5h18v14H3V5m0 0 9 8 9-8" },
  { id: "ai", label: "AI 模型设置", path: "M12 3v3m-7 4h14v11H5V10m3 5h1m6 0h1M2 13v5m20-5v5M9 18h6" },
] as const;
type Section = typeof sections[number]["id"];
const navItems = sections.map((s) => ({ ...s, icon: <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24"><path d={s.path} /></svg> }));

export function AdminDashboard() {
  const [section, setSection] = useState<Section>("overview");
  return <SidebarShell role="admin" activeSection={section} navItems={navItems} onSectionChange={(id) => setSection(id as Section)}>
    <div className={styles.page}>
      <header className={styles.header}><div><p className={styles.eyebrow}>学校管理</p><h1>{sections.find((s) => s.id === section)?.label}</h1><p>统一管理教学数据、师生账号与平台服务。</p></div><span className={styles.badge}>管理员 · lure</span></header>
      {section === "overview" ? <SchoolOverview /> : null}
      <Activity mode={section === "accounts" ? "visible" : "hidden"}><AdminAccounts /></Activity>
      {section === "backup" ? <DatabaseBackup /> : null}
      {section === "contact" ? <DeveloperContact /> : null}
      {section === "ai" ? <ModelSettings /> : null}
    </div>
  </SidebarShell>;
}

type Overview = { today: string; students: number; teachers: number; classes: number; solved: number; participants: number; submissions: number; correct: number; trend: { date: string; solved: number }[] | null; categories: { category: string; solved: number }[] | null };

function SchoolOverview() {
  const [data, setData] = useState<Overview | null>(null);
  const [error, setError] = useState("");
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    apiFetch<Overview>("admin/overview", { signal: controller.signal }).then(setData).catch((e) => { if (!controller.signal.aborted) setError(errorMessage(e)); });
    return () => controller.abort();
  }, [revision]);
  if (error) return <div className="notice" role="alert">{error} <button className="text-button" onClick={() => { setError(""); setRevision((v) => v + 1); }}>重试</button></div>;
  if (!data) return <p role="status">正在加载全校数据…</p>;
  const days = Array.from({ length: 14 }, (_, i) => {
    const date = new Date(`${data.today}T00:00:00Z`); date.setUTCDate(date.getUTCDate() - 13 + i);
    const key = date.toISOString().slice(0, 10);
    return { date: key, solved: data.trend?.find((d) => d.date === key)?.solved ?? 0 };
  });
  const max = Math.max(1, ...days.map((d) => d.solved));
  return <>
    <div className={styles.toolbar}><p className="muted">累计数据包含已停用账号的历史记录，师生人数为当前启用账号。</p><button className="secondary-button" onClick={() => setRevision((v) => v + 1)}>刷新数据</button></div>
    <section className={styles.metrics} aria-label="学校数据概览">{[
      ["学生", data.students, "当前启用"], ["教师", data.teachers, "当前启用"], ["班级", data.classes, "未归档班级"],
      ["完成题次", data.solved, "按学生与题目版本去重"], ["通关学生", data.participants, "至少完成一道题"], ["训练提交", data.submissions, `其中正确 ${data.correct} 次`],
    ].map(([label, value, detail]) => <article className={`panel ${styles.metric}`} key={label}><span>{label}</span><strong>{Number(value).toLocaleString("zh-CN")}</strong><small>{detail}</small></article>)}</section>
    <section className={`panel content-panel ${styles.panel}`}><div className="panel-title"><div><h2>近 14 天通关趋势</h2><p>北京时间；覆盖班级训练与自主练习，同一学生同一题目版本只计算首次完成。</p></div></div><div className={styles.chart}>{days.map((d) => <div className={styles.bar} key={d.date} title={`${d.date}：${d.solved} 题次`}><strong>{d.solved}</strong><i style={{ height: `${Math.max(3, d.solved / max * 140)}px` }} /><small>{d.date.slice(5)}</small></div>)}</div></section>
    <section className={`panel content-panel ${styles.panel}`}><h2>各题目分类累计完成量</h2>{data.categories?.length ? <div className={styles.categories}>{data.categories.map((c) => <div key={c.category}><strong>{c.category || "未分类"}</strong><span>{c.solved} 题次</span></div>)}</div> : <p className="muted">还没有通关记录。师生开始练习后，数据将在这里展示。</p>}</section>
  </>;
}

function DatabaseBackup() {
  const [busy, setBusy] = useState(false); const [message, setMessage] = useState("");
  async function backup() {
    setBusy(true); setMessage("");
    try {
      const response = await fetch(apiHref("admin/backup"), { method: "POST", credentials: "include", headers: { accept: "application/octet-stream" } });
      if (!response.ok) { const error = await response.json().catch(() => ({})); throw new Error(error.message || "备份下载失败，请重试"); }
      downloadFile(await response.blob(), `lure-backup-${new Date().toISOString().replaceAll(":", "-")}.db`);
      setMessage("数据库备份已生成，下载已开始。");
    } catch (error) { setMessage(errorMessage(error)); } finally { setBusy(false); }
  }
  return <section className={`panel content-panel ${styles.panel}`}><h2>下载完整数据库</h2><p>在线生成 SQLite 数据快照，包含账号、班级、题单、学习记录和系统数据。</p><p className="muted">备份包含账号凭据哈希和会话数据，请妥善保管。AI 接口密钥、外部题目附件和运行中的容器不包含在数据库内。</p><button className="primary-button" disabled={busy} onClick={() => void backup()}>{busy ? "正在生成备份…" : "生成并下载备份"}</button><p role="status">{message}</p></section>;
}

function DeveloperContact() {
  return <section className={styles.panel}><h2>问题反馈</h2><p>请向平台维护者提供操作步骤、发生时间和错误提示。提交前请移除账号信息和访问凭据。</p></section>;
}

type Presets = { selected: string; items: { id: string; name: string; model: string; available: boolean }[] };
function ModelSettings() {
  const [data, setData] = useState<Presets | null>(null); const [selected, setSelected] = useState("");
  const [message, setMessage] = useState(""); const [busy, setBusy] = useState(false);
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    apiFetch<Presets>("admin/ai-presets", { signal: controller.signal }).then((d) => { setData(d); setSelected(d.selected); }).catch((e) => { if (!controller.signal.aborted) setMessage(errorMessage(e)); });
    return () => controller.abort();
  }, [revision]);
  async function save() {
    setBusy(true); setMessage("");
    try { const d = await apiFetch<Presets>("admin/ai-presets", { method: "PUT", body: JSON.stringify({ id: selected }) }); setData(d); setMessage("模型已切换，全校后续 AI 请求立即生效；正在进行的请求继续使用原模型。"); }
    catch (e) { setMessage(errorMessage(e)); } finally { setBusy(false); }
  }
  return <section className={`panel content-panel ${styles.panel}`}><h2>全校 AI 模型</h2><p>选择已配置的模型，用于 AI 对话、题目生成、学习分析和名单识别。</p>{data ? <><div className={styles.presets}>{data.items.map((p) => <label className={`${styles.preset} ${selected === p.id ? styles.selected : ""}`} key={p.id}><input type="radio" name="model-preset" value={p.id} checked={selected === p.id} disabled={!p.available || busy} onChange={() => setSelected(p.id)} /><span><strong>{p.name}</strong><small>{p.model || "未配置模型"}</small></span><small>{p.id === data.selected ? "当前使用" : p.available ? "可用" : "尚未配置"}</small></label>)}</div>{data.items.length === 1 ? <p className="muted">目前仅配置了默认模型，更多选项需先在服务器配置预设。</p> : null}<button className="primary-button" disabled={busy || !selected || selected === data.selected || !data.items.find((p) => p.id === selected)?.available} onClick={() => void save()}>{busy ? "正在切换…" : "应用到全校"}</button></> : <button className="secondary-button" onClick={() => { setMessage(""); setRevision((v) => v + 1); }}>重新加载模型列表</button>}<p role="status">{message}</p></section>;
}
