"use client";

import { ChangeEvent, FormEvent, useCallback, useEffect, useMemo, useState } from "react";

import { LazyAIChatPage } from "@/components/ai-chat/lazy-ai-chat-page";
import { TeacherNotifications } from "@/components/notifications/teacher-notifications";
import { PracticeTrainingDetail, PracticeTrainingPanel, type PracticeTrainingDraft } from "@/components/teacher/practice-training-panel";
import { TeacherChallengeBank } from "@/components/teacher/teacher-challenge-bank";
import { DockerChallengeManager } from "@/components/teacher/docker-challenge-manager";
import { TeacherProfile } from "@/components/teacher/teacher-profile";
import { QuestionGenerator } from "@/components/teacher/question-generator";
import { TeacherShell, type TeacherSection } from "@/components/teacher/teacher-shell";
import { ApiError, apiFetch } from "@/lib/api/client";
import { downloadClassHtmlReport, printClassHtmlReport } from "@/lib/class-report-export";
import { downloadAnalyticsExcel } from "@/lib/excel-export";
import { downloadStudentImportTemplate, parseStudentExcel } from "@/lib/student-excel-import";
import type { ClassAnalytics, ClassMember, ClassSummary, ItemResponse, SmartClassAnalytics, TrainingSummary } from "@/types/platform";

function errorText(error: unknown) { return error instanceof ApiError ? error.message : "操作失败，请稍后重试"; }
function toISO(value: string) { return value ? new Date(value).toISOString() : null; }
const classTabs = [
  { id: "trainings", label: "训练题单" },
  { id: "student-data", label: "学生数据" },
  { id: "members", label: "学生名单" },
  { id: "settings", label: "班级设置" },
] as const;
type ClassTab = (typeof classTabs)[number]["id"];

