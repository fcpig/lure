const tauri = window.__TAURI__;
const invoke = tauri?.core?.invoke;
const listen = tauri?.event?.listen;

const body = document.body;
const orbButton = document.querySelector("#orbButton");
const messages = document.querySelector("#messages");
const composer = document.querySelector("#composer");
const messageInput = document.querySelector("#messageInput");
const sendButton = document.querySelector("#sendButton");
const chatTitle = document.querySelector("#chatTitle");
const chatSubtitle = document.querySelector("#chatSubtitle");
const modePill = document.querySelector("#modePill");
const screenshotPreview = document.querySelector("#screenshotPreview");
const screenshotSelect = document.querySelector("#screenshotSelect");
const selectionBox = document.querySelector("#selectionBox");
const cropDialog = document.querySelector("#cropDialog");
const cropMeta = document.querySelector("#cropMeta");
const closeCropDialog = document.querySelector("#closeCropDialog");
const confirmCropButton = document.querySelector("#confirmCropButton");
const contextTools = document.querySelector("#contextTools");
const compareScreenButton = document.querySelector("#compareScreenButton");
const contextToolsHint = document.querySelector("#contextToolsHint");
const screenshotAttachment = document.querySelector("#screenshotAttachment");
const screenshotAttachmentImage = document.querySelector("#screenshotAttachmentImage");
const screenshotAttachmentMeta = document.querySelector("#screenshotAttachmentMeta");
const removeScreenshotAttachment = document.querySelector("#removeScreenshotAttachment");
const configWarning = document.querySelector("#configWarning");
const loginPanel = document.querySelector("#loginPanel");
const loginForm = document.querySelector("#loginForm");
const loginInput = document.querySelector("#loginInput");
const passwordInput = document.querySelector("#passwordInput");
const loginButton = document.querySelector("#loginButton");
const loginError = document.querySelector("#loginError");
const loginSuccess = document.querySelector("#loginSuccess");
const accountLabel = document.querySelector("#accountLabel");
const logoutButton = document.querySelector("#logoutButton");
const messageError = document.querySelector("#messageError");
const messageCounter = document.querySelector("#messageCounter");
const dragStrip = document.querySelector(".drag-strip");

// Images are decoration in LittleLure, never files to drag out of the window.
// Prevent the WebView's native image drag so dragging the orb only moves the
// Tauri window instead of creating an image on the desktop.
document.addEventListener("dragstart", (event) => {
  event.preventDefault();
});

// LittleLure is a desktop teaching surface, not a browser. Keep WebView
// browser affordances disabled even if a future UI element is added without
// an explicit handler. This is a defense-in-depth layer; the release window
// also disables devtools, drag/drop, zoom hotkeys, extensions, and navigation
// gestures in tauri.conf.json.
const blockedBrowserShortcutKeys = new Set([
  "f", "g", "h", "j", "l", "n", "o", "p", "r", "s", "u",
]);
const blockedBrowserShiftShortcutKeys = new Set(["c", "i", "j", "r"]);

function isBlockedBrowserShortcut(event) {
  const key = event.key.toLowerCase();
  if (["f5", "f6", "f7", "f12"].includes(key)) return true;
  if (event.altKey && !event.ctrlKey && !event.metaKey && ["arrowleft", "arrowright", "home"].includes(key)) {
    return true;
  }
  if (!event.ctrlKey && !event.metaKey) return false;
  if (event.shiftKey) return blockedBrowserShiftShortcutKeys.has(key);
  return blockedBrowserShortcutKeys.has(key);
}

// Capture at document level so right-click and browser shortcuts are blocked
// regardless of which child currently has focus, including the chat input.
document.addEventListener("contextmenu", (event) => {
  event.preventDefault();
  event.stopPropagation();
}, { capture: true });
document.addEventListener("auxclick", (event) => {
  event.preventDefault();
  event.stopPropagation();
}, { capture: true });
document.addEventListener("keydown", (event) => {
  if (!isBlockedBrowserShortcut(event)) return;
  event.preventDefault();
  event.stopPropagation();
}, { capture: true });

const MAX_MESSAGE_LENGTH = 350;

