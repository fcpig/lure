# LittleLure

Windows 桌面教学助手，使用 Tauri 2 和 Rust。仅在用户主动选择截图时使用屏幕内容。发送前请检查预览并移除个人信息。

在本目录使用 pnpm 10 安装依赖，运行 pnpm dev 调试，或运行 pnpm build 打包。构建需要 Rust、Visual Studio C++ 生成工具和 WebView2。

默认连接 http://127.0.0.1:8080/api/v1。连接其他平台时，在构建前将 LURE_PLATFORM_API_BASE 设置为可信的 HTTPS API 地址，包含 /api/v1 路径。请勿在地址中包含凭据。

如需在网页提供安装包，请在构建 Web 前端前设置 NEXT_PUBLIC_ASSISTANT_DOWNLOAD_URL，使用可公开访问的下载地址。
