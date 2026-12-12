import html
import hashlib
import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit


MANIFEST_PATH = os.environ.get("LURE_MANIFEST_PATH", "/opt/lure/manifest.json")
with open(MANIFEST_PATH, "r", encoding="utf-8") as manifest_file:
    MANIFEST = json.load(manifest_file)


def escape(value):
    return html.escape(str(value), quote=True)


def page(body, status=200):
    return f'''<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{escape(MANIFEST["title"])}</title><style>
body{{margin:0;background:#f4f7fb;color:#172033;font:16px/1.65 system-ui,sans-serif}}main{{width:min(720px,calc(100% - 36px));margin:36px auto;padding:30px;background:#fff;border:1px solid #dce4ef;border-radius:16px}}h1{{margin-top:0}}.card{{margin:18px 0;padding:16px;border-radius:12px;background:#f7f9fc;border:1px solid #e4eaf2}}a{{display:inline-block;padding:10px 15px;border-radius:8px;background:#175cd3;color:#fff;font-weight:650;text-decoration:none}}small{{color:#516078}}
</style><main><p><strong>文件分析练习</strong></p><h1>{escape(MANIFEST["title"])}</h1>{body}</main>'''


class DownloadPage(BaseHTTPRequestHandler):
    server_version = "LureFileDownload/1.0"

    def log_message(self, format_string, *args):
        print(f"request {self.command} {urlsplit(self.path).path}", flush=True)

    def do_HEAD(self):
        self.do_GET()

    def do_GET(self):
        route = urlsplit(self.path).path.rstrip("/") or "/"
        if route == "/":
            verification_form = ""
            if MANIFEST.get("verificationHash"):
                verification_form = '''<form method="post" action="verify"><label for="answer">验证口令</label><p><input id="answer" name="answer" maxlength="128" autocomplete="off"></p><button type="submit">验证并获取 Flag</button></form>'''
            body = f'''<p>{escape(MANIFEST["description"])}</p><div class="card"><strong>任务</strong><p>{escape(MANIFEST["task"])}</p><small>提示：{escape(MANIFEST["hint"])}</small></div><div class="card"><strong>{escape(MANIFEST["fileName"])}</strong><p><small>{escape(MANIFEST["sizeLabel"])}</small></p><a href="download">下载附件</a><p><small>每次启动最多下载 3 次；两次下载至少间隔 10 秒。</small></p></div>{verification_form}'''
            self.send_page(body)
            return
        self.send_page("<p>页面不存在。</p>", 404)

    def do_POST(self):
        route = urlsplit(self.path).path.rstrip("/") or "/"
        if route != "/verify":
            self.send_page("<p>页面不存在。</p>", 404)
            return
        if not MANIFEST.get("verificationHash"):
            self.send_page("<p>本题无需在此验证，请回到题目页提交最终 Flag。</p>", 404)
            return
        length = min(int(self.headers.get("Content-Length", "0") or "0"), 2048)
        form = parse_qs(self.rfile.read(length).decode("utf-8", errors="replace"))
        answer = form.get("answer", [""])[0].strip()
        valid = answer and hashlib.sha256(answer.encode("utf-8")).hexdigest() == MANIFEST["verificationHash"]
        if valid:
            message = f'<div class="card"><strong>验证成功</strong><p>提交此 Flag：<code>{escape(os.environ.get("LURE_FLAG", ""))}</code></p></div>'
        else:
            message = '<div class="card"><strong>口令不正确</strong><p>请继续检查附件内容。</p></div>'
        self.send_page(message)

    def send_page(self, body, status=200):
        encoded = page(body, status).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Content-Length", str(len(encoded)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(encoded)


if __name__ == "__main__":
    ThreadingHTTPServer(("0.0.0.0", int(os.environ.get("LURE_PORT", "8080"))), DownloadPage).serve_forever()
