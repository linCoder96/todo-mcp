// 笔记纯逻辑单测：目录树构建（排序/计数/空树）、检索过滤（祖先保留/计数重算/
// 全滤）、相对标识、字数行数统计、Markdown 工具栏编辑事务。
import { describe, expect, it } from "vitest";
import {
    collectFolderNotes,
    countStats,
    decodeFolderDrag,
    decodeNoteDrag,
    encodeFolderDrag,
    encodeNoteDrag,
    filterNoteTree,
    flattenFolderOptions,
    noteFormatEdit,
    noteRel,
    noteRefToken,
    parseNoteTree,
    remapCollapsedPaths,
    NOTE_DRAG_MIME,
    type NoteNode,
} from "../note-logic";

type FolderNode = Extract<NoteNode, { type: "folder" }>;

function folder(nodes: NoteNode[], path: string): FolderNode | undefined {
    // 递归查文件夹节点，未命中 undefined
    for (const n of nodes) {
        if (n.type !== "folder") continue;
        if (n.path === path) return n;
        const found = folder(n.children, path);
        if (found) return found;
    }
    return undefined;
}

describe("noteRel", () => {
    it("根目录笔记无前缀，子目录带路径", () => {
        expect(noteRel("", "标题")).toBe("标题.md");
        expect(noteRel("a/b", "标题")).toBe("a/b/标题.md");
    });
});

describe("noteRefToken", () => {
    it("生成 @笔记:相对路径 标记（根目录与子目录）", () => {
        expect(noteRefToken("", "标题")).toBe("@笔记:标题.md");
        expect(noteRefToken("工作/方案", "周报")).toBe("@笔记:工作/方案/周报.md");
    });
});

describe("parseNoteTree", () => {
    it("空树返回空数组", () => {
        expect(parseNoteTree({ folders: [], notes: [] })).toEqual([]);
    });

    it("同层文件夹在前、笔记在后并各自排序，文件夹计数含子树", () => {
        const nodes = parseNoteTree({
            folders: ["b", "a", "a/sub"],
            notes: [
                { folder: "", name: "z笔记" },
                { folder: "", name: "a笔记" },
                { folder: "a", name: "子笔记1" },
                { folder: "a/sub", name: "孙笔记" },
            ],
        });
        expect(nodes.map((n) => n.type)).toEqual(["folder", "folder", "note", "note"]);
        expect(nodes.map((n) => n.name)).toEqual(["a", "b", "a笔记", "z笔记"]);
        const a = folder(nodes, "a");
        expect(a?.count).toBe(2);
        expect(folder(nodes, "a/sub")?.count).toBe(1);
        expect(folder(nodes, "b")?.count).toBe(0);
        // 笔记 rel 正确、层级结构正确
        const sub = folder(nodes, "a/sub");
        expect(sub?.children).toEqual([
            { type: "note", folder: "a/sub", name: "孙笔记", rel: "a/sub/孙笔记.md" },
        ]);
    });

    it("仅由笔记路径隐式补齐缺失的中间文件夹", () => {
        const nodes = parseNoteTree({
            folders: [],
            notes: [{ folder: "x/y", name: "深层" }],
        });
        expect(folder(nodes, "x")).toBeDefined();
        expect(folder(nodes, "x/y")?.children[0]).toMatchObject({ type: "note", rel: "x/y/深层.md" });
        expect(folder(nodes, "x")?.count).toBe(1);
    });
});

