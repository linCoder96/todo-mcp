<script setup lang="ts">
// 笔记板块：左侧目录树（文件夹 + 笔记，全文检索过滤）+ 右侧编辑/预览。
// 编辑器 CodeMirror 6；预览与 AI 聊天共用 markdown.ts 渲染口径，图片按笔记
// 相对路径重写到 /notefile/。自动保存 800ms 防抖（notes.ts），切换/卸载前冲刷。
// 粘贴/拖入图片落笔记目录 assets/，Markdown 用相对路径引用。
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import * as api from "../wailsjs/todo-mcp/app/guiweb/taskservice";
import { mode, resolvedTheme } from "../theme";
import { toast } from "../state";
import { menuStyleAt } from "../appearance";
import { appendDraftText, chatOpen, copyToClipboard, openChat } from "../chat";
import { formatClock } from "../chat-logic";
import { strToU8, zipSync } from "fflate";
import { bytesToBase64, classifyPaste, fileToBytes, MAX_PASTE_BYTES } from "../clipboard";
import { renderNoteMD } from "../markdown";
import {
    countStats,
    decodeFolderDrag,
    decodeNoteDrag,
    encodeFolderDrag,
    encodeNoteDrag,
    filterNoteTree,
    flattenFolderOptions,
    noteRefToken,
    remapCollapsedPaths,
    collectFolderNotes,
    NOTE_DRAG_MIME,
    noteRel,
    parseNoteTree,
    type NoteFormatAction,
    type NoteNode,
} from "../note-logic";
import NoteEditor from "./NoteEditor.vue";
import {
    clearMultiSelected,
    configDir,
    content,
    createFolder,
    createNote,
    deleteMultiSelected,
    deleteSelected,
    matched,
    moveFolderTo,
    moveMultiSelected,
    moveNoteTo,
    moveSelected,
    multiSelected,
    noteTree,
    query,
    refreshTree,
    renameSelected,
    saveNow,
    saveState,
    savedAt,
    selectFolder,
    selectNote,
    selected,
    setContent,
    setQuery,
    setViewMode,
    toggleMultiSelected,
    viewMode,
} from "../notes";

type TreeRow =
    | { kind: "folder"; key: string; depth: number; folder: string; name: string; path: string; count: number }
    | { kind: "note"; key: string; depth: number; folder: string; name: string; rel: string };

const editorRef = ref<InstanceType<typeof NoteEditor> | null>(null);
const collapsed = ref<Set<string>>(new Set());
const renameOpen = ref(false);
const renameValue = ref("");
const renameBusy = ref(false);
const moveOpen = ref(false);
const moveValue = ref("");
const moveBusy = ref(false);
const dark = ref(false);

type FormatItem = { action: NoteFormatAction; label: string; title: string };
const formatGroups: FormatItem[][] = [
    [
        { action: "h1", label: "H1", title: "一级标题" },
        { action: "h2", label: "H2", title: "二级标题" },
        { action: "h3", label: "H3", title: "三级标题" },
    ],
    [
        { action: "bold", label: "B", title: "加粗" },
        { action: "italic", label: "I", title: "斜体" },
        { action: "inlineCode", label: "</>", title: "行内代码" },
    ],
    [
        { action: "ul", label: "• 列表", title: "无序列表" },
        { action: "ol", label: "1. 列表", title: "有序列表" },
        { action: "task", label: "☑ 任务", title: "任务列表" },
        { action: "quote", label: "❝ 引用", title: "引用" },
    ],
    [
        { action: "link", label: "链接", title: "链接" },
        { action: "codeBlock", label: "代码块", title: "代码块" },
        { action: "table", label: "表格", title: "表格" },
        { action: "divider", label: "分割线", title: "分割线" },
    ],
];

const treeNodes = computed<NoteNode[]>(() => {
    const tree = noteTree.value;
    if (!tree) return [];
    const nodes = parseNoteTree({ folders: tree.folders ?? [], notes: tree.notes ?? [] });
    return matched.value ? filterNoteTree(nodes, matched.value) : nodes;
});

function isCollapsed(path: string): boolean {
    return collapsed.value.has(path);
}

function toggleCollapse(path: string): void {
    const next = new Set(collapsed.value);
    if (next.has(path)) next.delete(path);
    else next.add(path);
    collapsed.value = next;
}

/** allFolderPaths 当前树全部文件夹相对路径（含空文件夹），供「全部折叠」使用。 */
const allFolderPaths = computed<string[]>(() => {
    const out: string[] = [];
    const walk = (nodes: NoteNode[]) => {
        for (const n of nodes) {
            if (n.type === "folder") {
                out.push(n.path);
                walk(n.children);
            }
        }
    };
    walk(treeNodes.value);
    return out;
});

/** toggleAllCollapse 一键折叠/展开全部文件夹：有任一折叠则全部展开，否则全部折叠。 */
function toggleAllCollapse(): void {
    collapsed.value = collapsed.value.size > 0 ? new Set() : new Set(allFolderPaths.value);
}

/** remapCollapsedAfterMove 文件夹移动成功后，把折叠集合里的旧子树路径换算到新前缀
 *  （否则旧路径残留导致错误的折叠状态与「全部展开」计数）。 */