const state = {
  view: "ball",
  chatMode: "guide",
  screenshot: null,
  pendingCapture: null,
  pendingCrop: null,
  screenshotSelection: null,
  application: null,
  chatHistory: [],
  conversationId: null,
  trainingChallengeId: null,
  challengeRevisionId: null,
  challengeTitle: null,
  authenticated: false,
  isSending: false,
  // Invalidates an in-flight request when the active challenge changes. The
  // native request may still finish, but its result must never enter the new
  // challenge's conversation.
  requestVersion: 0,
  isCapturing: false,
  dragged: false,
  openingSignature: null,
  captureOnLogin: false,
  retryRequest: null,
};

const persistedConversationKey = "littlelure.desktop.conversation";

function persistConversation() {
  if (!state.conversationId) return;
  localStorage.setItem(persistedConversationKey, JSON.stringify({
    conversationId: state.conversationId,
    mode: state.chatMode,
    trainingChallengeId: state.trainingChallengeId,
    challengeRevisionId: state.challengeRevisionId,
  }));
}

function clearPersistedConversation() {
  localStorage.removeItem(persistedConversationKey);
}

function setFace(face = state.isSending ? "thinking" : "idle") {
  // Keep the default face calm; only active work changes its expression.
  orbButton.dataset.face = face;
}

function addMessage(role, content, extraClass = "", sources = [], attachment = null) {
  const item = document.createElement("div");
  item.className = `message ${role} ${extraClass}`.trim();

  if (attachment?.dataUrl) {
    item.classList.add("has-attachment");
    const media = document.createElement("figure");
    media.className = "message-attachment";
    media.setAttribute("aria-label", "学生发送的截图");

    const image = document.createElement("img");
    image.src = attachment.dataUrl;
    image.alt = "学生发送的截图";
    image.draggable = false;
    media.append(image);

    if (attachment.width && attachment.height) {
      const caption = document.createElement("figcaption");
      caption.textContent = `截图 · ${attachment.width} × ${attachment.height}`;
      media.append(caption);
    }
    item.append(media);
  }

  const text = document.createElement("div");
  text.className = "message-content";
  text.textContent = content;
  item.append(text);
  if (role === "assistant" && !extraClass && sources.length > 0) {
    const evidence = document.createElement("section");
    evidence.className = "rag-evidence";
    evidence.setAttribute("aria-label", "RAG 检索依据与来源");

    const head = document.createElement("div");
    head.className = "rag-evidence-head";
    const badge = document.createElement("span");
    badge.className = "rag-badge";
    const dot = document.createElement("i");
    dot.setAttribute("aria-hidden", "true");
    badge.append(dot, document.createTextNode("RAG 检索依据"));
    const count = document.createElement("small");
    count.textContent = `已引用 ${sources.length} 条来源`;
    head.append(badge, count);

    const list = document.createElement("ol");
    list.className = "rag-source-list";
    for (const [index, source] of sources.entries()) {
      const row = document.createElement("li");
      const number = document.createElement("b");
      number.textContent = String(index + 1).padStart(2, "0");
      const label = document.createElement("span");
      const name = document.createElement("strong");
      name.textContent = source.name;
      const chapter = document.createElement("small");
      chapter.textContent = source.chapter;
      label.append(name, chapter);
      row.append(number, label);
      list.append(row);
    }
    evidence.append(head, list);
    item.append(evidence);
  }
  messages.append(item);
  messages.scrollTop = messages.scrollHeight;
  return item;
}

function addThinking() {
  const item = document.createElement("div");
  item.className = "message assistant";
  item.setAttribute("aria-label", "正在思考");
  item.innerHTML = '<span class="thinking-dots"><i></i><i></i><i></i></span>';
  messages.append(item);
  messages.scrollTop = messages.scrollHeight;
  return item;
}

function setView(view, { syncNative = true } = {}) {
  state.view = view;
  body.dataset.view = view;
  if (syncNative) void syncWindowMode(view);
}

async function syncWindowMode(mode) {
  if (!invoke) return;
  // Let the browser paint the requested state before native resizing work begins.
  await invoke("set_window_mode", { mode }).catch(() => {});
}

function renderScreenshotAttachment() {
  const hasScreenshot = Boolean(state.screenshot);
  screenshotAttachment.classList.toggle("is-hidden", !hasScreenshot);
  if (!hasScreenshot) {
    screenshotAttachmentImage.removeAttribute("src");
    screenshotAttachmentMeta.textContent = "";
    return;
  }
  screenshotAttachmentImage.src = state.screenshot;
  const selection = state.screenshotSelection;
  screenshotAttachmentMeta.textContent = `${selection.width} × ${selection.height} · 已选择 · 可直接发送`;
}

