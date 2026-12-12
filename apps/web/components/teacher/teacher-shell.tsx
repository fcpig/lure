"use client";

import type { ReactNode } from "react";

import { SidebarShell, type SidebarNavItem } from "@/components/layout/sidebar-shell";

export type TeacherSection = "classes" | "bank" | "docker" | "generate" | "notifications" | "ai" | "profile";

function SectionIcon({ id }: { id: TeacherSection }) {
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
  if (id === "docker") {
    return (
      <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24">
        <path d="M4 7h16v12H4z" />
        <path d="M8 7V4h8v3M8 12h8M8 16h5" />
      </svg>
    );
  }
  if (id === "ai") {
    return (
      <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24">
        <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v10z" />
        <path d="M8 9h8" />
        <path d="M8 13h5" />
      </svg>
    );
  }
  if (id === "generate") {
    return (
      <svg aria-hidden="true" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.6" viewBox="0 0 24 24">
        <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8Z" />
        <path d="M14 2v6h6" />
        <path d="m12 11 .7 2.3L15 14l-2.3.7L12 17l-.7-2.3L9 14l2.3-.7L12 11Z" />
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
      <circle cx="12" cy="8" r="4" />
      <path d="M4.5 20c1.2-3.2 4-5 7.5-5s6.3 1.8 7.5 5" />
    </svg>
  );
}

const sections: readonly SidebarNavItem[] = [
  { id: "classes", label: "班级管理", icon: <SectionIcon id="classes" /> },
  { id: "bank", label: "题库管理", icon: <SectionIcon id="bank" /> },
  { id: "docker", label: "导入题目", icon: <SectionIcon id="docker" /> },
  { id: "generate", label: "题目生成", icon: <SectionIcon id="generate" /> },
  { id: "ai", label: "AI对话", icon: <SectionIcon id="ai" /> },
  { id: "notifications", label: "系统通知", icon: <SectionIcon id="notifications" /> },
  { id: "profile", label: "教师信息", icon: <SectionIcon id="profile" /> },
];

export function TeacherShell({
  activeSection,
  onSectionChange,
  children,
}: {
  activeSection: TeacherSection;
  onSectionChange: (section: TeacherSection) => void;
  children: ReactNode;
}) {
  return (
    <SidebarShell
      activeSection={activeSection}
      navItems={sections}
      onSectionChange={(id) => onSectionChange(id as TeacherSection)}
      role="teacher"
    >
      {children}
    </SidebarShell>
  );
}
