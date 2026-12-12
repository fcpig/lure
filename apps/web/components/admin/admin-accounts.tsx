"use client";

import { useEffect, useState } from "react";
import { apiFetch } from "@/lib/api/client";
import { downloadFile, errorMessage } from "./utils";
import styles from "./admin.module.css";

type AccountDraft = { username: string; email: string; role: "student" | "teacher" };
type Account = AccountDraft & { id: string; disabled: boolean };
type Credential = AccountDraft & { password: string };
const emptyDraft = (): AccountDraft => ({ username: "", email: "", role: "student" });

async function rosterText(file: File) {
  if (!file.size || file.size > 2 * 1024 * 1024) throw new Error("请选择不超过 2 MB 的名单文件");
  let text: string;
  if (file.name.toLowerCase().endsWith(".xlsx")) {
    const { readSheet } = await import("read-excel-file/browser");
    const rows = await readSheet(file);
    text = rows.map((row) => row.map((value) => value == null ? "" : String(value)).join("\t")).join("\n");
  } else if (/\.(txt|csv|tsv)$/i.test(file.name)) {
    text = await file.text();
    if (text.includes("\ufffd") || text.includes("\0")) throw new Error("请将名单保存为 UTF-8 编码后重新上传");
  } else { throw new Error("支持 .xlsx、.csv、.tsv 或 .txt 名单"); }
  if (Array.from(text).length > 12000) throw new Error("名单超过 12000 字，请拆分后上传（每批最多 100 人）");
  return text;
}