function addStreamingMessage() {
  const item = addMessage("assistant", "");
  const text = item.querySelector(".message-content");
  return { item, text, content: "" };
}

function updateContextToolsState() {
  const loginRequired = !state.authenticated;
  const busy = state.isSending || state.isCapturing;
  const disabled = loginRequired || busy;
  contextTools.classList.remove("is-hidden");
  compareScreenButton.disabled = disabled;
  contextToolsHint.classList.toggle("is-ready", !disabled);
  contextToolsHint.classList.toggle("is-busy", busy && !loginRequired);

  if (loginRequired) {
    contextToolsHint.textContent = "登录后可截取当前屏幕并随问题发送。";
    compareScreenButton.title = "请先登录后重新截图";
  } else if (state.isSending) {
    contextToolsHint.textContent = "正在等待 AI 回复，回复后即可重新截图。";
    compareScreenButton.title = "正在等待 AI 回复";
  } else if (state.isCapturing) {
    contextToolsHint.textContent = "正在截取当前屏幕…";
    compareScreenButton.title = "正在截取屏幕";
  } else {
    contextToolsHint.textContent = "截图后框选需要分析的区域；可直接发送，也可补充问题。";
    compareScreenButton.title = "截图并选择区域";
  }
}

function showBall() {
  clearScreenshotAttachment();
  setView("ball");
  setFace();
}

async function hideWindow() {
  state.view = "ball";
  body.dataset.view = "ball";
  if (invoke) await invoke("hide_window").catch(() => {});
}

function resetChat(mode) {
  state.chatMode = mode;
  clearScreenshotAttachment();
  state.chatHistory = [];
  state.conversationId = null;
  state.challengeTitle = null;
  messages.replaceChildren();
  setMessageLengthState();
  // Screenshot is optional, so keep its entry point available even before a
  // screen image has been captured.
  updateContextToolsState();
  renderScreenshotAttachment();
  selectionBox.classList.add("is-hidden");
  cropDialog.classList.add("is-hidden");
  configWarning.classList.add("is-hidden");

  // Both entry points use the same teaching surface. Screenshot is a context
  // tool in the header, not a separate conversation page.
  chatTitle.textContent = "悬浮球助手";
  chatSubtitle.textContent = "根据个人画像为你提供个性化引导。";
  modePill.textContent = "引导式教学";
  messageInput.placeholder = "说说你做到哪一步了…（附图后可直接发送）";
}

function invalidatePendingRequest() {
  state.requestVersion += 1;
  state.isSending = false;
  sendButton.disabled = false;
  updateContextToolsState();
  setFace();
}

function messageLength(value = messageInput.value) {
  return Array.from(value).length;
}

function setMessageLengthState() {
  const length = messageLength();
  messageCounter.textContent = `${length} / ${MAX_MESSAGE_LENGTH} 字`;
  messageCounter.classList.toggle("is-over-limit", length > MAX_MESSAGE_LENGTH);
  if (length <= MAX_MESSAGE_LENGTH) {
    messageError.textContent = "";
    messageError.classList.add("is-hidden");
  }
}

function showMessageLengthError() {
  messageError.textContent = `单次消息不能超过 ${MAX_MESSAGE_LENGTH} 字，请精简后再发送。`;
  messageError.classList.remove("is-hidden");
}

function showLogin(status) {
  state.authenticated = false;
  loginPanel.classList.remove("is-hidden");
  // Keep desktop context collection behind authentication, but expose its
  // disabled state so the student understands why the controls cannot run.
  updateContextToolsState();
  messages.classList.add("is-hidden");
  composer.classList.add("is-hidden");
  logoutButton.classList.add("is-hidden");
  accountLabel.textContent = status?.configured ? "登录后同步学习记录" : "平台地址尚未配置";
  loginInput.focus();
}

function showChat(status) {
  state.authenticated = true;
  loginPanel.classList.add("is-hidden");
  updateContextToolsState();
  messages.classList.remove("is-hidden");
  composer.classList.remove("is-hidden");
  logoutButton.classList.remove("is-hidden");
  accountLabel.textContent = status?.username ? `${status.username} · 记录已同步` : "记录已同步";
}

function waitForPaint() {
  return new Promise((resolve) => requestAnimationFrame(resolve));
}

