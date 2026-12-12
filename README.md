# Lure

Lure 是面向网络安全课程的教学平台。教师可以管理班级、发布题单和查看学习进展。学生可以完成练习、查阅反馈，并在启用模型后获得分步提示。

## Windows 本地运行

安装 Node.js 22 或 24、pnpm 11.19.0 和 Go 1.25 或更高版本。在仓库根目录打开 PowerShell。

~~~powershell
pnpm install --frozen-lockfile
if (!(Test-Path apps/server/.env)) { Copy-Item apps/server/.env.example apps/server/.env }
~~~

在 apps/server/.env 中为 ADMIN_PASSWORD 和 DEMO_ACCOUNT_PASSWORD 分别生成并填写不同的随机密码，建议各用 24 位以上的随机字母和数字。不要提交该文件。

~~~powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\start-lure.ps1 -LocalDemo
~~~

打开 [登录页](http://localhost:3000/login/)。管理员账号为 lure，教师和学生示例账号分别为 teacher01 和 student01。演示账号共用配置的演示密码，仅限隔离的本地环境。首次启动会初始化 bin/local-demo/lure.db，之后修改环境变量不会重置已有账号。

## 开发与部署

- [Web 前端](apps/web) 使用 Next.js。[服务端](apps/server) 使用 Go 和 SQLite。[接口定义](packages/contracts/openapi.yaml) 描述前后端协议。
- 本地演示使用内存环境和内置练习附件，关闭在线模型。其他运行模式的配置见 [服务端环境变量示例](apps/server/.env.example)。
- 生产环境设置 APP_ENV=production，使用独立数据库和管理员密码。不要导入演示账号。升级旧数据库时请核查并停用遗留测试账号。
- 运行 pnpm typecheck:web 检查前端。在 apps/server 下执行 go test ./... 检查后端。另见[浏览器测试](apps/e2e/README.md)和[桌面助手](littlelure/README.md)。

## 许可

[MIT](LICENSE)
