"use client";

import { useEffect, useState } from "react";
import type { FormEvent } from "react";

import { difficultyLabel } from "@/components/challenge/labels";
import { ApiError, apiFetch, arenaEntryHref } from "@/lib/api/client";
import type { ArenaInstanceView, DockerChallenge, DockerGuideStep, DockerTeachingGuide, ItemResponse } from "@/types/platform";

type ProxyMethod = "GET" | "HEAD" | "POST" | "PUT" | "PATCH" | "DELETE" | "OPTIONS";
type FormState = { title: string; description: string; category: string; difficulty: "easy" | "medium" | "hard"; image: string; port: string; allowedMethods: ProxyMethod[]; teachingGuide: DockerTeachingGuide };

const proxyMethodChoices: ProxyMethod[] = ["GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"];
const digestPattern = /^[A-Za-z0-9][A-Za-z0-9._:/-]*@sha256:[a-f0-9]{64}$/;
const defaultPitfalls = "仅在题目提供的隔离服务范围内验证，不把页面提示当作最终结论。";
const defaultHintStrategy = "先让学生描述已观察到的现象，再给出下一步最小验证动作。";

function newGuide(): DockerTeachingGuide { return { principles: "", learningObjectives: "", environment: "", keyObservations: "", steps: [{ action: "", evidence: "" }], commonPitfalls: defaultPitfalls, hintStrategy: defaultHintStrategy }; }
function newForm(): FormState { return { title: "", description: "", category: "web", difficulty: "easy", image: "", port: "8080", allowedMethods: ["GET", "HEAD"], teachingGuide: newGuide() }; }
function errorText(error: unknown) { return error instanceof ApiError ? error.message : "操作失败，请稍后重试"; }
function cloneGuide(guide: DockerTeachingGuide): DockerTeachingGuide { return { ...guide, steps: guide.steps.map((step) => ({ ...step })) }; }
function formatTime(value: string) { const date = new Date(value); return Number.isNaN(date.getTime()) ? "刚刚" : new Intl.DateTimeFormat("zh-CN", { dateStyle: "medium", timeStyle: "short", hour12: false }).format(date); }
function guideReady(guide: DockerTeachingGuide) { return [guide.principles, guide.learningObjectives, guide.environment].every((value) => value.trim().length >= 8) && guide.steps.length >= 1 && guide.steps.length <= 3 && guide.steps.every((step) => step.action.trim().length >= 8 && step.evidence.trim().length >= 6); }
function guidePayload(guide: DockerTeachingGuide) { return { ...guide, keyObservations: guide.steps.map((step) => step.evidence.trim()).filter(Boolean).join("；") }; }