function remapCollapsedAfterMove(movedPath: string, newParent: string): void {
    const name = movedPath.includes("/") ? movedPath.slice(movedPath.lastIndexOf("/") + 1) : movedPath;
    const newFolder = newParent ? `${newParent}/${name}` : name;
    collapsed.value = remapCollapsedPaths(collapsed.value, movedPath, newFolder);
}

/** showTitleIfOverflow 标题超长时悬浮展示全名：只在被 ellipsis 截断时设 title。 */
function showTitleIfOverflow(e: MouseEvent): void {
    const el = e.currentTarget as HTMLElement;
    el.title = el.scrollWidth > el.clientWidth ? (el.textContent ?? "") : "";
}

const rows = computed<TreeRow[]>(() => {
    const out: TreeRow[] = [];
    function walk(nodes: NoteNode[], depth: number) {
        for (const n of nodes) {
            if (n.type === "folder") {
                out.push({
                    kind: "folder",
                    key: `f:${n.path}`,
                    depth,
                    folder: n.path.includes("/") ? n.path.slice(0, n.path.lastIndexOf("/")) : "",
                    name: n.name,
                    path: n.path,
                    count: n.count,
                });
                // 检索时强制展开，命中项不能被折叠状态藏起来
                if (!isCollapsed(n.path) || matched.value) walk(n.children, depth + 1);
                continue;
            }
            out.push({ kind: "note", key: `n:${n.rel}`, depth, folder: n.folder, name: n.name, rel: n.rel });
        }
    }
    walk(treeNodes.value, 0);
    return out;
});

const activeNote = computed(() => {
    const s = selected.value;
    return s && s.kind === "note" ? { folder: s.folder, name: s.name } : null;
});

const activeEntry = computed(() => {
    const note = activeNote.value;
    if (!note || !noteTree.value) return null;
    return (noteTree.value.notes ?? []).find((n) => n.folder === note.folder && n.name === note.name) ?? null;
});

const canMove = computed(() => !!activeNote.value || multiSelected.value.size > 0);
// 「移动到文件夹」对话框的文件夹选项：根目录 + 全部现有文件夹（按层级缩进），不受检索过滤影响。
const folderOptions = computed(() => flattenFolderOptions(noteTree.value?.folders ?? []));
const previewHtml = computed(() => renderNoteMD(content.value, activeNote.value?.folder ?? ""));
const stats = computed(() => countStats(content.value));
const updatedClock = computed(() => formatClock(savedAt.value ?? activeEntry.value?.modTime ?? null));

function isFolderSelected(row: Extract<TreeRow, { kind: "folder" }>): boolean {
    const s = selected.value;
    return !!s && s.kind === "folder" && s.folder === row.folder && s.name === row.name;
}

function isNoteSelected(row: Extract<TreeRow, { kind: "note" }>): boolean {
    const s = selected.value;
    return !!s && s.kind === "note" && s.folder === row.folder && s.name === row.name;
}

function isNoteMulti(row: Extract<TreeRow, { kind: "note" }>): boolean {
    return multiSelected.value.has(row.rel);
}

/** onNoteRowClick 笔记行点击：Ctrl/⌘+点击切换多选（不动当前打开笔记），普通点击单选并清空多选。 */
async function onNoteRowClick(row: Extract<TreeRow, { kind: "note" }>, e: MouseEvent): Promise<void> {
    if (e.ctrlKey || e.metaKey) {
        e.preventDefault();
        toggleMultiSelected(row.folder, row.name);
        return;
    }
    clearMultiSelected();
    await selectNote(row.folder, row.name);
}

function onFolderRowClick(row: Extract<TreeRow, { kind: "folder" }>): void {
    clearMultiSelected();
    selectFolder(row.folder, row.name);
}

/** onDeleteClick 有多选时批量删除多选笔记，否则走单选删除。 */
function onDeleteClick(): void {
    if (multiSelected.value.size > 0) void deleteMultiSelected();
    else void deleteSelected();
}

function onSearchInput(e: Event): void {
    setQuery((e.target as HTMLInputElement).value);
}

function insertSql(): void {
    if (editorRef.value) editorRef.value.insertSqlBlock();
    else setContent(`${content.value}\n\`\`\`sql\n\n\`\`\`\n`);
}

function applyFormat(action: NoteFormatAction): void {
    if (!activeNote.value || viewMode.value === "preview") return;
    const editor = editorRef.value;
    if (!editor) return;
    editor.format(action);
}

function openAiChat(): void {
    chatOpen.value = true;
}

// ---------- 复制 / 助手引用（2026-12-22） ----------
/** copyNoteName 复制当前笔记的文件名（含 .md 后缀，磁盘真实名）。 */
async function copyNoteName(): Promise<void> {
    const note = activeNote.value;
    if (!note) return;
    const ok = await copyToClipboard(`${note.name}.md`);
    toast(ok ? "已复制文件名" : "复制失败，请手动选择文本", ok ? "ok" : "error");
}

/** copyNotePath 复制当前笔记的目录树相对路径（folder/name.md，根目录即 name.md）。 */
async function copyNotePath(): Promise<void> {
    const note = activeNote.value;
    if (!note) return;
    const ok = await copyToClipboard(noteRel(note.folder, note.name));
    toast(ok ? "已复制路径" : "复制失败，请手动选择文本", ok ? "ok" : "error");
}

