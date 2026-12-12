# 课堂流程浏览器测试

从仓库根目录执行。首次需要安装依赖和 Chromium。

```powershell
pnpm install --frozen-lockfile
pnpm --filter @lure/e2e exec playwright install chromium
pnpm test:e2e:smoke
pnpm test:e2e
```

默认创建临时 SQLite 数据库，在 13000、18080、19090 端口启动静态网页、Go API 和模拟模型。测试使用 memory 和仓库附件，不复制服务端开发配置。请确保这三个端口空闲。测试重新构建 `apps/web/out` 并指定测试 API，之后发布请重新构建前端，不要使用 `-SkipWeb`。

- 冒烟检查覆盖三种身份、班级与题单、知识点跳转和返回、目标推荐、附件下载、学生明细、环境启动与关闭、提交格式、模拟问答和模板预览。
- 完整检查还覆盖退出、会话切换、模板不支持时的反馈、嵌入页面的同源表单。表单测试使用空表单检查浏览器行为。
- 正确答案判定、重复提交和资源回收另由 Go 测试覆盖。模拟模型验证请求链路，不能据此判断真实回答质量。

只有设置 `LURE_E2E_SEALOS=1` 才读取 `apps/server/.env` 并使用真实 Kubernetes。该模式会创建资源，需在专用测试环境配置凭据。测试使用独立部署 ID，异常中断后需检查残留资源。
