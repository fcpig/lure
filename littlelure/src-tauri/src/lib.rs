use std::{env, io::Cursor, sync::Mutex, time::Duration};

use base64::{engine::general_purpose::STANDARD as BASE64, Engine};
use reqwest::{Client, Url};
use serde::{Deserialize, Serialize};
use serde_json::json;
use tauri::{
    menu::{Menu, MenuItem},
    tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent},
    AppHandle, Emitter, LogicalSize, Manager, PhysicalPosition, State, WebviewWindow, WindowEvent,
};
use xcap::{
    image::{DynamicImage, ImageFormat},
    Monitor, Window,
};

const BALL_SIZE: (f64, f64) = (92.0, 92.0);
const BALL_BOTTOM_MARGIN: f64 = 72.0;
const ACTIONS_SIZE: (f64, f64) = (390.0, 128.0);
const CHAT_SIZE: (f64, f64) = (404.0, 620.0);
const CROP_SIZE: (f64, f64) = (920.0, 720.0);
const SCREENSHOT_MAX_WIDTH: u32 = 1440;
const SCREENSHOT_MAX_HEIGHT: u32 = 900;
// Keep this aligned with the platform's inline image limit. It includes the
// data URL prefix and Base64 expansion.
const MAX_SCREENSHOT_DATA_URL_BYTES: usize = 10 << 20;
const LOCAL_PLATFORM_API_BASE: &str = "http://127.0.0.1:8080/api/v1";
// The model call is capped at 80 seconds; reserve a little delivery time so
// the desktop client does not cancel a valid platform response first.
const PLATFORM_AI_REQUEST_TIMEOUT: Duration = Duration::from_secs(90);
const MAX_PLATFORM_STREAM_BYTES: usize = 128 << 10;

#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct ScreenshotPayload {
    data_url: String,
    width: u32,
    height: u32,
    application: ApplicationContext,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct ScreenshotSelection {
    x: u32,
    y: u32,
    width: u32,
    height: u32,
}

#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct ScreenshotAttachment {
    data_url: String,
    width: u32,
    height: u32,
}

struct CapturedScreen {
    image: DynamicImage,
}

#[derive(Default)]
struct CaptureStore {
    current: Mutex<Option<CapturedScreen>>,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
struct ApplicationContext {
    name: String,
    category: String,
}

#[derive(Clone, Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct OpenPayload {
    mode: String,
    training_challenge_id: Option<String>,
    challenge_revision_id: Option<String>,
    challenge_title: Option<String>,
}

#[derive(Debug)]
struct PlatformSession {
    token: String,
    username: String,
}

struct PlatformHttpClient(Client);

#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct PlatformStatus {
    configured: bool,
    authenticated: bool,
    username: String,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct DesktopLoginResponse {
    user: DesktopUser,
    token: String,
}

#[derive(Debug, Deserialize)]
struct DesktopUser {
    username: String,
    role: String,
}

#[derive(Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
struct PlatformChatResponse {
    conversation_id: String,
    assistant_message: PlatformChatMessage,
}

#[derive(Debug, Deserialize)]
struct PlatformChatStreamEvent {
    #[serde(rename = "type")]
    kind: String,
    #[serde(default)]
    delta: String,
    turn: Option<PlatformChatResponse>,
    error: Option<PlatformErrorResponse>,
}

#[derive(Debug, Deserialize, Serialize)]
struct PlatformChatSource {
    name: String,
    chapter: String,
}

#[derive(Debug, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
struct PlatformConversationMessage {
    role: String,
    content: String,
    #[serde(default)]
    sources: Vec<PlatformChatSource>,
}

#[derive(Debug, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
struct PlatformConversationView {
    id: String,
    mode: String,
    training_challenge_id: Option<String>,
    challenge_revision_id: Option<String>,
    messages: Vec<PlatformConversationMessage>,
}

#[derive(Debug, Deserialize)]
struct PlatformChatMessage {
    content: String,
    #[serde(default)]
    sources: Vec<PlatformChatSource>,
}

#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct AiReply {
    conversation_id: String,
    reply: String,
    sources: Vec<PlatformChatSource>,
}

#[derive(Debug, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
struct PlatformErrorResponse {
    code: Option<String>,
    message: Option<String>,
    request_id: Option<String>,
}

fn mode_size(mode: &str) -> Result<(f64, f64), String> {
    match mode {
        "ball" => Ok(BALL_SIZE),
        "actions" => Ok(ACTIONS_SIZE),
        "chat" => Ok(CHAT_SIZE),
        "crop" => Ok(CROP_SIZE),
        _ => Err(format!("未知窗口模式：{mode}")),
    }
}

