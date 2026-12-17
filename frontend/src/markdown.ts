// Markdown 渲染共用口径（AI 聊天与笔记预览共用）：marked 解析 + DOMPurify
// 消毒（内容不可信：模型输出 / 本地文件）。链接统一新开标签；hook 只注册一次
// （模块级）。
import { marked } from "marked";
import DOMPurify from "dompurify";

DOMPurify.addHook("afterSanitizeAttributes", (node) => {
    if (node.tagName === "A") {
        node.setAttribute("target", "_blank");
        node.setAttribute("rel", "noopener noreferrer");
    }
});

/** renderMD 把 Markdown 文本渲染为消毒后的安全 HTML。 */
export function renderMD(text: string): string {
    const html = marked.parse(text, { async: false }) as string;
    return DOMPurify.sanitize(html);
}

/** normalizeNoteRel 归一化相对路径段（丢弃 "."、处理 ".."；越出根返回 ""）。 */
function normalizeNoteRel(parts: string[]): string {
    const out: string[] = [];
    for (const raw of parts) {
        const p = raw.trim();
        if (!p || p === ".") continue;
        if (p === "..") {
            if (out.length === 0) return "";
            out.pop();
            continue;
        }
        out.push(p);
    }
    return out.join("/");
}

export const NOTEFILE_PREFIX = "/notefile/";
/**
 * encodeNoteSegment 单段百分号编码。marked 解析 Markdown 时已把图片地址里的
 * 非 ASCII 转成 %XX，直接再编码会得到 %25E5 这种双重编码；先解码再编码保证
 * 恰好一层（解不开的原样编码，交给路由侧拒绝）。
 */
function encodeNoteSegment(segment: string): string {
    let decoded = segment;
    try {
        decoded = decodeURIComponent(segment);
    } catch {
        // 残缺百分号序列：保留原样
    }
    return encodeURIComponent(decoded);
}

/**
 * renderNoteMD 渲染笔记 Markdown：在 renderMD 基础上，把正文里相对路径的
 * 图片（非 http(s):// 非 data: 非协议相对 / 绝对路径）按笔记所在文件夹重写
 * 到 /notefile/ 流式路由（assets/ 等笔记目录内资源可见）。
 */
export function renderNoteMD(text: string, noteFolder: string): string {
    const html = renderMD(text);
    if (typeof DOMParser === "undefined") return html;
    const doc = new DOMParser().parseFromString(html, "text/html");
    for (const img of Array.from(doc.querySelectorAll("img"))) {
        const src = (img.getAttribute("src") ?? "").trim();
        if (!src || /^(?:[a-z][a-z0-9+.-]*:|\/\/|\/)/i.test(src)) continue;
        // 笔记里可能写 Windows 风格 assets\a.png：统一按两种分隔符切段，
        // 否则整段带 "\" 会被 /notefile/ 路由判非法（后端拒绝反斜杠）→ 404
        const rel = normalizeNoteRel([noteFolder, ...src.split(/[\\/]/)]);
        if (!rel) continue;
        const encoded = rel.split("/").map(encodeNoteSegment).join("/");
        img.setAttribute("src", NOTEFILE_PREFIX + encoded);
    }
    return doc.body.innerHTML;
}
