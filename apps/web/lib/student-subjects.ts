export type SubjectNode = {
  label: string;
  description?: string;
  children?: readonly SubjectNode[];
  slug?: string;
};

export type SubjectDetail = {
  title: string;
  path: string;
  introduction: string;
  sections: readonly { title: string; content: string }[];
  questions?: readonly { title: string; difficulty: string }[];
};

// 三条主线分别建立应用、通信与主机环境的最小安全能力闭环。
export const subjectTree: readonly SubjectNode[] = [
  {
    label: "Web 安全",
    description: "理解浏览器、服务端与输入边界，建立应用安全基本功",
    children: [
      { label: "Web 工作方式", children: [{ label: "HTTP 与会话", slug: "web-http-session" }, { label: "HTML", slug: "web-html" }, { label: "JavaScript", slug: "web-javascript" }] },
      { label: "服务端基础", children: [{ label: "PHP", slug: "web-php" }, { label: "Java", slug: "web-java" }, { label: "Python", slug: "web-python" }] },
      { label: "输入与访问控制", children: [{ label: "SQL 注入", slug: "web-sqli" }, { label: "XSS", slug: "web-xss" }, { label: "文件上传", slug: "web-upload" }, { label: "认证与授权", slug: "web-authz" }] },
    ],
  },
  {
    label: "网络与协议",
    description: "从地址、协议到流量，还原数据在网络中的真实路径",
    children: [
      { label: "通信基础", children: [{ label: "TCP/IP", slug: "network-tcp-ip" }, { label: "DNS", slug: "network-dns" }, { label: "路由与 NAT", slug: "network-routing-nat" }] },
      { label: "常用协议", children: [{ label: "HTTP/HTTPS", slug: "network-http" }, { label: "TLS 基础", slug: "network-tls" }, { label: "常见服务与端口", slug: "network-services" }] },
      { label: "流量分析", children: [{ label: "Wireshark", slug: "network-wireshark" }, { label: "TCP 流量排障", slug: "network-tcp-troubleshooting" }, { label: "协议识别", slug: "network-protocol" }] },
    ],
  },
  {
    label: "系统与主机",
    description: "掌握主机运行、身份权限与通用安全分析所需的基础工具",
    children: [
      { label: "Linux 基础", children: [{ label: "Shell 与文件系统", slug: "system-linux-shell" }, { label: "用户、权限与进程", slug: "system-linux-privilege" }, { label: "日志与服务", slug: "system-linux-logs" }] },
      { label: "Windows 基础", children: [{ label: "账户与 ACL", slug: "system-windows-acl" }, { label: "域与身份认证", slug: "system-windows-domain" }, { label: "事件日志分析", slug: "system-windows-logs" }] },
      { label: "通用安全基础", children: [{ label: "编码与现代密码", slug: "foundation-crypto" }, { label: "口令安全与审计", slug: "foundation-password-audit" }, { label: "隐写与文件分析", slug: "foundation-steganography" }] },
    ],
  },
];

type DetailSeed = Omit<SubjectDetail, "path">;
const paths = {
  web: "Web 安全", network: "网络与协议", system: "系统与主机",
} as const;

function detail(path: string, seed: DetailSeed): SubjectDetail { return { ...seed, path }; }

