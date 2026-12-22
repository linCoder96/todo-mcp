// 详情抽屉 + 编辑弹窗状态（对应旧 GUI beginEdit / openDetails 的缓冲模型）。
// 编辑缓冲独立持有：保存时按「与打开时原值比较」拼 TaskPatch 三态，
// 未改字段不写（saveEdit 口径逐字移植）。
import { ref } from "vue";
import * as api from "./wailsjs/todo-mcp/app/guiweb/taskservice";
import type { Comment, Task } from "./format";
import { decodeFieldValue, encodeFieldValue, fmtDate, fmtDateTime } from "./format";
import { fields, refresh, toast } from "./state";

export interface EditBuffer {
    id: string;
    title: string;
    titleOrig: string;
    remark: string;
    remarkOrig: string;
    priority: number;
    dueMs: number | null;
    startMs: number | null; // 开始日期零点（localDateLayout 口径）
    recurrence: string; // 定时规则（5 段 cron；空串 = 未定时）
    recurrenceOrig: string;
    runAt: number | null; // 单次执行时刻（与 recurrence 互斥；null = 非单次）
    runAtOrig: number | null;
    values: Record<string, string>;
    valuesOrig: Record<string, string>;
}

// 弹窗开合与缓冲（null = 关闭）。
export const edit = ref<EditBuffer | null>(null);
export const editSaving = ref(false);
export const editError = ref("");

// 详情抽屉（动态/附件）状态；与编辑弹窗可并存（抽屉内含编辑入口）。
export const detailTaskId = ref("");
export const detailComments = ref<Comment[]>([]);
export const detailLoading = ref(false);

// beginEdit 从任务快照建立缓冲；从 detail 抽屉打开时抽屉保持开。
export function beginEdit(task: Task) {
    editError.value = "";
    const values: Record<string, string> = {};
    const valuesOrig: Record<string, string> = {};
    for (const f of fields.value) {
        const text = decodeFieldValue(f, task.Values?.[f.name]);
        values[f.name] = text;
        valuesOrig[f.name] = text;
    }
    edit.value = {
        id: task.ID,
        title: task.Title,
        titleOrig: task.Title,
        remark: task.Description ?? "",
        remarkOrig: task.Description ?? "",
        priority: task.Priority,
        dueMs: task.DueAt,
        startMs: task.StartAt,
        recurrence: task.Recurrence ?? "",
        recurrenceOrig: task.Recurrence ?? "",
        runAt: task.RunAt ?? null,
        runAtOrig: task.RunAt ?? null,
        values,
        valuesOrig,
    };
}

export function cancelEdit() {
    edit.value = null;
    editError.value = "";
}

