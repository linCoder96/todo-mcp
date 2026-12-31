// Markdown 笔记模块级单例（chat.ts 同款）：目录树、当前选中、正文编辑态、
// 自动保存（800ms 防抖）、检索、重命名/移动/删除动作与配置目录。
// 数据为真实 .md 文件（Go store 层管理），笔记改动不写 SQLite 任务表；
// 仅 AI/MCP 调用工具后会经 tasks:changed 事件触发目录树刷新。
import { ref, watch } from "vue";
import { Events } from "@wailsio/runtime";
import * as api from "./wailsjs/todo-mcp/app/guiweb/taskservice";
import type { NoteEntry, NoteTree } from "./wailsjs/todo-mcp/app/store";
import { toast } from "./state";
import { confirmAction } from "./confirm";
import { noteRel } from "./note-logic";

export type NoteSelection =
    | { kind: "note"; folder: string; name: string }
    | { kind: "folder"; folder: string; name: string };

export type NoteSaveState = "saved" | "saving" | "error";
export type NoteViewMode = "split" | "source" | "preview";

export const noteTree = ref<NoteTree | null>(null);
export const selected = ref<NoteSelection | null>(null);
// 多选集合（Ctrl/⌘+点击）：键为 noteRel（folder/name.md），与当前打开的单选 selected 相互独立。
export const multiSelected = ref<Set<string>>(new Set());
export const content = ref("");
export const dirty = ref(false);
export const saveState = ref<NoteSaveState>("saved");
export const savedAt = ref<number | null>(null);
export const query = ref("");
export const matched = ref<Set<string> | null>(null);
export const viewMode = ref<NoteViewMode>("split");
export const configDir = ref("");

export function setQuery(text: string): void {
    query.value = text;
}

export function setViewMode(m: NoteViewMode): void {
    viewMode.value = m;
}

export const AUTO_SAVE_MS = 800;
export const SEARCH_DEBOUNCE_MS = 250;

let saveTimer: number | null = null;
let searchTimer: number | null = null;
let saving: Promise<void> | null = null;
let searchSeq = 0;

function clearSaveTimer() {
    if (saveTimer !== null) {
        clearTimeout(saveTimer);
        saveTimer = null;
    }
}

function selectedNote(): { folder: string; name: string } | null {
    const s = selected.value;
    return s && s.kind === "note" ? { folder: s.folder, name: s.name } : null;
}

function joinFolder(parent: string, child: string): string {
    return parent ? `${parent}/${child}` : child;
}

function targetFolder(): string {
    const s = selected.value;
    if (!s) return "";
    if (s.kind === "folder") return joinFolder(s.folder, s.name);
    return s.folder;
}

function errorText(err: unknown): string {
    return err instanceof Error ? err.message : String(err);
}

function isExistsError(err: unknown): boolean {
    const text = errorText(err);
    return text.includes("已存在") || text.toLowerCase().includes("exist");
}

/** refreshTree 重新读取目录树与笔记目录配置，并校验当前选中仍存在。 */
export async function refreshTree(): Promise<void> {
    try {
        const [tree, cfg] = await Promise.all([api.NoteTree(), api.NoteConfigInfo()]);
        noteTree.value = tree;
        configDir.value = cfg?.dir ?? "";
        // 多选集合只保留仍存在的笔记（外部删除/AI 改动后不残留幻影项）。
        const aliveNotes = new Set((tree?.notes ?? []).map((n) => noteRel(n.folder, n.name)));
        const nextMulti = new Set([...multiSelected.value].filter((k) => aliveNotes.has(k)));
        if (nextMulti.size !== multiSelected.value.size) multiSelected.value = nextMulti;
        const s = selected.value;
        if (s) {
            if (s.kind === "note") {
                const entry = (tree?.notes ?? []).find((n) => n.folder === s.folder && n.name === s.name);
                if (!entry) {
                    selected.value = null;
                    content.value = "";
                    dirty.value = false;
                    saveState.value = "saved";
                } else if (!dirty.value) {
                    // 无脏改动时重读正文：外部编辑器/AI 改了文件，刷新要看得见。
                    // 有脏改动一律不动，避免把未保存输入覆盖掉。
                    const text = await api.NoteRead(s.folder, s.name);
                    if (content.value !== text) {
                        clearSaveTimer();
                        content.value = text;
                        savedAt.value = null;
                        saveState.value = "saved";
                    }
                }
            } else {
                const path = joinFolder(s.folder, s.name);
                if (!(tree?.folders ?? []).includes(path)) {
                    selected.value = null;
                }
            }
        }
        if (query.value.trim()) void search();
    } catch (err) {
        toast(`读取笔记目录失败：${errorText(err)}`, "error");
    }
}

