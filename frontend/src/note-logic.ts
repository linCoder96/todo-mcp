// 笔记板块纯逻辑（零 DOM / vue 依赖，vitest 覆盖）：目录树构建与过滤、
// 笔记相对标识、字数/行数统计。输入为 store 返回的 NoteTree 形状。
export type NoteNode =
    | { type: "folder"; path: string; name: string; count: number; children: NoteNode[] }
    | { type: "note"; folder: string; name: string; rel: string };

export type NoteTreeInput = {
    folders: string[];
    notes: { folder: string; name: string }[];
};

/** noteRel 笔记相对标识：folder 为空时即 name.md，否则 folder/name.md。 */
export function noteRel(folder: string, name: string): string {
    return folder ? `${folder}/${name}.md` : `${name}.md`;
}

/** noteRefToken 助手引用笔记的标记：@笔记:folder/name.md（根目录即 @笔记:name.md）。 */
export function noteRefToken(folder: string, name: string): string {
    return `@笔记:${noteRel(folder, name)}`;
}

/** collectFolderNotes 收集文件夹（含子文件夹递归）下所有笔记，返回 ZIP 内相对路径映射。
 *  selPath 是选中文件夹的完整相对路径（"" = 根）。 */
export function collectFolderNotes(
    notes: { folder: string; name: string }[],
    selPath: string,
): { folder: string; name: string; zipPath: string }[] {
    const prefix = selPath ? `${selPath}/` : "";
    return notes
        .filter((n) => (selPath ? n.folder === selPath || n.folder.startsWith(prefix) : true))
        .map((n) => ({
            folder: n.folder,
            name: n.name,
            // ZIP 内路径相对选中文件夹：
            //  - selPath 非空且笔记直接在选中夹 → name.md
            //  - selPath 非空且笔记在子目录 → 保留相对选中夹的层级
            //  - selPath 空（根）→ 保留笔记自身 folder 层级
            zipPath: !selPath
                ? (n.folder ? `${n.folder}/${n.name}.md` : `${n.name}.md`)
                : n.folder === selPath
                    ? `${n.name}.md`
                    : `${n.folder.slice(selPath.length + 1)}/${n.name}.md`,
        }));
}

type FolderNode = Extract<NoteNode, { type: "folder" }>;

function compareZh(a: string, b: string): number {
    return a.localeCompare(b, "zh");
}

function sortNodes(nodes: NoteNode[]): void {
    nodes.sort((a, b) => {
        if (a.type !== b.type) return a.type === "folder" ? -1 : 1;
        return compareZh(a.name, b.name);
    });
    for (const n of nodes) {
        if (n.type === "folder") {
            sortNodes(n.children);
            let count = 0;
            for (const c of n.children) count += c.type === "folder" ? c.count : 1;
            n.count = count;
        }
    }
}

/**
 * parseNoteTree 由 store 的 folders（相对路径，含空文件夹）+ notes 构建
 * 混合树：同层文件夹在前、笔记在后，各自按中文 localeCompare 排序；
 * 文件夹 count = 子树笔记总数。
 */
export function parseNoteTree(tree: NoteTreeInput): NoteNode[] {
    const root: NoteNode[] = [];
    const folders = new Map<string, FolderNode>();

    function ensureFolder(path: string): FolderNode {
        const existing = folders.get(path);
        if (existing) return existing;
        const idx = path.lastIndexOf("/");
        const parentPath = idx < 0 ? "" : path.slice(0, idx);
        const name = idx < 0 ? path : path.slice(idx + 1);
        const parentChildren = parentPath ? ensureFolder(parentPath).children : root;
        const node: FolderNode = { type: "folder", path, name, count: 0, children: [] };
        folders.set(path, node);
        parentChildren.push(node);
        return node;
    }

    for (const folder of tree.folders) {
        if (!folder) continue;
        for (let i = 0; i < folder.length; i++) {
            if (folder[i] === "/") {
                const prefix = folder.slice(0, i);
                if (prefix) ensureFolder(prefix);
            }
        }
        ensureFolder(folder);
    }

    for (const note of tree.notes) {
        const parent = note.folder ? ensureFolder(note.folder).children : root;
        parent.push({ type: "note", folder: note.folder, name: note.name, rel: noteRel(note.folder, note.name) });
    }

    sortNodes(root);
    return root;
}

/**
 * filterNoteTree 按检索命中集合（笔记 rel）过滤树：保留命中笔记及其祖先
 * 文件夹，重算文件夹 count；没有任何命中笔记的文件夹被剔除。
 */
