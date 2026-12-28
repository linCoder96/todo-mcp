import { describe, expect, it } from "vitest";
import { addCalendarDays, bucketTasks, calendarDayDiff, clockLabel, dateKey, dayMoment, dragEligibility, hasClock, packLanes, rangeMs, shiftSpanForDrop, taskSpan, visibleDays, weekStart, type CalView } from "../calendar";
import { computeMetrics, countByDimension } from "../dashboard";
import type { Field, Task } from "../format";

const task = (partial: Partial<Task>): Task => ({
    ID: "x", Title: "任务", Description: null, ParentID: null, Priority: 0,
    DueAt: null, StartAt: null, Recurrence: null, RunAt: null, RunFiredAt: null, Status: 0, ArchivedAt: null,
    CompletedAt: null, CreatedAt: 0, UpdatedAt: 0, Values: null,
    Images: [], Files: [], CommentCount: 0, ...partial,
});

describe("日历可见日", () => {
    const d = new Date(2026, 11, 8); // 2026-12-08 周一
    it("周视图：周一~周日", () => {
        const days = visibleDays("week" as CalView, d, d);
        expect(days.length).toBe(7);
        expect(dateKey(days[0])).toBe("2026-12-07");
        expect(dateKey(days[6])).toBe("2026-12-13");
    });
    it("月视图：补齐格且为 7 的倍数", () => {
        const days = visibleDays("month", d, d);
        expect(days.length % 7).toBe(0);
        expect(dateKey(days[0])).toBe("2026-11-30");
        expect(days.some((x) => dateKey(x) === "2026-12-01")).toBe(true);
    });
    it("日视图：当天", () => {
        expect(visibleDays("day", d, d).length).toBe(1);
    });
    it("weekStart 周一", () => {
        expect(dateKey(weekStart(new Date(2026, 11, 13)))).toBe("2026-12-07"); // 周日回退
    });
    it("rangeMs 是 [from, to)", () => {
        const [from, to] = rangeMs(visibleDays("day", d, d));
        expect(to - from).toBe(24 * 3600 * 1000);
    });
});

describe("任务上历", () => {
    it("开始晚于到期：交换后区间", () => {
        const span = taskSpan(task({ StartAt: new Date(2026, 11, 10).getTime(), DueAt: new Date(2026, 11, 8).getTime() }));
        expect(span && dateKey(span[0])).toBe("2026-12-08");
        expect(span && dateKey(span[1])).toBe("2026-12-10");
    });
    it("仅到期：单日上历", () => {
        const span = taskSpan(task({ DueAt: new Date(2026, 11, 8, 15).getTime() }));
        expect(span && dateKey(span[0])).toBe("2026-12-08");
    });
    it("无日期：不上历", () => {
        expect(taskSpan(task({}))).toBeNull();
    });
    it("跨天任务在多格出现；完成日额外上历且同日去重", () => {
        const days = visibleDays("week", new Date(2026, 11, 8), new Date(2026, 11, 8));
        const t = task({
            ID: "t1", Title: "跨天",
            StartAt: new Date(2026, 11, 8).getTime(),
            DueAt: new Date(2026, 11, 10).getTime(),
            CompletedAt: new Date(2026, 11, 12, 10).getTime(),
        });
        const buckets = bucketTasks(days, [t]);
        const hitDays = buckets.map((list, i) => (list.length > 0 ? dateKey(days[i]) : "")).filter(Boolean);
        expect(hitDays).toEqual(["2026-12-08", "2026-12-09", "2026-12-10", "2026-12-12"]);
    });
    it("按到期/标题排序", () => {
        const days = visibleDays("day", new Date(2026, 11, 8), new Date(2026, 11, 8));
        const a = task({ ID: "a", Title: "B任务", DueAt: new Date(2026, 11, 8, 15).getTime() });
        const b = task({ ID: "b", Title: "A任务", DueAt: new Date(2026, 11, 8, 9).getTime() });
        expect(bucketTasks(days, [a, b])[0].map((t) => t.ID)).toEqual(["b", "a"]);
    });
    it("定时任务按规则在可见窗口展开（虚拟上历，不物化）", () => {
        // 周一~周日窗口，工作日 9:00 的定时任务，锚点=周一。
        const days = visibleDays("week", new Date(2026, 11, 14), new Date(2026, 11, 14));
        const t = task({
            ID: "rec", Title: "每日站会",
            StartAt: new Date(2026, 11, 14).getTime(), // 锚点周一
            Recurrence: "0 9 * * 1-5",
        });
        const buckets = bucketTasks(days, [t]);
        const hitDays = buckets.map((list, i) => (list.length > 0 ? dateKey(days[i]) : "")).filter(Boolean);
        expect(hitDays).toEqual(["2026-12-14", "2026-12-15", "2026-12-16", "2026-12-17", "2026-12-18"]);
    });
    it("定时任务锚点晚于窗口末尾：不展开", () => {
        const days = visibleDays("week", new Date(2026, 11, 14), new Date(2026, 11, 14));
        const t = task({
            ID: "future", Title: "未来定时",
            StartAt: new Date(2027, 0, 1).getTime(), // 2027-01-01
            Recurrence: "0 9 * * *",
        });
        const buckets = bucketTasks(days, [t]);
        expect(buckets.every((list) => list.length === 0)).toBe(true);
    });
});