fn place_at_bottom_right(window: &WebviewWindow, width: f64, height: f64) -> Result<(), String> {
    let monitor = window
        .current_monitor()
        .map_err(|error| error.to_string())?
        .or_else(|| window.primary_monitor().ok().flatten())
        .ok_or_else(|| "未找到可用显示器".to_string())?;
    let scale = monitor.scale_factor();
    let horizontal_margin = (18.0 * scale).round() as i32;
    // Leave room above the Windows taskbar / bottom dock. Monitor geometry
    // includes that reserved area, so the standard small margin can obscure
    // the floating ball.
    let bottom_margin = (BALL_BOTTOM_MARGIN * scale).round() as i32;
    let physical_width = (width * scale).round() as i32;
    let physical_height = (height * scale).round() as i32;
    let position = monitor.position();
    let size = monitor.size();
    let x = position.x + size.width as i32 - physical_width - horizontal_margin;
    let y = position.y + size.height as i32 - physical_height - bottom_margin;

    window
        .set_size(LogicalSize::new(width, height))
        .map_err(|error| error.to_string())?;
    window
        .set_position(PhysicalPosition::new(x, y))
        .map_err(|error| error.to_string())?;
    Ok(())
}

fn clamp_to_monitor(value: i32, minimum: i32, maximum: i32) -> i32 {
    value.clamp(minimum, maximum.max(minimum))
}

// Keep the orb at the lower-right corner of its previous bounds while a view
// changes size. This makes a user-selected floating position survive opening
// the actions tray or chat panel, without allowing the larger window to leave
// the display.
fn resize_at_current_position(
    window: &WebviewWindow,
    width: f64,
    height: f64,
) -> Result<(), String> {
    let monitor = window
        .current_monitor()
        .map_err(|error| error.to_string())?
        .or_else(|| window.primary_monitor().ok().flatten())
        .ok_or_else(|| "未找到可用显示器".to_string())?;
    let scale = monitor.scale_factor();
    let margin = (18.0 * scale).round() as i32;
    let next_width = (width * scale).round() as i32;
    let next_height = (height * scale).round() as i32;
    let previous_position = window.outer_position().map_err(|error| error.to_string())?;
    let previous_size = window.outer_size().map_err(|error| error.to_string())?;
    let monitor_position = monitor.position();
    let monitor_size = monitor.size();
    let x = clamp_to_monitor(
        previous_position.x + previous_size.width as i32 - next_width,
        monitor_position.x + margin,
        monitor_position.x + monitor_size.width as i32 - next_width - margin,
    );
    let y = clamp_to_monitor(
        previous_position.y + previous_size.height as i32 - next_height,
        monitor_position.y + margin,
        monitor_position.y + monitor_size.height as i32 - next_height - margin,
    );

    window
        .set_size(LogicalSize::new(width, height))
        .map_err(|error| error.to_string())?;
    window
        .set_position(PhysicalPosition::new(x, y))
        .map_err(|error| error.to_string())?;
    Ok(())
}

fn resize_to_current_monitor(window: &WebviewWindow) -> Result<(), String> {
    let monitor = window
        .current_monitor()
        .map_err(|error| error.to_string())?
        .or_else(|| window.primary_monitor().ok().flatten())
        .ok_or_else(|| "未找到可用显示器".to_string())?;
    let scale = monitor.scale_factor();
    let position = monitor.position();
    let size = monitor.size();
    window
        .set_size(LogicalSize::new(
            size.width as f64 / scale,
            size.height as f64 / scale,
        ))
        .map_err(|error| error.to_string())?;
    window
        .set_position(PhysicalPosition::new(position.x, position.y))
        .map_err(|error| error.to_string())?;
    Ok(())
}

fn show_mode(app: &AppHandle, mode: &str) -> Result<(), String> {
    let window = app
        .get_webview_window("main")
        .ok_or_else(|| "主窗口不存在".to_string())?;
    let size_mode = if mode == "guide" || mode == "screenshot" {
        "chat"
    } else {
        mode
    };
    let (width, height) = mode_size(size_mode)?;
    resize_at_current_position(&window, width, height)?;
    window.show().map_err(|error| error.to_string())?;
    if size_mode == "chat" {
        let _ = window.set_focus();
    }
    window
        .emit("littlelure://open", mode)
        .map_err(|error| error.to_string())?;
    Ok(())
}

fn parse_deep_link(value: &str) -> Option<OpenPayload> {
    let url = Url::parse(value).ok()?;
    if url.scheme() != "littlelure" || url.host_str() != Some("open") {
        return None;
    }
    let mut mode = "guide".to_string();
    let mut training_challenge_id = None;
    let mut challenge_revision_id = None;
    let mut challenge_title = None;
    for (key, value) in url.query_pairs() {
        match key.as_ref() {
            "mode" if value == "guide" || value == "screenshot" => mode = value.into_owned(),
            "trainingChallengeId" if valid_context_id(&value) => {
                training_challenge_id = Some(value.into_owned())
            }
            "challengeRevisionId" if valid_context_id(&value) => {
                challenge_revision_id = Some(value.into_owned())
            }
            "title" if !value.trim().is_empty() && value.chars().count() <= 120 => {
                challenge_title = Some(value.into_owned())
            }
            _ => {}
        }
    }
    Some(OpenPayload {
        mode,
        training_challenge_id,
        challenge_revision_id,
        challenge_title,
    })
}

