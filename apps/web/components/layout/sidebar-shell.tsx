"use client";

import type { ReactNode } from "react";
import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";

import { ApiError, apiFetch } from "@/lib/api/client";
import { DesktopAssistantDownload } from "@/components/layout/desktop-assistant-download";
import { notifySessionChange, rememberTabUser, tabUserChanged } from "@/lib/auth/session-sync";
import type { CurrentUser, UserRole } from "@/types/auth";

const roleRoutes: Record<UserRole, string> = { student: "/student", teacher: "/teacher", admin: "/admin" };
const roleLabels: Record<UserRole, string> = { student: "学生工作台", teacher: "教师工作台", admin: "管理员工作台" };

export type SidebarNavItem = { id: string; label: string; icon: ReactNode };

export function SidebarShell({
  role,
  navItems,
  activeSection,
  onSectionChange,
  children,
}: {
  role: UserRole;
  navItems: readonly SidebarNavItem[];
  activeSection: string;
  onSectionChange: (id: string) => void;
  children: ReactNode;
}) {
  const router = useRouter();
  const [user, setUser] = useState<CurrentUser | null>(null);
  const [failed, setFailed] = useState(false);
  const [loggingOut, setLoggingOut] = useState(false);
  const [logoutError, setLogoutError] = useState("");

  useEffect(() => {
    let active = true;
    apiFetch<CurrentUser>("auth/me")
      .then((current) => {
        if (!active) return;
        if (tabUserChanged(current.id)) {
          router.replace("/login");
          return;
        }
        if (current.role !== role) {
          router.replace(roleRoutes[current.role]);
          return;
        }
        rememberTabUser(current.id);
        setUser(current);
      })
      .catch((error: unknown) => {
        if (!active) return;
        if (error instanceof ApiError && error.status === 401) {
          router.replace("/login");
          return;
        }
        setFailed(true);
      });
    return () => { active = false; };
  }, [role, router]);

  async function logout() {
    if (loggingOut) return;
    setLoggingOut(true);
    try {
      await apiFetch<void>("auth/logout", { method: "POST" });
      notifySessionChange();
      router.replace("/login");
    } catch (error) {
      setLogoutError(error instanceof ApiError ? error.message : "退出登录失败，请重试");
      setLoggingOut(false);
    }
  }

  if (failed) {
    return <main className="center-state"><p>暂时无法连接后端。</p><button onClick={() => location.reload()} type="button">重新连接</button></main>;
  }
  if (!user) {
    return <main className="center-state"><span className="loader" /><p>正在确认身份</p></main>;
  }

  return (
    <div className="teacher-shell">
      <aside className="teacher-nav" aria-label={`${roleLabels[role]}导航`}>
        <div className="teacher-nav__brand">
          <span>L</span>
          <strong className="teacher-nav__label">LURE</strong>
        </div>
        <nav className="teacher-nav__menu">
          {navItems.map((item) => (
            <button
              aria-current={activeSection === item.id ? "page" : undefined}
              className={activeSection === item.id ? "is-active" : ""}
              key={item.id}
              onClick={() => onSectionChange(item.id)}
              type="button"
            >
              <span className="teacher-nav__tile">{item.icon}</span>
              <span className="teacher-nav__label"><strong>{item.label}</strong></span>
            </button>
          ))}
        </nav>
        <div className="teacher-nav__footer">
          <DesktopAssistantDownload
            className="teacher-nav__logout"
            title="Lure 助手"
          >
            <span className="teacher-nav__tile">
              <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24">
                <path d="M12 3v12" />
                <path d="m7 10 5 5 5-5" />
                <path d="M5 21h14" />
              </svg>
            </span>
            <span className="teacher-nav__label">Lure 助手</span>
          </DesktopAssistantDownload>
          <button className="teacher-nav__logout" disabled={loggingOut} onClick={logout} type="button">
            <span className="teacher-nav__tile">
              <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24">
                <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2V5a2 2 0 0 1 2-2h4" />
                <path d="M16 17l5-5-5-5" />
                <path d="M21 12H9" />
              </svg>
            </span>
            <span className="teacher-nav__label">{loggingOut ? "退出中…" : "退出登录"}</span>
          </button>
          {logoutError ? <p className="notice" role="alert">{logoutError}</p> : null}
        </div>
      </aside>
      <main className="teacher-shell__main">{children}</main>
    </div>
  );
}
