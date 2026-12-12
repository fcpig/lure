import Link from "next/link";

import { DesktopAssistantDownload } from "@/components/layout/desktop-assistant-download";
import { SiteHeader } from "@/components/layout/site-header";

export default function HomePage() {
  return (
    <div className="landing cloud-entry">
      <SiteHeader />
      <main>
        <section className="landing-section landing-hero" id="home">
          <div className="hero-copy">
            <h1><em>网络安全学科</em><span className="hero-title-dark">智能靶场</span></h1>
            <div className="hero-actions">
              <Link className="primary-button" href="/login">登录平台 <span>→</span></Link>
              <DesktopAssistantDownload className="secondary-button hero-download">下载桌面助手 <span>↓</span></DesktopAssistantDownload>
            </div>
          </div>
          <aside className="hero-photo-slot" aria-label="AI 网络安全智能靶场视觉图">
            <div className="photo-slot-inner photo-slot-inner--image">
              <svg viewBox="0 0 400 400" width="100%" height="100%" aria-hidden="true">
                <path d="M200 32 342 86v99q0 115-142 183Q58 300 58 185V86Z" fill="#e2efff" stroke="#2865cc" strokeWidth="10" />
                <path d="m132 192 48 48 90-96" fill="none" stroke="#2865cc" strokeWidth="22" strokeLinecap="round" strokeLinejoin="round" />
              </svg>
            </div>
          </aside>
        </section>

        <section className="landing-section landing-about" id="about">
          <div className="section-index" aria-hidden="true"><i /></div>
          <div className="about-intro">
            <div className="landing-heading"><h2><span>把学科知识，</span><span>带进每次训练。</span></h2></div>
            <div className="about-copy"><p>面向一流学科建设，把网络安全知识、实践训练与教师教学组织连接起来，支持学生从“学知识”走向“强能力”。</p><p>通过配置模型接入网络安全学科 RAG 知识库，让问题理解、概念讲解与训练场景彼此连通。</p></div>
          </div>
          <div className="capability-grid" aria-label="模型与知识能力">
            <article><span>01</span><h3>学科 RAG</h3><p>用可追溯的网络安全知识，为课堂提问和训练理解提供上下文。</p></article>
            <article><span>02</span><h3>模型接入</h3><p>结合课程术语、训练任务与学习记录提供提示。</p></article>
            <article><span>03</span><h3>训练相连</h3><p>知识库与题目、班级和练习场景连接，减少学习中的信息断层。</p></article>
          </div>
        </section>

        <section className="landing-section landing-workflow landing-workflow--student">
          <div className="workflow-copy"><h2>每次练习，<br />都留下记录。</h2><p>平台汇总练习完成情况与知识点进展，并给出精简的学习计划；通用对话只讲解网络安全知识，不读取或解答题目。</p></div>
          <ol className="workflow-list" aria-label="学生学习支持路径">
            <li>
              <span>01</span>
              <div><strong>学习进展</strong><small>看见完成了什么，也知道下一步练什么</small></div>
            </li>
            <li><span>02</span><div><strong>引导式提示</strong><small>卡住时给你一条可执行的线索，不直接透露答案</small></div></li>
            <li><span>03</span><div><strong>个性化教学</strong><small>根据能力变化，安排更合适的下一次训练</small></div></li>
          </ol>
        </section>

        <section className="landing-section landing-workflow landing-workflow--management">
          <div className="workflow-copy"><h2>让班级与题目，<br />各得其所。</h2><p>从题目建设、题单发布到班级管理，教师在同一工作台完成日常教学组织，并清晰掌握训练进展。</p></div>
          <ol className="workflow-list">
            <li><span>01</span><div><strong>智能班级管理</strong><small>一起看成员进展，及时找到需要帮助的同学</small></div></li>
            <li><span>02</span><div><strong>题目高效编排</strong><small>整理题库与题单，把合适的练习发给对应班级</small></div></li>
            <li><span>03</span><div><strong>教学持续优化</strong><small>根据真实数据，调整训练节奏与课堂重点</small></div></li>
          </ol>
          <footer className="landing-footer"><span>LURE · 网络安全智能教学平台</span><span>从知识理解到训练管理</span></footer>
        </section>
      </main>
    </div>
  );
}
