import type JSZip from "jszip";

const MAX_FILE_BYTES = 12 * 1024 * 1024;
const MAX_CONTEXT_CHARACTERS = 5_000;
const MAX_SLIDES = 300;
const MAX_SLIDE_XML_BYTES = 2 * 1024 * 1024;
const MAX_TOTAL_SLIDE_XML_BYTES = 12 * 1024 * 1024;
const MAX_OFFICE_XML_BYTES = 20 * 1024 * 1024;
const MAX_OFFICE_XML_ENTRY_BYTES = 4 * 1024 * 1024;
const MAX_OFFICE_ARCHIVE_ENTRIES = 3_000;

const LEGACY_OFFICE_EXTENSIONS = new Set(["doc", "ppt"]);
const KNOWN_BINARY_EXTENSIONS = new Set([
  "7z", "avi", "bmp", "dmg", "exe", "gif", "gz", "heic", "ico", "jpeg", "jpg", "mov",
  "mp3", "mp4", "pdf", "png", "rar", "tar", "webp", "xls", "xlsx", "zip",
]);

export const FILE_TEXT_ACCEPT = [
  ".txt", ".md", ".markdown", ".log", ".csv", ".tsv", ".json", ".jsonl", ".xml", ".yaml", ".yml",
  ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".css", ".scss", ".html", ".htm", ".vue", ".svelte",
  ".py", ".go", ".rs", ".java", ".kt", ".kts", ".c", ".h", ".cpp", ".hpp", ".cs", ".php", ".rb",
  ".sh", ".bash", ".zsh", ".ps1", ".sql", ".toml", ".ini", ".conf", ".env", ".properties",
  ".pem", ".crt", ".cer", ".pub", ".asc", ".enc", ".docx", ".pptx",
].join(",");

export type FileTextKind = "text" | "docx" | "pptx";

export type ExtractedFileText = {
  fileName: string;
  kind: FileTextKind;
  text: string;
  characterCount: number;
  originalCharacterCount: number;
  truncated: boolean;
  pageCount?: number;
};

export type AIFileContext = { name: string; text: string };

export class FileTextError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "FileTextError";
  }
}

function extensionOf(fileName: string): string {
  const dot = fileName.lastIndexOf(".");
  return dot < 0 ? "" : fileName.slice(dot + 1).toLowerCase();
}

function normalizeText(value: string): string {
  return value
    .replace(/^\uFEFF/, "")
    .replace(/\u0000/g, "")
    .replace(/\r\n?/g, "\n")
    .split("\n")
    .map((line) => line.replace(/[\t ]+$/g, ""))
    .join("\n")
    .replace(/\n{4,}/g, "\n\n\n")
    .trim();
}

function limitText(text: string): Pick<ExtractedFileText, "text" | "characterCount" | "originalCharacterCount" | "truncated"> {
  const characters = Array.from(normalizeText(text));
  const originalCharacterCount = characters.length;
  const truncated = originalCharacterCount > MAX_CONTEXT_CHARACTERS;
  const limited = truncated ? characters.slice(0, MAX_CONTEXT_CHARACTERS).join("").trimEnd() : characters.join("");
  return { text: limited, characterCount: Array.from(limited).length, originalCharacterCount, truncated };
}

function looksBinary(bytes: Uint8Array): boolean {
  const sample = bytes.subarray(0, Math.min(bytes.length, 8_192));
  if (sample.length === 0) return false;
  let suspicious = 0;
  for (const byte of sample) {
    if (byte === 0) return true;
    if (byte < 7 || (byte > 13 && byte < 32)) suspicious += 1;
  }
  return suspicious / sample.length > 0.03;
}

function ensureUsableText(text: string): void {
  if (!text.trim()) throw new FileTextError("文件中没有可提取的文字。");
}

async function extractDocx(buffer: ArrayBuffer): Promise<string> {
  try {
    const [{ default: JSZip }, mammoth] = await Promise.all([import("jszip"), import("mammoth")]);
    validateOfficeArchive(await JSZip.loadAsync(buffer));
    const result = await mammoth.extractRawText({ arrayBuffer: buffer });
    return result.value;
  } catch (error) {
    if (error instanceof FileTextError) throw error;
    throw new FileTextError("无法读取 DOCX；文件可能已损坏、受密码保护或不是有效的 DOCX。");
  }
}

type OrderedXMLNode = Record<string, unknown>;

function validateOfficeArchive(zip: JSZip): void {
  const entries = Object.values(zip.files);
  if (entries.length > MAX_OFFICE_ARCHIVE_ENTRIES) {
    throw new FileTextError("Office 文件包含过多内部条目，已停止解析。");
  }
  let totalXMLBytes = 0;
  for (const entry of entries) {
    if (entry.dir || !entry.name.toLowerCase().endsWith(".xml")) continue;
    const size = (entry as unknown as { _data?: { uncompressedSize?: number } })._data?.uncompressedSize ?? 0;
    totalXMLBytes += size;
    if (size > MAX_OFFICE_XML_ENTRY_BYTES || totalXMLBytes > MAX_OFFICE_XML_BYTES) {
      throw new FileTextError("Office 文件展开后的 XML 数据过大，已停止解析。");
    }
  }
}

function collectSlideText(value: unknown, output: string[]): void {
  if (Array.isArray(value)) {
    for (const child of value) collectSlideText(child, output);
    return;
  }
  if (!value || typeof value !== "object") return;
  for (const [key, child] of Object.entries(value as OrderedXMLNode)) {
    if (key === "a:t") {
      collectTextValue(child, output);
    } else {
      collectSlideText(child, output);
    }
  }
}

