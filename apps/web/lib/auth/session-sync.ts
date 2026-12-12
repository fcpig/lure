const AUTH_SESSION_CHANGE_KEY = "lure.auth.session-change";
const TAB_USER_KEY = "lure.auth.tab-user";

// localStorage is deliberately used only as a cross-tab signal. The actual
// credential remains the HttpOnly session cookie and is never exposed to JS.
export function notifySessionChange(): void {
  localStorage.setItem(AUTH_SESSION_CHANGE_KEY, `${Date.now()}-${Math.random()}`);
}

export function isSessionChange(event: StorageEvent): boolean {
  return event.key === AUTH_SESSION_CHANGE_KEY && event.newValue !== null;
}

export function rememberTabUser(userId: string): void {
  sessionStorage.setItem(TAB_USER_KEY, userId);
}

export function tabUserChanged(userId: string): boolean {
  const remembered = sessionStorage.getItem(TAB_USER_KEY);
  return remembered !== null && remembered !== userId;
}
