// 仪表盘纯逻辑：四指标卡 + 分维度柱状统计。
// 移植 app/gui/dashboard.go 的 refreshDashMetrics / countByDimension：
// - 指标基于未归档任务；进行中/已完成/逾期/今天到期（本地日历日）。
// - 内置维度：状态 / 优先级 / 到期情况；自定义字段按取值动态分桶
//   （按数量降序、同数按名称，至多 8 类）。
import type { Field, Task } from "./format";
import { fieldValueLabel, PRIORITY_LABELS } from "./format";

export interface Bucket {
    label: string;
    count: number;
}

export interface Metrics {
    active: number;
    done: number;
    overdue: number;
    dueToday: number;
    total: number;
    doneRatio: string;
}

export function computeMetrics(tasks: Task[], now = Date.now()): Metrics {
    const todayEnd = new Date(now);
    todayEnd.setHours(24, 0, 0, 0);
    let active = 0, done = 0, overdue = 0, dueToday = 0;
    for (const t of tasks) {
        if (t.Status === 2) { done++; continue; }
        // 未完成（待开始 + 进行中）计入 active 卡（描述=未完成的任务数），逾期/今天基数同源。
        active++;
        if (t.DueAt === null) continue;
        if (t.DueAt < now) overdue++;
        else if (t.DueAt < todayEnd.getTime()) dueToday++;
    }
    const total = active + done;
    return {
        active, done, overdue, dueToday, total,
        doneRatio: total > 0 ? `完成率 ${Math.round(done * 100 / total)}%` : "暂无任务",
    };
}

export const DASH_DIMENSIONS = [
    { key: "status", label: "状态" },
    { key: "priority", label: "优先级" },
    { key: "due", label: "到期情况" },
] as const;

export type DashDimension = string;

export function dimensionLabel(dim: DashDimension, fields: Field[]): string {
    if (dim === "status") return "状态";
    if (dim === "priority") return "优先级";
    if (dim === "due") return "到期情况";
    return fields.find((f) => f.id === dim)?.name ?? dim;
}

export function allDimensions(fields: Field[]): DashDimension[] {
    return [...DASH_DIMENSIONS.map((d) => d.key), ...fields.map((f) => f.id)];
}

// countByDimension 内置维度 + 自定义字段。
export function countByDimension(tasks: Task[], dim: DashDimension, fields: Field[], now = Date.now()): Bucket[] {
    const todayEnd = new Date(now);
    todayEnd.setHours(24, 0, 0, 0);

    if (dim === "status") {
        const pending = tasks.filter((t) => t.Status === 0).length;
        const active = tasks.filter((t) => t.Status === 1).length;
        const done = tasks.filter((t) => t.Status === 2).length;
        return [
            { label: "待开始", count: pending },
            { label: "进行中", count: active },
            { label: "已完成", count: done },
        ];
    }
    if (dim === "priority") {
        const counts = [0, 0, 0, 0];
        for (const t of tasks) if (t.Priority >= 0 && t.Priority < 4) counts[t.Priority]++;
        return counts.map((count, i) => ({ label: PRIORITY_LABELS[i], count }));
    }
    if (dim === "due") {
        const counts = [0, 0, 0, 0, 0]; // 无期限 / 已逾期 / 今天到期 / 未来 / 已完成
        for (const t of tasks) {
            if (t.Status === 2) counts[4]++;
            else if (t.DueAt === null) counts[0]++;
            else if (t.DueAt < now) counts[1]++;
            else if (t.DueAt < todayEnd.getTime()) counts[2]++;
            else counts[3]++;
        }
        return ["无期限", "已逾期", "今天到期", "未来", "已完成"].map((label, i) => ({ label, count: counts[i] }));
    }

    const field = fields.find((f) => f.id === dim);
    if (!field) return [];
    const counts = new Map<string, number>();
    for (const t of tasks) {
        const raw = t.Values?.[field.name];
        const label = fieldValueLabel(field, raw) || "未设置";
        counts.set(label, (counts.get(label) ?? 0) + 1);
    }
    return [...counts.entries()]
        .map(([label, count]) => ({ label, count }))
        .sort((a, b) => b.count - a.count || a.label.localeCompare(b.label))
        .slice(0, 8);
}
