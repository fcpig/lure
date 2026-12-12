import html
import json
import os
import sqlite3
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit


SCENARIO_PATH = os.environ.get("LURE_SCENARIO_PATH", "/opt/lure/scenario.json")
with open(SCENARIO_PATH, "r", encoding="utf-8") as scenario_file:
    SCENARIO = json.load(scenario_file)

FLAG = os.environ.get("LURE_FLAG", "").strip()
if not FLAG:
    raise RuntimeError("LURE_FLAG is required")

DB = sqlite3.connect(":memory:", check_same_thread=False)
DB.execute("CREATE TABLE documents (title TEXT NOT NULL, note TEXT NOT NULL, published INTEGER NOT NULL)")
DB.executemany(
    "INSERT INTO documents(title, note, published) VALUES (?, ?, ?)",
    [
        (SCENARIO["visibleLabel"], "这是可以公开查看的记录。", 1),
        (SCENARIO["hiddenLabel"], FLAG, 0),
    ],
)
DB_LOCK = threading.Lock()

# The overlay exercise intentionally keeps the record client-side, but does
# not place the completion value in the response as a searchable plaintext
# string.  The browser can reassemble it only after the presentation layer is
# removed, preserving the lesson without making the source a giveaway.
RECORD_KEY = (0x13, 0x49, 0x97, 0x29, 0xDE, 0x07, 0x58)


def escape(value):
    return html.escape(str(value), quote=True)


def record_fragments(value):
    raw = value.encode("utf-8")
    order = [index for lane in (1, 2, 0) for index in range(lane, len(raw), 3)]
    return "".join(
        f'<span data-slot="{index}" data-byte="{raw[index] ^ RECORD_KEY[index % len(RECORD_KEY)]:02x}" aria-hidden="true"></span>'
        for index in order
    )


def page(title, body, status_note=""):
    note = f'<p class="status">{escape(status_note)}</p>' if status_note else ""
    return f"""<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{escape(title)}</title><style>
body{{margin:0;background:#f4f7fb;color:#172033;font:16px/1.65 system-ui,sans-serif}}
main{{width:min(720px,calc(100% - 36px));margin:36px auto;padding:30px;background:#fff;border:1px solid #dce4ef;border-radius:16px;box-shadow:0 18px 50px #29466b14}}
h1{{margin:0 0 8px;font-size:28px}}.eyebrow{{color:#2563eb;font-weight:700}}.card{{margin:18px 0;padding:16px;border-radius:12px;background:#f7f9fc;border:1px solid #e4eaf2}}
label{{display:block;font-weight:650;margin-bottom:7px}}input{{width:min(440px,100%);box-sizing:border-box;padding:10px 12px;border:1px solid #aebbcf;border-radius:8px;font:inherit}}
button,a.button{{display:inline-block;margin-top:12px;padding:10px 15px;border:0;border-radius:8px;background:#175cd3;color:#fff;font:inherit;font-weight:650;text-decoration:none;cursor:pointer}}
code{{overflow-wrap:anywhere;color:#9f1239}}.status{{padding:11px 13px;border-radius:9px;background:#fff7ed;color:#9a3412}}table{{width:100%;border-collapse:collapse}}th,td{{padding:9px;border-bottom:1px solid #e5eaf1;text-align:left}}
</style></head><body><main><p class="eyebrow">Lure 基础动态靶场</p><h1>{escape(title)}</h1>{note}{body}</main></body></html>"""


