# 题目表单的来源策略

`origin_forbidden` 由平台的 `allowedOriginGuard` 返回，发生在认证和容器代理之前，不能据此判断题目容器崩溃或密码错误。

## 成因

题目原生 POST 表单使用浏览器的 navigation 模式。页面若设置 `Referrer-Policy: no-referrer`，浏览器会把提交请求的 `Origin` 写成 `null`；平台来源校验随后拒绝请求。GET 页面仍然能打开，因此表现为进入题目正常、提交密码才失败。参见 [Fetch 标准的 Origin 生成规则](https://fetch.spec.whatwg.org/#append-a-request-origin-header)。

## 维护约束

- 包装页、代理入口、代理子页面和登录失败响应统一调用 `setArenaDocumentHeaders`，使用 `Referrer-Policy: same-origin`。不要在页面分支、HTML meta 标签或反向代理中另行覆盖成 `no-referrer`。
- 内置无脚本表单题的 iframe 需要 `allow-forms allow-same-origin`。允许执行不可信脚本的页面仍需保持隔离；不能通过同时开启 `allow-scripts` 和 `allow-same-origin` 解决来源报错。
- `Origin: null` 仅在 POST、`Sec-Fetch-Site: same-origin`、`Sec-Fetch-Mode: navigate` 三项同时成立时兜底。跨站、仅同站、缺少这些元数据的请求仍拒绝；不能把 `null` 放入 CORS 白名单，也不能豁免整个题目代理路径。Fetch Metadata 的来源关系定义见 [W3C 标准](https://www.w3.org/TR/fetch-metadata/#sec-fetch-site-header)。
- 同源兜底继续经过登录认证、角色和实例归属校验。普通 HTTP 或旧浏览器可能没有 Fetch Metadata，因此正确的响应头仍是必要修复，不能仅依赖兜底。

## 发布与排查

修复位于 Go 平台服务中。必须将相关文件纳入同一次发布、重新构建并替换线上运行的服务；本地修改、重启旧程序或只重建题目容器都不会更新此策略。发布时记录版本，使用现有 `version` 命令或 `/api/v1/health/live` 的 `version` 字段核对实际运行版本；已打开的题目页面需要重新加载才能取得新响应头。

若再次出现报错，按响应中的 `requestId` 查找 `request origin rejected` 日志：

- `opaque_origin_without_same_origin_navigation`：检查页面实际收到的 Referrer-Policy、iframe sandbox 和 Fetch Metadata。
- `untrusted_origin`：对比浏览器 Origin 与服务端 Host，检查反向代理是否保留外部 Host，以及明确配置的可信来源是否正确。
- `cross_origin_without_origin`：请求缺少 Origin，但 Fetch Metadata 表明来源不同。

日志只记录请求 ID、方法、路径、Host、Origin 和 Fetch Metadata，不记录密码、Cookie、请求体或查询参数。应依据这些证据定位页面策略、代理配置或发布版本，不要反复扩大来源白名单。