/** selectNote 打开一篇笔记：先冲刷当前脏内容（保存失败则中止，避免丢改动）。 */
export async function selectNote(folder: string, name: string): Promise<void> {
    if (dirty.value) {
        await saveNow();
        if (dirty.value) return;
    }
    try {
        const text = await api.NoteRead(folder, name);
        clearSaveTimer();
        selected.value = { kind: "note", folder, name };
        content.value = text;
        dirty.value = false;
        saveState.value = "saved";
        savedAt.value = null;
    } catch (err) {
        toast(`读取笔记失败：${errorText(err)}`, "error");
    }
}

/** selectFolder 选中一个文件夹（供新建/重命名/删除定位）。 */
export function selectFolder(folder: string, name: string): void {
    selected.value = { kind: "folder", folder, name };
}

/** toggleMultiSelected 多选集合加选/减选一篇笔记（Ctrl/⌘+点击入口）。 */
export function toggleMultiSelected(folder: string, name: string): void {
    const key = noteRel(folder, name);
    const next = new Set(multiSelected.value);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    multiSelected.value = next;
}

/** clearMultiSelected 清空多选集合。 */
export function clearMultiSelected(): void {
    if (multiSelected.value.size > 0) multiSelected.value = new Set();
}

/** setContent 编辑正文：标记脏并重置 800ms 防抖自动保存。 */
export function setContent(text: string): void {
    content.value = text;
    dirty.value = true;
    clearSaveTimer();
    saveTimer = setTimeout(() => {
        saveTimer = null;
        void saveNow();
    }, AUTO_SAVE_MS);
}

/** saveNow 立即保存当前笔记（自动保存/切换前冲刷/Ctrl+S/卸载前）。 */
export function saveNow(): Promise<void> {
    if (saving) return saving;
    const target = selectedNote();
    if (!target || !dirty.value) return Promise.resolve();
    clearSaveTimer();
    saving = (async () => {
        const text = content.value;
        saveState.value = "saving";
        dirty.value = false;
        try {
            await api.NoteSave(target.folder, target.name, text);
            const cur = selectedNote();
            if (cur && cur.folder === target.folder && cur.name === target.name) {
                if (content.value === text) {
                    saveState.value = "saved";
                    savedAt.value = Date.now();
                } else {
                    // 保存期间又有新输入：保持脏态并再排一次防抖保存
                    dirty.value = true;
                    setContent(content.value);
                }
            }
        } catch (err) {
            dirty.value = true;
            saveState.value = "error";
            toast(`保存笔记失败：${errorText(err)}`, "error");
        }
    })();
    saving.finally(() => {
        saving = null;
    });
    return saving;
}

/** createNote 在目标文件夹新建「未命名笔记」（冲突依次 -2 / -3…）。 */
export async function createNote(): Promise<void> {
    const target = targetFolder();
    for (let i = 1; i <= 100; i++) {
        const name = i === 1 ? "未命名笔记" : `未命名笔记-${i}`;
        try {
            await api.NoteCreate(target, name, "");
            await refreshTree();
            await selectNote(target, name);
            return;
        } catch (err) {
            if (!isExistsError(err)) {
                toast(`新建笔记失败：${errorText(err)}`, "error");
                return;
            }
        }
    }
    toast("同名笔记过多，请先重命名现有笔记", "error");
}

/** createFolder 在目标文件夹下新建「新建文件夹」（冲突依次 -2 / -3…）。 */
export async function createFolder(): Promise<void> {
    const parent = targetFolder();
    for (let i = 1; i <= 100; i++) {
        const name = i === 1 ? "新建文件夹" : `新建文件夹-${i}`;
        try {
            await api.NoteFolderCreate(parent, name);
            await refreshTree();
            selected.value = { kind: "folder", folder: parent, name };
            return;
        } catch (err) {
            if (!isExistsError(err)) {
                toast(`新建文件夹失败：${errorText(err)}`, "error");
                return;
            }
        }
    }
    toast("同名文件夹过多，请先重命名现有文件夹", "error");
}

/** renameSelected 重命名当前选中的笔记或文件夹；返回是否成功（供弹层关闭判断）。 */
export async function renameSelected(newName: string): Promise<boolean> {
    const s = selected.value;
    if (!s) return false;
    const trimmed = newName.trim();
    if (!trimmed) {
        toast("名称不能为空", "error");
        return false;
    }
    try {
        if (s.kind === "note") {
            const old = { folder: s.folder, name: s.name };
            if (trimmed === old.name) return true;
            await api.NoteRename(old.folder, old.name, trimmed, "");
            await refreshTree();
            await selectNote(old.folder, trimmed);
            return true;
        }
        if (trimmed === s.name) return true;
        await api.NoteFolderRename(s.folder, s.name, trimmed);
        selected.value = { kind: "folder", folder: s.folder, name: trimmed };
        await refreshTree();
        return true;
    } catch (err) {
        toast(`重命名失败：${errorText(err)}`, "error");
        return false;
    }
}

