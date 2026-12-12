const DEFAULT_API_BASE_URL = "/api/v1/";
const DEFAULT_REQUEST_TIMEOUT_MS = 15_000;
const UPLOAD_TIMEOUT_MS = 120_000;

export type ApiFetchOptions = RequestInit & { timeoutMs?: number };

type ErrorPayload = {
  code?: string;
  message?: string;
  requestId?: string;
};

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly code?: string,
    readonly requestId?: string,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

export function apiHref(path: string): string {
  const base = process.env.NEXT_PUBLIC_LURE_API_BASE_URL?.trim() || DEFAULT_API_BASE_URL;
  return `${base.replace(/\/$/, "")}/${path.replace(/^\//, "")}`;
}

// The API returns root-relative /api/v1/ paths even when Next runs on a separate port.
export function arenaEntryHref(entryUrl: string): string {
  return entryUrl.startsWith(DEFAULT_API_BASE_URL) ? apiHref(entryUrl.slice(DEFAULT_API_BASE_URL.length)) : entryUrl;
}

/** Best-effort lifecycle notification; the server persists cleanup. */
export function apiBeacon(path: string): void {
  const url = apiHref(path);
  try {
    if (typeof navigator.sendBeacon === "function" && navigator.sendBeacon(url)) return;
  } catch {
    // Fall through to keepalive fetch. The server expiry reconciler is the
    // final cleanup guarantee when both browser mechanisms are unavailable.
  }
  void fetch(url, {
    method: "POST",
    credentials: "include",
    headers: { accept: "application/json" },
    keepalive: true,
  }).catch(() => undefined);
}

async function request(path: string, init: RequestInit, timeoutMs: number): Promise<Response> {
  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), timeoutMs);
  const abort = () => controller.abort();
  if (init.signal?.aborted) controller.abort();
  else init.signal?.addEventListener("abort", abort, { once: true });

  try {
    return await fetch(apiHref(path), {
      ...init,
      credentials: "include",
      signal: controller.signal,
    });
  } catch (error) {
    if (controller.signal.aborted && !init.signal?.aborted) {
      throw new ApiError("请求超时，请稍后重试", 0, "request_timeout");
    }
    if (init.signal?.aborted) {
      throw error;
    }
    throw new ApiError("无法连接服务器，请检查网络后重试", 0, "network_error");
  } finally {
    window.clearTimeout(timeout);
    init.signal?.removeEventListener("abort", abort);
  }
}

async function throwResponseError(response: Response, fallback: string): Promise<never> {
  const payload = (await response.json().catch(() => ({}))) as ErrorPayload;
  throw new ApiError(payload.message || fallback, response.status, payload.code, payload.requestId);
}

export async function apiFetch<T>(path: string, options: ApiFetchOptions = {}): Promise<T> {
  const { timeoutMs = DEFAULT_REQUEST_TIMEOUT_MS, ...init } = options;
  const headers = new Headers(init.headers);
  headers.set("accept", "application/json");
  if (init.body) {
    headers.set("content-type", "application/json");
  }

  const response = await request(path, { ...init, headers }, timeoutMs);
  if (!response.ok) {
    await throwResponseError(response, "请求失败，请稍后重试");
  }
  if (response.status === 204) {
    return undefined as T;
  }
  return (await response.json()) as T;
}

export async function apiUpload<T>(path: string, formData: FormData, method = "PUT"): Promise<T> {
  const response = await request(
    path,
    {
      method,
      headers: { accept: "application/json" },
      body: formData,
    },
    UPLOAD_TIMEOUT_MS,
  );
  if (!response.ok) {
    await throwResponseError(response, "上传失败，请稍后重试");
  }
  return (await response.json()) as T;
}