/** referenceInChat 把 @笔记:相对路径 插入聊天草稿，助手发送后先 get_note 再答。 */
async function referenceInChat(): Promise<void> {
    const note = activeNote.value;
    if (!note) return;
    await saveNow();
    if (saveState.value === "error") {
        toast("笔记保存失败，未引用", "error");
        return;
    }
    appendDraftText(noteRefToken(note.folder, note.name));
    await openChat();
    toast("已插入笔记引用，发送后助手会读取该笔记", "ok");
}

async function openNotesDir(): Promise<void> {
    try {
        await api.OpenNotesDir();
    } catch (err) {
        toast(`打开笔记目录失败：${err instanceof Error ? err.message : String(err)}`, "error");
    }
}

/** exportNote 先冲刷自动保存，再把当前笔记正文下载为 .md 文件。 */
async function exportNote(): Promise<void> {
    const note = activeNote.value;
    if (!note) return;
    const text = content.value;
    await saveNow();
    if (saveState.value === "error") {
        toast("笔记保存失败，未导出", "error");
        return;
    }
    const url = URL.createObjectURL(new Blob([text], { type: "text/markdown;charset=utf-8" }));
    const link = document.createElement("a");
    link.href = url;
    link.download = `${note.name}.md`;
    link.rel = "noopener";
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    toast("已导出 Markdown 文件", "ok");
}

/** exportFolder 导出整个文件夹（含子文件夹递归）为 .zip，ZIP 内保持相对目录结构。 */
async function exportFolder(): Promise<void> {
    const s = selected.value;
    if (!s || s.kind !== "folder") return;
    const selPath = s.folder ? `${s.folder}/${s.name}` : s.name;
    const tree = noteTree.value;
    if (!tree) return;
    // 该文件夹下所有笔记（含子文件夹递归），ZIP 内保持相对目录结构
    const entries = collectFolderNotes(tree.notes ?? [], selPath);
    if (entries.length === 0) {
        toast("文件夹内没有笔记", "error");
        return;
    }
    try {
        const files: Record<string, Uint8Array> = {};
        for (const n of entries) {
            const text = await api.NoteRead(n.folder, n.name);
            files[n.zipPath] = strToU8(text);
        }
        const zipped = zipSync(files);
        const url = URL.createObjectURL(new Blob([zipped], { type: "application/zip" }));
        const link = document.createElement("a");
        link.href = url;
        link.download = `${s.name}.zip`;
        link.rel = "noopener";
        document.body.appendChild(link);
        link.click();
        link.remove();
        window.setTimeout(() => URL.revokeObjectURL(url), 1000);
        toast(`已导出 ${entries.length} 篇笔记为 ${s.name}.zip`, "ok");
    } catch (err) {
        toast(`导出文件夹失败：${err instanceof Error ? err.message : String(err)}`, "error");
    }
}

function openRename(): void {
    const s = selected.value;
    if (!s) return;
    renameValue.value = s.name;
    renameOpen.value = true;
}

async function confirmRename(): Promise<void> {
    if (renameBusy.value) return;
    renameBusy.value = true;
    try {
        if (await renameSelected(renameValue.value)) renameOpen.value = false;
    } finally {
        renameBusy.value = false;
    }
}

function openMove(): void {
    if (!canMove.value) return;
    moveValue.value = activeNote.value?.folder ?? "";
    moveOpen.value = true;
}

async function confirmMove(): Promise<void> {
    if (moveBusy.value) return;
    moveBusy.value = true;
    try {
        const ok = multiSelected.value.size > 0
            ? await moveMultiSelected(moveValue.value)
            : await moveSelected(moveValue.value);
        if (ok) moveOpen.value = false;
    } finally {
        moveBusy.value = false;
    }
}

// ---------- 右键菜单 ----------
type MenuItem = { label: string; danger?: boolean; act: () => void };
const menu = ref<{ x: number; y: number; row: TreeRow } | null>(null);
const MENU_W = 148;

const menuItems = computed<MenuItem[]>(() => {
    const row = menu.value?.row;
    if (!row) return [];
    if (row.kind === "note") {
        return [
            { label: "复制文件名", act: () => void copyNoteName() },
            { label: "复制路径", act: () => void copyNotePath() },
            { label: "助手直接引用", act: () => void referenceInChat() },
            { label: "导出 Markdown", act: () => void exportNote() },
            { label: "打开笔记目录", act: () => void openNotesDir() },
            { label: "重命名…", act: openRename },
            { label: "移动到…", act: openMove },
            { label: "删除", danger: true, act: () => void deleteSelected() },
        ];
    }
    return [
        { label: "新建笔记", act: () => void createNote() },
        { label: "新建文件夹", act: () => void createFolder() },
        { label: "导出文件夹", act: () => void exportFolder() },
        { label: "重命名…", act: openRename },
        { label: "删除", danger: true, act: () => void deleteSelected() },
    ];
});

