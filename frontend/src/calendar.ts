// 日历三视图的纯逻辑：可见日期网格、任务上历分桶、日期键。
// 移植 app/gui/calendar.go 的 calVisibleDays / refreshCalendar 口径：
// 任务按 [开始日期, 到期日期] 闭区间上历（开始晚于结束按交换后区间），
// 完成日额外上历一次（同日去重）。周日起点=周一（国内惯例）。
import type { Task } from "./format";
import { expandOccurrences } from "./recurrence";

export type CalView = "day" | "week" | "month";
export const CAL_VIEWS: CalView[] = ["day", "week", "month"];
export const CAL_VIEW_LABELS: Record<CalView, string> = { day: "日", week: "周", month: "月" };
export const WEEKDAYS = ["一", "二", "三", "四", "五", "六", "日"] as const;

// 本地零点 Date（不引入时区漂移）。
export function localMidnight(d: Date): Date {
    return new Date(d.getFullYear(), d.getMonth(), d.getDate());
}

export function dateKey(d: Date): string {
    const p = (n: number) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

// 周一为一周起点（calWeekStart）。
export function weekStart(d: Date): Date {
    const day = localMidnight(d);
    const delta = (day.getDay() + 6) % 7; // 周日=6, 周一=0
    return new Date(day.getFullYear(), day.getMonth(), day.getDate() - delta);
}

function daysInMonth(month: Date): number {
    return new Date(month.getFullYear(), month.getMonth() + 1, 0).getDate();
}

// 可见日期网格（本地零点，升序）：月=含前后补齐格的整月；周=周一~周日；日=当天。
export function visibleDays(view: CalView, selected: Date, month: Date): Date[] {
    if (view === "day") return [localMidnight(selected)];
    if (view === "week") {
        const first = weekStart(selected);
        return Array.from({ length: 7 }, (_, i) => new Date(first.getFullYear(), first.getMonth(), first.getDate() + i));
    }
    const first = localMidnight(new Date(month.getFullYear(), month.getMonth(), 1));
    const leading = (first.getDay() + 6) % 7;
    const count = Math.ceil((leading + daysInMonth(month)) / 7) * 7;
    return Array.from({ length: count }, (_, i) =>
        new Date(month.getFullYear(), month.getMonth(), 1 - leading + i));
}

// calTaskSpan：任务的 [开始日期, 结束日期]（本地日），开始晚于结束则交换。
// 开始日缺失时取到期日；到期日缺失时取开始日；两者都无 → 无区间（仅完成日可上历）。
export function taskSpan(task: Task): [Date, Date] | null {
    const start = task.StartAt ? localMidnight(new Date(task.StartAt)) : null;
    const due = task.DueAt ? localMidnight(new Date(task.DueAt)) : null;
    if (!start && !due) return null;
    const a = start ?? due!;
    const b = due ?? start!;
    return a <= b ? [a, b] : [b, a];
}

// 给可见日期分桶：返回与 days 等长的二维数组（存任务引用，按到期/标题/ID 排序）。
// 定时任务（Recurrence 非空）额外按其规则把可见窗口内每个匹配日 put 一次——
// 虚拟展开，不物化数据；发生锚点 = start_at 本地日，缺失取 created_at 本地日。
export function bucketTasks(days: Date[], tasks: Task[]): Task[][] {
    const index = new Map(days.map((d, i) => [dateKey(d), i]));
    const buckets: Task[][] = days.map(() => []);
    const seen = days.map(() => new Set<string>());

    const put = (day: Date, task: Task) => {
        const i = index.get(dateKey(day));
        if (i === undefined || seen[i].has(task.ID)) return;
        seen[i].add(task.ID);
        buckets[i].push(task);
    };

    for (const task of tasks) {
        const span = taskSpan(task);
        if (span) {
            for (let d = new Date(span[0]); d <= span[1]; d = new Date(d.getFullYear(), d.getMonth(), d.getDate() + 1)) {
                put(d, task);
            }
        }
        if (task.Recurrence) {
            const anchorMs = task.StartAt ?? task.CreatedAt ?? null;
            for (const key of expandOccurrences(task.Recurrence, days, anchorMs === null ? null : new Date(anchorMs))) {
                const i = index.get(key);
                if (i !== undefined) put(days[i], task);
            }
        }
        if (task.CompletedAt) put(localMidnight(new Date(task.CompletedAt)), task);
    }

    const dueKey = (t: Task) => (t.DueAt ? t.DueAt : Number.MAX_SAFE_INTEGER);
    for (const list of buckets) {
        list.sort((a, b) => dueKey(a) - dueKey(b) || a.Title.localeCompare(b.Title) || a.ID.localeCompare(b.ID));
    }
    return buckets;
}

// 日期区间 [from, to) 的 UTC 毫秒（喂给 store.ListCalendarRange）。
export function rangeMs(days: Date[]): [number, number] {
    if (days.length === 0) {
        const now = Date.now();
        return [now, now];
    }
    const last = days[days.length - 1];
    return [days[0].getTime(), new Date(last.getFullYear(), last.getMonth(), last.getDate() + 1).getTime()];
}

// 月视图标题（YYYY 年 M 月）。
export function monthTitle(month: Date): string {
    return `${month.getFullYear()} 年 ${month.getMonth() + 1} 月`;
}

// 周/日视图标题。
export function rangeTitle(days: Date[]): string {
    if (days.length === 1) {
        const d = days[0];
        const wd = WEEKDAYS[(d.getDay() + 6) % 7];
        return `${d.getFullYear()} 年 ${d.getMonth() + 1} 月 ${d.getDate()} 日 · 周${wd}`;
    }
    const a = days[0];
    const b = days[days.length - 1];
    return `${a.getMonth() + 1}月${a.getDate()}日 — ${b.getMonth() + 1}月${b.getDate()}日`;
}
