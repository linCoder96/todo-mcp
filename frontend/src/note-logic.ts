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
