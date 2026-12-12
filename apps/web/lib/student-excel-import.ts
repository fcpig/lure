/** 从 .xlsx 中读取已有学生的用户名或邮箱。 */

const loginHeaders = new Set(["用户名", "账号", "邮箱", "username", "account", "email"]);

function text(value: unknown): string {
  return value == null ? "" : String(value).trim();
}

function collectLogins(rows: unknown[][]): string[] {
  if (rows.length === 0) return [];

  const header = rows[0].map((value) => text(value).toLowerCase());
  const loginColumn = header.findIndex((value) => loginHeaders.has(value));
  const dataRows = loginColumn >= 0 ? rows.slice(1) : rows;
  const seen = new Set<string>();
  const result: string[] = [];

  for (const row of dataRows) {
    const candidate = loginColumn >= 0
      ? text(row[loginColumn])
      : row.map(text).find(Boolean) ?? "";
    const key = candidate.toLowerCase();
    if (!key || seen.has(key)) continue;
    seen.add(key);
    result.push(candidate);
  }
  return result;
}

export async function parseStudentExcel(file: File): Promise<string[]> {
  if (!file.name.toLowerCase().endsWith(".xlsx")) {
    throw new Error("请选择 .xlsx 文件");
  }
  const { readSheet } = await import("read-excel-file/browser");
  return collectLogins(await readSheet(file));
}

/** 生成班级学生导入模板（.xlsx），供教师按格式填写后上传。 */
export async function downloadStudentImportTemplate(): Promise<void> {
  const { default: writeExcelFile } = await import("write-excel-file/browser");
  const rows: Array<Array<string | number>> = [
    ["用户名", "邮箱"],
    ["student01", "student01@example.com"],
    ["student02", "student02@example.com"],
  ];
  await writeExcelFile(rows, {
    columns: [{ width: 18 }, { width: 32 }],
  }).toFile("学生导入模板.xlsx");
}
