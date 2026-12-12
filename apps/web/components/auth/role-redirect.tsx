"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";

import { apiFetch } from "@/lib/api/client";
import type { CurrentUser } from "@/types/auth";

export function RoleRedirect() {
  const router = useRouter();
  useEffect(() => {
    apiFetch<CurrentUser>("auth/me")
      .then((user) => router.replace(`/${user.role}`))
      .catch(() => router.replace("/login"));
  }, [router]);
  return <main className="center-state"><span className="loader" /><p>正在进入你的工作台</p></main>;
}
