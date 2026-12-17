<script setup lang="ts">
// 笔记板块：左侧目录树（文件夹 + 笔记，全文检索过滤）+ 右侧编辑/预览。
// 编辑器 CodeMirror 6；预览与 AI 聊天共用 markdown.ts 渲染口径，图片按笔记
// 相对路径重写到 /notefile/。自动保存 800ms 防抖（notes.ts），切换/卸载前冲刷。
// 粘贴/拖入图片落笔记目录 assets/，Markdown 用相对路径引用。
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import * as api from "../wailsjs/todo-mcp/app/guiweb/taskservice";
import { mode, resolvedTheme } from "../theme";
import { toast } from "../state";
import { chatOpen } from "../chat";
import { formatClock } from "../chat-logic";
import { bytesToBase64, classifyPaste, fileToBytes, MAX_PASTE_BYTES } from "../clipboard";
import { renderNoteMD } from "../markdown";
import { countStats, filterNoteTree, parseNoteTree, type NoteFormatAction, type NoteNode } from "../note-logic";
import NoteEditor from "./NoteEditor.vue";
import {
    configDir,
    content,
    createFolder,
    createNote,
    deleteSelected,
    matched,
    moveSelected,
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

const canMove = computed(() => !!activeNote.value);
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
    const note = activeNote.value;
    if (!note) return;
    moveValue.value = note.folder;
    moveOpen.value = true;
}

async function confirmMove(): Promise<void> {
    if (moveBusy.value) return;
    moveBusy.value = true;
    try {
        if (await moveSelected(moveValue.value)) moveOpen.value = false;
    } finally {
        moveBusy.value = false;
    }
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
    void saveNow();
});
</script>

<template>
    <div class="notes-view" @paste.capture="onPaste" @dragover.prevent @drop.prevent="onDrop" @keydown="onKeydown">
        <aside class="notes-sidebar">
            <div class="side-actions">
                <button class="small primary" @click="createNote">＋ 新建笔记</button>
                <button class="small ghost" @click="createFolder">＋ 新建文件夹</button>
                <button class="small ghost icon-btn" title="刷新目录" @click="refreshTree">↻</button>
            </div>
            <input
                class="search-input"
                type="search"
                placeholder="全文检索标题与正文…"
                :value="query"
                @input="onSearchInput"
            />
            <div class="note-tree" role="tree">
                <template v-for="row in rows" :key="row.key">
                    <div
                        v-if="row.kind === 'folder'"
                        class="tree-row folder-row"
                        :class="{ selected: isFolderSelected(row) }"
                        :style="{ paddingLeft: 6 + row.depth * 14 + 'px' }"
                        @click="selectFolder(row.folder, row.name)"
                    >
                        <button class="fold-btn" :aria-label="isCollapsed(row.path) ? '展开' : '折叠'" @click.stop="toggleCollapse(row.path)">
                            {{ isCollapsed(row.path) ? "▸" : "▾" }}
                        </button>
                        <svg class="row-icon" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
                            <path d="M2.5 6.5a1.5 1.5 0 0 1 1.5-1.5h3.4l1.5 2h7.1a1.5 1.5 0 0 1 1.5 1.5v6a1.5 1.5 0 0 1-1.5 1.5H4a1.5 1.5 0 0 1-1.5-1.5z" />
                        </svg>
                        <span class="row-name">{{ row.name }}</span>
                        <span class="row-count">{{ row.count }}</span>
                    </div>
                    <div
                        v-else
                        class="tree-row note-row"
                        :class="{ selected: isNoteSelected(row) }"
                        :style="{ paddingLeft: 6 + row.depth * 14 + 20 + 'px' }"
                        @click="selectNote(row.folder, row.name)"
                    >
                        <svg class="row-icon" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
                            <path d="M5 2.5h6.5L15.5 6.5V17a.5.5 0 0 1-.5.5H5a.5.5 0 0 1-.5-.5V3a.5.5 0 0 1 .5-.5z" />
                            <path d="M11 2.5v4h4" />
                        </svg>
                        <span class="row-name">{{ row.name }}</span>
                    </div>
                </template>
                <div v-if="rows.length === 0" class="tree-empty">
                    {{ query.trim() ? "没有匹配的笔记" : "还没有笔记" }}
                </div>
            </div>
            <div class="side-footer">
                <div class="footer-actions">
                    <button class="small ghost" :disabled="!selected" @click="openRename">重命名</button>
                    <button class="small ghost" :disabled="!canMove" @click="openMove">移动到…</button>
                    <button class="small ghost danger" :disabled="!selected" @click="deleteSelected">删除</button>
                </div>
                <div class="footer-count">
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
                    <details class="more">
                        <summary class="small ghost more-summary">更多 ▾</summary>
                        <div class="more-menu">
                            <button class="small ghost" :disabled="!activeNote" @click="exportNote">导出 Markdown</button>
                            <button class="small ghost" @click="openNotesDir">打开笔记目录</button>
                        </div>
                    </details>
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
                <input
                    v-model="moveValue"
                    class="modal-input"
                    placeholder="目标文件夹（留空 = 根目录，如：工作/周报）"
                    @keydown.enter.prevent="confirmMove"
                />
                <div class="modal-actions">
                    <button class="small ghost" @click="moveOpen = false">取消</button>
                    <button class="small primary" :disabled="moveBusy" @click="confirmMove">确定</button>
                </div>
            </div>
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
.more {
    position: relative;
}
.more-summary {
    list-style: none;
    cursor: pointer;
}
.more-summary::-webkit-details-marker {
    display: none;
}
.more-menu {
    position: absolute;
    right: 0;
    top: calc(100% + 4px);
    z-index: 20;
    padding: 4px;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    box-shadow: var(--shadow-md);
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
</style>