const menuStyle = computed<{ left?: string; top?: string }>(() => {
    if (!menu.value) return {};
    return menuStyleAt(menu.value.x, menu.value.y, MENU_W, menuItems.value.length * 30 + 12);
});

function closeMenu(): void {
    menu.value = null;
}

function runMenuItem(item: MenuItem): void {
    closeMenu();
    item.act();
}

function onMenuKeydown(e: KeyboardEvent): void {
    if (e.key === "Escape") closeMenu();
}

/** 窗口失焦时关闭菜单，避免回焦后菜单停留在过期位置。 */
function onWindowBlur(): void {
    closeMenu();
}

watch(menu, (m) => {
    if (m) {
        window.addEventListener("keydown", onMenuKeydown);
        window.addEventListener("blur", onWindowBlur);
    } else {
        window.removeEventListener("keydown", onMenuKeydown);
        window.removeEventListener("blur", onWindowBlur);
    }
});

/** onRowContextmenu 树行右键：先选中（菜单动作复用 selected 语义），再在光标处弹出。 */
async function onRowContextmenu(row: TreeRow, e: MouseEvent): Promise<void> {
    e.preventDefault();
    clearMultiSelected();
    if (row.kind === "note") {
        await selectNote(row.folder, row.name);
        // 选中失败（如脏内容保存失败）则不弹菜单，避免菜单动作作用在旧选中上。
        const s = selected.value;
        if (!s || s.kind !== "note" || s.folder !== row.folder || s.name !== row.name) return;
    } else {
        selectFolder(row.folder, row.name);
    }
    menu.value = { x: e.clientX, y: e.clientY, row };
}

// ---------- 拖拽移动笔记 ----------
const dragging = ref(false);
// null = 无；"__root__" = 树空白处（移到根目录）；其余 = 文件夹相对路径。
const dragOver = ref<string | null>(null);

function isTreeDrag(e: DragEvent): boolean {
    return Array.from(e.dataTransfer?.types ?? []).includes(NOTE_DRAG_MIME);
}

/** acceptTreeDrag 只认树内笔记/文件夹拖拽：dragover 上 preventDefault 才允许 drop。 */
function acceptTreeDrag(e: DragEvent): boolean {
    if (!dragging.value || !isTreeDrag(e)) return false;
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
    return true;
}

function onNoteDragStart(row: Extract<TreeRow, { kind: "note" }>, e: DragEvent): void {
    dragging.value = true;
    if (!e.dataTransfer) return;
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData(NOTE_DRAG_MIME, encodeNoteDrag(row.folder, row.name));
    // 兜底：外部不识别自定义 MIME 的应用也至少能看到文本。
    e.dataTransfer.setData("text/plain", row.name);
}

function onFolderDragStart(row: Extract<TreeRow, { kind: "folder" }>, e: DragEvent): void {
    dragging.value = true;
    if (!e.dataTransfer) return;
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData(NOTE_DRAG_MIME, encodeFolderDrag(row.path));
    e.dataTransfer.setData("text/plain", row.name);
}

function onTreeDragEnd(): void {
    dragging.value = false;
    dragOver.value = null;
}

function onFolderDragOver(row: Extract<TreeRow, { kind: "folder" }>, e: DragEvent): void {
    if (!acceptTreeDrag(e)) return;
    e.stopPropagation();
    dragOver.value = row.path;
}

function onFolderDragLeave(row: Extract<TreeRow, { kind: "folder" }>, e: DragEvent): void {
    const to = e.relatedTarget as Node | null;
    const el = e.currentTarget as HTMLElement | null;
    if (to && el?.contains(to)) return;
    if (dragOver.value === row.path) dragOver.value = null;
}

async function onFolderDrop(row: Extract<TreeRow, { kind: "folder" }>, e: DragEvent): Promise<void> {
    if (!acceptTreeDrag(e)) return;
    e.stopPropagation();
    const raw = e.dataTransfer?.getData(NOTE_DRAG_MIME) ?? "";
    dragging.value = false;
    dragOver.value = null;
    const folder = decodeFolderDrag(raw);
    if (folder) {
        if (folder.path === row.path || row.path.startsWith(folder.path + "/")) {
            toast("不能移动到自身或其子文件夹", "error");
            return;
        }
        if (await moveFolderTo(folder.path, row.path)) remapCollapsedAfterMove(folder.path, row.path);
        return;
    }
    const note = decodeNoteDrag(raw);
    if (!note) return;
    if (note.folder === row.path) {
        toast("笔记已在该文件夹", "ok");
        return;
    }
    await moveNoteTo(note, row.path);
}

/** 树空白处（含笔记行冒泡）：drop = 移到根目录。 */
function onTreeDragOver(e: DragEvent): void {
    if (!acceptTreeDrag(e)) return;
    e.stopPropagation();
    dragOver.value = "__root__";
}

async function onTreeDrop(e: DragEvent): Promise<void> {
    if (!acceptTreeDrag(e)) return;
    e.stopPropagation();
    const raw = e.dataTransfer?.getData(NOTE_DRAG_MIME) ?? "";
    dragging.value = false;
    dragOver.value = null;
    const folder = decodeFolderDrag(raw);
    if (folder) {
        if (folder.path === "") {
            toast("文件夹已在根目录", "ok");
            return;
        }
        if (await moveFolderTo(folder.path, "")) remapCollapsedAfterMove(folder.path, "");
        return;
    }
    const note = decodeNoteDrag(raw);
    if (!note) return;
    if (note.folder === "") {
        toast("笔记已在根目录", "ok");
        return;
    }
    await moveNoteTo(note, "");
}