describe("filterNoteTree", () => {
    const nodes = parseNoteTree({
        folders: ["工作", "工作/周报", "空目录"],
        notes: [
            { folder: "", name: "根笔记" },
            { folder: "工作", name: "计划" },
            { folder: "工作/周报", name: "第一篇" },
            { folder: "工作/周报", name: "第二篇" },
        ],
    });

    it("保留命中笔记及其祖先文件夹并重算 count", () => {
        const out = filterNoteTree(nodes, new Set(["工作/周报/第一篇.md"]));
        expect(out.map((n) => n.name)).toEqual(["工作"]);
        const work = out[0];
        expect(work.type).toBe("folder");
        if (work.type !== "folder") return;
        expect(work.count).toBe(1);
        const weekly = folder(work.children, "工作/周报");
        expect(weekly?.count).toBe(1);
        expect(weekly?.children.map((n) => (n.type === "note" ? n.rel : n.path))).toEqual([
            "工作/周报/第一篇.md",
        ]);
        expect(folder(out, "空目录")).toBeUndefined();
    });

    it("无命中全部过滤；根笔记命中保留在根层", () => {
        expect(filterNoteTree(nodes, new Set())).toEqual([]);
        const out = filterNoteTree(nodes, new Set(["根笔记.md"]));
        expect(out).toEqual([{ type: "note", folder: "", name: "根笔记", rel: "根笔记.md" }]);
    });
});

describe("countStats", () => {
    it("去除空白后计字符数，按行计数", () => {
        expect(countStats("")).toEqual({ chars: 0, lines: 0 });
        expect(countStats("ab c\n  d")).toEqual({ chars: 4, lines: 2 });
        expect(countStats("# 你好\n\n世界")).toEqual({ chars: 5, lines: 3 });
    });
});

describe("noteFormatEdit", () => {
    function apply(doc: string, from: number, to: number, action: Parameters<typeof noteFormatEdit>[3]): string {
        const edit = noteFormatEdit(doc, from, to, action);
        const change = edit.changes[0];
        return doc.slice(0, change.from) + change.insert + doc.slice(change.to);
    }

    it("标题替换已有标题前缀而非叠加", () => {
        expect(apply("# 旧\n正文\n", 0, 0, "h2")).toBe("## 旧\n正文\n");
    });

    it("加粗包裹选区并选中原文", () => {
        const edit = noteFormatEdit("hello", 0, 5, "bold");
        expect(apply("hello", 0, 5, "bold")).toBe("**hello**");
        expect(edit.selection).toEqual({ anchor: 2, head: 7 });
    });

    it("列表逐行加前缀，选区结束在下一行行首时不含下一行", () => {
        expect(apply("a\nb\nc", 0, 4, "ul")).toBe("- a\n- b\nc");
    });

    it("空文档插入表格模板并选中首列表头", () => {
        const edit = noteFormatEdit("", 0, 0, "table");
        const insert = edit.changes[0].insert;
        expect(insert).toContain("| 列1 | 列2 | 列3 |");
        expect(insert).toContain("| --- | --- | --- |");
        expect(insert.slice(edit.selection.anchor, edit.selection.head)).toBe("列1");
    });

    it("段落中间插入代码块时另起一行", () => {
        expect(apply("开头", 2, 2, "codeBlock")).toBe("开头\n```\n代码\n```");
    });

    it("文档以换行开头且光标在 0 时不产生反向区间", () => {
        for (const action of ["h1", "ul"] as const) {
            const edit = noteFormatEdit("\n正文", 0, 0, action);
            expect(edit.changes[0].from).toBeLessThanOrEqual(edit.changes[0].to);
        }
        expect(apply("\n正文", 0, 0, "h1")).toBe("# 标题\n正文");
        expect(apply("\n正文", 0, 0, "ul")).toBe("- 列表项\n正文");
    });
});

describe("flattenFolderOptions", () => {
    it("字典序排序，父路径在子路径前，depth 与末段名正确", () => {
        expect(flattenFolderOptions(["b", "a/sub", "a", "a/sub/deep"])).toEqual([
            { path: "a", name: "a", depth: 0 },
            { path: "a/sub", name: "sub", depth: 1 },
            { path: "a/sub/deep", name: "deep", depth: 2 },
            { path: "b", name: "b", depth: 0 },
        ]);
    });

    it("过滤空串与空数组", () => {
        expect(flattenFolderOptions(["", "a", ""])).toEqual([{ path: "a", name: "a", depth: 0 }]);
        expect(flattenFolderOptions([])).toEqual([]);
    });
});

