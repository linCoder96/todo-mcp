// 显示格式与字段值编解码：从 app/gui（fields_model.go / model.go）逐字移植，
// 保证 web 版与 Viva 版同一份数据呈现同一口径。

export type FieldType = "text" | "single_select" | "multi_select" | "number" | "date";
export type FieldDisplay = "plain" | "percent" | "currency" | "progress";

// FieldDTO 与生成 bindings 里的模型一致（json tag 命名）。
export interface Field {
    id: string;
    name: string;
    type: FieldType;
    display: FieldDisplay;
    choices?: string[];
    position: number;
}

// Task 的 wire 形状 = store.Task 的 Go 字段名（无 json tag）。
export interface Task {
    ID: string;
    Title: string;
    Description: string | null;
    /** 父任务 id（2026-12-11 父子任务）：null = 顶层任务；单层口径（最深两层） */
    ParentID: string | null;
    Priority: number;
    DueAt: number | null;
    StartAt: number | null;
    /** 定时/重复规则（2026-12-15）：标准 5 段 cron「分 时 日 月 周」；null/空 = 未定时 */
    Recurrence: string | null;
    Status: number;
    ArchivedAt: number | null;
    CompletedAt: number | null;
    CreatedAt: number;
    UpdatedAt: number;
    Values: Record<string, unknown> | null;
    Images: Attachment[] | null;
    Files: Attachment[] | null;
    CommentCount: number;
}

// 附件元数据（store.TaskImage / TaskFile 的 wire 形状是 Go 字段名）。
export interface Attachment {
    ID: string;
    TaskID: string;
    FileName: string;
    StoredName: string;
    Mime?: string;
    Kind?: string;
    SrcPath?: string;
    Size: number;
    Position: number;
    CreatedAt: number;
}

// 评论（store.TaskComment，Go 字段名 wire）。
export interface Comment {
    ID: string;
    TaskID: string;
    Author: string;
    Source: "gui" | "mcp";
    Body: string;
    CreatedAt: number;
}

export const PRIORITY_LABELS = ["无", "低", "中", "高"] as const;

const pad2 = (n: number) => String(n).padStart(2, "0");

// "yyyy-MM-dd HH:mm" 本地时区（localTimeLayout 口径）。
export function fmtDateTime(ms: number | null | undefined): string {
    if (!ms) return "";
    const d = new Date(ms);
    return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

// "yyyy-MM-dd" 本地时区（自定义 date 字段单元格的显示口径）。
export function fmtDate(ms: number | null | undefined): string {
    if (!ms) return "";
    const d = new Date(ms);
    return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
}

// dueToday/overdue 判定（refresh() 的 toView 口径）：以本地日历日为界。
// 三态下「未完成」= 待开始(0) 或 进行中(1)，即 Status !== 2（已完成）。
export function dueFlags(task: Pick<Task, "DueAt" | "Status">, now = Date.now()): { overdue: boolean; dueToday: boolean } {
    if (!task.DueAt) return { overdue: false, dueToday: false };
    const unfinished = task.Status !== 2;
    const overdue = unfinished && task.DueAt < now;
    // 「今天」界从 now 派生（调用方传 Date.now() 时与运行时一致；可测确定性）。
    const lo = new Date(now);
    lo.setHours(0, 0, 0, 0);
    const hi = lo.getTime() + 24 * 3600 * 1000;
    const dueToday = unfinished && task.DueAt >= lo.getTime() && task.DueAt < hi;
    return { overdue, dueToday };
}

// colRemaining「时间」列文案：仅逾期/今天到期有字（Viva 同口径）。
export function remainingLabel(task: Pick<Task, "DueAt" | "Status">, now = Date.now()): string {
    const { overdue, dueToday } = dueFlags(task, now);
    if (overdue) return "已逾期";
    if (dueToday) return "今天到期";
    return "";
}

// fieldValueLabel 自定义字段值的显示文本（fieldValueLabel 移植）。
export function fieldValueLabel(field: Field, raw: unknown): string {
    if (raw === null || raw === undefined) return "";
    switch (field.type) {
        case "text":
        case "single_select":
            return typeof raw === "string" ? raw : String(raw);
        case "multi_select":
            return Array.isArray(raw) ? raw.join("、") : String(raw);
        case "number": {
            if (typeof raw !== "number") return String(raw);
            switch (field.display) {
                case "percent": return `${raw.toFixed(1)}%`;
                case "currency": return `¥${raw.toFixed(2)}`;
                case "progress": return `进度 ${Math.round(raw)}%`;
                default: return String(raw);
            }
        }
        case "date": {
            if (typeof raw !== "string") return String(raw);
            const ms = Date.parse(raw);
            return Number.isNaN(ms) ? raw : fmtDate(ms);
        }
    }
}

// decodeFieldValue 把协议 JSON 值转为编辑器文本（decodeCustomText 移植）。
export function decodeFieldValue(field: Field, raw: unknown): string {
    if (raw === null || raw === undefined) return "";
    switch (field.type) {
        case "number":
            return typeof raw === "number" ? String(raw) : String(raw);
        case "multi_select":
            return Array.isArray(raw) ? raw.map((s) => String(s).trim()).filter(Boolean).join(",") : String(raw);
        case "date":
            return typeof raw === "string" && !Number.isNaN(Date.parse(raw)) ? fmtDateTime(Date.parse(raw)) : String(raw);
        default:
            return typeof raw === "string" ? raw : String(raw);
    }
}

// encodeFieldValue 把编辑器文本按字段类型编码为协议值（encodeCustomValue 移植）。
// 失败抛中文错误（与旧 GUI 同文案），调用方展示且不落库。
export function encodeFieldValue(field: Field, text: string): unknown {
    const t = text.trim();
    switch (field.type) {
        case "number": {
            const num = Number(t);
            if (t === "" || Number.isNaN(num)) throw new Error(`需要数字，收到 ${JSON.stringify(text)}`);
            return num;
        }
        case "multi_select": {
            const items = t.split(",").map((s) => s.trim()).filter(Boolean);
            if (items.length === 0) throw new Error("至少需要一个选项（逗号分隔）");
            return items;
        }
        case "date": {
            // 编辑器口径 "yyyy-MM-dd HH:mm"（datetime-local 控件同构）
            const m = /^(\d{4})-(\d{2})-(\d{2})[T ](\d{2}):(\d{2})$/.exec(t);
            if (!m) throw new Error("日期格式应为 2006-01-02 15:04");
            const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]), Number(m[4]), Number(m[5]));
            if (Number.isNaN(d.getTime())) throw new Error("日期格式应为 2006-01-02 15:04");
            return d.toISOString();
        }
        default:
            return t;
    }
}

// toDatetimeLocal / fromDatetimeLocal：datetime-local 控件与毫秒互转。
export function toDatetimeLocal(ms: number | null | undefined): string {
    if (!ms) return "";
    const d = new Date(ms);
    return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

export function fromDatetimeLocal(text: string): number | null {
    if (!text) return null;
    const ms = Date.parse(text);
    return Number.isNaN(ms) ? null : ms;
}
