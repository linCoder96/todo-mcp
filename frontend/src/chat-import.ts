// 从聊天记录导入任务的前端纯逻辑（2026-12-23-chat-import-tasks）：候选归一化、
// 输入截断、创建入参组装。交互编排收口在 ChatImportDialog.vue，语义在这里，
// 便于 vitest 离线覆盖（chat-logic 同款纪律）。

// ImportCandidate 是一张候选卡片的可变状态（勾选/编辑标题/清除截止都直接改它）。
export interface ImportCandidate {
    localId: number;
    title: string;
    dueAt: number | null; // UTC epoch 毫秒；null = 无截止
    selected: boolean;
}

// RawCandidate 是 Go AIExtractChatTasks 的单个返回元素（宽松形状，容忍 null 项）。
export type RawCandidate = { title?: string | null; dueAt?: number | null } | null;

// 上限与 Go 侧 aiMaxChatImportChars / aiMaxChatImportCandidates 对齐：
// 前端先拦，Go 侧兜底拒绝。
export const MAX_IMPORT_CHARS = 20000;
export const MAX_IMPORT_CANDIDATES = 20;

let candidateSeq = 0;

// ConfigShape 是 AIConfig 绑定里判就绪用到的字段子集（数据类，无方法）。
export interface ConfigShape {
    Protocol?: string | null;
    Model?: string | null;
    APIKey?: string | null;
}

// isConfigReady 模型配置是否齐备到可发起提取。与 chat.ts loadConfig 的
// chatReady 同口径（openai 兼容允许空 key，其余协议必须有 key）。
export function isConfigReady(cfg: ConfigShape | null | undefined): boolean {
    return !!cfg && !!cfg.Protocol && !!cfg.Model && (cfg.Protocol === "openai" || !!cfg.APIKey);
}

// trimImportText 超 20000 字截断（textarea maxlength 之外的双保险），
// 返回截断标记供界面提示。
export function trimImportText(text: string): { text: string; truncated: boolean } {
    if (text.length <= MAX_IMPORT_CHARS) return { text, truncated: false };
    return { text: text.slice(0, MAX_IMPORT_CHARS), truncated: true };
}

// normalizeCandidates 模型返回 → 卡片列表：null/空标题丢弃、超量截断、
// 默认全选（用户反勾剔除，需求口径）。
export function normalizeCandidates(raw: RawCandidate[] | null | undefined): ImportCandidate[] {
    const out: ImportCandidate[] = [];
    for (const item of raw ?? []) {
        if (!item) continue;
        const title = (item.title ?? "").trim();
        if (!title) continue;
        if (out.length >= MAX_IMPORT_CANDIDATES) break;
        out.push({ localId: ++candidateSeq, title, dueAt: item.dueAt ?? null, selected: true });
    }
    return out;
}

// routeImportText QuickAdd 单行框粘贴路由：多行文本（≥2 非空行）返回规范化
// 导入文本（交给导入对话框预填），单行返回 null（走原生快捷新建语义）。
// QuickAdd 是单行 <input>，多行聊天记录粘贴进去会被吃掉换行——用户实际
// 粘贴多行时改路由到导入对话框，保留每行。先 trim 再判：IM 复制单行常带
// 尾随换行（"明天交周报\n"），不得误判成多行弹对话框。
export function routeImportText(plain: string): string | null {
    const t = plain.replace(/\r\n?/g, "\n").trim();
    return t.includes("\n") ? t : null;
}

// htmlToText 把剪贴板 text/html 转纯文本。IM（微信/钉钉）「复制带图消息」
// 常只给 text/html、text/plain 为空——纯文本路径读不到聊天文字，这里兜底：
// 块级标签（br/p/div/li/tr/标题）→ 换行、剥其余标签、解常用实体、CRLF→LF、
// 折叠多余空行。纯函数、零 IO。
export function htmlToText(html: string): string {
    if (!html) return "";
    return html
        .replace(/<\s*(br|p|div|li|tr|h[1-6])\b[^>]*>/gi, "\n")
        .replace(/<\s*\/\s*(p|div|li|tr|h[1-6])\s*>/gi, "\n")
        .replace(/<[^>]+>/g, "")
        .replace(/&nbsp;/gi, " ")
        .replace(/&lt;/gi, "<")
        .replace(/&gt;/gi, ">")
        .replace(/&quot;/gi, '"')
        .replace(/&#39;/g, "'")
        .replace(/&amp;/gi, "&")
        .replace(/\r\n?/g, "\n")
        .replace(/\n{3,}/g, "\n\n")
        .trim();
}

// dedupeAttachments 按「文件名+字节长度+前 16 字节」去重。WebView2 把剪贴板里
// 同一张图按多种表现形式（CF_DIB/PNG/Bitmap）展开成多个 File，不去重会让
// 创建的任务挂重复图片。纯函数，保持原顺序。
export function dedupeAttachments<T extends { name: string; data: Uint8Array }>(items: T[]): T[] {
    const seen = new Set<string>();
    const out: T[] = [];
    for (const it of items) {
        const head = Array.from(it.data.subarray(0, 16)).join(",");
        const key = `${it.name}|${it.data.byteLength}|${head}`;
        if (seen.has(key)) continue;
        seen.add(key);
        out.push(it);
    }
    return out;
}

// isBareFileName 判定剪贴板 text/plain 是否只是所复制文件自身的文件名/路径。
// 资源管理器复制文件时 Chromium 会同时给 File 与文件名文本；这种文本不能
// 当作聊天内容插进 textarea，而 IM 复制（消息文本 + 图片）则应一并保留。
export function isBareFileName(text: string, names: string[]): boolean {
    const t = text.trim();
    if (!t) return true;
    const base = t.split(/[\\/]/).pop() ?? "";
    return names.some((n) => n === t || n === base || base === n.replace(/\.[^.]+$/, ""));
}

// CreateInputShape 是 CreateTask 入参里本功能用到的形状（最小字段口径：
// 仅标题+截止，其余字段由调用方按 state.ts 样板补零值）。
export interface CreateInputShape {
    Title: string;
    DueAt: number | null;
}

// buildCreateInputs 勾选中的候选 → 批量创建入参；再次过滤空标题（用户
// 可能在卡片里把标题清空）。
export function buildCreateInputs(cands: ImportCandidate[]): CreateInputShape[] {
    return cands
        .filter((c) => c.selected && c.title.trim().length > 0)
        .map((c) => ({ Title: c.title.trim(), DueAt: c.dueAt }));
}