fn parse_hide_deep_link(value: &str) -> Option<OpenPayload> {
    let url = Url::parse(value).ok()?;
    if url.scheme() != "littlelure" || url.host_str() != Some("hide") {
        return None;
    }
    let mut training_challenge_id = None;
    let mut challenge_revision_id = None;
    for (key, value) in url.query_pairs() {
        match key.as_ref() {
            "trainingChallengeId" if valid_context_id(&value) => {
                training_challenge_id = Some(value.into_owned())
            }
            "challengeRevisionId" if valid_context_id(&value) => {
                challenge_revision_id = Some(value.into_owned())
            }
            _ => {}
        }
    }
    if training_challenge_id.is_none() && challenge_revision_id.is_none() {
        return None;
    }
    Some(OpenPayload {
        mode: "guide".to_string(),
        training_challenge_id,
        challenge_revision_id,
        challenge_title: None,
    })
}

fn valid_context_id(value: &str) -> bool {
    value.len() == 36
        && value.bytes().enumerate().all(|(index, byte)| {
            if matches!(index, 8 | 13 | 18 | 23) {
                byte == b'-'
            } else {
                byte.is_ascii_hexdigit()
            }
        })
}

fn remember_open_payload(app: &AppHandle, payload: &OpenPayload) {
    if let Ok(mut pending) = app.state::<Mutex<Option<OpenPayload>>>().lock() {
        *pending = Some(payload.clone());
    }
}

#[tauri::command]
fn take_pending_open(pending: State<'_, Mutex<Option<OpenPayload>>>) -> Option<OpenPayload> {
    pending.lock().ok()?.take()
}

fn open_from_deep_link(app: &AppHandle, value: &str) {
    let Some(payload) = parse_deep_link(value) else {
        return;
    };
    remember_open_payload(app, &payload);
    if let Some(window) = app.get_webview_window("main") {
        if resize_at_current_position(&window, CHAT_SIZE.0, CHAT_SIZE.1).is_ok() {
            let _ = window.show();
            let _ = window.set_focus();
            let _ = window.emit("littlelure://open", payload);
        }
    }
}

fn schedule_deep_link(app: &AppHandle, value: String) {
    if parse_hide_deep_link(&value).is_some() {
        let app = app.clone();
        tauri::async_runtime::spawn_blocking(move || {
            // The app may have just launched, so wait for the frontend event
            // listener before asking it to clear and hide its matching chat.
            std::thread::sleep(Duration::from_millis(500));
            if let Some(payload) = parse_hide_deep_link(&value) {
                if let Some(window) = app.get_webview_window("main") {
                    let _ = window.emit("littlelure://hide", payload);
                }
            }
        });
        return;
    }
    if let Some(payload) = parse_deep_link(&value) {
        remember_open_payload(app, &payload);
    }
    let app = app.clone();
    tauri::async_runtime::spawn_blocking(move || {
        // A deep link can start a fresh process before the WebView has
        // installed its event listener. Give the frontend one paint cycle
        // before delivering the open event, otherwise the challenge context
        // is silently lost and the first chat request is unscoped.
        std::thread::sleep(Duration::from_millis(500));
        open_from_deep_link(&app, &value);
    });
}

#[tauri::command]
fn set_window_mode(window: WebviewWindow, mode: String) -> Result<(), String> {
    if mode == "crop" {
        resize_to_current_monitor(&window)?;
        window.show().map_err(|error| error.to_string())?;
        let _ = window.set_focus();
        return Ok(());
    }
    let (width, height) = mode_size(&mode)?;
    resize_at_current_position(&window, width, height)?;
    window.show().map_err(|error| error.to_string())?;
    if mode == "chat" {
        let _ = window.set_focus();
    }
    Ok(())
}

#[tauri::command]
fn hide_window(window: WebviewWindow) -> Result<(), String> {
    window.hide().map_err(|error| error.to_string())
}

#[tauri::command]
fn start_drag(window: WebviewWindow) -> Result<(), String> {
    window.start_dragging().map_err(|error| error.to_string())
}

#[tauri::command]
fn reset_to_bottom_right(window: WebviewWindow) -> Result<(), String> {
    place_at_bottom_right(&window, BALL_SIZE.0, BALL_SIZE.1)?;
    window.show().map_err(|error| error.to_string())
}

fn application_category(name: &str) -> &'static str {
    let normalized = name.to_ascii_lowercase();
    if ["chrome", "edge", "msedge", "firefox", "brave", "opera"]
        .iter()
        .any(|item| normalized.contains(item))
    {
        "browser"
    } else if ["terminal", "powershell", "pwsh", "cmd", "conhost"]
        .iter()
        .any(|item| normalized.contains(item))
    {
        "terminal"
    } else if [
        "visual studio code",
        "code",
        "devenv",
        "idea",
        "pycharm",
        "notepad++",
    ]
    .iter()
    .any(|item| normalized.contains(item))
    {
        "editor"
    } else if ["burp", "wireshark", "ghidra", "ida"]
        .iter()
        .any(|item| normalized.contains(item))
    {
        "security-tool"
    } else if normalized.contains("explorer") {
        "file-manager"
    } else {
        "application"
    }
}