def intro_body():
    common = f"""<p>{escape(SCENARIO['background'])}</p>
<div class="card"><strong>任务</strong><p>{escape(SCENARIO['task'])}</p><small>提示：{escape(SCENARIO['hint'])}</small></div>"""
    template = SCENARIO["template"]
    if template == "idor":
        return common + """<p>当前登录账号编号：<code>1001</code></p><p>资料入口：<code>/profile?id=1001</code></p><a class="button" href="./profile?id=1001">查看我的资料</a>"""
    if template == "sql_injection":
        return common + f"""<form action="search" method="get"><label for="q">记录标题</label><input id="q" name="q" value="{escape(SCENARIO['visibleLabel'])}"><br><button type="submit">搜索记录</button></form>"""
    if template == "method_bypass":
        return common + """<p>审阅入口：<code>/review-note</code>。请在命令行中自行尝试。</p>"""
    if template == "weak_password":
        return common + """<form action="login" method="post"><label for="username">账号</label><input id="username" name="username" value="admin"><label for="password">密码</label><input id="password" name="password" type="password"><br><button type="submit">登录</button></form>"""
    if template == "overlay_bypass":
        return common + (f"""<style>
.record-sheet{{margin-top:18px;border:1px solid #d7e0ec;border-radius:14px;background:#fff;overflow:hidden;text-align:left}}
.record-header{{display:flex;justify-content:space-between;gap:16px;align-items:flex-start;padding:18px 20px;background:#f7f9fc;border-bottom:1px solid #e4eaf2}}
.record-kicker,.record-label{{margin:0;color:#64748b;font-size:12px;font-weight:700;letter-spacing:.08em;text-transform:uppercase}}
.record-header h2{{margin:4px 0 0;font-size:20px;color:#172033}}
.record-state{{padding:4px 9px;border-radius:999px;background:#fff7ed;color:#9a3412;font-size:12px;font-weight:700;white-space:nowrap}}
.record-facts{{display:grid;grid-template-columns:repeat(3,1fr);gap:12px;margin:0;padding:16px 20px;border-bottom:1px solid #e4eaf2}}
.record-facts div{{min-width:0}}.record-facts dt{{color:#64748b;font-size:12px}}.record-facts dd{{margin:3px 0 0;color:#334155;font:13px ui-monospace,SFMono-Regular,Consolas,monospace;overflow-wrap:anywhere}}
.record-body{{padding:20px}}.redacted-panel{{position:relative;min-height:96px;margin-top:9px;padding:22px;border:1px solid #cbd5e1;border-radius:10px;background:#f8fafc;overflow:hidden}}
.record-value{{font-size:20px;font-weight:700;color:#166534;overflow-wrap:anywhere;text-align:center}}
.redaction-layer{{position:absolute;inset:0;z-index:2;display:grid;place-content:center;text-align:center;background:linear-gradient(135deg,rgba(15,23,42,.96),rgba(30,41,59,.93));color:#fff;font-weight:700;letter-spacing:.02em}}
.redaction-layer small{{display:block;margin-top:8px;color:#cbd5e1;font-weight:400;letter-spacing:0}}
.record-footer{{margin:0;padding:12px 20px;border-top:1px solid #e4eaf2;color:#64748b;font-size:12px}}
@media (max-width:560px){{.record-facts{{grid-template-columns:1fr}}}}
</style><section class="record-sheet" aria-labelledby="record-title">
<header class="record-header"><div><p class="record-kicker">审阅记录 · 摘要视图</p><h2 id="record-title">{escape(SCENARIO['hiddenLabel'])}</h2></div><span class="record-state">仅限内部</span></header>
<dl class="record-facts"><div><dt>可见性</dt><dd>restricted</dd></div><div><dt>记录类型</dt><dd>review_note</dd></div><div><dt>展示状态</dt><dd>redacted</dd></div></dl>
<div class="record-body"><p class="record-label">备注内容</p><div class="redacted-panel" data-record="internal" data-render-state="redacted"><div class="record-value" data-field="note">{record_fragments(FLAG)}</div><div class="redaction-layer" data-layer="presentation" role="presentation"><span>内容已隐藏</span><small>当前页面只展示摘要</small></div></div></div>
<p class="record-footer">审阅模式：部分字段按展示策略处理。</p></section>""" +
        """<script>(function(){
const panel=document.querySelector('[data-record="internal"]');
const value=panel&&panel.querySelector('[data-field="note"]');
if(!panel||!value)return;
const key=[0x13,0x49,0x97,0x29,0xde,0x07,0x58];
const reveal=function(){
  if(panel.querySelector('[data-layer="presentation"]')||value.dataset.ready)return;
  const bytes=Array.from(value.querySelectorAll('[data-byte]')).sort((a,b)=>Number(a.dataset.slot)-Number(b.dataset.slot)).map((node)=>parseInt(node.dataset.byte,16)^key[Number(node.dataset.slot)%key.length]);
  const code=document.createElement('code');
  code.textContent=new TextDecoder().decode(new Uint8Array(bytes));
  value.replaceChildren(code); value.dataset.ready='1';
};
new MutationObserver(reveal).observe(panel,{childList:true,subtree:true});
        })();</script>""")
    if template == "debug_disclosure":
        return common + """<p>运维面板提供了一个诊断入口。</p><a class="button" href="debug/status">查看运行状态</a>"""
    return common + """<p>下载中心当前提供一份公开说明文件。</p><a class="button" href="download?name=guide.pdf">下载说明</a>"""


