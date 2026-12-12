import type { Metadata, Viewport } from "next";

import "@/app/globals.css";
import "@/app/theme.css";
import { SessionSync } from "@/components/auth/session-sync";

export const metadata: Metadata = {
  title: {
    default: "Lure 智能云端攻防靶场",
    template: "%s · Lure",
  },
  description: "面向约 50 人教学班的传统攻防靶场与 AI 教学分析平台。",
};

// Keep the orientation notice at the device's actual CSS width. Without this,
// some mobile browsers create a desktop-sized layout viewport and scale the
// notice down until it appears blank.
export const viewport: Viewport = {
  width: "device-width",
  initialScale: 1,
  viewportFit: "cover",
};

export default function RootLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  return (
    <html data-scroll-behavior="smooth" lang="zh-CN">
      <body>
        <SessionSync />
        {children}
        <aside className="orientation-guard" role="status">
          <div className="orientation-guard__mark" aria-hidden="true"><span>↻</span></div>
          <p>DESKTOP EXPERIENCE</p>
          <h1>请使用横屏电脑访问</h1>
          <span>Lure 专注桌面端攻防训练体验，请旋转设备或扩大浏览器窗口。</span>
        </aside>
      </body>
    </html>
  );
}