function wait(milliseconds) {
  return new Promise((resolve) => window.setTimeout(resolve, milliseconds));
}

async function showLoginSuccess() {
  loginSuccess.classList.remove("is-hidden");
  await waitForPaint();
  await wait(420);
}

function hideLoginSuccess() {
  loginSuccess.classList.add("is-hidden");
}

function desktopContextPayload() {
  return {
    applicationName: state.application?.name || "",
    applicationCategory: state.application?.category || "",
  };
}

async function refreshPlatformStatus() {
  if (!invoke) {
    configWarning.classList.remove("is-hidden");
    return false;
  }
  try {
    const status = await invoke("platform_status");
    configWarning.classList.toggle("is-hidden", status.configured);
    if (status.authenticated) showChat(status);
    else showLogin(status);
    return status.authenticated;
  } catch {
    configWarning.classList.remove("is-hidden");
    showLogin({ configured: false });
    return false;
  }
}

async function obtainScreen() {
  if (!invoke) return;
  try {
    return await invoke("capture_screen");
  } catch (error) {
    await syncWindowMode("chat");
    addMessage("assistant", `截图失败：${String(error)}`, "error");
    return null;
  }
}

function openScreenshotCropDialog(screenshot) {
  state.pendingCapture = screenshot;
  state.pendingCrop = null;
  screenshotPreview.src = screenshot.dataUrl;
  cropMeta.textContent = `${screenshot.width} × ${screenshot.height} · 拖拽框选需要发送的区域；Esc 可取消。`;
  selectionBox.classList.add("is-hidden");
  confirmCropButton.disabled = true;
  cropDialog.classList.remove("is-hidden");
}

function closeScreenshotCropDialog() {
  cropDialog.classList.add("is-hidden");
  selectionBox.classList.add("is-hidden");
  setView("chat");
  messageInput.focus();
}

async function cancelScreenshotCrop() {
  // A cancelled picker must never alter the existing draft attachment.
  if (invoke) await invoke("discard_capture").catch(() => {});
  state.pendingCapture = null;
  state.pendingCrop = null;
  closeScreenshotCropDialog();
}

async function confirmScreenshotCrop() {
  if (!state.pendingCrop || !state.pendingCapture || !invoke) return;
  confirmCropButton.disabled = true;
  try {
    const attachment = await invoke("confirm_capture", { selection: state.pendingCrop });
    state.screenshot = attachment.dataUrl;
    state.screenshotSelection = { width: attachment.width, height: attachment.height };
    state.application = state.pendingCapture.application;
    state.pendingCapture = null;
    state.pendingCrop = null;
    renderScreenshotAttachment();
    closeScreenshotCropDialog();
  } catch (error) {
    cropMeta.textContent = `无法使用此区域：${String(error)}`;
    confirmCropButton.disabled = false;
  }
}

function cropScreenshot(startX, startY, endX, endY) {
  const rect = screenshotPreview.getBoundingClientRect();
  if (!rect.width || !rect.height) return;
  const capture = state.pendingCapture;
  if (!capture) return;
  const scaleX = capture.width / rect.width;
  const scaleY = capture.height / rect.height;
  const left = Math.max(0, Math.min(startX, endX) - rect.left);
  const top = Math.max(0, Math.min(startY, endY) - rect.top);
  const width = Math.min(rect.width - left, Math.abs(endX - startX));
  const height = Math.min(rect.height - top, Math.abs(endY - startY));
  if (width < 8 || height < 8) {
    state.pendingCrop = null;
    confirmCropButton.disabled = true;
    selectionBox.classList.add("is-hidden");
    return;
  }

  state.pendingCrop = {
    x: Math.round(left * scaleX),
    y: Math.round(top * scaleY),
    width: Math.max(1, Math.round(width * scaleX)),
    height: Math.max(1, Math.round(height * scaleY)),
  };
  cropMeta.textContent = `${state.pendingCrop.width} × ${state.pendingCrop.height} · 已选中，确认后附带。`;
  confirmCropButton.disabled = false;
}

