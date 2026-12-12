"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";

import { isSessionChange } from "@/lib/auth/session-sync";

// A browser profile has one cookie jar, not one cookie jar per tab. When a
// different account signs in, move every already-open app tab back to login so
// it cannot continue displaying or acting on the previous user's workspace.
export function SessionSync() {
  const router = useRouter();

  useEffect(() => {
    const handleStorage = (event: StorageEvent) => {
      if (isSessionChange(event)) router.replace("/login");
    };
    window.addEventListener("storage", handleStorage);
    return () => window.removeEventListener("storage", handleStorage);
  }, [router]);

  return null;
}