async function uploadImages(files: File[]): Promise<void> {
    const note = activeNote.value;
    if (!note || files.length === 0) return;
    for (const file of files) {
        if (file.size > MAX_PASTE_BYTES) {
            toast(`图片超过 50 MiB 上限：${file.name || "图片"}`, "error");
            continue;
        }
        try {
            const bytes = await fileToBytes(file);
            const rel = await api.NoteUploadAsset(file.name || "粘贴图片.png", bytesToBase64(bytes));
            const depth = note.folder ? note.folder.split("/").length : 0;
            // 资源落在笔记根目录 assets/；笔记在子目录时用 ../ 回到根再引用
            const mdPath = "../".repeat(depth) + rel;
            const alt = (file.name || "图片").replace(/\.[^.]+$/, "");
            const markdown = `![${alt}](${mdPath})`;
            if (editorRef.value) editorRef.value.insertText(markdown);
            else setContent(`${content.value}\n${markdown}\n`);
        } catch (err) {
            toast(`插入图片失败：${err instanceof Error ? err.message : String(err)}`, "error");
        }
    }
}

function onPaste(e: ClipboardEvent): void {
    if (!e.clipboardData) return;
    const { images } = classifyPaste(e.clipboardData);
    if (images.length === 0) return;
    e.preventDefault();
    void uploadImages(images);
}

function onDrop(e: DragEvent): void {
    const files = Array.from(e.dataTransfer?.files ?? []).filter((f) => f.type.startsWith("image/"));
    if (files.length > 0) void uploadImages(files);
}

function onKeydown(e: KeyboardEvent): void {
    if (!(e.ctrlKey || e.metaKey) || e.key.toLowerCase() !== "s") return;
    e.preventDefault();
    void saveNow();
}

let mql: MediaQueryList | null = null;
function syncSystemTheme(): void {
    dark.value = resolvedTheme(mode.value) === "dark";
}

watch(mode, syncSystemTheme);

onMounted(() => {
    syncSystemTheme();
    mql = window.matchMedia("(prefers-color-scheme: dark)");
    mql.addEventListener("change", syncSystemTheme);
    void refreshTree();
});

onBeforeUnmount(() => {
    mql?.removeEventListener("change", syncSystemTheme);
    window.removeEventListener("keydown", onMenuKeydown);
    void saveNow();
});
</script>