export function filterNoteTree(nodes: NoteNode[], matched: Set<string>): NoteNode[] {
    const out: NoteNode[] = [];
    for (const n of nodes) {
        if (n.type === "note") {
            if (matched.has(n.rel)) out.push(n);
            continue;
        }
        const children = filterNoteTree(n.children, matched);
        if (children.length === 0) continue;
        let count = 0;
        for (const c of children) count += c.type === "folder" ? c.count : 1;
        out.push({ type: "folder", path: n.path, name: n.name, count, children });
    }
    return out;
}

/** countStats 字数（去除空白后的字符数，按 code point 计）与行数（空串 0 行）。 */
export function countStats(text: string): { chars: number; lines: number } {
    let chars = 0;
    for (const ch of text) {
        if (!/\s/.test(ch)) chars++;
    }
    const lines = text ? text.split("\n").length : 0;
    return { chars, lines };
}

/** 笔记工具栏可插入的 Markdown 格式。 */
export type NoteFormatAction =
    | "h1"
    | "h2"
    | "h3"
    | "bold"
    | "italic"
    | "inlineCode"
    | "quote"
    | "ul"
    | "ol"
    | "task"
    | "link"
    | "codeBlock"
    | "table"
    | "divider";

/** CodeMirror 事务所需的编辑描述：变更与插入后选区。 */
export interface NoteFormatEdit {
    changes: { from: number; to: number; insert: string }[];
    selection: { anchor: number; head: number };
}

function lineStartOf(doc: string, pos: number): number {
    if (pos <= 0) return 0;
    return doc.lastIndexOf("\n", pos - 1) + 1;
}

function lineEndOf(doc: string, pos: number): number {
    const idx = doc.indexOf("\n", pos);
    return idx < 0 ? doc.length : idx;
}

function blockRange(doc: string, from: number, to: number): { start: number; end: number } {
    // 选区恰好结束在下一行行首时，不把下一行算进来
    const endPos = to > from ? Math.max(from, to - 1) : to;
    return { start: lineStartOf(doc, from), end: lineEndOf(doc, endPos) };
}

