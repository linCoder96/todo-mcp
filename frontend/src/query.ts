// 查询构建（纯函数，无 wails 依赖）：旧 GUI buildQuery() 的 TS 移植。
// Tab→基础过滤、条件上限、搜索、排序、分组的映射口径逐字一致；
// store.Query 执行全部语义（design-viva.md §1.2 业务契约第 3 项继承）。

// wire 形状 = store.ListQuery 的 Go 字段名（无 json tag）。
export interface SortKey {
    Field: string;
    Desc: boolean;
}

export interface FilterCond {
    field: string;
    op: string;
    value?: unknown;
}

export interface ListQuery {
    Status?: number | null;
    Priority?: number | null;
    Archived?: boolean | null;
    Filters?: FilterCond[];
    Sort?: SortKey[];
    GroupBy?: string;
    Search?: string;
    Limit?: number;
    Offset?: number;
}

// TABS 状态页签（2026-12-10 五分口径：待开始=未完成且开始日期在未来；
// 进行中=未完成且已开始（无开始日期或开始≤今天）；已完成；全部；已归档）。
export const TABS = ["待开始", "进行中", "已完成", "全部", "已归档"] as const;
export type Tab = (typeof TABS)[number];

// MAX_CONDS 协议上限（MaxFilterCondCount），超限截断与旧 GUI 一致。
export const MAX_CONDS = 10;

// builtinFieldKeys 可筛选/排序/分组的内置字段池（page.go 同名变量）。
export const BUILTIN_FIELD_KEYS = ["title", "description", "priority", "due_at", "status", "created_at", "completed_at"] as const;

// FIELD_LABELS 内置字段的显示文案（fieldKeyLabel 移植 + 列头口径）。
export const FIELD_LABELS: Record<string, string> = {
    "": "无",
    title: "标题",
    description: "备注",
    priority: "优先级",
    due_at: "到期时间",
    status: "状态",
    created_at: "创建时间",
    completed_at: "完成时间",
    start_at: "开始日期",
    recurrence: "定时",
    archived_at: "归档时间",
};

export function fieldLabel(key: string): string {
    return FIELD_LABELS[key] ?? key;
}

// queryLimit 全量视图上限（旧 GUI buildQuery 的 Limit 1000）。
export const QUERY_LIMIT = 1000;

export interface QueryState {
    tab: Tab;
    conds: FilterCond[];
    sortField: string;
    sortDesc: boolean;
    groupBy: string;
    search: string;
}

// localEndOfDayRFC3339 当天 23:59:59.999 的本地时区 RFC3339（喂给 store 日期比较；
// store 的 rfc3339ToMs 接受任意偏移，归一化 UTC 毫秒）。
export function localEndOfDayRFC3339(now: number): string {
    const e = new Date(now);
    e.setHours(23, 59, 59, 999);
    const pad = (n: number) => String(n).padStart(2, "0");
    const off = -e.getTimezoneOffset();
    const sign = off >= 0 ? "+" : "-";
    const abs = Math.abs(off);
    return `${e.getFullYear()}-${pad(e.getMonth() + 1)}-${pad(e.getDate())}T${pad(e.getHours())}:${pad(e.getMinutes())}:${pad(e.getSeconds())}.${String(e.getMilliseconds()).padStart(3, "0")}${sign}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`;
}

// buildListQuery 状态 → store.ListQuery。
// now 参数保留签名（调用方与测试仍传），三态页签改为纯 status 值后不再使用。
export function buildListQuery(state: QueryState, _now: number = Date.now()): ListQuery {
    const q: ListQuery = { Limit: QUERY_LIMIT };
    // 页签语义全部下推 store。状态模型见 store/dto.go：Status 0=待开始 1=进行中 2=已完成。
    const tabCond: FilterCond[] = [];
    switch (state.tab) {
        case "待开始":
            q.Status = 0;
            break;
        case "进行中":
            q.Status = 1;
            break;
        case "已完成":
            q.Status = 2;
            break;
        case "已归档":
            q.Archived = true;
            break;
        default:
            break; // 全部：不过滤（store 默认口径=未归档）
    }
    if (tabCond.length > 0 || state.conds.length > 0) {
        q.Filters = [...tabCond, ...state.conds].slice(0, MAX_CONDS);
    }
    const text = state.search.trim();
    if (text) {
        q.Search = text;
    }
    if (state.sortField) {
        q.Sort = [{ Field: state.sortField, Desc: state.sortDesc }];
    }
    if (state.groupBy) {
        q.GroupBy = state.groupBy;
    }
    return q;
}

// OPS_BY_TYPE 每种字段类型可用的操作符（validateFilterOp 的白名单口径）。
export const OPS_BY_TYPE: Record<string, { op: string; label: string }[]> = {
    text: [
        { op: "eq", label: "等于" },
        { op: "contains", label: "包含" },
        { op: "empty", label: "为空" },
        { op: "not_empty", label: "非空" },
    ],
    single_select: [
        { op: "is", label: "是" },
        { op: "empty", label: "为空" },
        { op: "not_empty", label: "非空" },
    ],
    multi_select: [
        { op: "has", label: "包含选项" },
        { op: "empty", label: "为空" },
        { op: "not_empty", label: "非空" },
    ],
    number: [
        { op: "eq", label: "等于" },
        { op: "gt", label: "大于" },
        { op: "lt", label: "小于" },
        { op: "not_after", label: "为空或不晚于" },
        { op: "empty", label: "为空" },
        { op: "not_empty", label: "非空" },
    ],
    date: [
        { op: "before", label: "早于" },
        { op: "after", label: "晚于" },
        { op: "not_after", label: "为空或不晚于" },
        { op: "empty", label: "为空" },
        { op: "not_empty", label: "非空" },
    ],
};

// priorityText 内置优先级的筛选值文案（1 低 / 2 中 / 3 高）。
export const PRIORITY_CHOICES = [
    { value: 1, label: "低" },
    { value: 2, label: "中" },
    { value: 3, label: "高" },
];

// STATUS_CHOICES 状态筛选值（三态：待开始/进行中/已完成）。
export const STATUS_CHOICES = [
    { value: 0, label: "待开始" },
    { value: 1, label: "进行中" },
    { value: 2, label: "已完成" },
];

// condNeedsValue 空值类操作符不需要填值。
export function condNeedsValue(op: string): boolean {
    return op !== "empty" && op !== "not_empty";
}