fn foreground_application() -> ApplicationContext {
    let Ok(windows) = Window::all() else {
        return ApplicationContext::default();
    };
    for candidate in windows {
        if !candidate.is_focused().unwrap_or(false) {
            continue;
        }
        let name = candidate.app_name().unwrap_or_default().trim().to_string();
        if name.is_empty() || name.eq_ignore_ascii_case("LittleLure") {
            continue;
        }
        return ApplicationContext {
            category: application_category(&name).to_string(),
            name,
        };
    }
    ApplicationContext::default()
}

#[tauri::command]
async fn capture_screen(
    window: WebviewWindow,
    captures: State<'_, CaptureStore>,
) -> Result<ScreenshotPayload, String> {
    let cursor = window.cursor_position().ok();
    window.hide().map_err(|error| error.to_string())?;

    let capture_result = tauri::async_runtime::spawn_blocking(move || {
        std::thread::sleep(Duration::from_millis(180));
        let application = foreground_application();
        let screen = if let Some(point) = cursor {
            Monitor::from_point(point.x as i32, point.y as i32)
                .map_err(|error| format!("选择显示器失败：{error}"))?
        } else {
            let mut monitors =
                Monitor::all().map_err(|error| format!("枚举显示器失败：{error}"))?;
            let primary_index = monitors
                .iter()
                .position(|monitor| monitor.is_primary().unwrap_or(false));
            match primary_index {
                Some(index) => monitors.swap_remove(index),
                None => monitors
                    .pop()
                    .ok_or_else(|| "未找到可截图的显示器".to_string())?,
            }
        };

        let image = screen
            .capture_image()
            .map_err(|error| format!("截取屏幕失败：{error}"))?;
        Ok::<_, String>((DynamicImage::ImageRgba8(image), application))
    })
    .await
    .map_err(|error| format!("截图任务异常：{error}"))?;

    let (image, application) = match capture_result {
        Ok(result) => result,
        Err(error) => {
            let _ = window.show();
            let _ = window.set_focus();
            return Err(error);
        }
    };
    let preview = image.thumbnail(SCREENSHOT_MAX_WIDTH, SCREENSHOT_MAX_HEIGHT);
    let width = image.width();
    let height = image.height();
    let mut bytes = Vec::new();
    if let Err(error) = preview.write_to(&mut Cursor::new(&mut bytes), ImageFormat::Png) {
        let _ = window.show();
        let _ = window.set_focus();
        return Err(format!("编码截图预览失败：{error}"));
    }
    let mut stored = match captures.current.lock() {
        Ok(stored) => stored,
        Err(_) => {
            let _ = window.show();
            let _ = window.set_focus();
            return Err("截图状态暂时不可用".to_string());
        }
    };
    stored.replace(CapturedScreen { image });
    Ok(ScreenshotPayload {
        data_url: format!("data:image/png;base64,{}", BASE64.encode(bytes)),
        width,
        height,
        application,
    })
}

fn encode_screenshot_attachment(image: DynamicImage) -> Result<ScreenshotAttachment, String> {
    let mut candidate = image;
    for _ in 0..8 {
        let width = candidate.width();
        let height = candidate.height();
        let mut bytes = Vec::new();
        candidate
            .write_to(&mut Cursor::new(&mut bytes), ImageFormat::Png)
            .map_err(|error| format!("编码截图失败：{error}"))?;
        let data_url = format!("data:image/png;base64,{}", BASE64.encode(bytes));
        if data_url.len() <= MAX_SCREENSHOT_DATA_URL_BYTES {
            return Ok(ScreenshotAttachment {
                data_url,
                width,
                height,
            });
        }
        if width <= 320 || height <= 240 {
            break;
        }
        candidate = candidate.thumbnail(width.saturating_mul(3) / 4, height.saturating_mul(3) / 4);
    }
    Err("所选区域仍然过大，请缩小截图范围后重试".to_string())
}