export function DockerChallengeManager() {
  const [items, setItems] = useState<DockerChallenge[]>([]);
  const [form, setForm] = useState<FormState>(newForm);
  const [editingId, setEditingId] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [workingId, setWorkingId] = useState("");
  const [testURL, setTestURL] = useState("");
  const [activeTest, setActiveTest] = useState<{ id: string; challengeId: string } | null>(null);
  const [notice, setNotice] = useState<{ text: string; error?: boolean } | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    apiFetch<ItemResponse<DockerChallenge>>("challenges/docker", { signal: controller.signal })
      .then((result) => { if (!controller.signal.aborted) setItems(result.items ?? []); })
      .catch((error) => { if (!controller.signal.aborted) setNotice({ text: errorText(error), error: true }); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, []);
  function updateField<K extends Exclude<keyof FormState, "teachingGuide">>(key: K, value: FormState[K]) { setForm((current) => ({ ...current, [key]: value })); }
  function updateGuide(key: "principles" | "learningObjectives" | "environment", value: string) { setForm((current) => ({ ...current, teachingGuide: { ...current.teachingGuide, [key]: value } })); }
  function updateStep(index: number, key: keyof DockerGuideStep, value: string) { setForm((current) => ({ ...current, teachingGuide: { ...current.teachingGuide, steps: current.teachingGuide.steps.map((step, position) => position === index ? { ...step, [key]: value } : step) } })); }
  function addStep() { setForm((current) => current.teachingGuide.steps.length >= 3 ? current : ({ ...current, teachingGuide: { ...current.teachingGuide, steps: [...current.teachingGuide.steps, { action: "", evidence: "" }] } })); }
  function removeStep(index: number) { setForm((current) => current.teachingGuide.steps.length <= 1 ? current : ({ ...current, teachingGuide: { ...current.teachingGuide, steps: current.teachingGuide.steps.filter((_, position) => position !== index) } })); }
  function toggleAllowedMethod(method: ProxyMethod) { if (method === "GET" || method === "HEAD") return; setForm((current) => ({ ...current, allowedMethods: current.allowedMethods.includes(method) ? current.allowedMethods.filter((item) => item !== method) : [...current.allowedMethods, method] })); }
  function cancelEdit() { setForm(newForm()); setEditingId(""); setNotice(null); }

  function edit(item: DockerChallenge) {
    if (item.published || workingId || activeTest?.challengeId === item.id) return;
    const guide = cloneGuide(item.teachingGuide);
    guide.commonPitfalls ||= defaultPitfalls;
    guide.hintStrategy ||= defaultHintStrategy;
    setForm({ title: item.title, description: item.description, category: item.category, difficulty: item.difficulty, image: item.image, port: String(item.port), allowedMethods: item.allowedMethods, teachingGuide: guide });
    setEditingId(item.id); setTestURL(""); setNotice({ text: "正在编辑草稿。保存修改后需要重新测试。" });
  }

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault(); if (saving) return;
    if (!digestPattern.test(form.image.trim())) { setNotice({ text: "镜像地址需使用完整且固定的 sha256 摘要，例如 registry.example.com/course/app@sha256:…", error: true }); return; }
    if (!guideReady(form.teachingGuide)) { setNotice({ text: "请填写教学重点、学习目标、环境说明，并为每个步骤写清操作方向和观察证据。", error: true }); return; }
    setSaving(true); setNotice(null); setTestURL("");
    const payload = { ...form, image: form.image.trim(), port: Number(form.port), teachingGuide: guidePayload(form.teachingGuide) };
    try { const saved = await apiFetch<DockerChallenge>(editingId ? `challenges/docker/${editingId}` : "challenges/docker", { method: editingId ? "PATCH" : "POST", body: JSON.stringify(payload) }); setItems((current) => editingId ? current.map((item) => item.id === saved.id ? saved : item) : [saved, ...current]); setForm(newForm()); setEditingId(""); setNotice({ text: "草稿已保存。下一步启动测试，确认镜像服务能正常打开。" }); } catch (error) { setNotice({ text: errorText(error), error: true }); } finally { setSaving(false); }
  }

  async function test(item: DockerChallenge) {
    if (workingId || activeTest) { setNotice({ text: "请先结束当前测试环境，再启动新的测试。", error: true }); return; }
    setWorkingId(item.id); setNotice(null); setTestURL("");
    try { const instance = await apiFetch<ArenaInstanceView>("arena/test-instances", { method: "POST", body: JSON.stringify({ challengeId: item.id, revisionId: item.revisionId }), timeoutMs: 55_000 }); const href = instance.entryUrl ? arenaEntryHref(instance.entryUrl) : ""; setTestURL(href); setActiveTest({ id: instance.id, challengeId: item.id }); setItems((current) => current.map((entry) => entry.id === item.id ? { ...entry, testedAt: new Date().toISOString() } : entry)); setNotice({ text: href ? "测试环境已启动，验证通过后即可发布；结束测试不会取消本次验证。" : "测试环境已启动，但暂未返回入口地址。" }); } catch (error) { setNotice({ text: errorText(error), error: true }); } finally { setWorkingId(""); }
  }

  async function closeTest() { if (!activeTest || workingId) return; setWorkingId(activeTest.challengeId); setNotice(null); try { await apiFetch<void>(`arena/instances/${activeTest.id}`, { method: "DELETE" }); setActiveTest(null); setTestURL(""); setNotice({ text: "测试环境已结束。本次验证结果已保留，可以发布。" }); } catch (error) { setNotice({ text: errorText(error), error: true }); } finally { setWorkingId(""); } }
  async function publish(item: DockerChallenge) { if (workingId || item.published || !item.testedAt) return; setWorkingId(item.id); setNotice(null); try { const updated = await apiFetch<DockerChallenge>(`challenges/docker/${item.id}/publish`, { method: "POST" }); setItems((current) => current.map((entry) => entry.id === updated.id ? updated : entry)); setNotice({ text: "题目已发布到题库，现在可加入班级题单。" }); } catch (error) { setNotice({ text: errorText(error), error: true }); } finally { setWorkingId(""); } }
  async function remove(item: DockerChallenge) { if (workingId || !window.confirm(`确认删除「${item.title}」？`)) return; setWorkingId(item.id); setNotice(null); try { await apiFetch<void>(`challenges/${item.id}`, { method: "DELETE" }); setItems((current) => current.filter((entry) => entry.id !== item.id)); if (editingId === item.id) cancelEdit(); setNotice({ text: "镜像题已删除。" }); } catch (error) { setNotice({ text: errorText(error), error: true }); } finally { setWorkingId(""); } }

  return <div className="docker-challenge-page">
    <header className="docker-challenge-hero"><div><span className="eyebrow">镜像题工作流</span><h1>导入镜像题</h1><p>粘贴已构建的镜像，写下课堂引导，再由平台使用已配置的 Sealos 环境完成测试与发布。</p></div><div className="docker-challenge-hero__rule"><strong>3 步</strong><span>填写 → 测试 → 发布</span></div></header>
    {notice ? <p className={notice.error ? "notice notice--error" : "notice"} role={notice.error ? "alert" : "status"}>{notice.text}</p> : null}
    <section className="panel docker-create-panel"><div className="panel-title"><div><h2>{editingId ? "修改草稿" : "新建镜像题"}</h2><p>平台会从环境变量读取 Sealos 凭据与镜像拉取配置；教师不需要填写这些信息。</p></div></div>
      <form className="docker-form" onSubmit={(event) => void save(event)}>
        <label><span>题目名称</span><input maxLength={160} onChange={(event) => updateField("title", event.target.value)} placeholder="例如：订单服务越权访问" required value={form.title} /></label>
        <label><span>题目说明</span><textarea maxLength={20_000} onChange={(event) => updateField("description", event.target.value)} placeholder="说明学生目标、入口与完成标准，不写具体解法。" required rows={3} value={form.description} /></label>
        <label><span>镜像地址</span><input onChange={(event) => updateField("image", event.target.value)} placeholder="registry.example.com/course/app@sha256:…" required value={form.image} /><small>请使用已推送、带 sha256 摘要的完整镜像地址。平台默认连接容器的 8080 端口。</small></label>
        <section className="docker-guide" aria-labelledby="docker-guide-title"><header><div><span>课堂引导</span><h3 id="docker-guide-title">写给学生与 AI 的最小教学路线</h3></div><p className={guideReady(form.teachingGuide) ? "docker-guide__status is-ready" : "docker-guide__status"}>{guideReady(form.teachingGuide) ? "引导已完整" : "还需补齐引导"}</p></header>
          <div className="docker-guide__grid"><label><span>教学重点</span><textarea minLength={8} maxLength={600} onChange={(event) => updateGuide("principles", event.target.value)} placeholder="例如：对象归属校验与服务端授权边界。" required rows={2} value={form.teachingGuide.principles} /></label><label><span>学习目标</span><textarea minLength={8} maxLength={600} onChange={(event) => updateGuide("learningObjectives", event.target.value)} placeholder="例如：建立正常访问基线，并识别授权校验缺口。" required rows={2} value={form.teachingGuide.learningObjectives} /></label></div>
          <label><span>环境说明</span><textarea minLength={8} maxLength={1000} onChange={(event) => updateGuide("environment", event.target.value)} placeholder="说明可使用的账号、入口、数据范围与限制。" required rows={2} value={form.teachingGuide.environment} /></label>
          <div className="docker-guide__steps"><div className="docker-guide__steps-title"><div><span>引导步骤</span><small>1–3 步；每步写清学生应观察到什么</small></div>{form.teachingGuide.steps.length < 3 ? <button className="text-button" onClick={addStep} type="button">添加一步</button> : null}</div>{form.teachingGuide.steps.map((step, index) => <article className="docker-guide-step" key={index}><div className="docker-guide-step__number">{index + 1}</div><div><label><span>操作或观察方向</span><textarea minLength={8} maxLength={300} onChange={(event) => updateStep(index, "action", event.target.value)} placeholder="例如：先记录当前账号访问自身对象时的正常响应。" required rows={2} value={step.action} /></label><label><span>学生应看到的证据</span><input minLength={6} maxLength={220} onChange={(event) => updateStep(index, "evidence", event.target.value)} placeholder="例如：能说明状态码和关键页面字段。" required value={step.evidence} /></label></div>{form.teachingGuide.steps.length > 1 ? <button aria-label={`删除第 ${index + 1} 步`} className="text-button docker-guide-step__remove" onClick={() => removeStep(index)} type="button">删除</button> : null}</article>)}</div>
        </section>
        <details className="docker-advanced"><summary>高级设置（仅在镜像不使用默认端口或需要提交表单时展开）</summary><div className="docker-form__grid"><label><span>容器端口</span><input inputMode="numeric" min="1" max="65535" onChange={(event) => updateField("port", event.target.value)} required type="number" value={form.port} /></label><label><span>分类</span><input maxLength={32} onChange={(event) => updateField("category", event.target.value)} value={form.category} /></label><label><span>难度</span><select onChange={(event) => updateField("difficulty", event.target.value as FormState["difficulty"])} value={form.difficulty}>{Object.entries(difficultyLabel).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></label></div><fieldset className="docker-methods"><legend>允许的请求方法</legend><p>默认只读；只有题目确实需要提交数据时才勾选其他方法。</p><div>{proxyMethodChoices.map((method) => <label key={method}><input checked={form.allowedMethods.includes(method)} disabled={method === "GET" || method === "HEAD"} onChange={() => toggleAllowedMethod(method)} type="checkbox" /><span>{method}</span></label>)}</div></fieldset></details>
        <div className="docker-form__actions"><button className="primary-button" disabled={saving} type="submit">{saving ? "保存中…" : editingId ? "保存修改" : "保存草稿"}</button>{editingId ? <button className="secondary-button" onClick={cancelEdit} type="button">取消编辑</button> : null}<span>保存后须完成一次成功测试，才能发布。</span></div>
      </form>
    </section>
    <section className="panel docker-list-panel"><div className="panel-title"><div><h2>我的镜像题</h2><p>测试成功后才能发布；已发布题目会出现在题库管理中。</p></div><strong>{items.length}</strong></div><div className="docker-list">{loading ? <p className="muted">正在读取镜像题…</p> : null}{!loading && items.length === 0 ? <p className="muted">还没有镜像题，从上方保存第一道草稿。</p> : null}{items.map((item) => <article className="docker-item" key={item.id}><div className="docker-item__main"><div className="docker-item__title"><span className={`status-pill ${item.published ? "status-pill--published" : ""}`}>{item.published ? "已发布" : item.testedAt ? "已验证" : "待测试"}</span><h3>{item.title}</h3></div><p>{item.description}</p><code>{item.image}</code><small>{item.category} · {difficultyLabel[item.difficulty]} · 端口 {item.port} · {formatTime(item.updatedAt)}</small></div><div className="docker-item__actions">{item.published ? null : <button className="secondary-button" disabled={Boolean(workingId) || activeTest?.challengeId === item.id} onClick={() => edit(item)} type="button">编辑</button>}<button className="secondary-button" disabled={Boolean(workingId) || Boolean(activeTest)} onClick={() => void test(item)} type="button">{workingId === item.id ? "启动中…" : item.testedAt ? "重新测试" : "启动测试"}</button>{item.published ? null : <button className="primary-button" disabled={Boolean(workingId) || !item.testedAt} onClick={() => void publish(item)} type="button">发布</button>}<button className="text-button" disabled={Boolean(workingId) || activeTest?.challengeId === item.id} onClick={() => void remove(item)} type="button">删除</button></div></article>)}</div>{activeTest ? <div className="docker-test-link"><strong>测试环境运行中</strong>{testURL ? <a href={testURL} rel="noreferrer" target="_blank">打开测试环境 ↗</a> : <span>入口地址暂不可用。</span>}<button className="secondary-button" disabled={Boolean(workingId)} onClick={() => void closeTest()} type="button">{workingId === activeTest.challengeId ? "结束中…" : "结束测试"}</button></div> : null}</section>
  </div>;
}