function stripLinePrefix(line: string): string {
    return line.replace(/^(?:#{1,6}\s+|>\s?|[-*+]\s+\[[ xX]\]\s+|[-*+]\s+|\d+\.\s+)/, "");
}

function prefixEdit(doc: string, from: number, to: number, prefix: string, placeholder: string): NoteFormatEdit {
    const { start, end } = blockRange(doc, from, to);
    const block = doc.slice(start, end);
    const insert = block.length
        ? block
              .split("\n")
              .map((line) => prefix + stripLinePrefix(line))
              .join("\n")
        : prefix + placeholder;
    const anchor = start + prefix.length;
    const head = block.length ? start + insert.length : anchor + placeholder.length;
    return { changes: [{ from: start, to: end, insert }], selection: { anchor, head } };
}

function wrapEdit(doc: string, from: number, to: number, before: string, after: string, placeholder: string): NoteFormatEdit {
    const inner = doc.slice(from, to) || placeholder;
    const insert = before + inner + after;
    const anchor = from + before.length;
    return { changes: [{ from, to, insert }], selection: { anchor, head: anchor + inner.length } };
}

function snippetEdit(
    doc: string,
    from: number,
    to: number,
    snippet: string,
    placeholder: string,
    afterLine: boolean,
): NoteFormatEdit {
    let baseFrom = from;
    let baseTo = to;
    if (afterLine && from === to) {
        baseFrom = lineEndOf(doc, from);
        baseTo = baseFrom;
    } else {
        const range = blockRange(doc, from, to);
        baseFrom = range.start;
        baseTo = range.end;
    }
    const lead = baseFrom > 0 && doc[baseFrom - 1] !== "\n" ? "\n" : "";
    const tail = baseTo < doc.length && doc[baseTo] !== "\n" ? "\n" : "";
    const insert = lead + snippet + tail;
    let anchor = baseFrom + lead.length + snippet.length;
    let head = anchor;
    if (placeholder) {
        const idx = insert.indexOf(placeholder);
        if (idx >= 0) {
            anchor = baseFrom + idx;
            head = anchor + placeholder.length;
        }
    }
    return { changes: [{ from: baseFrom, to: baseTo, insert }], selection: { anchor, head } };
}

/** noteFormatEdit 为工具栏动作生成编辑事务；纯字符串计算，不依赖 DOM / CodeMirror。 */
export function noteFormatEdit(doc: string, from: number, to: number, action: NoteFormatAction): NoteFormatEdit {
    switch (action) {
        case "h1":
            return prefixEdit(doc, from, to, "# ", "标题");
        case "h2":
            return prefixEdit(doc, from, to, "## ", "标题");
        case "h3":
            return prefixEdit(doc, from, to, "### ", "标题");
        case "quote":
            return prefixEdit(doc, from, to, "> ", "引用");
        case "ul":
            return prefixEdit(doc, from, to, "- ", "列表项");
        case "ol":
            return prefixEdit(doc, from, to, "1. ", "列表项");
        case "task":
            return prefixEdit(doc, from, to, "- [ ] ", "任务");
        case "bold":
            return wrapEdit(doc, from, to, "**", "**", "加粗文字");
        case "italic":
            return wrapEdit(doc, from, to, "*", "*", "斜体文字");
        case "inlineCode":
            return wrapEdit(doc, from, to, "`", "`", "代码");
        case "link":
            return wrapEdit(doc, from, to, "[", "](https://example.com)", "链接文字");
        case "codeBlock":
            return snippetEdit(doc, from, to, "```\n代码\n```", "代码", true);
        case "table":
            return snippetEdit(
                doc,
                from,
                to,
                "| 列1 | 列2 | 列3 |\n| --- | --- | --- |\n| 内容 | 内容 | 内容 |",
                "列1",
                true,
            );
        case "divider":
            return snippetEdit(doc, from, to, "---", "", true);
    }
}

/** 笔记内部拖拽的 MIME 类型：自定义命名空间，与操作系统文件拖拽（图片等）区分。 */
export const NOTE_DRAG_MIME = "application/x-todo-note";

/** 树内拖拽载荷：note=拖一篇笔记，folder=拖一个文件夹（含子树）。 */
export type NoteDragPayload =
    | { kind: "note"; folder: string; name: string }
    | { kind: "folder"; path: string };

/** encodeNoteDrag 序列化笔记拖拽载荷（当前位置 {folder,name}）。 */
export function encodeNoteDrag(folder: string, name: string): string {
    return JSON.stringify({ kind: "note", folder, name } satisfies NoteDragPayload);
}

/** encodeFolderDrag 序列化文件夹拖拽载荷（相对路径，含子树）。 */
export function encodeFolderDrag(path: string): string {
    return JSON.stringify({ kind: "folder", path } satisfies NoteDragPayload);
}

/** decodeNoteDrag 解析笔记拖拽载荷；非 note 类型或字段缺失/为空返回 null。 */
export function decodeNoteDrag(raw: string): { kind: "note"; folder: string; name: string } | null {
    const v = parseDrag(raw);
    if (!v || v.kind !== "note") return null;
    if (typeof v.folder !== "string" || typeof v.name !== "string" || v.name === "") return null;
    return { kind: "note", folder: v.folder, name: v.name };
}

/** decodeFolderDrag 解析文件夹拖拽载荷；非 folder 类型或路径为空返回 null。 */
export function decodeFolderDrag(raw: string): { kind: "folder"; path: string } | null {
    const v = parseDrag(raw);
    if (!v || v.kind !== "folder") return null;
    if (typeof v.path !== "string" || v.path === "") return null;
    return { kind: "folder", path: v.path };
}

/** remapCollapsedPaths 文件夹移动后换算折叠集合：被移动文件夹及其子孙的旧路径
 *  映射到新前缀，其余保持不变。返回新集合（不改传入）。 */
export function remapCollapsedPaths(
    collapsed: Iterable<string>,
    movedPath: string,
    newFolder: string,
): Set<string> {
    const prefix = movedPath + "/";
    const out = new Set<string>();
    for (const p of collapsed) {
        if (p === movedPath) out.add(newFolder);
        else if (p.startsWith(prefix)) out.add(newFolder + p.slice(movedPath.length));
        else out.add(p);
    }
    return out;
}

function parseDrag(raw: string): Record<string, unknown> | null {
    let v: unknown;
    try {
        v = JSON.parse(raw);
    } catch {
        return null;
    }
    if (!v || typeof v !== "object" || Array.isArray(v)) return null;
    return v as Record<string, unknown>;
}

/** 移动对话框的文件夹选项：path 为相对路径（= 移动目标值），depth 为缩进层级。 */
export type FolderOption = { path: string; name: string; depth: number };

/**
 * flattenFolderOptions 把文件夹相对路径平铺为有序列表（字典序，父路径恒在子路径前），
 * 供「移动到文件夹」对话框渲染缩进单选列表。
 */
export function flattenFolderOptions(folders: string[]): FolderOption[] {
    return folders
        .filter((p) => typeof p === "string" && p.length > 0)
        .sort((a, b) => a.localeCompare(b, "zh"))
        .map((path) => {
            const segs = path.split("/").filter((s) => s.length > 0);
            return { path, name: segs[segs.length - 1] ?? path, depth: segs.length - 1 };
        });
}