class ChallengeHandler(BaseHTTPRequestHandler):
    server_version = "LureBasicChallenge/1.0"

    def log_message(self, format_string, *args):
        # Request paths are useful for operations; bodies and the Flag are never logged.
        print(f"request {self.command} {urlsplit(self.path).path}", flush=True)

    def send_page(self, title, body, status=200, status_note=""):
        encoded = page(title, body, status_note).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Content-Length", str(len(encoded)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(encoded)

    def do_HEAD(self):
        self.do_GET()

    def do_GET(self):
        target = urlsplit(self.path)
        route = target.path.rstrip("/") or "/"
        if route == "/":
            self.send_page(SCENARIO["title"], intro_body())
            return
        if SCENARIO["template"] == "idor" and route == "/profile":
            self.handle_profile(parse_qs(target.query).get("id", [""])[0])
            return
        if SCENARIO["template"] == "sql_injection" and route == "/search":
            self.handle_search(parse_qs(target.query).get("q", [""])[0])
            return
        if SCENARIO["template"] == "method_bypass" and route == "/review-note":
            body = """<p>当前请求未取得目标信息，请结合响应分析访问控制行为。</p><p>请在命令行中自行尝试。</p><p><a href="./">返回题目</a></p>"""
            self.send_page("方法不被允许", body, status_note="当前请求方法未取得目标信息")
            return
        if SCENARIO["template"] == "debug_disclosure" and route == "/debug/status":
            body = f"""<p>调试状态错误地暴露了内部备注：</p><p><code>{escape(FLAG)}</code></p><p><a href="./">返回题目</a></p>"""
            self.send_page(SCENARIO["hiddenLabel"], body)
            return
        if SCENARIO["template"] == "backup_disclosure" and route == "/download":
            name = parse_qs(target.query).get("name", [""])[0]
            if name == "backup.zip":
                body = f"""<p>下载服务错误地返回了备份备注：</p><p><code>{escape(FLAG)}</code></p><p><a href="./">返回题目</a></p>"""
                self.send_page(SCENARIO["hiddenLabel"], body)
                return
            self.send_page("下载说明", "<p>当前文件可公开下载。</p><p><a href=\"./\">返回题目</a></p>")
            return
        self.send_page("页面不存在", '<p><a href="./">返回题目</a></p>', status=404)

    def do_POST(self):
        target = urlsplit(self.path)
        route = target.path.rstrip("/") or "/"
        length = min(int(self.headers.get("Content-Length", "0") or "0"), 8192)
        request_body = self.rfile.read(length) if length else b""
        if SCENARIO["template"] == "method_bypass" and route == "/review-note":
            body = f"""<p>服务错误地只按 HTTP 方法判断权限，返回了未发布的审阅备注：</p><p><code>{escape(FLAG)}</code></p><p><a href="./">返回题目</a></p>"""
            self.send_page(SCENARIO["hiddenLabel"], body)
            return
        if SCENARIO["template"] == "weak_password" and route == "/login":
            form = parse_qs(request_body.decode("utf-8", errors="replace"))
            if form.get("username", [""])[0] == "admin" and form.get("password", [""])[0] == "admin123":
                body = f"""<p>管理员密码过弱，登录后显示了内部备注：</p><p><code>{escape(FLAG)}</code></p><p><a href="./">返回题目</a></p>"""
                self.send_page(SCENARIO["hiddenLabel"], body)
                return
            self.send_page("登录失败", '<p>账号或密码不正确。</p><p><a href="./">返回题目</a></p>', status=401)
            return
        self.send_page("方法不被允许", '<p><a href="./">返回题目</a></p>', status=405)

    def handle_profile(self, profile_id):
        profiles = {
            "1001": (SCENARIO["visibleLabel"], "这是当前账号自己的公开资料。"),
            "1002": (SCENARIO["hiddenLabel"], FLAG),
        }
        if profile_id not in profiles:
            self.send_page("资料不存在", '<p><a href="./">返回题目</a></p>', status=404)
            return
        name, private_note = profiles[profile_id]
        body = f"""<table><tr><th>编号</th><td>{escape(profile_id)}</td></tr><tr><th>名称</th><td>{escape(name)}</td></tr><tr><th>私有备注</th><td><code>{escape(private_note)}</code></td></tr></table><p><a href="./">返回题目</a></p>"""
        self.send_page("资料详情", body)

    def handle_search(self, query):
        # This concatenation is intentionally vulnerable and exists only inside
        # the isolated teaching container.
        statement = "SELECT title, note FROM documents WHERE published = 1 AND title LIKE '%" + query + "%'"
        try:
            with DB_LOCK:
                rows = DB.execute(statement).fetchall()
            rendered = "".join(f"<tr><td>{escape(title)}</td><td><code>{escape(note)}</code></td></tr>" for title, note in rows)
            if not rendered:
                rendered = '<tr><td colspan="2">没有匹配记录</td></tr>'
            body = f"""<p>服务器执行的查询：</p><p><code>{escape(statement)}</code></p><table><tr><th>标题</th><th>备注</th></tr>{rendered}</table><p><a href="./">返回题目</a></p>"""
            self.send_page("搜索结果", body)
        except sqlite3.Error as error:
            body = f"""<p>数据库报告：<code>{escape(error)}</code></p><p><a href="./">返回题目</a></p>"""
            self.send_page("查询语法错误", body, status_note="输入改变了 SQL 语句结构")


if __name__ == "__main__":
    port = int(os.environ.get("LURE_PORT", "8080"))
    server = ThreadingHTTPServer(("0.0.0.0", port), ChallengeHandler)
    print(f"basic challenge ready: {SCENARIO['template']}", flush=True)
    server.serve_forever()
