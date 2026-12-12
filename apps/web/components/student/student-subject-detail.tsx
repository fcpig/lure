"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";

import { apiFetch } from "@/lib/api/client";
import { subjectDetails } from "@/lib/student-subjects";
import { StudentShell, type StudentSection } from "@/components/student/student-shell";

export function StudentSubjectDetail({ slug }: { slug: string }) {
  const router = useRouter();
  const subject = subjectDetails[slug];
  const [result, setResult] = useState<{ slug: string; items: Array<{ trainingId: string; trainingChallengeId: string; title: string; difficulty: string; status: string }>; failed?: boolean }>();
  const loadingQuestions = result?.slug !== slug;
  const questions = loadingQuestions ? [] : result.items;
  const onSectionChange = (section: StudentSection) => router.push(`/student${section === "classes" ? "" : `?section=${section}`}`);

  useEffect(() => {
    if (!subject) return;
    let active = true;
    apiFetch<{ items: Array<{ trainingId: string; trainingChallengeId: string; title: string; difficulty: string; status: string }> }>(`learning/knowledge-points/${encodeURIComponent(slug)}/challenges`)
      .then((data) => { if (active) setResult({ slug, items: data.items }); })
      .catch(() => { if (active) setResult({ slug, items: [], failed: true }); });
    return () => { active = false; };
  }, [slug, subject]);

  if (!subject) {
    return (
      <StudentShell activeSection="subjects" onSectionChange={onSectionChange}>
        <div className="workspace-region"><section className="subject-detail"><button className="subject-detail__back" onClick={() => router.push("/student?section=subjects")} type="button">← 返回学科体系</button><h1>未找到该知识点</h1></section></div>
      </StudentShell>
    );
  }

  return (
    <StudentShell activeSection="subjects" onSectionChange={onSectionChange}>
      <div className="workspace-region">
        <section className="subject-detail">
          <button className="subject-detail__back" onClick={() => router.push("/student?section=subjects")} type="button">← 返回学科体系</button>
          <p className="subject-map__eyebrow">KNOWLEDGE MODULE</p>
          <p className="subject-detail__path">{subject.path}</p>
          <h1>{subject.title}</h1>
          <p className="subject-detail__introduction">{subject.introduction}</p>

          <div className="subject-detail__content" aria-label={`${subject.title}学习内容`}>
            {subject.sections.map((section, index) => (
              <article className="subject-detail__section" key={section.title}>
                <span>{String(index + 1).padStart(2, "0")}</span>
                <div><h2>{section.title}</h2><p>{section.content}</p></div>
              </article>
            ))}
          </div>

          <aside className="subject-detail__ai-note">
            <span aria-hidden="true">✦</span>
            <p>想结合案例、命令输出或自己的疑问继续拆解？</p>
            <Link href="/student?section=ai">前往 AI 对话深入交流 →</Link>
          </aside>

          <section className="subject-detail__questions" aria-labelledby="subject-questions-title">
            <header><div><p className="subject-map__eyebrow">PRACTICE AREA</p><h2 id="subject-questions-title">对应题目</h2></div><span>{questions.length} 道</span></header>
            {loadingQuestions ? <p className="muted">正在加载可用练习…</p> : result?.failed ? <p role="alert">读取练习失败，请刷新重试。</p> : questions.length ? <ul>{questions.map((question) => <li key={question.trainingChallengeId}><strong>{question.title}</strong><small>{question.difficulty} · {question.status === "solved" ? "已完成" : "待练习"}</small><Link href={`/student?section=bank&trainingId=${encodeURIComponent(question.trainingId)}&challengeId=${encodeURIComponent(question.trainingChallengeId)}`}>{question.status === "solved" ? "查看记录" : "开始练习"} →</Link></li>)}</ul> : <div className="subject-detail__questions-empty"><span aria-hidden="true">⌁</span><p>暂无对应题目</p><small>老师在题单中关联知识点并开放后，练习会显示在这里。</small></div>}
          </section>
        </section>
      </div>
    </StudentShell>
  );
}