function collectTextValue(value: unknown, output: string[]): void {
  if (typeof value === "string" || typeof value === "number") {
    output.push(String(value));
    return;
  }
  if (Array.isArray(value)) {
    for (const child of value) collectTextValue(child, output);
    return;
  }
  if (!value || typeof value !== "object") return;
  const record = value as OrderedXMLNode;
  if (typeof record["#text"] === "string" || typeof record["#text"] === "number") {
    output.push(String(record["#text"]));
  } else {
    for (const child of Object.values(record)) collectTextValue(child, output);
  }
}

async function extractPptx(buffer: ArrayBuffer): Promise<{ text: string; pageCount: number }> {
  try {
    const [{ default: JSZip }, { XMLParser }] = await Promise.all([import("jszip"), import("fast-xml-parser")]);
    const zip = await JSZip.loadAsync(buffer);
    validateOfficeArchive(zip);
    const slides = Object.values(zip.files)
      .map((entry) => {
        const match = /^ppt\/slides\/slide(\d+)\.xml$/i.exec(entry.name);
        return match ? { entry, page: Number(match[1]) } : null;
      })
      .filter((slide): slide is NonNullable<typeof slide> => slide !== null)
      .sort((left, right) => left.page - right.page);

    if (slides.length === 0) throw new FileTextError("PPTX 中没有找到幻灯片页面。");
    if (slides.length > MAX_SLIDES) throw new FileTextError(`PPTX 页数超过 ${MAX_SLIDES} 页限制。`);

    const parser = new XMLParser({ preserveOrder: true, ignoreAttributes: true, parseTagValue: false, trimValues: false });
    const pages: string[] = [];
    let totalXMLBytes = 0;
    for (const { entry, page } of slides) {
      const declaredSize = (entry as unknown as { _data?: { uncompressedSize?: number } })._data?.uncompressedSize ?? 0;
      if (declaredSize > MAX_SLIDE_XML_BYTES || totalXMLBytes + declaredSize > MAX_TOTAL_SLIDE_XML_BYTES) {
        throw new FileTextError("PPTX 展开后的页面数据过大，已停止解析。");
      }
      const xml = await entry.async("string");
      const xmlBytes = new TextEncoder().encode(xml).byteLength;
      totalXMLBytes += xmlBytes;
      if (xmlBytes > MAX_SLIDE_XML_BYTES || totalXMLBytes > MAX_TOTAL_SLIDE_XML_BYTES) {
        throw new FileTextError("PPTX 展开后的页面数据过大，已停止解析。");
      }
      if (/<!DOCTYPE|<!ENTITY/i.test(xml)) throw new FileTextError("PPTX 页面包含不安全的 XML 声明。");
      const textNodes: string[] = [];
      collectSlideText(parser.parse(xml), textNodes);
      const pageText = normalizeText(textNodes.join("\n"));
      if (pageText) pages.push(`[第 ${page} 页]\n${pageText}`);
    }
    return { text: pages.join("\n\n"), pageCount: slides.length };
  } catch (error) {
    if (error instanceof FileTextError) throw error;
    throw new FileTextError("无法读取 PPTX；文件可能已损坏、受密码保护或不是有效的 PPTX。");
  }
}

/**
 * Extracts a small, plain-text-only AI context from one local file.
 * Heavy Office parsers are loaded only after the matching extension is selected.
 * The same function is shared by chat and any question-generation workflow.
 */
export async function extractFileText(file: File): Promise<ExtractedFileText> {
  if (file.size === 0) throw new FileTextError("文件为空。");
  if (file.size > MAX_FILE_BYTES) throw new FileTextError("文件不能超过 12 MB。");

  const extension = extensionOf(file.name);
  if (LEGACY_OFFICE_EXTENSIONS.has(extension)) {
    throw new FileTextError("不支持旧版 .doc/.ppt，请另存为 .docx/.pptx 或纯文本。");
  }
  const buffer = await file.arrayBuffer();
  let kind: FileTextKind = "text";
  let rawText = "";
  let pageCount: number | undefined;

  if (extension === "docx") {
    kind = "docx";
    rawText = await extractDocx(buffer);
  } else if (extension === "pptx") {
    kind = "pptx";
    const presentation = await extractPptx(buffer);
    rawText = presentation.text;
    pageCount = presentation.pageCount;
  } else {
    const bytes = new Uint8Array(buffer);
    if (KNOWN_BINARY_EXTENSIONS.has(extension) || looksBinary(bytes)) {
      throw new FileTextError("该文件不是可识别的纯文本；图片请继续使用现有图片识别功能。");
    }
    rawText = new TextDecoder("utf-8").decode(bytes);
    let replacementCount = 0;
    for (const character of rawText) {
      if (character === "\uFFFD") replacementCount += 1;
    }
    if (replacementCount > Math.max(3, rawText.length * 0.02)) {
      throw new FileTextError("文件不是 UTF-8 文本，或包含无法识别的二进制内容。");
    }
  }

  ensureUsableText(rawText);
  return { fileName: file.name.slice(0, 180), kind, pageCount, ...limitText(rawText) };
}

/** Small transport shape shared by AI chat and question-generation requests. */
export function toAIFileContext(extracted: ExtractedFileText): AIFileContext {
  return { name: extracted.fileName, text: extracted.text };
}

export const FILE_TEXT_LIMITS = {
  maxFileBytes: MAX_FILE_BYTES,
  maxContextCharacters: MAX_CONTEXT_CHARACTERS,
} as const;