/** moveNoteTo 移动指定笔记到目标文件夹（"" = 根目录）；返回是否成功。拖拽移动未选中笔记也走这里。 */
export async function moveNoteTo(src: { folder: string; name: string }, newFolder: string): Promise<boolean> {
    const folder = newFolder.trim().replace(/^\/+|\/+$/g, "");
    if (folder === src.folder) return true;
    // 仅当被移动笔记正是当前选中项时才跟随选中，避免拖拽未选中笔记顶掉用户正在读的内容
    const wasSelected =
        selected.value?.kind === "note" && selected.value.folder === src.folder && selected.value.name === src.name;
    try {
        if (dirty.value) {
            await saveNow();
            if (dirty.value) return false;
        }
        // store 约定：newFolder 空串 = 不移动；"/" 哨兵 = 移到根目录
        await api.NoteRename(src.folder, src.name, "", folder === "" ? "/" : folder);
        await refreshTree();
        if (wasSelected) await selectNote(folder, src.name);
        return true;
    } catch (err) {
        toast(`移动失败：${errorText(err)}`, "error");
        return false;
    }
}

/** moveFolderTo 移动文件夹（含子树）到新父目录（"" = 根目录）；返回是否成功。
 *  拖拽文件夹走这里。打开的笔记/选中的文件夹若在被移动的子树内，先冲刷脏
 *  内容，移动后把选中项换算到新路径跟随（避免顶掉用户正在读的内容）。 */
export async function moveFolderTo(path: string, newParent: string): Promise<boolean> {
    const parent = newParent.trim().replace(/^\/+|\/+$/g, "");
    const name = path.includes("/") ? path.slice(path.lastIndexOf("/") + 1) : path;
    const newFolder = parent ? `${parent}/${name}` : name;
    // 拖到自身（前端已拦）或自身所在父目录（newFolder == path）→ 无操作
    if (parent === path || newFolder === path) return true;

    const s = selected.value;
    const selNote = s?.kind === "note" ? s : null;
    const selFolder = s?.kind === "folder" ? s : null;
    const selFolderCur = selFolder
        ? selFolder.folder ? `${selFolder.folder}/${selFolder.name}` : selFolder.name
        : "";
    const noteAffected = !!selNote &&
        (selNote.folder === path || selNote.folder.startsWith(path + "/"));
    const folderAffected = !!selFolder &&
        (selFolderCur === path || selFolderCur.startsWith(path + "/"));
    // 打开的是子树内笔记且有未保存内容：先保存再移动，否则移走后文件路径变了会丢改动
    if (noteAffected && dirty.value) {
        await saveNow();
        if (dirty.value) return false;
    }
    try {
        await api.NoteFolderMove(path, parent);
        await refreshTree();
        if (selNote && noteAffected) {
            const rest = selNote.folder.slice(path.length + 1);
            await selectNote(newFolder ? `${newFolder}/${rest}` : rest, selNote.name);
        } else if (selFolder && folderAffected) {
            const cur = selFolder.folder ? `${selFolder.folder}/${selFolder.name}` : selFolder.name;
            const rest = cur.slice(path.length + 1);
            const nf = newFolder ? `${newFolder}/${rest}` : rest;
            const nfParent = nf.includes("/") ? nf.slice(0, nf.lastIndexOf("/")) : "";
            const nfName = nf.slice(nf.lastIndexOf("/") + 1);
            selected.value = { kind: "folder", folder: nfParent, name: nfName };
        }
        return true;
    } catch (err) {
        toast(`移动失败：${errorText(err)}`, "error");
        return false;
    }
}

/** moveSelected 移动当前选中的笔记到目标文件夹（"" = 根目录）；返回是否成功。 */
export async function moveSelected(newFolder: string): Promise<boolean> {
    const s = selected.value;
    if (!s || s.kind !== "note") return false;
    return moveNoteTo({ folder: s.folder, name: s.name }, newFolder);
}