let selectionStart = null;
screenshotSelect.addEventListener("pointerdown", (event) => {
  if (!screenshotPreview.naturalWidth) return;
  event.preventDefault();
  screenshotSelect.setPointerCapture(event.pointerId);
  const rect = screenshotPreview.getBoundingClientRect();
  const containerRect = screenshotSelect.getBoundingClientRect();
  selectionStart = {
    x: Math.max(rect.left, Math.min(event.clientX, rect.right)),
    y: Math.max(rect.top, Math.min(event.clientY, rect.bottom)),
  };
  selectionBox.classList.remove("is-hidden");
  selectionBox.style.left = `${selectionStart.x - containerRect.left}px`;
  selectionBox.style.top = `${selectionStart.y - containerRect.top}px`;
  selectionBox.style.width = "0px";
  selectionBox.style.height = "0px";
});
screenshotSelect.addEventListener("pointermove", (event) => {
  if (!selectionStart) return;
  const rect = screenshotPreview.getBoundingClientRect();
  const containerRect = screenshotSelect.getBoundingClientRect();
  const x = Math.max(rect.left, Math.min(event.clientX, rect.right));
  const y = Math.max(rect.top, Math.min(event.clientY, rect.bottom));
  selectionBox.style.left = `${Math.min(selectionStart.x, x) - containerRect.left}px`;
  selectionBox.style.top = `${Math.min(selectionStart.y, y) - containerRect.top}px`;
  selectionBox.style.width = `${Math.abs(x - selectionStart.x)}px`;
  selectionBox.style.height = `${Math.abs(y - selectionStart.y)}px`;
});
screenshotSelect.addEventListener("pointerup", (event) => {
  if (!selectionStart) return;
  const start = selectionStart;
  selectionStart = null;
  cropScreenshot(start.x, start.y, event.clientX, event.clientY);
});

async function recaptureCurrentScreen() {
  if (!invoke || state.isSending || compareScreenButton.disabled) return;
  state.isCapturing = true;
  updateContextToolsState();
  try {
    const screenshot = await obtainScreen();
    if (!screenshot) return;
    openScreenshotCropDialog(screenshot);
    setView("crop", { syncNative: false });
    await waitForPaint();
    await syncWindowMode("crop");
  } catch (error) {
    addMessage("assistant", String(error), "error");
  } finally {
    state.isCapturing = false;
    updateContextToolsState();
    if (state.view === "chat") messageInput.focus();
  }
}

async function openChat(mode, trainingChallengeId = null, challengeRevisionId = null, challengeTitle = null) {
  // Screenshot is an action available from the teaching page, not a separate
  // chat mode. Normalize deep links and tray/menu entries to the same guide.
  const captureImmediately = mode === "screenshot";
  mode = "guide";
  // Keep an explicit screenshot request distinct from opening an already
  // visible guide, even though both share the same conversation surface.
  const openingSignature = `${mode}:${trainingChallengeId || ""}:${challengeRevisionId || ""}:${captureImmediately ? "screenshot" : "guide"}`;
  if (state.openingSignature === openingSignature && state.view === "chat") return;
  state.openingSignature = openingSignature;
  state.captureOnLogin = captureImmediately;
  const resumeCurrent = state.conversationId
    && state.chatMode === mode
    && state.trainingChallengeId === trainingChallengeId
    && state.challengeRevisionId === challengeRevisionId;
  if (!resumeCurrent) {
    invalidatePendingRequest();
    clearPersistedConversation();
    resetChat(mode);
    state.trainingChallengeId = trainingChallengeId;
    state.challengeRevisionId = challengeRevisionId;
    state.challengeTitle = challengeTitle;
    if (mode === "guide" && !trainingChallengeId && !challengeRevisionId) {
      addMessage("assistant", "先告诉我：你已经确认了什么，卡在哪一步？我只陪你往前推一小步。");
    }
  }
  // Paint the chat before any native I/O. Loading a saved conversation or
  // capturing the desktop can take seconds on some Windows machines; neither
  // is allowed to make the user wait on an empty window.
  setView("chat", { syncNative: false });
  await waitForPaint();
  await syncWindowMode("chat");
  messageInput.focus();

  // Everything below is supplementary context. It deliberately runs after
  // the chat is visible so the user can orient themselves immediately.
  const authenticated = await refreshPlatformStatus();
  if (!authenticated || state.openingSignature !== openingSignature || state.view !== "chat") return;

  if (!resumeCurrent) {
    await restorePersistedConversation(mode, trainingChallengeId, challengeRevisionId);
    if (state.openingSignature !== openingSignature || state.view !== "chat") return;
  }

  // Teaching guidance starts without reading the screen. Only the explicit
  // screenshot entry point captures immediately; the header can do so later.
  if (captureImmediately) await recaptureCurrentScreen();
  if (state.openingSignature !== openingSignature || state.view !== "chat") return;

  if ((trainingChallengeId || challengeRevisionId) && !state.conversationId) await startChallengeGuide();
}