// 日期控件口径：datetime-local 的 value 是 "yyyy-MM-ddTHH:mm"，
// 与本地时间互转（time.ParseInLocation 等价：不引入时区漂移）。
function toLocalInput(ms: number | null): string {
    if (!ms) return "";
    const d = new Date(ms);
    const p = (n: number) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

function fromLocalInput(text: string): number | null {
    if (!text.trim()) return null;
    const ms = Date.parse(text);
    return Number.isNaN(ms) ? null : ms;
}

// saveEdit 移植：标题空白校验 → 三态补丁 → 全部字段先校验再落库。
export async function saveEdit(): Promise<boolean> {
    const buf = edit.value;
    if (!buf) return false;
    editError.value = "";

    // 标题是单行概念：连续空白折成一个空格（strings.Fields 等价）。
    const title = buf.title.trim().split(/\s+/).filter(Boolean).join(" ");
    if (!title) {
        editError.value = "任务标题不能为空白";
        return false;
    }
    // 日期控件已保证合法；这里仍兜底（用户可能直接改 DOM）。
    const patch: Record<string, unknown> = {
        title,
        priority: buf.priority,
        due_at: buf.dueMs === null ? null : new Date(buf.dueMs).toISOString(),
        start_at: buf.startMs === null ? null : new Date(buf.startMs).toISOString(), // 本地零点 → UTC RFC3339
    };
    const remark = buf.remark.trim();
    if (remark !== buf.remarkOrig.trim()) {
        patch.description = remark === "" ? null : remark;
    }
    // 定时规则：仅在与打开时不同才写；空串 = 显式清空（与 due_at null 同款三态）。
    const recurrence = buf.recurrence.trim();
    if (recurrence !== (buf.recurrenceOrig ?? "").trim()) {
        patch.recurrence = recurrence === "" ? null : recurrence;
    }
    // 单次执行：与打开时不同才写；时刻改动由 store 重置 run_fired_at。
    if (buf.runAt !== buf.runAtOrig) {
        patch.run_at = buf.runAt === null ? null : new Date(buf.runAt).toISOString();
    }
    const values: Record<string, unknown> = {};
    for (const f of fields.value) {
        const text = (buf.values[f.name] ?? "").trim();
        if (text === (buf.valuesOrig[f.name] ?? "").trim()) continue;
        if (text === "") {
            values[f.name] = null; // 显式清空
            continue;
        }
        try {
            values[f.name] = encodeFieldValue(f, text);
        } catch (err) {
            editError.value = `字段 ${f.name}：${err instanceof Error ? err.message : String(err)}`;
            return false;
        }
    }
    if (Object.keys(values).length > 0) patch.values = values;

    editSaving.value = true;
    try {
        await api.UpdateTask(buf.id, patch as never);
        cancelEdit();
        await refresh();
        return true;
    } catch (err) {
        editError.value = err instanceof Error ? err.message : String(err);
        return false;
    } finally {
        editSaving.value = false;
    }
}

// ---------- 详情抽屉（动态 + 附件） ----------

export async function openDetail(task: Task) {
    detailTaskId.value = task.ID;
    await loadComments();
}

export function closeDetail() {
    detailTaskId.value = "";
    detailComments.value = [];
}

export async function loadComments() {
    if (!detailTaskId.value) return;
    detailLoading.value = true;
    try {
        const list = await api.Comments(detailTaskId.value);
        detailComments.value = (list ?? []) as unknown as Comment[];
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        detailLoading.value = false;
    }
}

export async function postComment(body: string): Promise<boolean> {
    if (!detailTaskId.value || !body.trim()) return false;
    try {
        await api.AddComment(detailTaskId.value, body);
        await loadComments();
        await refresh(); // 行内「评 N」徽标同刷
        return true;
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
        return false;
    }
}

// 附件 URL：与 gui.go 的 attachmentRouter 路由同构。
export function attachmentURL(kind: "image" | "file", taskId: string, storedName: string): string {
    return `/attachment/${kind}/${encodeURIComponent(taskId)}/${encodeURIComponent(storedName)}`;
}

// 粘贴图片（bytes）：浏览器 paste 事件里取 image/png 的 ClipboardItem → base64。
export async function pasteImage(taskId: string, base64: string, name = "pasted.png"): Promise<boolean> {
    const binary = atob(base64);
    const bytes = new Uint8Array(binary.length);
    for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
    try {
        await api.AddImageBytes(taskId, name, bytes as never);
        await refresh();
        return true;
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
        return false;
    }
}

// 拖放/system picker 的图片与文件：原生路径走 store copy。
export async function attachImagePaths(taskId: string, paths: string[]): Promise<boolean> {
    try {
        for (const p of paths) await api.AddImageFile(taskId, p);
        await refresh();
        return true;
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
        return false;
    }
}

export async function attachFilePaths(taskId: string, paths: string[]): Promise<boolean> {
    try {
        for (const p of paths) await api.AddFileCopy(taskId, p);
        await refresh();
        return true;
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
        return false;
    }
}

export async function removeAttachment(kind: "image" | "file", taskId: string, id: string) {
    try {
        if (kind === "image") await api.RemoveImage(taskId, id);
        else await api.RemoveFile(taskId, id);
        await refresh();
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

// 供组件读取的只读工具（模板里用到的格式化函数集中导出）。
export const editFmt = { fmtDate, fmtDateTime, toLocalInput, fromLocalInput };

// 编辑弹窗开着时外部写入（MCP）不覆写本地缓冲：state.ts 的 tasks:changed
// 只刷新列表，详情抽屉的评论经 loadComments 按需重取。
export function refreshDetailOnTaskChanged() {
    if (detailTaskId.value) void loadComments();
}