<template>
    <div class="notes-view" @paste.capture="onPaste" @dragover.prevent @drop.prevent="onDrop" @keydown="onKeydown">
        <aside class="notes-sidebar">
            <div class="side-actions">
                <button class="small primary" @click="createNote">＋ 新建笔记</button>
                <button class="small ghost" @click="createFolder">＋ 新建文件夹</button>
                <button
                    class="small ghost icon-btn"
                    :title="collapsed.size > 0 ? '全部展开' : '全部折叠'"
                    @click="toggleAllCollapse"
                >{{ collapsed.size > 0 ? "⊞" : "⊟" }}</button>
                <button class="small ghost icon-btn" title="刷新目录" @click="refreshTree">↻</button>
            </div>
            <input
                class="search-input"
                type="search"
                placeholder="全文检索标题与正文…"
                :value="query"
                @input="onSearchInput"
            />
            <div
                class="note-tree"
                :class="{ 'root-drop': dragOver === '__root__' }"
                role="tree"
                @dragover="onTreeDragOver"
                @drop="onTreeDrop"
            >
                <template v-for="row in rows" :key="row.key">
                    <div
                        v-if="row.kind === 'folder'"
                        class="tree-row folder-row"
                        :class="{ selected: isFolderSelected(row), 'drop-target': dragOver === row.path }"
                        :style="{ paddingLeft: 6 + row.depth * 14 + 'px' }"
                        draggable="true"
                        @click="onFolderRowClick(row)"
                        @contextmenu="onRowContextmenu(row, $event)"
                        @dragstart="onFolderDragStart(row, $event)"
                        @dragend="onTreeDragEnd"
                        @dragover="onFolderDragOver(row, $event)"
                        @dragleave="onFolderDragLeave(row, $event)"
                        @drop="onFolderDrop(row, $event)"
                    >
                        <button class="fold-btn" :aria-label="isCollapsed(row.path) ? '展开' : '折叠'" @click.stop="toggleCollapse(row.path)">
                            {{ isCollapsed(row.path) ? "▸" : "▾" }}
                        </button>
                        <svg class="row-icon" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
                            <path d="M2.5 6.5a1.5 1.5 0 0 1 1.5-1.5h3.4l1.5 2h7.1a1.5 1.5 0 0 1 1.5 1.5v6a1.5 1.5 0 0 1-1.5 1.5H4a1.5 1.5 0 0 1-1.5-1.5z" />
                        </svg>
                        <span class="row-name" @mouseenter="showTitleIfOverflow">{{ row.name }}</span>
                        <span class="row-count">{{ row.count }}</span>
                    </div>
                    <div
                        v-else
                        class="tree-row note-row"
                        :class="{ selected: isNoteSelected(row), 'multi-selected': isNoteMulti(row) }"
                        :style="{ paddingLeft: 6 + row.depth * 14 + 20 + 'px' }"
                        draggable="true"
                        @click="onNoteRowClick(row, $event)"
                        @contextmenu="onRowContextmenu(row, $event)"
                        @dragstart="onNoteDragStart(row, $event)"
                        @dragend="onTreeDragEnd"
                    >
                        <svg class="row-icon" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
                            <path d="M5 2.5h6.5L15.5 6.5V17a.5.5 0 0 1-.5.5H5a.5.5 0 0 1-.5-.5V3a.5.5 0 0 1 .5-.5z" />
                            <path d="M11 2.5v4h4" />
                        </svg>
                        <span class="row-name" @mouseenter="showTitleIfOverflow">{{ row.name }}</span>
                    </div>
                </template>
                <div v-if="rows.length === 0" class="tree-empty">
                    {{ query.trim() ? "没有匹配的笔记" : "还没有笔记" }}
                </div>
            </div>
            <div class="side-footer">
                <div class="footer-actions">
                    <button class="small ghost" :disabled="!selected || multiSelected.size > 0" @click="openRename">重命名</button>
                    <button class="small ghost" :disabled="!canMove" @click="openMove">移动到…</button>
                    <button class="small ghost danger" :disabled="!selected && multiSelected.size === 0" @click="onDeleteClick">删除</button>
                </div>
                <div v-if="multiSelected.size > 0" class="footer-count multi-count">
                    已选 {{ multiSelected.size }} 篇 · <button class="link-btn" @click="clearMultiSelected">清空</button>
                </div>
                <div v-else class="footer-count">
                    {{ noteTree?.notes.length ?? 0 }} 篇笔记 · {{ noteTree?.folders.length ?? 0 }} 个文件夹
                </div>
            </div>
        </aside>

        <section class="notes-main">
            <header class="notes-header">
                <h2 class="note-title">
                    {{ activeNote?.name ?? (selected?.kind === "folder" ? selected.name : "笔记") }}
                </h2>
                <div class="header-actions">
                    <button class="small ghost" :disabled="!activeNote" @click="insertSql">插入 SQL 块</button>
                    <button class="small ghost" @click="openAiChat">AI 助手</button>
                </div>
            </header>

            <div v-if="activeNote && viewMode !== 'preview'" class="format-bar" role="toolbar" aria-label="Markdown 格式">
                <template v-for="(group, groupIndex) in formatGroups" :key="groupIndex">
                    <span v-if="groupIndex > 0" class="format-sep" aria-hidden="true"></span>
                    <button
                        v-for="item in group"
                        :key="item.action"
                        class="format-btn"
                        type="button"
                        :title="item.title"
                        :aria-label="item.title"
                        @click="applyFormat(item.action)"
                    >{{ item.label }}</button>
                </template>
            </div>

            <div v-if="!activeNote" class="notes-empty">选择或新建一篇笔记</div>
            <div v-else class="notes-body">
                <div v-if="viewMode !== 'preview'" class="editor-pane">
                    <NoteEditor
                        ref="editorRef"
                        :model-value="content"
                        :dark="dark"
                        @update:model-value="setContent"
                    />
                </div>
                <div v-if="viewMode !== 'source'" class="preview-pane">
                    <!-- eslint-disable-next-line vue/no-v-html -- renderNoteMD 已 DOMPurify 消毒 -->
                    <div class="md-body" v-html="previewHtml"></div>
                </div>
            </div>

            <footer class="notes-status">
                <div class="status-left">
                    <template v-if="saveState === 'saving'">保存中…</template>
                    <template v-else-if="saveState === 'error'">
                        <button class="link-btn" @click="saveNow">保存失败（点击重试）</button>
                    </template>
                    <template v-else>
                        <span class="status-path">已保存到 {{ configDir }}</span>
                        <span v-if="updatedClock">· 更新于 {{ updatedClock }}</span>
                    </template>
                </div>
                <div class="status-right">
                    <div class="mode-seg">
                        <button :class="{ active: viewMode === 'split' }" @click="setViewMode('split')">双栏</button>
                        <button :class="{ active: viewMode === 'source' }" @click="setViewMode('source')">源码</button>
                        <button :class="{ active: viewMode === 'preview' }" @click="setViewMode('preview')">预览</button>
                    </div>
                    <span class="status-stats">{{ stats.chars }} 字 · {{ stats.lines }} 行</span>
                </div>
            </footer>
        </section>

        <div v-if="renameOpen" class="modal-overlay" @click.self="renameOpen = false">
            <div class="modal-card">
                <h3>重命名</h3>
                <input v-model="renameValue" class="modal-input" autofocus @keydown.enter.prevent="confirmRename" />
                <div class="modal-actions">
                    <button class="small ghost" @click="renameOpen = false">取消</button>
                    <button class="small primary" :disabled="renameBusy" @click="confirmRename">确定</button>
                </div>
            </div>
        </div>

        <div v-if="moveOpen" class="modal-overlay" @click.self="moveOpen = false">
            <div class="modal-card">
                <h3>移动到文件夹</h3>
                <div class="move-list" role="listbox" aria-label="目标文件夹">
                    <button
                        class="move-item"
                        :class="{ active: moveValue === '' }"
                        role="option"
                        :aria-selected="moveValue === ''"
                        @click="moveValue = ''"
                    >
                        根目录
                    </button>
                    <button
                        v-for="opt in folderOptions"
                        :key="opt.path"
                        class="move-item"
                        :class="{ active: moveValue === opt.path }"
                        role="option"
                        :aria-selected="moveValue === opt.path"
                        :style="{ paddingLeft: 12 + opt.depth * 16 + 'px' }"
                        @click="moveValue = opt.path"
                    >
                        {{ opt.name }}
                    </button>
                </div>
                <div class="modal-actions">
                    <button class="small ghost" @click="moveOpen = false">取消</button>
                    <button class="small primary" :disabled="moveBusy" @click="confirmMove">确定</button>
                </div>
            </div>
        </div>

        <div v-if="menu" class="ctx-overlay" @click="closeMenu" @contextmenu.prevent="closeMenu"></div>
        <div v-if="menu" class="ctx-menu" :style="menuStyle" role="menu">
            <button
                v-for="item in menuItems"
                :key="item.label"
                class="ctx-item"
                :class="{ danger: item.danger }"
                role="menuitem"
                @click="runMenuItem(item)"
            >
                {{ item.label }}
            </button>
        </div>
    </div>
