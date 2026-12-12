package arena

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"lure.local/server/internal/challengeruntime"
	"lure.local/server/internal/deploymentplan"
)

// MemoryProvider keys its instances by provider reference, not by instance ID,
// because Inspect and Delete receive the ProviderRef handed out by Create —
// the same contract the Kubernetes provider implements with resource names.
type MemoryProvider struct {
	mu              sync.RWMutex
	instances       map[string]InstanceHandle
	contents        map[string]string
	specs           map[string]InstanceSpec
	defaultLifetime time.Duration
	now             func() time.Time
}

func memoryRef(id string) string { return "memory:" + id }

func NewMemoryProvider(defaultLifetime time.Duration) *MemoryProvider {
	return &MemoryProvider{
		instances:       make(map[string]InstanceHandle),
		contents:        make(map[string]string),
		specs:           make(map[string]InstanceSpec),
		defaultLifetime: defaultLifetime,
		now:             time.Now,
	}
}

func (provider *MemoryProvider) Name() string { return "memory" }

func (provider *MemoryProvider) ReferenceForInstance(instanceID string) string {
	return memoryRef(instanceID)
}

func (provider *MemoryProvider) Create(_ context.Context, spec InstanceSpec) (InstanceHandle, error) {
	provider.mu.Lock()
	defer provider.mu.Unlock()

	id := spec.ID
	if id == "" {
		id = uuid.NewString()
	}
	ref := provider.ReferenceForInstance(id)
	if _, exists := provider.instances[ref]; exists {
		return InstanceHandle{}, fmt.Errorf("arena instance %s already exists", id)
	}

	lifetime := spec.Lifetime
	if lifetime <= 0 {
		lifetime = provider.defaultLifetime
	}
	startedAt := provider.now().UTC()
	handle := InstanceHandle{
		ID:          id,
		ProviderRef: ref,
		Status:      "running",
		EntryURL:    InstanceEntryURL(id, spec.RuntimeTemplate),
		StartedAt:   startedAt,
		ExpiresAt:   startedAt.Add(lifetime),
	}
	provider.instances[ref] = handle
	content := spec.AssetContent
	if content == "" {
		content = spec.StaticHTML
	}
	provider.contents[ref] = content
	provider.specs[ref] = spec
	return handle, nil
}

func (provider *MemoryProvider) Inspect(_ context.Context, ref string) (InstanceHandle, error) {
	provider.mu.RLock()
	defer provider.mu.RUnlock()
	handle, ok := provider.instances[ref]
	if !ok {
		return InstanceHandle{}, ErrNotFound
	}
	return handle, nil
}

func (provider *MemoryProvider) Delete(_ context.Context, ref string) error {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if _, ok := provider.instances[ref]; !ok {
		return ErrNotFound
	}
	delete(provider.instances, ref)
	delete(provider.contents, ref)
	delete(provider.specs, ref)
	return nil
}

func (provider *MemoryProvider) Health(context.Context) error { return nil }

func (provider *MemoryProvider) FetchContent(_ context.Context, ref string) ([]byte, error) {
	provider.mu.RLock()
	defer provider.mu.RUnlock()
	if _, ok := provider.instances[ref]; !ok {
		return nil, ErrNotFound
	}
	content := provider.contents[ref]
	if content == "" {
		content = "<!doctype html><html lang=\"zh-CN\"><meta charset=\"utf-8\"><title>Lure 模拟环境</title><body><h1>题目环境已启动</h1><p>当前使用内存模拟器；启用 Kubernetes 后这里会由 Sealos 容器返回。</p></body></html>"
	}
	return []byte(content), nil
}

func (provider *MemoryProvider) ProxyHTTP(ctx context.Context, ref string, request HTTPRequest) (HTTPResponse, error) {
	provider.mu.RLock()
	spec, exists := provider.specs[ref]
	provider.mu.RUnlock()
	if !exists {
		return HTTPResponse{}, ErrNotFound
	}
	if spec.RuntimeTemplate == deploymentplan.RuntimeBasicWeb {
		return proxyMemoryBasicWeb(spec, request)
	}
	if spec.RuntimeTemplate == deploymentplan.RuntimeFileDownload {
		return memoryFileDownloadResponse(spec, request), nil
	}
	if request.Method != "" && !IsSupportedProxyMethod(request.Method) {
		return HTTPResponse{StatusCode: http.StatusMethodNotAllowed, ContentType: "text/plain; charset=utf-8", Body: []byte("memory provider only previews the entry page")}, nil
	}
	body, err := provider.FetchContent(ctx, ref)
	if err != nil {
		return HTTPResponse{}, err
	}
	return HTTPResponse{StatusCode: 200, ContentType: "text/html; charset=utf-8", Body: body}, nil
}