#[tauri::command]
fn confirm_capture(
    selection: ScreenshotSelection,
    captures: State<'_, CaptureStore>,
) -> Result<ScreenshotAttachment, String> {
    if selection.width < 8 || selection.height < 8 {
        return Err("请选择更大的截图区域".to_string());
    }
    let stored = captures
        .current
        .lock()
        .map_err(|_| "截图状态暂时不可用".to_string())?;
    let captured = stored
        .as_ref()
        .ok_or_else(|| "截图已失效，请重新截图".to_string())?;
    let source_width = captured.image.width();
    let source_height = captured.image.height();
    let right = selection
        .x
        .checked_add(selection.width)
        .ok_or_else(|| "截图区域无效".to_string())?;
    let bottom = selection
        .y
        .checked_add(selection.height)
        .ok_or_else(|| "截图区域无效".to_string())?;
    if selection.x >= source_width
        || selection.y >= source_height
        || right > source_width
        || bottom > source_height
    {
        return Err("截图区域超出当前屏幕，请重新框选".to_string());
    }
    let crop = captured
        .image
        .crop_imm(selection.x, selection.y, selection.width, selection.height);
    drop(stored);
    let attachment = encode_screenshot_attachment(crop)?;
    captures
        .current
        .lock()
        .map_err(|_| "截图状态暂时不可用".to_string())?
        .take();
    Ok(attachment)
}

#[tauri::command]
fn discard_capture(captures: State<'_, CaptureStore>) -> Result<(), String> {
    captures
        .current
        .lock()
        .map_err(|_| "截图状态暂时不可用".to_string())?
        .take();
    Ok(())
}

fn platform_api_base() -> String {
    option_env!("LURE_PLATFORM_API_BASE")
        .unwrap_or(LOCAL_PLATFORM_API_BASE)
        .to_string()
}

#[tauri::command]
fn platform_status(session: State<'_, Mutex<Option<PlatformSession>>>) -> PlatformStatus {
    let current = session.lock().expect("platform session mutex poisoned");
    PlatformStatus {
        configured: is_valid_endpoint(&platform_api_base()),
        authenticated: current.is_some(),
        username: current
            .as_ref()
            .map(|value| value.username.clone())
            .unwrap_or_default(),
    }
}

#[tauri::command]
async fn platform_login(
    login: String,
    password: String,
    session: State<'_, Mutex<Option<PlatformSession>>>,
    http_client: State<'_, PlatformHttpClient>,
) -> Result<PlatformStatus, String> {
    let login = login.trim();
    if login.is_empty() || password.is_empty() {
        return Err("请输入平台账号和密码".to_string());
    }
    let base = platform_api_base();
    if !is_valid_endpoint(&base) {
        return Err("平台 API 地址无效；远程地址必须使用 HTTPS".to_string());
    }
    let response = http_client
        .0
        .post(format!("{base}/auth/desktop/login"))
        .timeout(Duration::from_secs(20))
        .json(&json!({ "login": login, "password": password }))
        .send()
        .await
        .map_err(|error| format!("连接 Lure 平台失败：{error}"))?;
    let status = response.status();
    let body = response
        .text()
        .await
        .map_err(|error| format!("读取登录响应失败：{error}"))?;
    if !status.is_success() {
        return Err(platform_error(&body, &format!("登录失败（HTTP {status}）")));
    }
    let result: DesktopLoginResponse =
        serde_json::from_str(&body).map_err(|_| "平台返回了无法识别的登录响应".to_string())?;
    if result.user.role != "student" {
        return Err("LittleLure 仅用于学生引导，请使用学生账号登录".to_string());
    }
    let username = result.user.username;
    *session
        .lock()
        .map_err(|_| "登录状态暂时不可用".to_string())? = Some(PlatformSession {
        token: result.token,
        username: username.clone(),
    });
    Ok(PlatformStatus {
        configured: true,
        authenticated: true,
        username,
    })
}

#[tauri::command]
async fn platform_logout(
    session: State<'_, Mutex<Option<PlatformSession>>>,
    http_client: State<'_, PlatformHttpClient>,
) -> Result<(), String> {
    let token = session
        .lock()
        .map_err(|_| "登录状态暂时不可用".to_string())?
        .as_ref()
        .map(|value| value.token.clone());
    if let Some(token) = token {
        let base = platform_api_base();
        let response = http_client
            .0
            .post(format!("{base}/auth/logout"))
            .timeout(Duration::from_secs(15))
            .bearer_auth(token)
            .send()
            .await
            .map_err(|error| format!("注销平台会话失败：{error}"))?;
        if !response.status().is_success() {
            return Err(format!("注销平台会话失败（HTTP {}）", response.status()));
        }
    }
    *session
        .lock()
        .map_err(|_| "登录状态暂时不可用".to_string())? = None;
    Ok(())
}

fn platform_error(body: &str, fallback: &str) -> String {
    let Ok(value) = serde_json::from_str::<PlatformErrorResponse>(body) else {
        return fallback.to_string();
    };
    let message = value
        .message
        .filter(|message| !message.trim().is_empty())
        .unwrap_or_else(|| fallback.to_string());
    let code = value.code.filter(|code| !code.trim().is_empty());
    let request_id = value
        .request_id
        .filter(|request_id| !request_id.trim().is_empty());
    match (code, request_id) {
        (Some(code), Some(request_id)) => {
            format!("{message}（错误码：{code}，请求 ID：{request_id}）")
        }
        (Some(code), None) => format!("{message}（错误码：{code}）"),
        (None, Some(request_id)) => format!("{message}（请求 ID：{request_id}）"),
        (None, None) => message,
    }
}

