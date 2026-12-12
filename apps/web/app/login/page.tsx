import { LoginForm } from "@/components/auth/login-form";

export const metadata = { title: "登录" };

export default function LoginPage() {
  return <main className="auth-page cloud-entry"><section className="auth-stage"><div className="auth-welcome"><div><p className="kicker">WELCOME BACK</p><h1><span className="gradient-word">LURE</span> 智能靶场</h1><p>为网络安全课堂提供稳定、清晰的训练与管理空间。</p></div><div className="auth-signal" aria-hidden="true"><span><i /></span><span><i /></span><span><i /></span></div></div><LoginForm /></section></main>;
}
