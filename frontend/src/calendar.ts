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

// 周视图：任务在某个可见日的「时刻源」毫秒——开始 → 到期 → 完成，
// 取第一个落在当天的（完成日上历的任务只有完成时刻，也要能排）。
export function dayMoment(t: Task, day: Date): number | null {
    const key = dateKey(day);
    for (const src of [t.StartAt, t.DueAt, t.CompletedAt]) {
        if (src && dateKey(new Date(src)) === key) return src;
    }
    return null;
}

// 时刻是否带钟点：本地 00:00 视为全天（只有日期没有时刻的任务），不显示时间标签。
export function hasClock(ms: number): boolean {
    const d = new Date(ms);
    return d.getHours() !== 0 || d.getMinutes() !== 0;
}

// 本地时钟标签「09:05」。
export function clockLabel(ms: number): string {
    const d = new Date(ms);
    return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

// 周视图时间轴防重叠：同一天的任务条按顶部落差分配车道并排。
// poses[i].top 是任务条顶部（0-100，列高百分比）；gap 是任务条视觉高度
// （同单位，top 落差 ≥ gap 才算不重叠，偏保守：宁可多开车道也不叠条）。
// 贪心：每条落进第一条「last top + gap ≤ top」的车道，都不行就新车道。
export interface WeekPose { top: number }
export interface WeekLanePos { lane: number; lanes: number }
export function packLanes(poses: WeekPose[], gap = 7): WeekLanePos[] {
    const laneLast: number[] = [];
    // 先按 top 升序（稳定排序）再贪心：调用方给的顺序是 bucketTasks 的排序
    // （到期时间/标题），不保证按当天时刻递增；乱序直接首适配会多开车道白白
    // 挤窄任务条。
    const order = poses.map((p, i) => ({ i, top: p.top })).sort((a, b) => a.top - b.top);
    const laneOf = new Array<number>(poses.length);
    for (const p of order) {
        let lane = laneLast.findIndex((last) => p.top >= last + gap);
        if (lane === -1) {
            lane = laneLast.length;
            laneLast.push(p.top);
        } else {
            laneLast[lane] = p.top;
        }
        laneOf[p.i] = lane;
    }
    // 第二趟回填：车道总数要等全部分配完才知道，同列的任务条必须拿到同一个
    // 总数，宽度才能按 1/lanes 一致均分。
    return poses.map((_, i) => ({ lane: laneOf[i], lanes: laneLast.length }));
}

// ---------- 日历拖拽改期（平移整段，2026-12-25） ----------

// 两个本地日历日之间的天数差：用 UTC 日序相减，避开夏令时 23/25 小时漂移。
export function calendarDayDiff(from: Date, to: Date): number {
    const a = Date.UTC(from.getFullYear(), from.getMonth(), from.getDate());
    const b = Date.UTC(to.getFullYear(), to.getMonth(), to.getDate());
    return Math.round((b - a) / 86400000);
}

// 按本地日历日平移 UTC 毫秒，保留原本地时分秒毫秒（跨夏令时仍保持本地钟点）。
export function addCalendarDays(ms: number, deltaDays: number): number {
    const d = new Date(ms);
    return new Date(
        d.getFullYear(), d.getMonth(), d.getDate() + deltaDays,
        d.getHours(), d.getMinutes(), d.getSeconds(), d.getMilliseconds(),
    ).getTime();
}

// 拖拽准入：周期任务（虚拟展开无单实例语义）、已完成/归档、无时间字段均不可拖。
export function dragEligibility(task: Task): { draggable: boolean; reason?: string } {
    if (task.Recurrence) return { draggable: false, reason: "周期任务请在编辑中修改规则" };
    if (task.Status === 2) return { draggable: false, reason: "已完成任务不能拖拽改期" };
    if (task.ArchivedAt !== null) return { draggable: false, reason: "已归档任务不能拖拽改期" };
    if (task.StartAt === null && task.DueAt === null) return { draggable: false, reason: "该任务没有可平移的日期" };
    return { draggable: true };
}

// 拖拽补丁：只含实际变动的时间字段，形状与 detail.ts saveEdit 的三态补丁一致
// （RFC3339 UTC 字符串，直接传给 UpdateTask；缺席字段不写）。
export interface DragShiftPatch {
    due_at?: string;
    start_at?: string;
}

// 拖拽落点补丁：fromDay 是拖起时任务块所在的日历日，toDay 是落点日历日。
// 口径（用户拍板「平移整段」）：StartAt 与 DueAt 同天数平移以保留跨度；只有一端
// 时只平移该端（不凭空补另一端）；同日落点、不可拖任务返回 null（不写库）。
export function shiftSpanForDrop(task: Task, fromDay: Date, toDay: Date): DragShiftPatch | null {
    if (!dragEligibility(task).draggable) return null;
    const delta = calendarDayDiff(fromDay, toDay);
    if (delta === 0) return null;
    const patch: DragShiftPatch = {};
    if (task.StartAt !== null) patch.start_at = new Date(addCalendarDays(task.StartAt, delta)).toISOString();
    if (task.DueAt !== null) patch.due_at = new Date(addCalendarDays(task.DueAt, delta)).toISOString();
    return patch;
}