function clearScreenshotAttachment() {
  if (state.pendingCapture && invoke) void invoke("discard_capture").catch(() => {});
  state.screenshot = null;
  state.pendingCapture = null;
  state.pendingCrop = null;
  state.screenshotSelection = null;
  state.application = null;
  state.retryRequest = null;
  renderScreenshotAttachment();
}

function closeSolvedChallengeChat(payload) {
  const trainingChallengeId = payload?.trainingChallengeId ?? null;
  const challengeRevisionId = payload?.challengeRevisionId ?? null;
  const matchesCurrentChat = (trainingChallengeId && state.trainingChallengeId === trainingChallengeId)
    || (challengeRevisionId && state.challengeRevisionId === challengeRevisionId);
  if (!matchesCurrentChat) return;

  invalidatePendingRequest();
  clearPersistedConversation();
  resetChat("guide");
  state.trainingChallengeId = null;
  state.challengeRevisionId = null;
  showBall();
  void hideWindow();
}

async function restorePersistedConversation(mode, trainingChallengeId, challengeRevisionId) {
  if (!invoke) return;
  let saved;
  try {
    saved = JSON.parse(localStorage.getItem(persistedConversationKey) || "null");
  } catch {
    clearPersistedConversation();
    return;
  }
  if (!saved?.conversationId || saved.mode !== mode || saved.trainingChallengeId !== trainingChallengeId || saved.challengeRevisionId !== challengeRevisionId) return;
  try {
    const conversation = await invoke("load_conversation", { conversationId: saved.conversationId });
    state.conversationId = conversation.id;
    state.chatMode = conversation.mode || mode;
    state.trainingChallengeId = conversation.trainingChallengeId || trainingChallengeId;
    state.challengeRevisionId = conversation.challengeRevisionId || challengeRevisionId;
    state.chatHistory = conversation.messages.map((message) => ({ role: message.role, content: message.content, sources: message.sources || [] }));
    messages.replaceChildren();
    for (const message of conversation.messages) addMessage(message.role, message.content, "", message.sources || []);
  } catch {
    clearPersistedConversation();
  }
}

function friendlyChatError(error) {
  const text = String(error);
  if (text.includes("invalid_image")) return "截图无法发送，请重新选择较小区域。";
  if (text.includes("invalid_conversation_context")) return "当前题目或会话已变化，请重新打开助手后发送。";
  if (text.includes("invalid_message")) return "问题为空或超过长度限制，请修改后重试。";
  if (text.includes("登录已失效")) return "登录已失效，请重新登录。";
  return text.replace(/（错误码：[^）]+）/g, "").trim();
}

function addRetryMessage(error, request) {
  const item = addMessage("assistant", `发送失败：${friendlyChatError(error)}\n已保留本次文字和截图。`, "error");
  const retry = document.createElement("button");
  retry.className = "retry-button";
  retry.type = "button";
  retry.textContent = "重试";
  retry.addEventListener("click", () => void requestGuide(request.content, {
    bootstrap: request.bootstrap,
    showUser: false,
    requestSnapshot: request,
  }));
  item.append(retry);
}