func memoryFileDownloadResponse(spec InstanceSpec, request HTTPRequest) HTTPResponse {
	if request.Method != "" && request.Method != http.MethodGet && request.Method != http.MethodHead {
		return HTTPResponse{StatusCode: http.StatusMethodNotAllowed, ContentType: "text/plain; charset=utf-8", Body: []byte("该文件题只支持 GET")}
	}
	return HTTPResponse{StatusCode: http.StatusOK, ContentType: "text/html; charset=utf-8", Body: []byte("<!doctype html><html lang=\"zh-CN\"><meta charset=\"utf-8\"><title>Lure 文件分析题</title><body><main><h1>文件分析练习</h1><p>附件下载由平台安全代理提供。</p><p><a href=\"download\">下载附件</a></p><small>每次启动最多下载 3 次；两次下载至少间隔 10 秒。</small></main></body></html>")}
}

// proxyMemoryBasicWeb keeps local development and automated demos usable when
// Kubernetes is disabled. Production still runs the maintained Python image;
// this small simulator follows the same audited routes and Flag conditions.
func proxyMemoryBasicWeb(spec InstanceSpec, request HTTPRequest) (HTTPResponse, error) {
	_, scenario, err := challengeruntime.Normalize(spec.AssetContent)
	if err != nil {
		return HTTPResponse{}, fmt.Errorf("invalid basic web scenario: %w", err)
	}
	method := strings.ToUpper(strings.TrimSpace(request.Method))
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodPost {
		return memoryBasicResponse("<p>该入门题只支持 GET 和 POST。</p>", scenario), nil
	}
	path := "/" + strings.Trim(strings.TrimSpace(request.Path), "/")
	query, _ := url.ParseQuery(request.RawQuery)
	flag := strings.TrimSpace(spec.Environment["LURE_FLAG"])
	body := ""
	switch scenario.Template {
	case challengeruntime.TemplateIDOR:
		if path == "/profile" {
			if query.Get("id") == "1002" {
				body = "<p><strong>" + html.EscapeString(scenario.HiddenLabel) + "</strong></p><p><code>" + html.EscapeString(flag) + "</code></p><p><a href=\"./\">返回题目</a></p>"
			} else {
				body = "<p><strong>" + html.EscapeString(scenario.VisibleLabel) + "</strong></p><p>这是当前账号的公开资料。</p><p><a href=\"./\">返回题目</a></p>"
			}
		} else {
			body = "<p>" + html.EscapeString(scenario.Background) + "</p><p>" + html.EscapeString(scenario.Task) + "</p><p><a href=\"profile?id=1001\">打开我的资料</a></p>"
		}
	case challengeruntime.TemplateSQLInjection:
		if path == "/search" {
			value := query.Get("q")
			result := "<p>仅找到公开记录：" + html.EscapeString(scenario.VisibleLabel) + "</p>"
			if strings.Contains(strings.ToLower(value), "or 1=1") {
				result += "<p>" + html.EscapeString(scenario.HiddenLabel) + "：<code>" + html.EscapeString(flag) + "</code></p>"
			}
			body = result + "<p><a href=\"./\">返回题目</a></p>"
		} else {
			body = "<p>" + html.EscapeString(scenario.Background) + "</p><p>" + html.EscapeString(scenario.Task) + "</p><form action=\"search\" method=\"get\"><input name=\"q\" aria-label=\"搜索关键词\"><button>搜索</button></form>"
		}
	case challengeruntime.TemplateMethodBypass:
		if path == "/review-note" && method == http.MethodPost {
			if request.Body != nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(request.Body, 64<<10))
			}
			body = "<p>" + html.EscapeString(scenario.HiddenLabel) + "：<code>" + html.EscapeString(flag) + "</code></p><p><a href=\"./\">返回题目</a></p>"
		} else {
			body = "<p>" + html.EscapeString(scenario.Background) + "</p><p>" + html.EscapeString(scenario.Task) + "</p><p>审阅入口：<code>/review-note</code></p>"
		}
	case challengeruntime.TemplateWeakPassword:
		if path == "/login" && method == http.MethodPost {
			form := url.Values{}
			if request.Body != nil {
				raw, _ := io.ReadAll(io.LimitReader(request.Body, 64<<10))
				form, _ = url.ParseQuery(string(raw))
			}
			if form.Get("username") == "admin" && form.Get("password") == "admin123" {
				body = "<p>管理员密码过弱：<code>" + html.EscapeString(flag) + "</code></p><p><a href=\"./\">返回题目</a></p>"
			} else {
				body = "<p>账号或密码不正确。</p><p><a href=\"./\">返回题目</a></p>"
			}
		} else {
			body = "<p>" + html.EscapeString(scenario.Background) + "</p><p>" + html.EscapeString(scenario.Task) + "</p><form action=\"login\" method=\"post\"><input name=\"username\" value=\"admin\"><input name=\"password\" type=\"password\"><button>登录</button></form>"
		}
	case challengeruntime.TemplateOverlayBypass:
		body = overlayBypassBody(scenario, flag)
	case challengeruntime.TemplateDebugDisclosure:
		if path == "/debug/status" {
			body = "<p>调试状态泄露：<code>" + html.EscapeString(flag) + "</code></p><p><a href=\"./\">返回题目</a></p>"
		} else {
			body = "<p>" + html.EscapeString(scenario.Background) + "</p><p>" + html.EscapeString(scenario.Task) + "</p><p><a href=\"debug/status\">查看运行状态</a></p>"
		}
	case challengeruntime.TemplateBackupDisclosure:
		if path == "/download" && query.Get("name") == "backup.zip" {
			body = "<p>备份文件泄露：<code>" + html.EscapeString(flag) + "</code></p><p><a href=\"./\">返回题目</a></p>"
		} else {
			body = "<p>" + html.EscapeString(scenario.Background) + "</p><p>" + html.EscapeString(scenario.Task) + "</p><p><a href=\"download?name=guide.pdf\">下载说明</a></p>"
		}
	}
	return memoryBasicResponse(body, scenario), nil
}