export function AdminAccounts() {
  const [accounts, setAccounts] = useState<Account[]>([]); const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1); const [query, setQuery] = useState(""); const [search, setSearch] = useState("");
  const [role, setRole] = useState(""); const [selected, setSelected] = useState<string[]>([]);
  const [revision, setRevision] = useState(0); const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false); const [message, setMessage] = useState("");
  const [confirmDisable, setConfirmDisable] = useState(false);
  const [drafts, setDrafts] = useState<AccountDraft[]>([emptyDraft()]);
  const [text, setText] = useState(""); const [defaultRole, setDefaultRole] = useState<"student" | "teacher">("student");
  const [credentials, setCredentials] = useState<Credential[]>([]);
  const [downloadedCount, setDownloadedCount] = useState(0);

  useEffect(() => {
    if (credentials.length <= downloadedCount) return;
    const warn = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = ""; };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [credentials.length, downloadedCount]);

  useEffect(() => {
    const controller = new AbortController();
    apiFetch<{ items: Account[]; total: number }>(`admin/accounts?page=${page}&q=${encodeURIComponent(search)}&role=${role}`, { signal: controller.signal })
      .then((d) => { setAccounts(d.items ?? []); setTotal(d.total); setSelected([]); setConfirmDisable(false); })
      .catch((e) => { if (!controller.signal.aborted) setMessage(errorMessage(e)); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [page, search, role, revision]);

  function reload() { setLoading(true); setRevision((v) => v + 1); }
  function edit(index: number, key: keyof AccountDraft, value: string) {
    setDrafts((rows) => rows.map((row, i) => i === index ? { ...row, [key]: value } : row));
  }
  async function parse() {
    if (drafts.some((row) => row.username || row.email) && !window.confirm("AI 识别结果将替换当前待创建名单，是否继续？")) return;
    setBusy(true); setMessage("");
    try {
      const result = await apiFetch<{ accounts: AccountDraft[] }>("admin/accounts/preview", { method: "POST", body: JSON.stringify({ text, role: defaultRole }), timeoutMs: 95000 });
      setDrafts(result.accounts); setMessage(`已识别 ${result.accounts.length} 人，请核对名单、角色和邮箱，再确认创建。`);
    } catch (error) { setMessage(errorMessage(error)); } finally { setBusy(false); }
  }
  async function create() {
    setBusy(true); setMessage("");
    try {
      const result = await apiFetch<{ items: Credential[] }>("admin/accounts", { method: "POST", body: JSON.stringify({ accounts: drafts }), timeoutMs: 95000 });
      setCredentials((previous) => [...previous, ...result.items]); setDrafts([emptyDraft()]);
      setMessage(`已创建 ${result.items.length} 个账号，请下载初始密码表后再离开页面。`); reload();
    } catch (error) { setMessage(errorMessage(error)); } finally { setBusy(false); }
  }
  async function changeStatus(disabled: boolean) {
    setBusy(true); setMessage("");
    try {
      await apiFetch<void>("admin/accounts/status", { method: "PATCH", body: JSON.stringify({ ids: selected, disabled }) });
      setMessage(`已${disabled ? "停用" : "启用"} ${selected.length} 个账号${disabled ? "，历史学习数据已保留" : ""}。`); setConfirmDisable(false); reload();
    } catch (error) { setMessage(errorMessage(error)); } finally { setBusy(false); }
  }
  function exportPasswords() {
    const cell = (value: string) => `"${(/^[=+\-@\t\r]/.test(value) ? "'" : "") + value.replaceAll('"', '""')}"`;
    const rows = [["账号", "邮箱", "角色", "初始密码"], ...credentials.map((c) => [c.username, c.email, c.role === "teacher" ? "教师" : "学生", c.password])];
    downloadFile(new Blob(["\ufeff", rows.map((row) => row.map(cell).join(",")).join("\r\n")], { type: "text/csv;charset=utf-8" }), "师生账号初始密码.csv");
    setDownloadedCount(credentials.length);
  }
  return <>
    {message ? <p className={styles.notice} role="status">{message}</p> : null}
    {credentials.length ? <div className={styles.notice}><strong>已生成 {credentials.length} 个账号的初始密码</strong><p>初始密码仅在本次创建后提供，切换页面前请下载保存。</p><button className="primary-button" onClick={exportPasswords}>下载账号与初始密码</button></div> : null}
    <section className={`panel content-panel ${styles.panel}`}><h2>师生账号</h2><p className="muted">批量删除以停用方式执行，学习记录和班级关系保留，可随时重新启用。</p>
      <form className={styles.toolbar} onSubmit={(event) => { event.preventDefault(); setLoading(true); setPage(1); setSearch(query); setRevision((v) => v + 1); }}>
        <input aria-label="搜索师生账号或邮箱" placeholder="搜索账号或邮箱" maxLength={255} value={query} onChange={(e) => setQuery(e.target.value)} />
        <select aria-label="筛选角色" value={role} onChange={(e) => { setLoading(true); setPage(1); setRole(e.target.value); }}><option value="">全部角色</option><option value="student">学生</option><option value="teacher">教师</option></select>
        <button className="secondary-button" type="submit">搜索</button><button className="text-button" type="button" onClick={reload}>刷新</button>
      </form>
      <div className={styles.toolbar}><span>已选 {selected.length} 人 / 共 {total} 人</span><button className="danger-button" disabled={busy || loading || !selected.length} onClick={() => setConfirmDisable(true)}>批量停用（删除）</button><button className="secondary-button" disabled={busy || loading || !selected.length} onClick={() => void changeStatus(false)}>重新启用</button></div>
      {confirmDisable ? <div className={styles.confirm}><strong>确认停用所选 {selected.length} 个账号？</strong><p>这些师生将立即退出登录，无法继续使用平台。历史做题记录会保留。</p><div className={styles.toolbar}><button className="danger-button" disabled={busy || loading} onClick={() => void changeStatus(true)}>确认停用</button><button className="secondary-button" disabled={busy} onClick={() => setConfirmDisable(false)}>取消</button></div></div> : null}
      <div className={styles.tableWrap}><table className={styles.table}><thead><tr><th><input type="checkbox" aria-label="选择本页全部账号" disabled={loading || busy || !accounts.length} checked={!!accounts.length && accounts.every((a) => selected.includes(a.id))} onChange={(e) => setSelected(e.target.checked ? accounts.map((a) => a.id) : [])} /></th><th>账号</th><th>邮箱</th><th>角色</th><th>状态</th></tr></thead><tbody>{loading ? <tr><td colSpan={5}>正在加载账号…</td></tr> : accounts.length ? accounts.map((a) => <tr key={a.id}><td><input type="checkbox" aria-label={`选择 ${a.username}`} checked={selected.includes(a.id)} disabled={busy} onChange={(e) => setSelected((ids) => e.target.checked ? [...ids, a.id] : ids.filter((id) => id !== a.id))} /></td><td>{a.username}</td><td>{a.email}</td><td>{a.role === "teacher" ? "教师" : "学生"}</td><td><span className={`${styles.status} ${a.disabled ? styles.disabled : ""}`}>{a.disabled ? "已停用" : "正常"}</span></td></tr>) : <tr><td colSpan={5}>暂无匹配账号</td></tr>}</tbody></table></div>
      <div className={styles.toolbar}><button className="secondary-button" disabled={page <= 1 || loading} onClick={() => { setLoading(true); setPage((p) => p - 1); }}>上一页</button><span>第 {page} / {Math.max(1, Math.ceil(total / 50))} 页</span><button className="secondary-button" disabled={page * 50 >= total || loading} onClick={() => { setLoading(true); setPage((p) => p + 1); }}>下一页</button></div>
    </section>
    <section className={`panel content-panel ${styles.panel}`}><h2>上传名单 · AI 智能识别</h2><p>支持 Excel、CSV、TSV、TXT，每批最多 100 人。点击识别后，名单会发送至当前配置的 AI 服务。</p><div className={styles.form}>
      <label>名单文件<input className={styles.file} type="file" accept=".xlsx,.csv,.tsv,.txt" disabled={busy} onChange={async (e) => { const file = e.target.files?.[0]; e.target.value = ""; if (!file) return; setBusy(true); try { setText(await rosterText(file)); setMessage(`已读取 ${file.name}，可点击 AI 识别名单。`); } catch (error) { setText(""); setMessage(errorMessage(error)); } finally { setBusy(false); } }} /></label>
      <label>名单内容<textarea placeholder="也可以直接粘贴姓名、学号、工号、角色、邮箱等信息" value={text} maxLength={12000} disabled={busy} onChange={(e) => setText(e.target.value)} /></label>
      <label>未注明角色时使用<select value={defaultRole} disabled={busy} onChange={(e) => setDefaultRole(e.target.value as "student" | "teacher")}><option value="student">学生</option><option value="teacher">教师</option></select></label>
    </div><div className={styles.toolbar}><button className="primary-button" disabled={busy || !text.trim()} onClick={() => void parse()}>{busy ? "正在处理…" : "AI 识别名单"}</button><span className="muted">识别后不会自动创建账号，请核对下方预览。</span></div></section>
    <section className={`panel content-panel ${styles.panel}`}><h2>待创建账号 · {drafts.length} 人</h2><p>可手动添加或修改 AI 识别结果。邮箱留空时自动分配内部登录邮箱；每人生成独立的随机初始密码。</p><div className={styles.tableWrap}><table className={styles.table}><thead><tr><th>账号 / 学工号</th><th>邮箱（可选）</th><th>角色</th><th>操作</th></tr></thead><tbody>{drafts.map((row, index) => <tr key={index}><td><input aria-label={`第 ${index + 1} 行账号`} maxLength={64} disabled={busy} value={row.username} onChange={(e) => edit(index, "username", e.target.value)} /></td><td><input aria-label={`第 ${index + 1} 行邮箱`} type="email" maxLength={255} disabled={busy} value={row.email} onChange={(e) => edit(index, "email", e.target.value)} /></td><td><select aria-label={`第 ${index + 1} 行角色`} value={row.role} disabled={busy} onChange={(e) => edit(index, "role", e.target.value)}><option value="student">学生</option><option value="teacher">教师</option></select></td><td><button className="text-button" disabled={busy || drafts.length <= 1} onClick={() => setDrafts((rows) => rows.filter((_, i) => i !== index))}>移除</button></td></tr>)}</tbody></table></div><div className={styles.toolbar}><button className="secondary-button" disabled={busy || drafts.length >= 100} onClick={() => setDrafts((rows) => [...rows, emptyDraft()])}>添加一行</button><button className="primary-button" disabled={busy || !drafts.length || drafts.some((row) => !row.username.trim())} onClick={() => void create()}>{busy ? "正在处理…" : `确认创建 ${drafts.length} 个账号`}</button></div></section>
  </>;
}