fn is_valid_endpoint(endpoint: &str) -> bool {
    let Ok(url) = Url::parse(endpoint) else {
        return false;
    };
    if url.scheme() == "https" {
        return url.host_str().is_some();
    }
    if url.scheme() != "http" {
        return false;
    }
    match url.host_str() {
        Some("localhost") => true,
        Some(host) => host
            .parse::<std::net::IpAddr>()
            .is_ok_and(|address| address.is_loopback()),
        None => false,
    }
}

fn bounded_reply(reply: &str) -> String {
    reply.trim().to_string()
}

#[tauri::command]
async fn ask_ai(
    app: AppHandle,
    mode: String,
    message: String,
    screenshot_data_url: Option<String>,
    conversation_id: Option<String>,
    training_challenge_id: Option<String>,
    challenge_revision_id: Option<String>,
    bootstrap: bool,
    desktop_context: Option<serde_json::Value>,
    request_id: String,
    session: State<'_, Mutex<Option<PlatformSession>>>,
    http_client: State<'_, PlatformHttpClient>,
) -> Result<AiReply, String> {
    let message = message.trim();
    if message.is_empty() || message.chars().count() > 350 {
        return Err("请输入 1～350 个字符的问题".to_string());
    }
    if mode != "guide" && mode != "screenshot" {
        return Err("未知对话模式".to_string());
    }
    if request_id.trim().is_empty() || request_id.len() > 80 {
        return Err("聊天请求编号无效".to_string());
    }

    let base = platform_api_base();
    if !is_valid_endpoint(&base) {
        return Err("平台 API 地址无效；远程地址必须使用 HTTPS".to_string());
    }
    let token = session
        .lock()
        .map_err(|_| "登录状态暂时不可用".to_string())?
        .as_ref()
        .map(|value| value.token.clone())
        .ok_or_else(|| "请先登录 Lure 平台，聊天才会保存到你的学习记录".to_string())?;

    let images = match screenshot_data_url {
        Some(data_url)
            if data_url.starts_with("data:image/png;base64,")
                && data_url.len() <= MAX_SCREENSHOT_DATA_URL_BYTES =>
        {
            vec![data_url]
        }
        Some(_) => return Err("截图格式无效或体积过大".to_string()),
        None => Vec::new(),
    };

    let response = http_client
        .0
        .post(format!("{base}/ai/chat"))
        .timeout(PLATFORM_AI_REQUEST_TIMEOUT)
        .bearer_auth(token)
        .header("Accept", "application/x-ndjson")
        .json(&json!({
            "conversationId": conversation_id.unwrap_or_default(),
            "message": message,
            "images": images,
            "channel": "desktop",
            "mode": mode,
            "trainingChallengeId": training_challenge_id.unwrap_or_default(),
            "challengeRevisionId": challenge_revision_id.unwrap_or_default(),
            "bootstrap": bootstrap,
            "desktopContext": desktop_context
        }))
        .send()
        .await
        .map_err(|error| format!("连接 Lure 平台失败：{error}"))?;
    let status = response.status();
    if !status.is_success() {
        let body = response
            .text()
            .await
            .map_err(|error| format!("读取平台响应失败：{error}"))?;
        if status.as_u16() == 401 {
            *session
                .lock()
                .map_err(|_| "登录状态暂时不可用".to_string())? = None;
            return Err("登录已失效，请重新登录".to_string());
        }
        return Err(platform_error(
            &body,
            &format!("平台 AI 请求失败（HTTP {status}）"),
        ));
    }
    let mut pending = Vec::new();
    let mut received_bytes = 0usize;
    let mut completed_turn = None;
    let mut response = response;
    while let Some(chunk) = response
        .chunk()
        .await
        .map_err(|error| format!("读取平台流式响应失败：{error}"))?
    {
        received_bytes = received_bytes.saturating_add(chunk.len());
        if received_bytes > MAX_PLATFORM_STREAM_BYTES {
            return Err("平台 AI 流式响应过大".to_string());
        }
        pending.extend_from_slice(&chunk);
        while let Some(newline) = pending.iter().position(|byte| *byte == b'\n') {
            let mut line: Vec<u8> = pending.drain(..=newline).collect();
            if line.last() == Some(&b'\n') {
                line.pop();
            }
            if line.last() == Some(&b'\r') {
                line.pop();
            }
            if line.is_empty() {
                continue;
            }
            let event: PlatformChatStreamEvent = serde_json::from_slice(&line)
                .map_err(|_| "平台返回了无法识别的 AI 流式响应".to_string())?;
            match event.kind.as_str() {
                "delta" => {
                    if !event.delta.is_empty() {
                        app.emit(
                            "littlelure://ai-delta",
                            json!({
                                "requestId": request_id,
                                "delta": event.delta,
                            }),
                        )
                        .map_err(|error| format!("更新流式回复失败：{error}"))?;
                    }
                }
                "done" => completed_turn = event.turn,
                "error" => {
                    let payload = event.error.unwrap_or(PlatformErrorResponse {
                        code: None,
                        message: None,
                        request_id: None,
                    });
                    let body = serde_json::to_string(&payload)
                        .map_err(|_| "平台返回了无法识别的 AI 错误".to_string())?;
                    return Err(platform_error(&body, "平台 AI 流式请求失败"));
                }
                _ => return Err("平台返回了未知的 AI 流式事件".to_string()),
            }
        }
    }
    if !pending.is_empty() {
        return Err("平台 AI 流式响应不完整".to_string());
    }
    let parsed = completed_turn.ok_or_else(|| "平台 AI 流式响应未正常结束".to_string())?;
    let reply = bounded_reply(&parsed.assistant_message.content);
    if reply.is_empty() {
        return Err("AI 没有返回有效提示".to_string());
    }
    Ok(AiReply {
        conversation_id: parsed.conversation_id,
        reply,
        sources: parsed.assistant_message.sources,
    })
}