async function requestGuide(content, { bootstrap = false, showUser = true, requestSnapshot = null } = {}) {
  if (state.isSending) return false;
  const request = requestSnapshot || {
    content,
    bootstrap,
    screenshot: state.screenshot,
    screenshotSelection: state.screenshotSelection ? { ...state.screenshotSelection } : null,
    desktopContext: desktopContextPayload(),
  };
  const requestVersion = ++state.requestVersion;
  const isCurrentRequest = () => requestVersion === state.requestVersion;
  if (showUser) {
    addMessage("user", request.content, "", [], request.screenshot ? {
      dataUrl: request.screenshot,
      width: request.screenshotSelection?.width,
      height: request.screenshotSelection?.height,
    } : null);
    state.chatHistory.push({ role: "user", content: request.content });
    messageInput.value = "";
    resizeComposer();
    // Once sent, the screenshot belongs to the message above. Keep the
    // composer quiet while the assistant is preparing its reply.
    clearScreenshotAttachment();
  }
  state.isSending = true;
  sendButton.disabled = true;
  updateContextToolsState();
  setFace();
  const thinking = addThinking();
  const streamRequestId = `desktop-ai-${requestVersion}`;
  let streaming = null;
  let unlisten = null;

  try {
    if (!invoke) throw new Error("请在 Tauri 窗口中运行 LittleLure。");
    if (listen) {
      unlisten = await listen("littlelure://ai-delta", ({ payload }) => {
        if (!isCurrentRequest() || payload?.requestId !== streamRequestId || !payload.delta) return;
        if (!streaming) {
          thinking.remove();
          streaming = addStreamingMessage();
        }
        streaming.content += payload.delta;
        streaming.text.textContent = streaming.content;
        messages.scrollTop = messages.scrollHeight;
      });
    }
    const reply = await invoke("ask_ai", {
      mode: state.chatMode,
      message: request.content,
      screenshotDataUrl: request.screenshot,
      conversationId: state.conversationId,
      trainingChallengeId: state.trainingChallengeId,
      challengeRevisionId: state.challengeRevisionId,
      bootstrap: request.bootstrap,
      desktopContext: request.desktopContext,
      requestId: streamRequestId,
    });
    if (!isCurrentRequest()) return false;
    thinking.remove();
    state.conversationId = reply.conversationId;
    persistConversation();
    state.retryRequest = null;
    if (streaming) {
      streaming.text.textContent = reply.reply;
      if ((reply.sources || []).length > 0) {
        streaming.item.remove();
        addMessage("assistant", reply.reply, "", reply.sources || []);
      }
    } else {
      addMessage("assistant", reply.reply, "", reply.sources || []);
    }
    state.chatHistory.push({ role: "assistant", content: reply.reply, sources: reply.sources || [] });
    if (state.screenshot === request.screenshot) clearScreenshotAttachment();
    setFace();
    return true;
  } catch (error) {
    thinking.remove();
    if (!isCurrentRequest()) return false;
    state.retryRequest = request;
    addRetryMessage(error, request);
    if (String(error).includes("登录已失效")) {
      clearPersistedConversation();
      resetChat(state.chatMode);
      showLogin({ configured: true });
    }
    setFace();
    return false;
  } finally {
    if (unlisten) unlisten();
    thinking.remove();
    if (isCurrentRequest()) {
      state.isSending = false;
      sendButton.disabled = false;
      updateContextToolsState();
      setFace();
      messageInput.focus();
    }
  }
}

async function startChallengeGuide() {
  if ((!state.trainingChallengeId && !state.challengeRevisionId) || state.conversationId || state.isSending) return;
  addMessage("assistant", `已激活题目《${state.challengeTitle || "当前题目"}》。\n先讲讲你的思路，我会一步步指引你完成题目。`);
  await requestGuide("开始本题引导", {
    bootstrap: true,
    showUser: false,
    requestSnapshot: {
      content: "开始本题引导",
      bootstrap: true,
      screenshot: null,
      desktopContext: null,
    },
  });
}

async function sendMessage() {
  if (state.isSending) return;
  if (messageLength() > MAX_MESSAGE_LENGTH) {
    showMessageLengthError();
    messageInput.focus();
    return;
  }
  const fallback = state.screenshot
    ? "请根据截图给我一个下一步提示。"
    : "";
  const content = messageInput.value.trim() || fallback;
  if (!content) {
    messageInput.focus();
    return;
  }
  await requestGuide(content);
}

loginForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  if (!invoke) return;
  loginError.classList.add("is-hidden");
  hideLoginSuccess();
  loginButton.disabled = true;
  try {
    const status = await invoke("platform_login", { login: loginInput.value.trim(), password: passwordInput.value });
    await showLoginSuccess();
    showChat(status);
    // A normal teaching login opens directly into the guide. A screenshot
    // request made before login still captures once authentication completes.
    if (state.captureOnLogin) await recaptureCurrentScreen();
    else await syncWindowMode("chat");
    state.captureOnLogin = false;
    if (state.trainingChallengeId || state.challengeRevisionId) await startChallengeGuide();
    messageInput.focus();
  } catch (error) {
    hideLoginSuccess();
    loginError.textContent = String(error);
    loginError.classList.remove("is-hidden");
  } finally {
    hideLoginSuccess();
    passwordInput.value = "";
    loginButton.disabled = false;
  }
});