</template>

<style scoped>
.notes-view {
    flex: 1;
    min-width: 0;
    min-height: 0;
    display: flex;
    overflow: hidden;
    color: var(--text);
}

/* ---------- 左侧目录 ---------- */
.notes-sidebar {
    width: 280px;
    flex: 0 0 280px;
    min-height: 0;
    display: flex;
    flex-direction: column;
    border-right: 1px solid var(--border);
    background: var(--card);
}
.side-actions {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 10px 10px 6px;
}
.icon-btn {
    margin-left: auto;
    font-size: 14px;
    line-height: 1;
}
.search-input {
    margin: 0 10px 8px;
    height: 28px;
    padding: 0 8px;
    font-size: 12.5px;
    color: var(--text);
    background: var(--bg);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    outline: none;
}
.search-input:focus {
    border-color: var(--primary);
}
.note-tree {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 0 6px 6px;
}
.tree-row {
    display: flex;
    align-items: center;
    gap: 4px;
    height: 28px;
    padding-right: 6px;
    border-radius: var(--radius-sm);
    cursor: pointer;
    font-size: 13px;
    color: var(--muted);
    user-select: none;
}
.tree-row:hover {
    background: var(--hover);
    color: var(--text);
}
.tree-row.selected {
    background: var(--primary-soft);
    color: var(--primary);
}
.tree-row.multi-selected {
    background: var(--selection);
    color: var(--text);
}
.tree-row.multi-selected .row-icon {
    color: var(--primary);
}
.fold-btn {
    width: 16px;
    height: 20px;
    padding: 0;
    border: 0;
    background: transparent;
    color: var(--faint);
    font-size: 10px;
    cursor: pointer;
}
.row-icon {
    width: 15px;
    height: 15px;
    flex: 0 0 15px;
    color: var(--faint);
}
.tree-row.selected .row-icon {
    color: var(--primary);
}
.row-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
}
.row-count {
    font-size: 11px;
    color: var(--faint);
    background: var(--bg);
    border-radius: 8px;
    padding: 0 6px;
    line-height: 16px;
}
.tree-empty {
    padding: 18px 10px;
    font-size: 12.5px;
    color: var(--faint);
    text-align: center;
}
.side-footer {
    border-top: 1px solid var(--border);
    padding: 8px 10px;
}
.footer-actions {
    display: flex;
    gap: 4px;
}
.footer-actions button {
    flex: 1;
}
button.danger {
    color: var(--danger);
}
button:disabled {
    opacity: 0.45;
    cursor: default;
}
.footer-count {
    margin-top: 6px;
    font-size: 11px;
    color: var(--faint);
}
.multi-count {
    color: var(--primary);
}

/* ---------- Markdown 快捷工具栏 ---------- */
.format-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 2px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    background: color-mix(in srgb, var(--bg) 55%, var(--card));
}
.format-btn {
    min-width: 26px;
    height: 24px;
    padding: 0 7px;
    border: 1px solid transparent;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--muted);
    font-size: 12px;
    line-height: 1;
    cursor: pointer;
}
.format-btn:hover {
    background: var(--hover);
    border-color: var(--border);
    color: var(--text);
}
.format-btn:focus-visible {
    outline: 2px solid var(--primary);
    outline-offset: 1px;
}
.format-sep {
    width: 1px;
    height: 16px;
    margin: 0 4px;
    background: var(--border);
}