export const subjectDetails: Readonly<Record<string, SubjectDetail>> = {
  "web-http-session": detail(`${paths.web} / Web 工作方式`, { title: "HTTP 与会话", introduction: "HTTP 定义浏览器与服务端交换信息的方式；会话机制则解决无状态协议如何识别同一用户。读懂请求、响应和 Cookie，是审查多数 Web 功能的起点。", sections: [
    { title: "先看请求链路", content: "逐项拆解方法、路径、查询参数、请求头和消息体，并对应观察状态码、响应头与响应内容。特别注意 Host、Origin、Referer、Cookie 与 Set-Cookie：它们常决定请求被送往哪里、由谁发起及服务端把谁视为当前用户。" },
    { title: "理解会话边界", content: "Cookie 的 Domain、Path、Secure、HttpOnly、SameSite 共同限定了会话令牌的发送范围。测试时应区分“已登录但无权限”和“未登录”的返回差异，避免只凭页面跳转判断授权是否正确。" },
    { title: "常用观察工具", content: "浏览器开发者工具的 Network 面板适合建立直觉，Burp Suite Repeater 适合在授权环境中复现单个请求。先保存一组正常请求，再一次只改变一个字段，才能可靠定位行为变化。" },
  ] }),
  "web-html": detail(`${paths.web} / Web 工作方式`, { title: "HTML", introduction: "HTML 决定页面的文档结构和表单数据入口。安全学习中，它帮助你识别哪些数据来自用户、哪些属性会影响浏览器解析，以及页面为何会出现预期外的跳转或提交。", sections: [
    { title: "从结构识别输入面", content: "重点阅读 form、input、textarea、select、iframe 与 a 标签的属性。name 决定表单提交的参数名，action 与 method 决定去向；hidden 字段只是视觉隐藏，不能替代服务端校验。" },
    { title: "区分内容与上下文", content: "同一段外部数据出现在文本节点、HTML 属性、URL 或脚本数据中，浏览器的解析规则并不相同。审查模板时先标记数据落点，再确认是否采用该上下文对应的编码，而不是笼统地“过滤特殊字符”。" },
    { title: "练习方法", content: "使用开发者工具的 Elements 面板检查最终 DOM，而不仅看原始源码；再用 Network 查看表单真实提交值。把一个简短页面从标签、属性到请求参数完整追一遍，会比记忆标签更有效。" },
  ] }),
  "web-javascript": detail(`${paths.web} / Web 工作方式`, { title: "JavaScript", introduction: "JavaScript 将页面数据、浏览器接口和异步请求连接起来。掌握它的执行位置与数据流，才能判断校验是在客户端“提示”还是在服务端真正生效。", sections: [
    { title: "追踪数据流", content: "从 location、表单、localStorage、postMessage 和接口响应等来源开始，追踪数据如何流入 DOM、URL 或 fetch/XHR 请求。客户端限制可以改善体验，但任何权限、金额或身份判断都必须由服务端再次验证。" },
    { title: "掌握异步请求", content: "fetch、Promise 和 async/await 常用于加载接口数据。用开发者工具的 Sources 断点或 Network 的 Initiator 列，能把一次用户操作关联到实际请求；分析时同时查看请求载荷和前端对响应的处理。" },
    { title: "安全使用浏览器接口", content: "避免把敏感令牌长期放在可被脚本读取的位置，也不要把来自其他窗口的 postMessage 直接信任。审查代码时关注 targetOrigin、来源校验和对动态 HTML 的处理路径。" },
  ] }),
  "web-php": detail(`${paths.web} / 服务端基础`, { title: "PHP", introduction: "PHP 常用于处理表单、会话和文件上传。理解其请求变量、类型转换和文件路径处理方式，能帮助你从应用逻辑角度验证安全假设。", sections: [
    { title: "输入不是可信类型", content: "$_GET、$_POST、$_COOKIE 与 $_FILES 都来自请求。PHP 的宽松比较和自动类型转换容易掩盖边界问题；业务判断宜使用严格比较，并在进入核心逻辑前做明确的格式、范围和语义校验。" },
    { title: "数据库与文件操作", content: "访问数据库时使用 PDO 或 mysqli 的参数化查询；处理上传时以服务端生成文件名、限制内容类型和大小，并把文件放在非公开目录。不要依据客户端提供的 MIME 或扩展名单独放行。" },
    { title: "本地验证", content: "可用 PHP 内置开发服务器和临时测试数据复现请求流程。结合 Xdebug 或 error_log 观察变量变化，练习把一次异常请求映射到控制器、校验函数和最终副作用。" },
  ] }),
  "web-java": detail(`${paths.web} / 服务端基础`, { title: "Java", introduction: "Java Web 应用常以 Spring MVC、Servlet 或 JPA 组织路由、数据绑定和持久化。学习重点是弄清框架替你完成了什么，以及哪些授权与校验仍需要业务代码明确承担。", sections: [
    { title: "看清控制器边界", content: "Controller 的参数绑定会将请求数据映射为对象，DTO 应只包含允许用户修改的字段。把实体对象直接作为入参，可能让客户端影响原本不应暴露的属性；写入前还需要针对当前身份校验对象归属。" },
    { title: "安全持久化", content: "JPA/ORM 不等于自动安全：动态拼接 JPQL、排序字段或原生 SQL 仍可能产生注入风险。参数化绑定用于值，字段名等结构性内容应采用受控枚举或白名单。" },
    { title: "工具与线索", content: "阅读日志中的 request id 和异常栈可串起一次调用。IDE 的调用层级、Spring Actuator 的健康信息以及依赖漏洞扫描适合开发环境审查；不要在生产环境公开调试端点。" },
  ] }),
  "web-python": detail(`${paths.web} / 服务端基础`, { title: "Python", introduction: "Python 的 Flask、Django 与 FastAPI 让接口开发很快，但快捷的序列化、模板和对象操作也要求开发者明确数据边界。重点是输入模型、权限依赖和危险解释器的使用范围。", sections: [
    { title: "建立输入模型", content: "用 Django Form/Serializer 或 Pydantic 模型声明字段类型和允许范围，把参数校验靠近接口入口。验证格式不代表完成业务验证，例如资源是否属于当前用户、状态是否允许迁移仍要单独判断。" },
    { title: "避免动态执行", content: "不要把外部输入送入 eval、exec、pickle 或 shell=True。需要调用系统工具时使用参数数组和固定可执行文件，并把用户可控选项映射为白名单，而不是拼接一条命令字符串。" },
    { title: "排查方式", content: "Django Debug Toolbar、结构化日志和 pytest 的接口测试能帮助观察一次请求的路由、查询和返回。为认证、越权和异常输入建立回归测试，比依赖手工点页面更稳定。" },
  ] }),
  "web-sqli": detail(`${paths.web} / 输入与访问控制`, { title: "SQL 注入", introduction: "SQL 注入的根因是把不受信任的数据混入数据库查询结构。学习它的目的不是记忆绕过片段，而是准确判断“数据”和“语法”是否被可靠分离。", sections: [
    { title: "识别危险拼接", content: "查看查询构建过程：用户输入若通过字符串拼接进入 WHERE、ORDER BY 或 LIMIT，就需要审查。预编译参数适用于值；表名、列名和排序方向等 SQL 结构不能参数化，应被限制在固定的白名单内。" },
    { title: "验证与修复", content: "在自建靶场或获授权系统中，先以正常值建立预期结果，再观察异常字符是否改变错误、响应时间或结果集。修复后必须复测：仅加转义不足以替代参数化，数据库账号也应只拥有完成业务所需权限。" },
    { title: "辅助工具", content: "Burp Suite 适合保存和对比请求，数据库日志可确认服务端实际执行了什么。自动化测试工具只能帮助覆盖输入面；最终结论应回到代码中的参数绑定与权限设计。" },
  ] }),
  "web-xss": detail(`${paths.web} / 输入与访问控制`, { title: "XSS", introduction: "跨站脚本问题发生在不可信数据被浏览器当作可执行内容解释时。要有效处理它，必须先区分数据所在的 HTML、属性、URL、CSS 或脚本上下文。", sections: [
    { title: "定位输出点", content: "将输入、存储、接口响应和 URL 参数作为来源，追踪到 innerHTML、模板原样输出或事件属性等落点。不同落点需要不同的上下文编码；把所有内容做同一种替换，常会遗漏边缘场景或破坏正常文本。" },
    { title: "以安全渲染为默认", content: "优先使用框架默认的文本渲染和自动转义。确需展示富文本时，采用成熟的 HTML 净化器并限定允许标签和属性；CSP 可以降低影响面，但不能替代正确的输出编码。" },
    { title: "观察与复盘", content: "在本地或授权靶场中使用开发者工具观察最终 DOM，确认数据是文本还是被解析的节点。复盘时记录来源、上下文、修复方式和回归用例，形成可重复的审查清单。" },
  ] }),
  "web-upload": detail(`${paths.web} / 输入与访问控制`, { title: "文件上传", introduction: "上传功能连接了客户端、解析器、存储和下载链路。安全设计的关键是把“接收文件”当作不可信数据处理，而不是仅检查一个文件扩展名。", sections: [
    { title: "建立多层校验", content: "服务端应限制大小、数量、允许格式和解析复杂度，并通过文件头或可信解析库识别真实类型。原始文件名不应直接用于路径；以随机标识重命名并在数据库保存元数据更可控。" },
    { title: "隔离存储与访问", content: "将上传目录置于 Web 根目录之外，下载时由受控接口读取并设置 Content-Disposition。图像、压缩包和文档的解析同样可能消耗资源或触发解析漏洞，因此需要超时、配额和病毒扫描策略。" },
    { title: "检查链路", content: "用浏览器 Network 或 Burp 观察 multipart/form-data 的实际字段，然后追踪服务端校验、落盘位置和访问 URL。验证时覆盖空文件、伪造类型、大文件和同名文件等边界，而非只上传一个正常样本。" },
  ] }),
  "web-authz": detail(`${paths.web} / 输入与访问控制`, { title: "认证与授权", introduction: "认证回答“你是谁”，授权回答“你能操作什么”。两者都必须由服务端在每次敏感操作时执行，前端隐藏按钮和路由跳转不构成权限控制。", sections: [
    { title: "分清身份与资源", content: "审查接口时列出主体、资源与动作，例如“当前用户能否读取此订单”。对象 ID、角色名称和租户标识都来自请求或会话，服务端应根据当前身份重新查询归属，而不是信任页面传来的字段。" },
    { title: "设计稳健会话", content: "登录后应轮换会话标识，设置合理过期和退出失效策略；令牌中携带的声明也要考虑撤销、过期与密钥轮换。对重要操作增加二次验证或审计记录，能提升误用和异常行为的可追溯性。" },
    { title: "测试矩阵", content: "至少准备未登录、普通用户、资源所有者和管理员四种身份，分别测试读写删除等动作。借助 Burp 的项目文件或接口测试集合保存矩阵，后续权限调整时可快速回归。" },
  ] }),
  "network-tcp-ip": detail(`${paths.network} / 通信基础`, { title: "TCP/IP", introduction: "TCP/IP 是网络分层通信的共同语言。学习时应把一次访问拆成地址选择、路由转发、传输连接和应用数据四件事，而不是孤立记忆协议名称。", sections: [
    { title: "建立分层视角", content: "IP 负责跨网络寻址和转发，TCP 通过端口、序号与确认号提供可靠字节流，UDP 提供轻量报文传递。排障时先问数据包有没有到主机，再问端口有没有服务、连接是否建立、应用是否正确响应。" },
    { title: "读懂连接状态", content: "TCP 三次握手、四次挥手和重传反映连接的生命周期。SYN 没有得到 SYN/ACK 可能是路由、防火墙或服务不可达；频繁重传则提示丢包、拥塞或中间设备问题，不能直接归因于应用。" },
    { title: "命令与练习", content: "ipconfig/ip addr、route print/ip route、ss/netstat 和 ping/traceroute 分别用于查看地址、路由、套接字和路径。配合抓包工具对照命令输出，能把抽象分层落实为可观察的证据。" },
  ] }),
  "network-dns": detail(`${paths.network} / 通信基础`, { title: "DNS", introduction: "DNS 将域名映射到可连接的资源，也承载服务发现、邮件路由和验证记录。理解递归查询、缓存与记录类型，能避免把“域名打不开”简单等同于网站故障。", sections: [
    { title: "理解解析链", content: "客户端通常向递归解析器询问，解析器再按根、顶级域和权威服务器逐级取得答案。A/AAAA 用于地址，CNAME 用于别名，MX 用于邮件，TXT 常用于验证；TTL 决定缓存多久。" },
    { title: "排查优先级", content: "先使用 dig 或 nslookup 指定不同解析器，对比返回记录、TTL、权威服务器和失败码。若公网与内网结果不同，还应检查分裂 DNS、hosts 文件、VPN 和本地缓存，避免只刷新浏览器。" },
    { title: "安全关注点", content: "DNS 记录属于配置资产，应限制变更权限并审计。DNSSEC 能为签名区域提供真实性校验，但并不加密查询内容；DoH/DoT 改善传输隐私，也会改变网络可见性与排障方式。" },
  ] }),
  "network-routing-nat": detail(`${paths.network} / 通信基础`, { title: "路由与 NAT", introduction: "路由决定数据包下一跳，NAT 在地址边界改写地址或端口。它们解释了为何同一服务在内外网、容器或 VPN 环境里看到的地址与连接状态不同。", sections: [
    { title: "从路由表判断去向", content: "最长前缀匹配决定目标地址使用哪一条路由；默认路由处理未命中的目的地。排查时同时核对源主机和目标主机的回程路由，因为单向可达也会导致连接失败。" },
    { title: "理解地址转换", content: "SNAT 常用于出网共享地址，DNAT/端口映射常用于把外部连接引向内部服务。NAT 设备需维护连接状态，协议中嵌入地址或端口时可能需要额外处理，不能把 NAT 当作访问控制策略。" },
    { title: "验证工具", content: "traceroute/tracert 用于观察路径变化，路由表命令确认本机决策，防火墙或网关日志帮助确认转换规则。采集证据时记录时间、源目的地址和端口，才能跨设备对齐一条连接。" },
  ] }),
  "network-http": detail(`${paths.network} / 常用协议`, { title: "HTTP/HTTPS", introduction: "HTTP 规定应用层消息的语义，HTTPS 将其置于 TLS 保护之下。网络视角更关注连接复用、代理链路和证书验证，而非只停留在浏览器地址栏的锁形图标。", sections: [
    { title: "读取关键字段", content: "方法、状态码、Host、Content-Type、Cache-Control 和 Location 描述请求含义与响应行为。HTTP/2 会在一条连接上复用多个流，排查时应结合请求 ID 与时间线，而不是只依赖 TCP 端口顺序。" },
    { title: "代理与真实来源", content: "反向代理可能终止 TLS、重写路径或添加 X-Forwarded-For 等头。应用只有在请求确实来自受信任代理时才应使用这些转发头，否则客户端可以伪造来源信息影响审计或访问控制。" },
    { title: "实用工具", content: "curl -v 可快速观察握手和响应头，浏览器 Network 适合分析页面加载瀑布，代理日志能关联边缘与应用的行为。使用测试证书和本地环境练习时，注意区分证书错误与业务错误。" },
  ] }),
  "network-tls": detail(`${paths.network} / 常用协议`, { title: "TLS 基础", introduction: "TLS 通过认证、密钥协商和完整性保护，让客户端能在不可信网络中建立受保护的连接。理解证书链与握手过程，是排查 HTTPS 失败和评估加密配置的必要基础。", sections: [
    { title: "握手解决什么", content: "客户端与服务端协商版本和密码套件，服务端用证书证明身份，双方协商会话密钥，之后应用数据才被加密和认证。现代 TLS 通常使用前向保密的密钥交换，私钥泄露不应自动解密历史会话。" },
    { title: "证书校验要点", content: "客户端会验证签发链、有效期、主机名和撤销信息。自签名证书并非天然不安全，但必须通过受控信任分发；忽略浏览器证书告警会让中间人风险失去最后一道提醒。" },
    { title: "检查方式", content: "openssl s_client 可查看服务端证书与协商结果，浏览器安全面板可检查证书主体和连接版本。配置评估应禁用过时协议与弱套件，并持续关注证书到期和自动续期日志。" },
  ] }),
  "network-services": detail(`${paths.network} / 常用协议`, { title: "常见服务与端口", introduction: "端口是传输层区分服务的编号，不是安全等级。认识常见服务有助于资产梳理和异常流量判断，但最终仍要以实际协议、进程和访问控制为准。", sections: [
    { title: "形成服务地图", content: "HTTP/HTTPS、SSH、RDP、SMTP、DNS、数据库等服务都有常见端口和连接特征。主机上监听端口只说明进程准备接收连接，是否对外可达还取决于绑定地址、防火墙、路由和云安全组。" },
    { title: "最小暴露原则", content: "只开放实际需要的服务，管理接口宜限制来源网络并使用强认证。不要因为服务改到高端口就认为其不可见；资产清单、版本更新和日志审计才是持续治理的基础。" },
    { title: "观察工具", content: "ss -lntup 或 netstat 查看本机监听，nmap 仅应在获授权范围内用于资产发现与版本识别。将扫描结果与部署清单比对，优先处理意外暴露、过期服务或管理端口。" },
  ] }),
  "network-wireshark": detail(`${paths.network} / 流量分析`, { title: "Wireshark", introduction: "Wireshark 能按包展示网络协议细节，适合验证连接事实和定位时序问题。有效抓包的核心不是收集更多数据，而是在正确位置、正确时间捕获足以回答问题的流量。", sections: [
    { title: "先确定捕获范围", content: "开始前写清楚源/目的、端口、时间窗口与假设。捕获过滤器在采集时减少数据量，显示过滤器用于事后筛选；例如先定位某台主机，再逐步收窄到协议或 TCP 流。" },
    { title: "按会话而非单包阅读", content: "使用 Follow TCP Stream、会话统计和时间序列把请求、响应、重传关联起来。查看包详情时保留帧号、相对时间和五元组，便于把抓包结论与服务日志交叉验证。" },
    { title: "注意敏感数据", content: "抓包可能包含会话标识、个人信息和明文内容，文件应按敏感日志管理并限制传播。需要长期留存时先进行裁剪或脱敏；在生产环境抓包还应评估性能和合规影响。" },
  ] }),
  "network-tcp-troubleshooting": detail(`${paths.network} / 流量分析`, { title: "TCP 流量排障", introduction: "TCP 排障以连接状态和时序证据为中心。将症状分为无法建连、连接中断、延迟高和吞吐低，可以避免在网络、主机与应用之间无目的地猜测。", sections: [
    { title: "按阶段定位", content: "建连阶段观察 SYN、SYN/ACK、ACK 是否完整；传输阶段关注重复 ACK、重传、窗口大小和零窗口；断开阶段关注 FIN/RST 由哪一侧发起。每种现象都只是线索，应结合主机资源和服务日志确认原因。" },
    { title: "建立时间对照", content: "客户端、服务端和中间设备的时钟误差会让事件难以关联。排障前尽量确保 NTP 同步，并记录时区、抓包点和相对时间；必要时在两端同时抓包，比较包是否丢在链路中间。" },
    { title: "工具组合", content: "Wireshark 的 Expert Information 可提示异常模式，ss 的连接状态反映主机视角，ping 和 mtr 能补充路径与抖动信息。一次实验只调整一个变量，例如 MTU、代理或并发量，以免失去因果关系。" },
  ] }),
  "network-protocol": detail(`${paths.network} / 流量分析`, { title: "协议识别", introduction: "协议识别是从端口、报文结构、握手和行为模式判断流量类型的过程。端口号只是惯例，代理、隧道和自定义服务都会让“按端口分类”失效。", sections: [
    { title: "多维度判断", content: "先看五元组和连接方向，再观察首包特征、字段长度、文本命令、TLS SNI/ALPN 与会话节奏。一个结论应由多个独立证据支持，尤其不能把加密流量的不可见内容误判为恶意。" },
    { title: "使用解析器但不盲信", content: "Wireshark dissector、Zeek 日志和 IDS 规则能快速提取协议字段，但可能因非标准端口、分片或版本变化解析失败。遇到未知流量时保留原始 pcap，并比较解析结果与字节视图。" },
    { title: "建立基线", content: "识别异常的前提是知道正常：记录关键业务的目的域名、协议、频率和数据量区间。基线应随业务变更更新，并将安全告警与资产负责人、变更记录关联起来。" },
  ] }),
  "system-linux-shell": detail(`${paths.system} / Linux 基础`, { title: "Shell 与文件系统", introduction: "Shell 是观察和管理 Linux 主机的基本界面，文件系统则组织程序、配置和日志。熟悉路径、权限和管道，才能在排障或安全分析中可靠收集证据。", sections: [
    { title: "先掌握可验证的命令", content: "pwd、ls、find、grep、stat 和 file 分别用于定位、枚举、检索和识别文件。命令执行前先理解当前目录与通配符范围，涉及删除、覆盖或权限变更时先用只读方式确认目标。" },
    { title: "理解标准流", content: "stdin、stdout、stderr 让命令可以用管道组合；重定向会改变输出去向。排查脚本时应明确错误信息是否被丢弃、变量是否被正确引用，避免因为空格、换行或通配符导致意外参数展开。" },
    { title: "日常工具", content: "less、tail -f、journalctl 和 history 适合阅读变化中的信息；tar、sha256sum 用于归档和完整性核验。建议在虚拟机中建立快照，练习前后对比文件、进程和日志的变化。" },
  ] }),
  "system-linux-privilege": detail(`${paths.system} / Linux 基础`, { title: "用户、权限与进程", introduction: "Linux 的用户、组、文件权限和进程身份共同决定操作边界。安全分析重点是识别某个进程以谁的身份运行、能访问哪些资源，以及权限是否被不必要地扩大。", sections: [
    { title: "解读权限模型", content: "rwx 权限分别面向所有者、组和其他用户；目录的执行权限决定能否进入和访问其中条目。umask 影响新建文件默认权限，ACL 用于更细颗粒度授权，二者都应纳入权限审计。" },
    { title: "关注特权路径", content: "sudo 规则、systemd 服务、cron 任务、SUID/SGID 文件和可写配置都会改变执行身份。审计时先确认业务必要性、所有者和写权限，再在获授权实验环境验证影响；不要在生产主机上尝试提权操作。" },
    { title: "证据与工具", content: "id、getent、ps、systemctl、sudo -l 和 getfacl 可提供身份、进程和授权信息。把发现项记录为“对象—权限—可影响的主体—业务用途”，有助于区分真实风险与正常配置。" },
  ] }),
  "system-linux-logs": detail(`${paths.system} / Linux 基础`, { title: "日志与服务", introduction: "Linux 服务的运行状态通常同时存在于 systemd、应用日志和内核日志中。掌握服务生命周期与日志时间线，能够更快定位异常登录、启动失败或资源耗尽。", sections: [
    { title: "从服务状态入手", content: "systemctl status 显示单元状态和最近日志，journalctl 可按服务、时间或启动周期检索。服务失败时同时检查配置语法、依赖端口、运行用户和资源限制，而不是反复重启掩盖现场。" },
    { title: "建立时间线", content: "认证、Web、数据库与系统日志各自记录不同维度。统一时区和时间同步后，以账号、进程 ID、连接地址或 request id 关联事件，可将零散日志还原为一次完整操作。" },
    { title: "采集与保留", content: "日志轮转防止磁盘被写满，但也可能缩短调查窗口。重要主机应考虑集中采集、访问控制和完整性保护；导出日志时保留原文件、哈希与采集时间，避免破坏可追溯性。" },
  ] }),
  "system-windows-acl": detail(`${paths.system} / Windows 基础`, { title: "账户与 ACL", introduction: "Windows 通过账户、组和访问控制列表（ACL）管理本地资源。理解令牌权限、继承和拒绝规则，能够帮助你判断文件共享、服务目录和注册表权限是否符合最小授权原则。", sections: [
    { title: "读懂访问控制", content: "对象的 DACL 列出允许或拒绝哪些主体执行哪些操作，继承决定父目录规则如何传播。不要只看“管理员”组：服务账户、普通用户、Everyone 和 Authenticated Users 的宽泛授予往往更值得审查。" },
    { title: "账户使用边界", content: "日常工作与管理操作宜使用不同账户，服务应采用权限最小的专用身份。共享目录不仅要设置文件 ACL，也要检查共享权限与网络暴露范围；有效权限由多层规则共同决定。" },
    { title: "检查工具", content: "whoami /all 显示当前令牌，icacls 用于查看文件 ACL，Computer Management 可查看本地用户和组。变更前先导出或记录现有 ACL，修改后以低权限测试账户验证实际效果。" },
  ] }),
  "system-windows-domain": detail(`${paths.system} / Windows 基础`, { title: "域与身份认证", introduction: "Windows 域将账户、策略和资源管理集中到 Active Directory。Kerberos、NTLM、组策略和域控制器共同构成企业内网身份体系，基础概念必须与实际权限模型一起理解。", sections: [
    { title: "认识认证流程", content: "域用户登录通常通过 Kerberos 票据访问资源，NTLM 多作为兼容机制存在。认证成功不等于获得资源权限：服务端仍会依据用户、组和 ACL 执行授权，所以排查需同时看票据、组成员关系和资源规则。" },
    { title: "保护高价值对象", content: "域控制器、管理员组、服务账号、委派配置和组策略都应受到严格变更控制。服务账户应使用强口令或托管账号，避免复用交互式管理员身份；权限调整需有审批、审计和可回滚记录。" },
    { title: "基础观察", content: "whoami /groups、klist、gpresult 和 Active Directory Users and Computers 可分别查看组、票据和策略结果。在实验域中建立最小案例，观察一个策略或组成员变化如何影响登录与资源访问。" },
  ] }),
  "system-windows-logs": detail(`${paths.system} / Windows 基础`, { title: "事件日志分析", introduction: "Windows 事件日志记录登录、进程、服务和策略变化，是主机排障与调查的重要证据。正确分析依赖事件上下文、时间线和多来源交叉验证，而不是孤立搜索某个事件编号。", sections: [
    { title: "从事件上下文阅读", content: "Security、System、Application 以及 PowerShell 等日志各有侧重。对一个登录事件，应同时记录账号、登录类型、来源地址、主机名和结果；同一账号在不同终端的行为可能有完全不同的含义。" },
    { title: "构建关联时间线", content: "把登录、进程创建、网络连接、服务安装和权限变更按时间排序，再与 EDR、代理或域控日志对照。时钟不同步和日志覆盖会影响结论，因此调查开始时应先确认日志保留策略与主机时间。" },
    { title: "检索工具", content: "事件查看器适合快速筛选，Get-WinEvent 便于可复现查询，Sysmon 可补充进程和网络遥测（需按组织策略部署）。导出证据时保存原始 evtx，并在副本上进行过滤与分析。" },
  ] }),
  "foundation-crypto": detail(`${paths.system} / 通用安全基础`, { title: "编码与现代密码", introduction: "编码用于表示数据，密码学用于保密、认证和完整性；两者不能混为一谈。建立这一边界后，才能正确判断一段文本是可逆表示、散列摘要还是需要密钥的加密数据。", sections: [
    { title: "先做类型识别", content: "Base64、URL 编码和十六进制通常是可逆编码；哈希用于完整性或口令验证，设计上不可逆；对称加密使用同一把密钥，加密与解密相关，非对称加密则使用密钥对。长度、字符集和上下文只是线索，不足以单独定性。" },
    { title: "选择正确原语", content: "新系统应优先采用经验证的库和协议，如 AEAD 模式提供机密性与完整性，口令应使用专用的慢哈希方案并配合随机盐。不要自创算法、固定 IV 或把密钥写入源码；密钥生命周期与算法选择同样重要。" },
    { title: "学习工具", content: "CyberChef 适合在本地或脱敏样本上探索编码转换，OpenSSL 可用于理解证书和加密命令。工具输出只是起点，务必记录输入来源、所用参数和是否存在密钥，避免把猜测当作结论。" },
  ] }),
  "foundation-password-audit": detail(`${paths.system} / 通用安全基础`, { title: "口令安全与审计", introduction: "口令审计用于评估获授权系统中凭据策略的强度，并推动修复弱口令、复用和过时哈希。它不是针对他人账户的破解活动；应始终有明确范围、书面授权和数据保护措施。", sections: [
    { title: "从策略而非猜测开始", content: "先检查是否启用多因素认证、密码管理器支持、登录限速、锁定策略和泄露凭据检测。高强度且唯一的口令、现代哈希和适当的速率限制，通常比单纯提高复杂度规则更能降低可利用性。" },
    { title: "授权审计流程", content: "对经批准的摘要样本，应最小化数据、设定时间和算力上限，并只使用组织批准的字典与工具。审计结果应按风险汇总为可修复问题，例如弱策略、过时算法或缺少 MFA，而不是传播具体凭据。" },
    { title: "工具与改进", content: "Hashcat、John the Ripper 等工具仅适用于隔离实验或明确授权的审计。修复后应轮换受影响凭据、升级哈希参数、排查复用范围，并通过检测与演练确认控制措施真正生效。" },
  ] }),
  "foundation-steganography": detail(`${paths.system} / 通用安全基础`, { title: "隐写与文件分析", introduction: "隐写关注信息是否被嵌入图像、音频、文档或文件结构中；文件分析则从格式、元数据和内容一致性建立证据。二者在竞赛、取证和安全排查中都要求先观察，再谨慎提取。", sections: [
    { title: "从文件结构开始", content: "不要只依赖扩展名：用 file、ExifTool、strings 和十六进制查看器核对魔数、元数据、可读字符串和尾部数据。压缩包、文档和图像都可能包含嵌入对象，格式规范能帮助判断哪些内容属于正常结构。" },
    { title: "分层提取而非盲扫", content: "先记录文件哈希和原始副本，再检查元数据、附加数据、色彩通道或嵌套容器。binwalk、foremost、zsteg 等工具可以协助识别和提取，但提取结果需要通过格式校验和上下文验证，避免把随机数据误判为隐藏信息。" },
    { title: "保持证据可复现", content: "每一步记录工具版本、命令参数、输入哈希和输出路径；对于来源不明的文件，优先在隔离环境打开或解析。若分析涉及真实业务数据，还应遵守隐私、保密和事件响应流程。" },
  ] }),
};

function collectSubjectSlugs(nodes: readonly SubjectNode[]): string[] {
  return nodes.flatMap((node) => [
    ...(node.slug ? [node.slug] : []),
    ...(node.children ? collectSubjectSlugs(node.children) : []),
  ]);
}

export const subjectSlugs = collectSubjectSlugs(subjectTree);
export const subjectTitles = Object.fromEntries(Object.entries(subjectDetails).map(([slug, item]) => [slug, item.title]));