describe("仪表盘", () => {
    const now = new Date(2026, 11, 8, 21, 0).getTime();
    const tasks = [
        task({ ID: "1", Status: 1, DueAt: now - 3600_000 }), // 逾期（进行中）
        task({ ID: "2", Status: 1, DueAt: now + 3600_000 }), // 今天晚些
        task({ ID: "3", Status: 1 }), // 无期限
        task({ ID: "4", Status: 2, DueAt: now - 7200_000 }), // 已完成
    ];
    it("四指标", () => {
        const m = computeMetrics(tasks, now);
        expect(m.active).toBe(3);
        expect(m.done).toBe(1);
        expect(m.overdue).toBe(1);
        expect(m.dueToday).toBe(1);
        expect(m.doneRatio).toBe("完成率 25%");
    });
    it("状态维度", () => {
        expect(countByDimension(tasks, "status", [], now)).toEqual([
            { label: "待开始", count: 0 },
            { label: "进行中", count: 3 },
            { label: "已完成", count: 1 },
        ]);
    });
    it("到期维度（五类守恒）", () => {
        const b = countByDimension(tasks, "due", [], now);
        expect(b.reduce((s, x) => s + x.count, 0)).toBe(4);
        expect(b.find((x) => x.label === "已逾期")?.count).toBe(1);
    });
    it("自定义字段维度：按数量降序、未设置兜底", () => {
        const f: Field = { id: "f1", name: "等级", type: "single_select", display: "plain", choices: ["A", "B"], position: 0 };
        const withValues = [
            task({ Values: { 等级: "A" } }),
            task({ Values: { 等级: "A" } }),
            task({ Values: { 等级: "B" } }),
            task({ Values: null }),
        ];
        const b = countByDimension(withValues, "f1", [f], now);
        expect(b[0]).toEqual({ label: "A", count: 2 });
        expect(b.some((x) => x.label === "未设置" && x.count === 1)).toBe(true);
    });
});

describe("周视图时刻与车道", () => {
    it("dayMoment 按 开始→到期→完成 取第一个落在当天的时刻", () => {
        const day = new Date(2026, 11, 14); // 周一
        const nine = new Date(2026, 11, 14, 9, 30).getTime();
        const ten = new Date(2026, 11, 14, 10, 0).getTime();
        const otherDay = new Date(2026, 11, 15, 8, 0).getTime();
        expect(dayMoment(task({ StartAt: nine, DueAt: ten }), day)).toBe(nine);
        expect(dayMoment(task({ StartAt: otherDay, DueAt: ten }), day)).toBe(ten);
        expect(dayMoment(task({ StartAt: otherDay, DueAt: otherDay, CompletedAt: ten }), day)).toBe(ten);
        expect(dayMoment(task({}), day)).toBeNull();
    });
    it("hasClock：本地 00:00 视为全天；clockLabel 本地 HH:MM", () => {
        expect(hasClock(new Date(2026, 11, 14).getTime())).toBe(false);
        expect(hasClock(new Date(2026, 11, 14, 0, 0).getTime())).toBe(false);
        expect(hasClock(new Date(2026, 11, 14, 9, 30).getTime())).toBe(true);
        expect(clockLabel(new Date(2026, 11, 14, 9, 5).getTime())).toBe("09:05");
    });
    it("packLanes：时刻相邻错开车道，落差足够复用同车道", () => {
        const lanes = packLanes([{ top: 10 }, { top: 12 }, { top: 30 }, { top: 50 }]);
        expect(lanes.map((l) => l.lane)).toEqual([0, 1, 0, 0]);
        expect(lanes.every((l) => l.lanes === 2)).toBe(true);
        expect(packLanes([])).toEqual([]);
        // 自定义 gap：gap=20 时 25 与 10 落差不够，仍要错开车道
        expect(packLanes([{ top: 10 }, { top: 25 }], 20).map((l) => l.lane)).toEqual([0, 1]);
        // 乱序输入先按 top 排序再贪心：50 在前 0 在后也只开一条车道，索引映射回原顺序
        const unsorted = packLanes([{ top: 50 }, { top: 0 }, { top: 4 }]);
        expect(unsorted.map((l) => l.lane)).toEqual([0, 0, 1]);
        expect(unsorted.every((l) => l.lanes === 2)).toBe(true);
    });
});