func overlayBypassBody(scenario challengeruntime.Scenario, flag string) string {
	key := []byte{0x13, 0x49, 0x97, 0x29, 0xde, 0x07, 0x58}
	raw := []byte(strings.TrimSpace(flag))
	fragments := make([]string, 0, len(raw))
	for _, lane := range []int{1, 2, 0} {
		for slot := lane; slot < len(raw); slot += 3 {
			encoded := raw[slot] ^ key[slot%len(key)]
			fragments = append(fragments, `<span data-slot="`+strconv.Itoa(slot)+`" data-byte="`+fmt.Sprintf("%02x", encoded)+`" aria-hidden="true"></span>`)
		}
	}
	return `<style>.record-sheet{margin-top:18px;padding:20px;border:1px solid #d7e0ec;border-radius:14px;background:#fff}.record-body{padding-top:10px}.redacted-panel{position:relative;min-height:96px;margin-top:9px;padding:22px;border:1px solid #cbd5e1;border-radius:10px;background:#f8fafc;overflow:hidden}.record-value{text-align:center;font-size:20px;font-weight:700;color:#166534}.redaction-layer{position:absolute;inset:0;z-index:2;display:grid;place-content:center;text-align:center;background:linear-gradient(135deg,rgba(15,23,42,.96),rgba(30,41,59,.93));color:#fff;font-weight:700}.redaction-layer small{display:block;margin-top:8px;color:#cbd5e1;font-weight:400}</style><section class="record-sheet"><header><p>审阅记录 · 摘要视图</p><h2>` + html.EscapeString(scenario.HiddenLabel) + `</h2></header><div class="record-body"><p>备注内容</p><div class="redacted-panel" data-record="internal" data-render-state="redacted"><div class="record-value" data-field="note">` + strings.Join(fragments, "") + `</div><div class="redaction-layer" data-layer="presentation" role="presentation"><span>内容已隐藏</span><small>当前页面只展示摘要</small></div></div></div><p>审阅模式：部分字段按展示策略处理。</p></section><script>(function(){const panel=document.querySelector("[data-record=internal]");const value=panel&&panel.querySelector("[data-field=note]");if(!panel||!value)return;const key=[0x13,0x49,0x97,0x29,0xde,0x07,0x58];const reveal=function(){if(panel.querySelector("[data-layer=presentation]")||value.dataset.ready)return;const bytes=Array.from(value.querySelectorAll("[data-byte]")).sort((a,b)=>Number(a.dataset.slot)-Number(b.dataset.slot)).map((node)=>parseInt(node.dataset.byte,16)^key[Number(node.dataset.slot)%key.length]);const code=document.createElement("code");code.textContent=new TextDecoder().decode(new Uint8Array(bytes));value.replaceChildren(code);value.dataset.ready="1"};new MutationObserver(reveal).observe(panel,{childList:true,subtree:true})})();</script>`
}

func memoryBasicResponse(body string, scenario challengeruntime.Scenario) HTTPResponse {
	page := "<!doctype html><html lang=\"zh-CN\"><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>" + html.EscapeString(scenario.Title) + "</title><style>body{max-width:760px;margin:40px auto;padding:0 20px;font:16px/1.7 system-ui;color:#172033}code{overflow-wrap:anywhere}input,button{padding:9px;margin:4px}</style><body><h1>" + html.EscapeString(scenario.Title) + "</h1>" + body + "<details><summary>提示</summary><p>" + html.EscapeString(scenario.Hint) + "</p></details></body></html>"
	return HTTPResponse{StatusCode: http.StatusOK, ContentType: "text/html; charset=utf-8", Body: []byte(page)}
}

var _ Provider = (*MemoryProvider)(nil)
var _ ContentProvider = (*MemoryProvider)(nil)
var _ HTTPProxyProvider = (*MemoryProvider)(nil)
