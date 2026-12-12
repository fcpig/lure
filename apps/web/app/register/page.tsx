"use client";

import { FormEvent, useState } from "react";
import Link from "next/link";

export default function RegisterPage() {
  const [submitted, setSubmitted] = useState(false);
  function submit(event: FormEvent<HTMLFormElement>) { event.preventDefault(); setSubmitted(true); }
  return <main className="simple-page"><section className="simple-card"><Link className="site-brand" href="/"><span>L</span><strong>LURE</strong></Link><p className="kicker">演示申请</p><h1>申请体验账号</h1><p>此页面只模拟申请，不会创建真实账号。测试账号由项目固定数据提供。</p><form className="compact-form" onSubmit={submit}><input placeholder="姓名" required /><input placeholder="联系邮箱" required type="email" /><textarea placeholder="用途说明" required />{submitted ? <p className="success-note" role="status">申请已模拟提交，请联系教师。</p> : null}<button className="primary-button" type="submit">模拟提交</button></form><Link className="plain-link" href="/login">返回登录</Link></section></main>;
}