logoutButton.addEventListener("click", async () => {
  if (!invoke) return;
  invalidatePendingRequest();
  try {
    await invoke("platform_logout");
    clearPersistedConversation();
    resetChat(state.chatMode);
    showLogin({ configured: true });
  } catch (error) {
    addMessage("assistant", String(error), "error");
  }
});

function resizeComposer() {
  messageInput.style.height = "auto";
  messageInput.style.height = `${Math.min(messageInput.scrollHeight, 88)}px`;
}

orbButton.addEventListener("click", (event) => {
  if (event.button !== 0) return;
  if (state.dragged) {
    state.dragged = false;
    return;
  }
  if (event.detail === 2) {
    state.view = "ball";
    body.dataset.view = "ball";
    if (invoke) void invoke("reset_to_bottom_right").catch(() => {});
    setFace();
    return;
  }
  setView(state.view === "actions" ? "ball" : "actions");
  setFace();
});

let pointerStart = null;
orbButton.addEventListener("pointerdown", (event) => {
  if (event.button !== 0) return;
  pointerStart = { x: event.clientX, y: event.clientY };
});
orbButton.addEventListener("pointermove", async (event) => {
  if (!pointerStart || !invoke) return;
  const distance = Math.hypot(event.clientX - pointerStart.x, event.clientY - pointerStart.y);
  if (distance > 6) {
    pointerStart = null;
    state.dragged = true;
    await invoke("start_drag").catch(() => {});
  }
});

dragStrip?.addEventListener("pointerdown", async (event) => {
  if (event.button !== 0 || !invoke) return;
  event.preventDefault();
  await invoke("start_drag").catch(() => {});
});
window.addEventListener("pointerup", () => {
  pointerStart = null;
});

document.querySelectorAll("[data-action]").forEach((button) => {
  button.addEventListener("click", async () => {
    const action = button.dataset.action;
    if (action === "hide") await hideWindow();
    if (action === "guide" || action === "screenshot") await openChat(action);
  });
});

document.querySelector("#closeChat").addEventListener("click", showBall);
document.querySelector("#hideFromChat").addEventListener("click", hideWindow);
compareScreenButton.addEventListener("click", () => void recaptureCurrentScreen());
closeCropDialog.addEventListener("click", () => void cancelScreenshotCrop());
confirmCropButton.addEventListener("click", () => void confirmScreenshotCrop());
removeScreenshotAttachment.addEventListener("click", clearScreenshotAttachment);
composer.addEventListener("submit", (event) => {
  event.preventDefault();
  sendMessage();
});
messageInput.addEventListener("input", () => {
  resizeComposer();
  setMessageLengthState();
});
messageInput.addEventListener("keydown", (event) => {
  if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
    event.preventDefault();
    sendMessage();
  }
});
window.addEventListener("keydown", (event) => {
  if (event.key !== "Escape") return;
  if (!cropDialog.classList.contains("is-hidden")) {
    void cancelScreenshotCrop();
    return;
  }
  showBall();
});

function openFromPayload(payload) {
  const mode = typeof payload === "string" ? payload : payload?.mode;
  const trainingChallengeId = typeof payload === "object" ? payload?.trainingChallengeId ?? null : null;
  const challengeRevisionId = typeof payload === "object" ? payload?.challengeRevisionId ?? null : null;
  const challengeTitle = typeof payload === "object" ? payload?.challengeTitle ?? null : null;
  if (mode === "guide" || mode === "screenshot") void openChat(mode, trainingChallengeId, challengeRevisionId, challengeTitle);
  else showBall();
}

async function consumePendingOpen() {
  if (!invoke) return;
  const payload = await invoke("take_pending_open").catch(() => null);
  if (payload) openFromPayload(payload);
}

if (listen) {
  listen("littlelure://open", ({ payload }) => {
    void consumePendingOpen().then(() => openFromPayload(payload));
  });
  listen("littlelure://hide", ({ payload }) => closeSolvedChallengeChat(payload));
  void consumePendingOpen();
}

// The native window starts hidden so launching LittleLure never flashes an
// empty window. Show the floating ball only after the WebView is ready.
if (invoke) {
  void invoke("set_window_mode", { mode: "ball" }).catch(() => {});
}

setFace();
