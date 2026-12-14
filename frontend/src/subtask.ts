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

// childProgressByParent 父任务 id → 子任务进度（2026-12-14 分组模式补入口）。
// 分组视图不做嵌套，但父行仍要显示「子 n/m」徽标；口径与 groupSubtaskRows
// 一致：父不在结果集时不计（孤儿不产生进度）。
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