/** deleteMultiSelected 批量删除多选笔记（二次确认；逐篇移入 .trash，失败计数汇总）。 */
export async function deleteMultiSelected(): Promise<void> {
    const keys = [...multiSelected.value];
    if (keys.length === 0) return;
    const ok = await confirmAction(`确定删除选中的 ${keys.length} 篇笔记吗？\n\n删除后会移入笔记目录下的 .trash/，不会物理清除。`, "删除");
    if (!ok) return;
    const map = new Map((noteTree.value?.notes ?? []).map((n) => [noteRel(n.folder, n.name), n]));
    let failed = 0;
    for (const key of keys) {
        const n = map.get(key);
        if (!n) continue;
        const cur = selectedNote();
        if (cur && cur.folder === n.folder && cur.name === n.name) clearSaveTimer();
        try {
            await api.NoteDelete(n.folder, n.name);
        } catch {
            failed++;
        }
    }
    multiSelected.value = new Set();
    const cur = selectedNote();
    if (cur && keys.includes(noteRel(cur.folder, cur.name))) {
        selected.value = null;
        content.value = "";
        dirty.value = false;
        saveState.value = "saved";
    }
    await refreshTree();
    if (failed > 0) toast(`有 ${failed} 篇笔记删除失败`, "error");
}

/** moveMultiSelected 批量移动多选笔记到目标文件夹（"" = 根目录）；清空多选并返回是否全部成功。 */
export async function moveMultiSelected(newFolder: string): Promise<boolean> {
    const keys = [...multiSelected.value];
    if (keys.length === 0) return false;
    const map = new Map((noteTree.value?.notes ?? []).map((n) => [noteRel(n.folder, n.name), n]));
    let allOk = true;
    for (const key of keys) {
        const n = map.get(key);
        if (!n) continue;
        allOk = (await moveNoteTo({ folder: n.folder, name: n.name }, newFolder)) && allOk;
    }
    // 全部成功才清空多选；部分失败保留剩余项（已成功项的新 rel 在 refreshTree 剪枝时已自动移除），
    // 对话框保持打开可重试，不会错误回落到单选分支。
    if (allOk) multiSelected.value = new Set();
    return allOk;
}

/** deleteSelected 删除当前选中的笔记或文件夹（二次确认；笔记移入 .trash）。 */
export async function deleteSelected(): Promise<void> {
    const s = selected.value;
    if (!s) return;
    const label = s.kind === "note" ? `笔记「${s.name}」` : `文件夹「${s.name}」及其全部内容`;
    const ok = await confirmAction(`确定删除${label}吗？\n\n删除后会移入笔记目录下的 .trash/，不会物理清除。`, "删除");
    if (!ok) return;
    try {
        if (s.kind === "note") {
            clearSaveTimer();
            await api.NoteDelete(s.folder, s.name);
            const cur = selectedNote();
            if (cur && cur.folder === s.folder && cur.name === s.name) {
                selected.value = null;
                content.value = "";
                dirty.value = false;
                saveState.value = "saved";
            }
        } else {
            const path = joinFolder(s.folder, s.name);
            await api.NoteFolderDelete(s.folder, s.name);
            const cur = selected.value;
            if (cur) {
                const curPath = cur.kind === "folder" ? joinFolder(cur.folder, cur.name) : joinFolder(cur.folder, cur.name);
                if (cur.kind === "note" && curPath.startsWith(path + "/")) {
                    selected.value = null;
                    content.value = "";
                    dirty.value = false;
                    saveState.value = "saved";
                } else if (cur.kind === "folder" && (curPath === path || curPath.startsWith(path + "/"))) {
                    selected.value = null;
                }
            }
        }
        await refreshTree();
    } catch (err) {
        toast(`删除失败：${errorText(err)}`, "error");
    }
}

/** search 按 query 全文检索（250ms 防抖）：空查询清空过滤；命中集合按 rel 记。 */
export async function search(): Promise<void> {
    if (searchTimer !== null) {
        clearTimeout(searchTimer);
        searchTimer = null;
    }
    const q = query.value.trim();
    if (!q) {
        matched.value = null;
        return;
    }
    const seq = ++searchSeq;
    try {
        const notes: NoteEntry[] = await api.NoteSearch(q);
        if (seq !== searchSeq) return;
        matched.value = new Set(notes.map((n) => noteRel(n.folder, n.name)));
    } catch (err) {
        if (seq !== searchSeq) return;
        toast(`检索失败：${errorText(err)}`, "error");
    }
}

watch(query, () => {
    if (searchTimer !== null) clearTimeout(searchTimer);
    const q = query.value.trim();
    if (!q) {
        searchSeq++;
        matched.value = null;
        return;
    }
    searchTimer = setTimeout(() => {
        searchTimer = null;
        void search();
    }, SEARCH_DEBOUNCE_MS);
});

let inited = false;
/** initNotes 注册 tasks:changed 监听（AI/MCP 调笔记工具后刷新目录树）。 */
export function initNotes(): void {
    if (inited) return;
    inited = true;
    let refreshTimer: number | null = null;
    Events.On("tasks:changed", () => {
        if (refreshTimer !== null) return;
        refreshTimer = setTimeout(() => {
            refreshTimer = null;
            void refreshTree();
        }, 300);
    });
}