describe("笔记拖拽载荷", () => {
    it("笔记编解码往返一致（含根目录空 folder，带 kind 判别）", () => {
        expect(decodeNoteDrag(encodeNoteDrag("a/b", "笔记"))).toEqual({ kind: "note", folder: "a/b", name: "笔记" });
        expect(decodeNoteDrag(encodeNoteDrag("", "根笔记"))).toEqual({ kind: "note", folder: "", name: "根笔记" });
    });

    it("文件夹编解码往返一致（含子树路径）", () => {
        expect(decodeFolderDrag(encodeFolderDrag("a/b/c"))).toEqual({ kind: "folder", path: "a/b/c" });
    });

    it("类型不串：笔记载荷不解出文件夹，反之亦然", () => {
        expect(decodeFolderDrag(encodeNoteDrag("a", "n"))).toBeNull();
        expect(decodeNoteDrag(encodeFolderDrag("a/b"))).toBeNull();
    });

    it("非法载荷返回 null", () => {
        expect(decodeNoteDrag("不是 JSON")).toBeNull();
        expect(decodeNoteDrag("[1,2]")).toBeNull();
        expect(decodeNoteDrag(JSON.stringify({ folder: 1, name: "x" }))).toBeNull();
        expect(decodeNoteDrag(JSON.stringify({ folder: "a", name: "" }))).toBeNull();
        expect(decodeFolderDrag("不是 JSON")).toBeNull();
        expect(decodeFolderDrag(JSON.stringify({ path: "" }))).toBeNull();
        expect(decodeFolderDrag(JSON.stringify({ kind: "note", path: "a" }))).toBeNull();
    });

    it("MIME 用自定义命名空间，避免与图片文件拖拽互扰", () => {
        expect(NOTE_DRAG_MIME).toBe("application/x-todo-note");
    });
});

describe("remapCollapsedPaths 移动后折叠集合换算", () => {
    it("被移动文件夹与其子孙路径换算到新前缀", () => {
        expect(remapCollapsedPaths(new Set(["a/b", "a/b/c", "x"]), "a/b", "c/b")).toEqual(
            new Set(["c/b", "c/b/c", "x"]),
        );
    });

    it("移到根目录（新路径无前缀）", () => {
        expect(remapCollapsedPaths(new Set(["top/b", "top/b/c"]), "top/b", "b")).toEqual(
            new Set(["b", "b/c"]),
        );
    });

    it("空集合保持为空；无相关路径原样保留", () => {
        expect(remapCollapsedPaths(new Set(), "a", "b")).toEqual(new Set());
        expect(remapCollapsedPaths(new Set(["ab", "a2"]), "a", "z")).toEqual(new Set(["ab", "a2"]));
    });
});

describe("collectFolderNotes 文件夹导出收集", () => {
    const notes = [
        { folder: "", name: "根笔记" },
        { folder: "project", name: "计划" },
        { folder: "project", name: "周报" },
        { folder: "project/sub", name: "子笔记" },
        { folder: "other", name: "别处" },
    ];

    it("选中子文件夹时只收集其下笔记（含递归子目录），ZIP 路径相对该文件夹", () => {
        const got = collectFolderNotes(notes, "project");
        expect(got.map((n) => n.zipPath)).toEqual(expect.arrayContaining(["计划.md", "周报.md", "sub/子笔记.md"]));
        expect(got.map((n) => n.zipPath)).toHaveLength(3);
        // folder 字段保留原始目录，供 NoteRead 用
        expect(got.find((n) => n.name === "子笔记")?.folder).toBe("project/sub");
    });

    it("选中根（空 selPath）时收集全部，ZIP 路径即相对根", () => {
        const got = collectFolderNotes(notes, "");
        expect(got.map((n) => n.zipPath)).toEqual(expect.arrayContaining([
            "project/计划.md", "project/周报.md", "project/sub/子笔记.md", "other/别处.md", "根笔记.md",
        ]));
        expect(got.map((n) => n.zipPath)).toHaveLength(5);
    });

    it("空文件夹返回空数组", () => {
        expect(collectFolderNotes(notes, "empty")).toEqual([]);
    });
});
