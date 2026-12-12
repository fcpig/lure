export function errorMessage(error: unknown) { return error instanceof Error ? error.message : "操作失败，请重试"; }

export function downloadFile(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob); const a = document.createElement("a");
  a.href = url; a.download = name; document.body.append(a); a.click(); a.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}
