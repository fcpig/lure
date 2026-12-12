"use client";

import type { ReactNode } from "react";

import { SidebarShell, type SidebarNavItem } from "@/components/layout/sidebar-shell";

export type StudentSection = "classes" | "subjects" | "bank" | "learning" | "notifications" | "profile" | "ai";

function SectionIcon({ id }: { id: StudentSection }) {
  if (id === "classes") {
    return (
      <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24">
        <path d="M4 5a2 2 0 0 1 2-2h13v16H6a2 2 0 0 0-2 2V5z" />
        <path d="M4 19a2 2 0 0 1 2-2h13" />
      </svg>
    );
  }
  if (id === "bank") {
    return (
      <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24">
        <path d="M12 3 3 8l9 5 9-5-9-5z" />
        <path d="M3 13l9 5 9-5" />
        <path d="M3 17.5 12 22l9-4.5" />
      </svg>
    );
  }
  if (id === "subjects") {
    return (
      <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24">
        <circle cx="12" cy="4" r="2" />
        <circle cx="5" cy="19" r="2" />
        <circle cx="19" cy="19" r="2" />
        <path d="M12 6v5M5 17l5.3-4.4M19 17l-5.3-4.4" />
      </svg>
    );
  }
  if (id === "learning") {
    return (
      <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24">
        <path d="M12 3v2" />
        <path d="M12 19v2" />
        <path d="M5.6 5.6 7 7" />
        <path d="M17 17l1.4 1.4" />
        <path d="M3 12h2" />
        <path d="M19 12h2" />
        <path d="M5.6 18.4 7 17" />
        <path d="M17 7l1.4-1.4" />
        <path d="M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8z" />
      </svg>
    );
  }
  if (id === "profile") {
    return (
      <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24">
        <circle cx="12" cy="8" r="4" />
        <path d="M4.5 20c1.2-3.2 4-5 7.5-5s6.3 1.8 7.5 5" />
      </svg>
    );
  }
  if (id === "notifications") {
    return (
      <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24">
        <path d="M18 8a6 6 0 0 0-12 0c0 7-3 7-3 9h18c0-2-3-2-3-9" />
        <path d="M10 21h4" />
      </svg>
    );
  }
  return (
    <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24">
      <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v10z" />
      <path d="M8 9h8" />
      <path d="M8 13h5" />
    </svg>
  );
}

const sections: readonly SidebarNavItem[] = [
  { id: "classes", label: "我的班级", icon: <SectionIcon id="classes" /> },
  { id: "bank", label: "自由练习", icon: <SectionIcon id="bank" /> },
  { id: "learning", label: "智能学习", icon: <SectionIcon id="learning" /> },
  { id: "subjects", label: "学科体系", icon: <SectionIcon id="subjects" /> },
  { id: "ai", label: "AI对话", icon: <SectionIcon id="ai" /> },
  { id: "notifications", label: "系统通知", icon: <SectionIcon id="notifications" /> },
  { id: "profile", label: "个人信息", icon: <SectionIcon id="profile" /> },
];

export function StudentShell({
  activeSection,
  onSectionChange,
  children,
}: {
  activeSection: StudentSection;
  onSectionChange: (section: StudentSection) => void;
  children: ReactNode;
}) {
  return (
    <SidebarShell
      activeSection={activeSection}
      navItems={sections}
      onSectionChange={(id) => onSectionChange(id as StudentSection)}
      role="student"
    >
      {children}
    </SidebarShell>
  );
}