export function TeacherDashboard() {
  const [activeSection, setActiveSection] = useState<TeacherSection>("classes");
  const [classes, setClasses] = useState<ClassSummary[]>([]);
  const [students, setStudents] = useState<ClassMember[]>([]);
  const [selectedId, setSelectedId] = useState("");
  const [members, setMembers] = useState<ClassMember[]>([]);
  const [trainings, setTrainings] = useState<TrainingSummary[]>([]);
  const [analytics, setAnalytics] = useState<ClassAnalytics | null>(null);
  const [smartAnalytics, setSmartAnalytics] = useState<SmartClassAnalytics | null>(null);
  const [classPageOpen, setClassPageOpen] = useState(false);
  const [classListView, setClassListView] = useState<"active" | "archived">("active");
  const [classTab, setClassTab] = useState<ClassTab>("trainings");
  const [newClassOpen, setNewClassOpen] = useState(false);
  const [newClassName, setNewClassName] = useState("");
  const [newClassDescription, setNewClassDescription] = useState("");
  const [className, setClassName] = useState("");
  const [memberSearch, setMemberSearch] = useState("");
  const [memberAddMessage, setMemberAddMessage] = useState("");
  const [message, setMessage] = useState("");
  const [task, setTask] = useState<PracticeTrainingDraft>({ title: "", description: "", learningObjective: "", openAt: "", deadline: "", status: "published" });
  const [openTrainingId, setOpenTrainingId] = useState<string | null>(null);
  const [showDrafts, setShowDrafts] = useState(false);
  const [studentDataSearch, setStudentDataSearch] = useState("");
  const [studentDataSort, setStudentDataSort] = useState<"solved" | "wrong" | "name">("solved");
  const [studentDataFilter, setStudentDataFilter] = useState<"all" | "solved" | "unsolved" | "retry">("all");
  const [expandedStudentId, setExpandedStudentId] = useState<string | null>(null);
  const [showArchivedTrainingRates, setShowArchivedTrainingRates] = useState(false);

  const loadOverview = useCallback(async () => {
    const [classData, studentData] = await Promise.all([
      apiFetch<ItemResponse<ClassSummary>>("classes"),
      apiFetch<ItemResponse<ClassMember>>("students"),
    ]);
    setClasses([...(classData.items ?? [])].sort((a, b) => a.name.localeCompare(b.name, "zh-CN", { numeric: true, sensitivity: "base" })));
    setStudents(studentData.items ?? []);
    setSelectedId((current) => current && (classData.items ?? []).some((item) => item.id === current) ? current : ((classData.items ?? [])[0]?.id ?? ""));
  }, []);

  const loadClass = useCallback(async (classId: string) => {
    if (!classId) { setMembers([]); setTrainings([]); setAnalytics(null); setSmartAnalytics(null); return; }
    const [memberData, trainingData, analyticsData, smartData] = await Promise.all([
      apiFetch<ItemResponse<ClassMember>>(`classes/${classId}/members`),
      apiFetch<ItemResponse<TrainingSummary>>(`trainings?classId=${encodeURIComponent(classId)}`),
      apiFetch<ClassAnalytics>(`classes/${classId}/analytics`),
      apiFetch<SmartClassAnalytics>(`classes/${classId}/smart-analytics`),
    ]);
    setMembers(memberData.items ?? []);
    setTrainings(trainingData.items ?? []);
    setAnalytics(analyticsData);
    setSmartAnalytics(smartData);
  }, []);
  const handleLoadError = useCallback((error: unknown) => setMessage(errorText(error)), []);

  useEffect(() => { void Promise.resolve().then(loadOverview).catch(handleLoadError); }, [handleLoadError, loadOverview]);
  useEffect(() => {
    if (!classPageOpen) return;
    void Promise.resolve().then(() => loadClass(selectedId)).catch(handleLoadError);
  }, [classPageOpen, handleLoadError, loadClass, selectedId]);

  const selected = classes.find((item) => item.id === selectedId);
  const activeClasses = useMemo(() => classes.filter((item) => !item.archived), [classes]);
  const archivedClasses = useMemo(() => classes.filter((item) => item.archived), [classes]);
  const visibleClasses = classListView === "archived" ? archivedClasses : activeClasses;
  const searchableStudents = useMemo(() => {
    const memberIds = new Set(members.map((item) => item.id));
    const query = memberSearch.trim().toLowerCase();
    return students.filter((student) => !memberIds.has(student.id) && (!query || student.username.toLowerCase().includes(query) || student.email.toLowerCase().includes(query))).slice(0, 8);
  }, [memberSearch, members, students]);

  function openClass(item: ClassSummary) {
    setAnalytics(null); setSmartAnalytics(null); setStudentDataSearch(""); setStudentDataFilter("all");
    setSelectedId(item.id); setClassName(item.name); setClassPageOpen(true); setClassTab("trainings"); setMemberAddMessage(""); setOpenTrainingId(null); setShowDrafts(false);
  }

  async function createClass(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    try {
      const created = await apiFetch<ClassSummary>("classes", { method: "POST", body: JSON.stringify({ name: newClassName, description: newClassDescription }) });
      setNewClassName(""); setNewClassDescription(""); setNewClassOpen(false);
      await loadOverview();
      setClassListView("active"); setClassName(created.name); setSelectedId(created.id); setClassPageOpen(true); setClassTab("members");
      setMessage("班级已创建。现在可以添加学生或创建题单。");
    } catch (error) { setMessage(errorText(error)); }
  }

  async function addMemberById(studentId: string) {
    const student = students.find((item) => item.id === studentId);
    if (!student) return;
    try {
      await apiFetch<void>(`classes/${selectedId}/members`, { method: "POST", body: JSON.stringify({ login: student.username }) });
      setMemberSearch(""); setMemberAddMessage(`已加入 ${student.username}`);
      await Promise.all([loadClass(selectedId), loadOverview()]);
    } catch (error) { setMemberAddMessage(errorText(error)); }
  }
  async function importStudentsFromExcel(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file || !selectedId) return;
    setMemberAddMessage("正在导入…");
    try {
      const logins = await parseStudentExcel(file);
      if (logins.length === 0) { setMemberAddMessage("Excel 中未找到有效的用户名或邮箱"); return; }
      let added = 0; const failures: string[] = [];
      for (const login of logins) {
        try {
          await apiFetch<void>(`classes/${selectedId}/members`, { method: "POST", body: JSON.stringify({ login }) });
          added++;
        } catch (error) {
          const reason = error instanceof ApiError ? error.message : "失败";
          failures.push(`${login}（${reason}）`);
        }
      }
      await Promise.all([loadClass(selectedId), loadOverview()]);
      const summary = `成功加入 ${added} 人${failures.length ? `；${failures.length} 人失败：${failures.join("、")}` : ""}`;
      setMemberAddMessage(summary);
    } catch (error) { setMemberAddMessage(error instanceof Error ? error.message : "导入失败，请检查文件格式"); }
  }
  async function removeMember(userId: string, username: string) {
    if (!window.confirm(`确认将「${username}」移出班级？该学生将无法继续访问本班题单。`)) return;
    try { await apiFetch<void>(`classes/${selectedId}/members/${userId}`, { method: "DELETE" }); await Promise.all([loadClass(selectedId), loadOverview()]); setMessage("学生已移出班级"); } catch (error) { setMessage(errorText(error)); }
  }
  async function createTraining(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    try {
      await apiFetch(`classes/${selectedId}/trainings`, { method: "POST", body: JSON.stringify({ ...task, openAt: toISO(task.openAt), deadline: toISO(task.deadline) }) });
      setTask({ title: "", description: "", learningObjective: "", openAt: "", deadline: "", status: "published" });
      await Promise.all([loadClass(selectedId), loadOverview()]);
      setMessage(task.status === "published" ? "题单已创建并发布" : "题单已保存为草稿");
    } catch (error) { setMessage(errorText(error)); }
  }
  async function setTrainingStatus(item: TrainingSummary, status: "draft" | "published" | "archived") {
    const prompt = status === "published"
      ? `确认发布「${item.title}」？学生将可以看到并开始做题。`
      : `确认归档「${item.title}」？学生将不能继续作答。`;
    if (!window.confirm(prompt)) return;
    try {
      await apiFetch<void>(`trainings/${item.id}`, { method: "PATCH", body: JSON.stringify({ title: item.title, description: item.description, learningObjective: item.learningObjective ?? "", openAt: item.openAt ?? null, deadline: item.deadline ?? null, status }) });
      await Promise.all([loadClass(selectedId), loadOverview()]);
      setMessage(status === "published" ? "题单已发布" : "题单已归档");
    } catch (error) { setMessage(errorText(error)); }
  }
  async function saveClassSettings(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!selected) return;
    try { await apiFetch<void>(`classes/${selected.id}`, { method: "PATCH", body: JSON.stringify({ name: className, description: selected.description }) }); await loadOverview(); setMessage("班级名称已保存"); } catch (error) { setMessage(errorText(error)); }
  }
  async function archiveAndExitClass() {
    if (!selected || !window.confirm(`退出「${selected.name}」后，班级将被归档且学生无法再加入。`)) return;
    try { await apiFetch<void>(`classes/${selected.id}`, { method: "PATCH", body: JSON.stringify({ name: selected.name, description: selected.description, archived: true }) }); await loadOverview(); setSelectedId(""); setClassListView("active"); setClassPageOpen(false); setMessage("已退出班级，班级记录已归档"); } catch (error) { setMessage(errorText(error)); }
  }

  function renderClassManagement() {
    if (classPageOpen && selected) return renderClassDetail();
    return renderClassList();
  }

  function renderClassesSection() {
    const openTraining = openTrainingId ? trainings.find((item) => item.id === openTrainingId) : null;
    if (openTraining && selected) {
      return <PracticeTrainingDetail analytics={analytics} onBack={() => { setShowDrafts(openTraining.status === "draft"); setOpenTrainingId(null); }} onChanged={() => void loadClass(selectedId)} onDownload={() => analytics && void downloadAnalyticsExcel({ ...analytics, trainings: analytics.trainings.filter((item) => item.id === openTraining.id), students: [], solvedCount: 0, wrongSubmissions: 0, expectedCompletions: 0, completionRate: 0 }, `${selected.name}－${openTraining.title}`, null, { trainingOnly: true }).then(() => setMessage("题单统计已导出")).catch(() => setMessage("导出失败，请重试"))} readOnly={selected.archived === true} training={openTraining} />;
    }
    return renderClassManagement();
  }

  function renderClassDetail() {
    return <div className="class-page">
      <header className="class-page__header class-page__header--refined"><button className="back-button" onClick={() => setClassPageOpen(false)} type="button">← {classListView === "archived" ? "已归档班级" : "班级管理"}</button><div><h1>{selected?.name}</h1></div><span className={selected?.archived ? "state-chip" : "state-chip state-chip--active"}>{selected?.archived ? "已归档" : "教学中"}</span></header>
      <nav className="class-tabs" aria-label="班级功能">{classTabs.map((tab) => <button className={classTab === tab.id ? "is-active" : ""} key={tab.id} onClick={() => setClassTab(tab.id)} type="button">{tab.label}</button>)}</nav>
      {classTab === "trainings" ? renderTrainingsPanel() : null}
      {classTab === "members" ? renderMembersPanel() : null}
      {classTab === "student-data" ? renderStudentDataPanel() : null}
      {classTab === "settings" ? renderSettingsPanel() : null}
    </div>;
  }
  function renderTrainingsPanel() {
    return <PracticeTrainingPanel
      analytics={analytics}
      draft={task}
      onCreate={createTraining}
      onOpenTraining={(training) => setOpenTrainingId(training.id)}
      onShowDraftsChange={setShowDrafts}
      onStatusChange={(training, status) => { void setTrainingStatus(training, status); }}
      readOnly={selected?.archived === true}
      setDraft={setTask}
      showDrafts={showDrafts}
      trainings={trainings}
    />;
  }
  function renderMembersPanel() {
    const isArchived = selected?.archived === true;
    return <section className="panel content-panel"><div className="panel-title"><div><h2>学生管理</h2>{isArchived ? <p>归档班级仅保留历史成员记录，不能再调整名单。</p> : null}</div><strong>{members.length}</strong></div><div className="member-list">{members.map((member) => <div className="member-row" key={member.id}><span className="avatar">{member.username[0]?.toUpperCase()}</span><p><strong>{member.username}</strong><small>{member.email}</small></p>{isArchived ? null : <button onClick={() => void removeMember(member.id, member.username)} type="button">移出</button>}</div>)}{members.length === 0 ? <p className="muted">{isArchived ? "归档时没有学生成员。" : "暂时还没有学生，从下方添加。"}</p> : null}</div>{isArchived ? null : <div className="member-search"><h3>添加学生</h3><input className="search-input" onChange={(event) => setMemberSearch(event.target.value)} placeholder="搜索学生用户名或邮箱" value={memberSearch} />{memberSearch && <div className="member-search__results">{searchableStudents.map((student) => <button key={student.id} onClick={() => void addMemberById(student.id)} type="button"><span className="avatar">{student.username[0]?.toUpperCase()}</span><p><strong>{student.username}</strong><small>{student.email}</small></p><em>加入</em></button>)}{searchableStudents.length === 0 ? <p className="muted">没有匹配的学生</p> : null}</div>}<div className="excel-import"><div className="excel-import__row"><label className="secondary-button"><input accept=".xlsx" hidden onChange={(event) => void importStudentsFromExcel(event)} type="file" />Excel 导入</label><button className="text-button" onClick={() => void downloadStudentImportTemplate()} type="button">下载模板</button></div></div>{memberAddMessage ? <p className="excel-import__result">{memberAddMessage}</p> : null}</div>}</section>;
  }
  function renderStudentDataPanel() {
    const allStudents = analytics?.students ?? [];
    const smartStudents = new Map((smartAnalytics?.students ?? []).map((student) => [student.id, student]));
    const needsHelp = (student: ClassAnalytics["students"][number]) => student.solvedCount === 0 && student.wrongSubmissions > 0;
    const students = allStudents.filter((student) => {
      if (!student.username.toLowerCase().includes(studentDataSearch.trim().toLowerCase())) return false;
      if (studentDataFilter === "retry") return needsHelp(student);
      if (studentDataFilter === "solved") return student.solvedCount > 0;
      return studentDataFilter === "all" || student.solvedCount === 0;
    }).sort((a, b) => studentDataSort === "name" ? a.username.localeCompare(b.username, "zh-CN") : studentDataSort === "wrong" ? b.wrongSubmissions - a.wrongSubmissions || a.username.localeCompare(b.username, "zh-CN") : b.solvedCount - a.solvedCount || a.username.localeCompare(b.username, "zh-CN"));
    const publishedAnalytics = (analytics?.trainings ?? []).filter((item) => item.status !== "draft" && item.status !== "archived");
    const archivedAnalytics = (analytics?.trainings ?? []).filter((item) => item.status === "archived");
    const chartTrainings = showArchivedTrainingRates ? archivedAnalytics : publishedAnalytics;
    const maxTrend = Math.max(1, ...(smartAnalytics?.dailySolves.map((item) => item.solvedCount) ?? []));
    return <>
      <header className="student-data-header"><div><h2>学生数据</h2><p>按当前班级成员统计，最近 14 天趋势按北京时间汇总。</p></div><div className="student-data-header__actions">
        <button className="export-button" type="button" onClick={() => void loadClass(selectedId).then(() => setMessage("学生数据已刷新")).catch(handleLoadError)}>刷新数据</button><button className="export-button" disabled={!analytics} onClick={() => { if (!analytics) return; downloadClassHtmlReport(analytics, smartAnalytics, selected?.name ?? "班级"); setMessage("HTML 教学成果报告已导出"); }} type="button">HTML</button><button className="export-button" disabled={!analytics} onClick={() => { if (analytics) void downloadAnalyticsExcel(analytics, selected?.name ?? "班级", smartAnalytics).then(() => setMessage("Excel 完整数据已导出")); }} type="button">Excel</button><button className="export-button" disabled={!analytics} onClick={() => { if (!analytics) return; printClassHtmlReport(analytics, smartAnalytics, selected?.name ?? "班级"); }} type="button">打印 PDF</button></div></header>
      <section className="training-data-summary"><div><span>班级人数</span><strong>{analytics?.memberCount ?? 0}</strong><small>当前成员</small></div><div><span>已发布题单数</span><strong>{analytics?.publishedTrainings ?? 0}</strong><small>当前教学任务</small></div><div><span>已完成题次</span><strong>{analytics?.solvedCount ?? 0}</strong><small>当前成员累计</small></div><div><span>错误提交次数</span><strong>{analytics?.wrongSubmissions ?? 0}</strong><small>当前成员累计</small></div></section>
      <section className="training-data-charts"><section className="panel content-panel"><div className="panel-title"><div><h2>各题单完成情况</h2><p>已完成题次 ÷（题目数 × 当前班级学生人数）</p></div><button className="text-button" onClick={() => setShowArchivedTrainingRates((value) => !value)} type="button">{showArchivedTrainingRates ? "查看已发布题单" : "查看已归档题单"}</button></div><div className="completion-bars">{chartTrainings.filter((item) => item.challengeCount > 0).map((item) => <div key={item.id}><span>{item.title}</span><i><b style={{ width: `${item.expectedCompletions ? Math.round(item.completionRate * 100) : 0}%` }} /></i><strong>{item.expectedCompletions ? `${item.solvedCount}/${item.expectedCompletions}完成` : "暂无统计条件"}</strong></div>)}{chartTrainings.length ? null : <p className="muted">{showArchivedTrainingRates ? "暂无已归档题单。" : "暂无已发布题单。"}</p>}</div></section><section className="panel content-panel"><div className="panel-title"><div><h2>最近 14 天完成题次</h2><p>按天统计；零值保留展示。</p></div></div><div className="daily-trend">{(smartAnalytics?.dailySolves ?? []).map((item) => <div key={item.date}><strong>{item.solvedCount}</strong><i style={{ height: `${Math.max(4, Math.round(item.solvedCount / maxTrend * 96))}px` }} /><small>{item.date.slice(5)}</small></div>)}</div></section><section className="panel content-panel"><div className="panel-title"><div><h2>学生完成题次分布</h2><p>0 题次仅表示尚无通关记录，不等同于未参与。</p></div></div><div className="student-distribution"><div><strong>{allStudents.filter((item) => item.solvedCount === 0).length}</strong><span>0 题次</span><small>尚无通关记录</small></div><div><strong>{allStudents.filter((item) => item.solvedCount >= 1 && item.solvedCount <= 5).length}</strong><span>1—5 题次</span></div><div><strong>{allStudents.filter((item) => item.solvedCount >= 6).length}</strong><span>6 题次及以上</span></div></div></section></section>
      <section className="panel content-panel"><div className="panel-title"><div><h2>学生明细</h2><p>筛选仅影响本表，不改变上方全班图表。</p></div><strong>{students.length} 人</strong></div><div className="student-data-toolbar"><input className="search-input" onChange={(event) => setStudentDataSearch(event.target.value)} placeholder="按学生名称搜索" value={studentDataSearch} /><label>筛选<select onChange={(event) => setStudentDataFilter(event.target.value as typeof studentDataFilter)} value={studentDataFilter}><option value="all">全部学生</option><option value="solved">有通关记录</option><option value="unsolved">无通关记录</option><option value="retry">已答错且尚未通关（{allStudents.filter(needsHelp).length} 人）</option></select></label><label>排序<select onChange={(event) => setStudentDataSort(event.target.value as typeof studentDataSort)} value={studentDataSort}><option value="solved">完成题次</option><option value="wrong">错误次数</option><option value="name">姓名</option></select></label></div><div className="student-data-table"><div className="student-data-table__head"><span>学生</span><span>已完成题次</span><span>错误提交次数</span><span>最近通关时间</span><span>操作</span></div>{students.map((student) => { const details = smartStudents.get(student.id)?.completedChallenges ?? []; const latest = details.toSorted((a, b) => b.solvedAt.localeCompare(a.solvedAt))[0]; const expanded = expandedStudentId === student.id; return <div className="student-data-table__group" key={student.id}><div><strong>{student.username}</strong><span>{student.solvedCount}</span><span>{student.wrongSubmissions}</span><span>{latest ? new Date(latest.solvedAt).toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false }) : "—"}</span><button className="text-button" onClick={() => setExpandedStudentId(expanded ? null : student.id)} type="button">{expanded ? "收起" : "查看明细"}</button></div>{expanded ? <section className="student-completion-detail"><strong>已通关题目</strong>{details.length ? details.map((item) => <p key={`${item.title}-${item.solvedAt}`}><b>{item.title}</b><span>{item.category} · {new Date(item.solvedAt).toLocaleString("zh-CN", { hour12: false })} · 提交 {item.submissionCount} 次</span></p>) : <p className="muted">尚无通关记录。</p>}</section> : null}</div>; })}{students.length ? null : <p className="muted">暂无匹配学生。</p>}</div></section>
    </>;
  }
  function renderSettingsPanel() {
    if (selected?.archived) return <section className="panel content-panel class-settings-panel"><p className="muted">该班级已归档，仅保留历史数据。</p></section>;
    return <section className="panel content-panel class-settings-panel"><form className="class-settings-form" onSubmit={saveClassSettings}><label><span>班级名称</span><input maxLength={120} onChange={(event) => setClassName(event.target.value)} required value={className} /></label><button className="primary-button" type="submit">保存名称</button></form><div className="class-settings-panel__danger"><strong>归档班级</strong><button className="danger-button" onClick={() => void archiveAndExitClass()} type="button">归档</button></div></section>;
  }
  function renderClassList() {
    const isArchivedView = classListView === "archived";
    return <div className="class-list-page class-list-page--refined"><header className="my-classes-hero"><div><h1>{isArchivedView ? "已归档班级" : "课后靶场实践"}</h1><p>{isArchivedView ? "查看已结束班级保留的题单、成员和训练数据。" : "按班级组织靶场题单，学生完成挑战后查看真实通关进度。"}</p></div><div className="my-classes-hero__actions"><div className="my-classes-hero__count"><strong>{visibleClasses.length}</strong><span>{isArchivedView ? "个已归档班级" : "个班级"}</span></div><button className="secondary-button" onClick={() => { setClassListView((view) => view === "archived" ? "active" : "archived"); setNewClassOpen(false); }} type="button">{isArchivedView ? "返回班级管理" : `已归档班级${archivedClasses.length ? ` (${archivedClasses.length})` : ""}`}</button>{isArchivedView ? null : <button className="primary-button" onClick={() => setNewClassOpen((open) => !open)} type="button"><span aria-hidden="true">+</span>{newClassOpen ? "收起" : "新建班级"}</button>}</div></header><section className="class-entries" aria-label={isArchivedView ? "已归档班级列表" : "我的班级列表"}>{visibleClasses.map((item) => <article className="class-entry-card" key={item.id}><div className="class-entry-card__mark" aria-hidden="true">班</div><div className="class-entry-card__body"><h2>{item.name}</h2><p>{item.memberCount} 名学生</p></div><button className="class-entry-card__action" onClick={() => openClass(item)} type="button">查看班级详情 <span aria-hidden="true">→</span></button></article>)}{visibleClasses.length === 0 ? <p className="muted">{isArchivedView ? "暂无已归档班级。" : "暂无班级，创建一个新的实践空间开始教学。"}</p> : null}{isArchivedView ? null : <button className="class-entry-card class-entry-card--new" onClick={() => setNewClassOpen((open) => !open)} type="button"><span className="class-entry-card__plus" aria-hidden="true">+</span><span className="class-entry-card__new-label">新建班级</span><span className="class-entry-card__new-hint">创建一个新的实践空间</span></button>}</section>{!isArchivedView && newClassOpen ? <section className="panel new-class-panel"><div className="panel-title"><div><h2>创建一个班级</h2></div></div><form className="compact-form" onSubmit={createClass}><input maxLength={120} onChange={(event) => setNewClassName(event.target.value)} placeholder="例如：网络安全实践 1 班" required value={newClassName} /><textarea maxLength={1000} onChange={(event) => setNewClassDescription(event.target.value)} placeholder="一句班级说明（可选）" value={newClassDescription} /><button className="primary-button" type="submit">创建班级</button></form></section> : null}</div>;
  }

  const isAIWorkspace = activeSection === "ai" || activeSection === "generate";
  return <TeacherShell activeSection={activeSection} onSectionChange={(section) => { setMessage(""); setActiveSection(section); setClassPageOpen(false); setOpenTrainingId(null); setShowDrafts(false); }}><>{message ? <p className="notice" role="status">{message}</p> : null}<div className={isAIWorkspace ? "workspace-region workspace-region--ai" : "workspace-region"} key={activeSection}>{activeSection === "classes" ? renderClassesSection() : null}{activeSection === "notifications" ? <TeacherNotifications /> : null}{activeSection === "bank" ? <TeacherChallengeBank /> : null}{activeSection === "docker" ? <DockerChallengeManager /> : null}{activeSection === "generate" ? <QuestionGenerator /> : null}{activeSection === "ai" ? <LazyAIChatPage audience="teacher" /> : null}{activeSection === "profile" ? <TeacherProfile /> : null}</div></></TeacherShell>;
}