#[tauri::command]
async fn load_conversation(
    conversation_id: String,
    session: State<'_, Mutex<Option<PlatformSession>>>,
    http_client: State<'_, PlatformHttpClient>,
) -> Result<PlatformConversationView, String> {
    if conversation_id.is_empty() || conversation_id.len() > 64 {
        return Err("会话编号无效".to_string());
    }
    let base = platform_api_base();
    if !is_valid_endpoint(&base) {
        return Err("平台 API 地址无效；远程地址必须使用 HTTPS".to_string());
    }
    let token = session
        .lock()
        .map_err(|_| "登录状态暂时不可用".to_string())?
        .as_ref()
        .map(|value| value.token.clone())
        .ok_or_else(|| "请先登录 Lure 平台".to_string())?;
    let response = http_client
        .0
        .get(format!("{base}/ai/conversations/{conversation_id}"))
        .timeout(Duration::from_secs(15))
        .bearer_auth(token)
        .send()
        .await
        .map_err(|error| format!("读取会话失败：{error}"))?;
    let status = response.status();
    let body = response
        .text()
        .await
        .map_err(|error| format!("读取会话响应失败：{error}"))?;
    if !status.is_success() {
        if status.as_u16() == 401 {
            *session
                .lock()
                .map_err(|_| "登录状态暂时不可用".to_string())? = None;
            return Err("登录已失效，请重新登录".to_string());
        }
        return Err(platform_error(
            &body,
            &format!("读取会话失败（HTTP {status}）"),
        ));
    }
    serde_json::from_str(&body).map_err(|_| "平台返回了无法识别的会话响应".to_string())
}

