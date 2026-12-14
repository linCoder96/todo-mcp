// 父子任务的视图分组纯逻辑（2026-12-11-task-parent-child）。
// 零 IO、确定性（nlparse/chat-logic 同款纪律）：输入平铺任务序列，输出
// 「父行 + 其子行」的视图序列，供 TaskTable 渲染缩进层级与进度徽标。
// 语义口径：父保持原有排序位置，子紧随父后（按 id 序 = 创建序，UUIDv7 字典序）；
// 父不在结果集时子任务按原位置平铺显示（搜索/筛选命中的场景，不追父链）。
import type { Task } from "./format";

export interface SubtaskRow {
    task: Task;
    /** 缩进层级：0 = 顶层（含父任务与父缺失的孤儿），1 = 子任务 */
    depth: 0 | 1;
    /** depth=1 时指向父任务（展开/收起判定用） */
    parent: Task | null;
    /** 仅 depth=0 且有子任务时非空：子任务进度 */
    progress: { done: number; total: number } | null;
}

// childProgressByParent 父任务 id → 子任务进度（平铺视图父行徽标口径）。
// 口径与 groupSubtaskRows 一致：父不在结果集时不计（孤儿不产生进度）。
export function childProgressByParent(tasks: Task[]): Map<string, { done: number; total: number }> {
    const byId = new Set(tasks.map((t) => t.ID));
    const stats = new Map<string, { done: number; total: number }>();
    for (const t of tasks) {
        if (!t.ParentID || !byId.has(t.ParentID)) continue;
        const cur = stats.get(t.ParentID) ?? { done: 0, total: 0 };
        cur.total += 1;
        if (t.Status === 2) cur.done += 1;
        stats.set(t.ParentID, cur);
    }
    return stats;
}

export interface GroupSubtaskRow {
    task: Task;
    /** 父在原结果集中的序号（组内排序与显示序号复用） */
    index: number;
    /** 0 = 顶层，1 = 子任务缩进行 */
    depth: 0 | 1;
}

// groupSubtasksInGroup 把单个分组的平铺任务序列重排为「父 + 紧随其子」的包含序列。
// 分组模式下父在哪个组，子就跟到哪个组——子任务不按分组字段独立成行、不参与
// 组内排序（用户实测反馈：子任务独立参与父级排序，包含关系丢失）。父不在结果集
// 的子任务视作孤儿，留在原组按原序平铺（与 groupSubtaskRows 的孤儿口径一致）。
// 入参已按 store 排序规则排好；子按 id（创建序）输出，父保持其原有位置。
export function groupSubtasksInGroup(tasks: Task[]): GroupSubtaskRow[] {
    const byId = new Set(tasks.map((t) => t.ID));
    const rows: GroupSubtaskRow[] = [];
    for (let i = 0; i < tasks.length; i++) {
        const t = tasks[i];
        // 有父且父在当前结果集 → 由父那一行负责输出，本轮跳过。
        if (t.ParentID && byId.has(t.ParentID)) continue;
        rows.push({ task: t, index: i, depth: 0 });
        const kids = tasks
            .filter((k) => k.ParentID === t.ID)
            .sort((a, b) => (a.ID < b.ID ? -1 : 1));
        for (const k of kids) rows.push({ task: k, index: i, depth: 1 });
    }
    return rows;
}

export function groupSubtaskRows(tasks: Task[]): SubtaskRow[] {
    const byId = new Map(tasks.map((t) => [t.ID, t]));
    const childrenOf = new Map<string, Task[]>();
    for (const t of tasks) {
        if (t.ParentID && byId.has(t.ParentID)) {
            const list = childrenOf.get(t.ParentID);
            if (list) list.push(t);
            else childrenOf.set(t.ParentID, [t]);
        }
    }

    const rows: SubtaskRow[] = [];
    for (const t of tasks) {
        // 子任务跟随父输出，跳过；父不在结果集的子任务按原位置平铺（孤儿）。
        if (t.ParentID && byId.has(t.ParentID)) continue;
        const kids = (childrenOf.get(t.ID) ?? []).sort((a, b) => (a.ID < b.ID ? -1 : 1));
        const done = kids.filter((k) => k.Status === 2).length;
        rows.push({
            task: t,
            depth: 0,
            parent: null,
            progress: kids.length > 0 ? { done, total: kids.length } : null,
        });
        for (const k of kids) {
            rows.push({ task: k, depth: 1, parent: t, progress: null });
        }
    }
    return rows;
}