describe("日历拖拽平移（平移整段）", () => {
    const from = new Date(2026, 11, 10); // 拖起所在日历日

    it("calendarDayDiff 按日历日差，跨月跨年不漂移", () => {
        expect(calendarDayDiff(from, new Date(2026, 11, 13))).toBe(3);
        expect(calendarDayDiff(from, new Date(2026, 11, 8))).toBe(-2);
        expect(calendarDayDiff(new Date(2026, 11, 31), new Date(2027, 0, 2))).toBe(2);
        expect(calendarDayDiff(from, from)).toBe(0);
    });

    it("addCalendarDays 保留本地时分秒毫秒，跨月自动进位", () => {
        const ms = new Date(2026, 11, 31, 9, 30, 15, 123).getTime();
        const next = new Date(addCalendarDays(ms, 2));
        expect([next.getFullYear(), next.getMonth(), next.getDate()]).toEqual([2027, 0, 2]);
        expect([next.getHours(), next.getMinutes(), next.getSeconds(), next.getMilliseconds()]).toEqual([9, 30, 15, 123]);
    });

    it("dragEligibility：周期任务/已完成/归档/无日期不可拖", () => {
        const due = new Date(2026, 11, 10).getTime();
        expect(dragEligibility(task({ DueAt: due })).draggable).toBe(true);
        expect(dragEligibility(task({ DueAt: due, Recurrence: "0 9 * * *" })).draggable).toBe(false);
        expect(dragEligibility(task({ DueAt: due, Status: 2 })).draggable).toBe(false);
        expect(dragEligibility(task({ DueAt: due, ArchivedAt: 1 })).draggable).toBe(false);
        expect(dragEligibility(task({})).draggable).toBe(false);
    });

    it("StartAt+DueAt 同天数平移：跨度与本地时分保留，输出 RFC3339", () => {
        const start = new Date(2026, 11, 9, 9, 0).getTime();
        const due = new Date(2026, 11, 11, 18, 30).getTime();
        const patch = shiftSpanForDrop(task({ StartAt: start, DueAt: due }), from, new Date(2026, 11, 15));
        expect(patch).not.toBeNull();
        const s = new Date(patch!.start_at!);
        const d = new Date(patch!.due_at!);
        expect([s.getFullYear(), s.getMonth(), s.getDate(), s.getHours(), s.getMinutes()]).toEqual([2026, 11, 14, 9, 0]);
        expect([d.getFullYear(), d.getMonth(), d.getDate(), d.getHours(), d.getMinutes()]).toEqual([2026, 11, 16, 18, 30]);
        expect(calendarDayDiff(s, d)).toBe(calendarDayDiff(new Date(start), new Date(due)));
        expect(patch!.start_at).toMatch(/Z$/);
        expect(patch!.due_at).toMatch(/Z$/);
    });

    it("仅 DueAt：只写 due_at，不凭空补 start_at，保留原时分", () => {
        const due = new Date(2026, 11, 10, 14, 15).getTime();
        const patch = shiftSpanForDrop(task({ DueAt: due }), from, new Date(2026, 11, 12));
        expect(patch && Object.keys(patch)).toEqual(["due_at"]);
        const d = new Date(patch!.due_at!);
        expect([d.getFullYear(), d.getMonth(), d.getDate(), d.getHours(), d.getMinutes()]).toEqual([2026, 11, 12, 14, 15]);
    });

    it("仅 StartAt：只写 start_at，向前平移跨年", () => {
        const start = new Date(2027, 0, 2, 8, 5).getTime();
        const patch = shiftSpanForDrop(task({ StartAt: start }), new Date(2027, 0, 2), new Date(2026, 11, 31));
        expect(patch && Object.keys(patch)).toEqual(["start_at"]);
        const s = new Date(patch!.start_at!);
        expect([s.getFullYear(), s.getMonth(), s.getDate(), s.getHours(), s.getMinutes()]).toEqual([2026, 11, 31, 8, 5]);
    });

    it("同日落点与不可拖任务返回 null（不写库）", () => {
        const due = new Date(2026, 11, 10).getTime();
        expect(shiftSpanForDrop(task({ DueAt: due }), from, from)).toBeNull();
        expect(shiftSpanForDrop(task({ DueAt: due, Recurrence: "0 9 * * *" }), from, new Date(2026, 11, 12))).toBeNull();
        expect(shiftSpanForDrop(task({ DueAt: due, Status: 2 }), from, new Date(2026, 11, 12))).toBeNull();
        expect(shiftSpanForDrop(task({}), from, new Date(2026, 11, 12))).toBeNull();
    });
});