/* ---------- 右侧编辑区 ---------- */
.notes-main {
    flex: 1;
    min-width: 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    background: var(--card);
}
.notes-header {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 44px;
    padding: 0 12px;
    border-bottom: 1px solid var(--border);
}
.note-title {
    flex: 1;
    min-width: 0;
    margin: 0;
    font-size: 14px;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
}
.header-actions {
    display: flex;
    align-items: center;
    gap: 6px;
}
.notes-empty {
    flex: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    color: var(--faint);
    font-size: 13px;
}
.notes-body {
    flex: 1;
    min-height: 0;
    display: flex;
}
.editor-pane,
.preview-pane {
    flex: 1;
    min-width: 0;
    min-height: 0;
    display: flex;
    overflow: hidden;
}
.preview-pane {
    overflow: auto;
    border-left: 1px solid var(--border);
    background: var(--bg);
}
.md-body {
    flex: 1;
    padding: 16px 20px;
    font-size: 14px;
    line-height: 1.75;
    color: var(--text);
    word-break: break-word;
}
.md-body :deep(h1),
.md-body :deep(h2),
.md-body :deep(h3),
.md-body :deep(h4) {
    margin: 1.1em 0 0.5em;
    line-height: 1.35;
}
.md-body :deep(h1) {
    font-size: 1.6em;
}
.md-body :deep(h2) {
    font-size: 1.35em;
}
.md-body :deep(h3) {
    font-size: 1.15em;
}
.md-body :deep(p) {
    margin: 0.6em 0;
}
.md-body :deep(pre) {
    padding: 10px 12px;
    background: var(--bg);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    overflow: auto;
}
.md-body :deep(code) {
    font-family: var(--font-mono, ui-monospace, SFMono-Regular, Consolas, monospace);
    font-size: 12.5px;
}
.md-body :deep(blockquote) {
    margin: 0.8em 0;
    padding: 2px 12px;
    color: var(--muted);
    border-left: 3px solid var(--border-strong);
}
.md-body :deep(table) {
    border-collapse: collapse;
    margin: 0.8em 0;
}
.md-body :deep(th),
.md-body :deep(td) {
    border: 1px solid var(--border);
    padding: 4px 10px;
}
.md-body :deep(img) {
    max-width: 100%;
}
.md-body :deep(a) {
    color: var(--primary);
}

/* ---------- 状态栏 ---------- */
.notes-status {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 26px;
    padding: 0 12px;
    border-top: 1px solid var(--border);
    font-size: 11.5px;
    color: var(--faint);
}
.status-left {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 4px;
    overflow: hidden;
    white-space: nowrap;
}
.status-path {
    overflow: hidden;
    text-overflow: ellipsis;
}
.link-btn {
    border: 0;
    padding: 0;
    background: transparent;
    color: var(--danger);
    font-size: 11.5px;
    cursor: pointer;
}
.status-right {
    display: flex;
    align-items: center;
    gap: 10px;
}
.mode-seg {
    display: inline-flex;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    overflow: hidden;
}
.mode-seg button {
    border: 0;
    padding: 1px 8px;
    background: transparent;
    color: var(--muted);
    font-size: 11px;
    cursor: pointer;
}
.mode-seg button.active {
    background: var(--primary-soft);
    color: var(--primary);
}

/* ---------- 轻量弹层 ---------- */
.modal-overlay {
    position: fixed;
    inset: 0;
    z-index: 60;
    display: flex;
    align-items: center;
    justify-content: center;
    background: rgba(10, 12, 20, 0.35);
}
.modal-card {
    width: 340px;
    padding: 16px;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    box-shadow: var(--shadow-md);
}
.modal-card h3 {
    margin: 0 0 10px;
    font-size: 14px;
}
.modal-input {
    width: 100%;
    height: 30px;
    padding: 0 8px;
    box-sizing: border-box;
    font-size: 13px;
    color: var(--text);
    background: var(--bg);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    outline: none;
}
.modal-input:focus {
    border-color: var(--primary);
}
.modal-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 14px;
}

/* ---------- 右键菜单与拖拽移动 ---------- */
.ctx-overlay {
    position: fixed;
    inset: 0;
    z-index: 90;
}
.ctx-menu {
    position: fixed;
    z-index: 91;
    min-width: 148px;
    padding: 4px;
    display: flex;
    flex-direction: column;
    gap: 2px;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    box-shadow: var(--shadow-md);
}
.ctx-item {
    height: 28px;
    padding: 0 10px;
    border: 0;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--text);
    font-size: 12.5px;
    text-align: left;
    cursor: pointer;
}
.ctx-item:hover {
    background: var(--hover);
}
.ctx-item.danger {
    color: var(--danger);
}
.tree-row.drop-target {
    outline: 1.5px dashed var(--primary);
    outline-offset: -1.5px;
    background: var(--primary-soft);
}
.note-tree.root-drop {
    outline: 1.5px dashed var(--primary);
    outline-offset: -3px;
    border-radius: var(--radius-sm);
}

/* ---------- 移动对话框文件夹列表 ---------- */
.move-list {
    max-height: 264px;
    overflow: auto;
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 4px;
    background: var(--bg);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
}
.move-item {
    height: 30px;
    padding: 0 12px;
    border: 0;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--text);
    font-size: 13px;
    text-align: left;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    cursor: pointer;
}
.move-item:hover {
    background: var(--hover);
}
.move-item.active {
    background: var(--primary-soft);
    color: var(--primary);
}
</style>