fn setup_tray(app: &tauri::App) -> tauri::Result<()> {
    let show_item = MenuItem::with_id(app, "show", "显示球球", true, None::<&str>)?;
    let guide_item = MenuItem::with_id(app, "guide", "悬浮球助手", true, None::<&str>)?;
    let screenshot_item = MenuItem::with_id(app, "screenshot", "截图询问", true, None::<&str>)?;
    let quit_item = MenuItem::with_id(app, "quit", "退出 LittleLure", true, None::<&str>)?;
    let menu = Menu::with_items(
        app,
        &[&show_item, &guide_item, &screenshot_item, &quit_item],
    )?;
    let icon = app
        .default_window_icon()
        .cloned()
        .expect("tauri.conf.json 必须配置应用图标");

    TrayIconBuilder::with_id("littlelure-tray")
        .icon(icon)
        .tooltip("LittleLure · 点一下叫醒球球")
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(|app, event| match event.id().as_ref() {
            "show" => {
                let _ = show_mode(app, "ball");
            }
            "guide" => {
                let _ = show_mode(app, "guide");
            }
            "screenshot" => {
                let _ = show_mode(app, "screenshot");
            }
            "quit" => app.exit(0),
            _ => {}
        })
        .on_tray_icon_event(|tray, event| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = event
            {
                let _ = show_mode(tray.app_handle(), "ball");
            }
        })
        .build(app)?;
    Ok(())
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let platform_http_client = Client::builder().build().expect("创建平台 HTTP 客户端失败");
    tauri::Builder::default()
        .manage(Mutex::new(None::<PlatformSession>))
        .manage(Mutex::new(None::<OpenPayload>))
        .manage(CaptureStore::default())
        .manage(PlatformHttpClient(platform_http_client))
        .plugin(tauri_plugin_single_instance::init(
            |app, arguments, _cwd| {
                for argument in arguments {
                    schedule_deep_link(app, argument);
                }
            },
        ))
        .plugin(tauri_plugin_deep_link::init())
        .setup(|app| {
            // The installer should register static schemes, but registering at
            // runtime also repairs missing or stale Windows protocol entries.
            #[cfg(any(windows, target_os = "linux"))]
            {
                use tauri_plugin_deep_link::DeepLinkExt;
                app.deep_link().register_all()?;
            }
            if let Some(window) = app.get_webview_window("main") {
                let _ = place_at_bottom_right(&window, BALL_SIZE.0, BALL_SIZE.1);
            }
            for argument in env::args() {
                schedule_deep_link(app.handle(), argument);
            }
            setup_tray(app)?;
            Ok(())
        })
        .on_window_event(|window, event| {
            if let WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                let _ = window.hide();
            }
        })
        .invoke_handler(tauri::generate_handler![
            set_window_mode,
            hide_window,
            start_drag,
            take_pending_open,
            load_conversation,
            reset_to_bottom_right,
            capture_screen,
            confirm_capture,
            discard_capture,
            platform_status,
            platform_login,
            platform_logout,
            ask_ai
        ])
        .run(tauri::generate_context!())
        .expect("LittleLure 启动失败");
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn window_modes_have_expected_sizes() {
        assert_eq!(mode_size("ball").unwrap(), BALL_SIZE);
        assert_eq!(mode_size("actions").unwrap(), ACTIONS_SIZE);
        assert_eq!(mode_size("chat").unwrap(), CHAT_SIZE);
        assert_eq!(mode_size("crop").unwrap(), CROP_SIZE);
        assert!(mode_size("unknown").is_err());
    }

    #[test]
    fn endpoint_policy_rejects_cleartext_remote_hosts() {
        assert!(is_valid_endpoint(
            "https://api.example.com/v1/chat/completions"
        ));
        assert!(is_valid_endpoint(
            "http://127.0.0.1:11434/v1/chat/completions"
        ));
        assert!(!is_valid_endpoint("http://example.com/v1/chat/completions"));
        assert!(!is_valid_endpoint(
            "http://localhost:@example.com/v1/chat/completions"
        ));
        assert!(!is_valid_endpoint("file:///tmp/secret"));
    }

    #[test]
    fn reply_is_trimmed_without_client_truncation() {
        assert_eq!(bounded_reply("  先观察响应头。  "), "先观察响应头。");
        assert_eq!(bounded_reply(&"a".repeat(361)), "a".repeat(361));
    }

    #[test]
    fn platform_error_keeps_safe_code_and_request_id_for_diagnostics() {
        assert_eq!(
            platform_error(
                r#"{"code":"ai_provider_endpoint_not_found","message":"AI 服务地址不存在","requestId":"req-123"}"#,
                "fallback"
            ),
            "AI 服务地址不存在（错误码：ai_provider_endpoint_not_found，请求 ID：req-123）"
        );
        assert_eq!(platform_error("not-json", "fallback"), "fallback");
    }

    #[test]
    fn application_names_map_to_small_learning_categories() {
        assert_eq!(application_category("Microsoft Edge"), "browser");
        assert_eq!(application_category("Windows Terminal"), "terminal");
        assert_eq!(application_category("Visual Studio Code"), "editor");
        assert_eq!(application_category("Wireshark"), "security-tool");
        assert_eq!(application_category("Calculator"), "application");
    }

    #[test]
    fn deep_link_carries_mode_and_training_context() {
        let payload = parse_deep_link(
            "littlelure://open?mode=screenshot&trainingChallengeId=01234567-89ab-cdef-0123-456789abcdef&title=%E9%A1%B5%E9%9D%A2%E5%9B%9E%E6%98%BE",
        )
        .unwrap();
        assert_eq!(payload.mode, "screenshot");
        assert_eq!(
            payload.training_challenge_id.as_deref(),
            Some("01234567-89ab-cdef-0123-456789abcdef")
        );
        assert_eq!(payload.challenge_title.as_deref(), Some("页面回显"));
        assert!(parse_deep_link("https://example.com/open").is_none());

        let payload = parse_deep_link(
            "littlelure://open?challengeRevisionId=01234567-89ab-cdef-0123-456789abcdef",
        )
        .unwrap();
        assert_eq!(
            payload.challenge_revision_id.as_deref(),
            Some("01234567-89ab-cdef-0123-456789abcdef")
        );
    }

    #[test]
    fn hide_link_only_accepts_a_valid_challenge_context() {
        let payload = parse_hide_deep_link(
            "littlelure://hide?trainingChallengeId=01234567-89ab-cdef-0123-456789abcdef",
        )
        .unwrap();
        assert_eq!(
            payload.training_challenge_id.as_deref(),
            Some("01234567-89ab-cdef-0123-456789abcdef")
        );
        assert!(parse_hide_deep_link("littlelure://hide").is_none());
        assert!(parse_hide_deep_link(
            "littlelure://open?trainingChallengeId=01234567-89ab-cdef-0123-456789abcdef"
        )
        .is_none());
    }

    #[test]
    fn training_context_id_requires_uuid_shape() {
        assert!(valid_context_id("01234567-89ab-cdef-0123-456789abcdef"));
        assert!(!valid_context_id("0123456789abcdef0123456789abcdef----"));
        assert!(!valid_context_id("------------------------------------"));
    }
}
