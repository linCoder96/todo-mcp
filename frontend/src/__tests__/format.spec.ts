import { describe, expect, it } from "vitest";
import {
    decodeFieldValue, dueFlags, encodeFieldValue, fieldValueLabel, fmtDate, fmtDateTime,
    remainingLabel, type Field, type Task,
} from "../format";
import { buildListQuery, condNeedsValue, TABS, type QueryState } from "../query";

// 本地时区固定的测试基准：2026-12-08 21:30 本地。
const BASE = new Date(2026, 11, 8, 21, 30).getTime();

const field = (partial: Partial<Field>): Field => ({
    id: "f1", name: "测试", type: "text", display: "plain", position: 0, ...partial,
});

describe("时间格式", () => {
    it("fmtDateTime 输出本地 yyyy-MM-dd HH:mm", () => {
        expect(fmtDateTime(BASE)).toBe("2026-12-08 21:30");
        expect(fmtDateTime(null)).toBe("");
    });
    it("fmtDate 输出本地 yyyy-MM-dd", () => {
        expect(fmtDate(BASE)).toBe("2026-12-08");
    });
});

describe("到期旗标（refresh toView 口径）", () => {
    const base = (dueAt: number | null, status = 0): Pick<Task, "DueAt" | "Status"> => ({ DueAt: dueAt, Status: status });
    it("无到期不起旗", () => {
        expect(dueFlags(base(null), BASE)).toEqual({ overdue: false, dueToday: false });
    });
    it("已完成任务不判逾期", () => {
        expect(dueFlags(base(BASE - 1000, 2), BASE).overdue).toBe(false);
    });
    it("过去时间且进行中 = 逾期", () => {
        expect(dueFlags(base(BASE - 60_000, 1), BASE).overdue).toBe(true);
    });
    it("待开始且过去时间 = 逾期（未完成同样判逾期）", () => {
        expect(dueFlags(base(BASE - 60_000, 0), BASE).overdue).toBe(true);
    });
    it("今天零点后明天零点前 = 今天到期", () => {
        const morning = new Date(2026, 11, 8, 8, 0).getTime();
        expect(dueFlags(base(morning, 1), BASE).dueToday).toBe(true);
    });
    it("明天到期不算今天", () => {
        const tomorrow = new Date(2026, 11, 9, 8, 0).getTime();
        expect(dueFlags(base(tomorrow, 1), BASE).dueToday).toBe(false);
    });
    it("remainingLabel 口径", () => {
        expect(remainingLabel(base(BASE - 1000, 0), BASE)).toBe("已逾期");
        expect(remainingLabel(base(BASE + 3600_000, 0), BASE)).toBe("今天到期");
        expect(remainingLabel(base(BASE + 48 * 3600_000, 0), BASE)).toBe("");
    });
});

describe("字段值显示（fieldValueLabel 移植）", () => {
    it("多选顿号连接", () => {
        expect(fieldValueLabel(field({ type: "multi_select" }), ["a", "b"])).toBe("a、b");
    });
    it("数字的显示变体", () => {
        expect(fieldValueLabel(field({ type: "number", display: "percent" }), 42.5)).toBe("42.5%");
        expect(fieldValueLabel(field({ type: "number", display: "currency" }), 12.5)).toBe("¥12.50");
        expect(fieldValueLabel(field({ type: "number", display: "progress" }), 66.6)).toBe("进度 67%");
        expect(fieldValueLabel(field({ type: "number", display: "plain" }), 3.5)).toBe("3.5");
    });
    it("date 显示本地日期", () => {
        expect(fieldValueLabel(field({ type: "date" }), new Date(BASE).toISOString())).toBe("2026-12-08");
    });
});

describe("字段值编解码（encode/decodeCustomText 移植）", () => {
    it("number 接受数字拒绝其它", () => {
        expect(encodeFieldValue(field({ type: "number" }), " 42 ")).toBe(42);
        expect(() => encodeFieldValue(field({ type: "number" }), "abc")).toThrow(/需要数字/);
    });
    it("multi_select 逗号分隔去空，至少一项", () => {
        expect(encodeFieldValue(field({ type: "multi_select" }), "a, b ,,c")).toEqual(["a", "b", "c"]);
        expect(() => encodeFieldValue(field({ type: "multi_select" }), " , ")).toThrow(/至少需要一个选项/);
    });
    it("date 本地解析转 UTC RFC3339", () => {
        const v = encodeFieldValue(field({ type: "date" }), "2026-12-08 21:30") as string;
        expect(Date.parse(v)).toBe(BASE);
        expect(() => encodeFieldValue(field({ type: "date" }), "2026/12/08")).toThrow(/日期格式/);
    });
    it("文本裁剪", () => {
        expect(encodeFieldValue(field({ type: "text" }), " hello ")).toBe("hello");
    });
    it("decode 往返", () => {
        const f = field({ type: "number" });
        expect(decodeFieldValue(f, encodeFieldValue(f, "4.5"))).toBe("4.5");
        const m = field({ type: "multi_select" });
        expect(decodeFieldValue(m, ["a", "b"])).toBe("a,b");
        const d = field({ type: "date" });
        expect(decodeFieldValue(d, new Date(BASE).toISOString())).toBe("2026-12-08 21:30");
    });
});

describe("buildListQuery（buildQuery 移植）", () => {
    const stateOf = (partial: Partial<QueryState>): QueryState => ({
        tab: "全部", conds: [], sortField: "", sortDesc: false, groupBy: "", search: "", ...partial,
    });
    it("全部 Tab 不带状态过滤", () => {
        expect(buildListQuery(stateOf({})).Status).toBeUndefined();
    });
    it("五分 Tab 的映射（status 值，待开始/进行中的三态见 tabs.spec）", () => {
        expect(buildListQuery(stateOf({ tab: "待开始" })).Status).toBe(0);
        expect(buildListQuery(stateOf({ tab: "进行中" })).Status).toBe(1);
        expect(buildListQuery(stateOf({ tab: "已完成" })).Status).toBe(2);
        expect(buildListQuery(stateOf({ tab: "已归档" })).Archived).toBe(true);
        expect(TABS).toEqual(["待开始", "进行中", "已完成", "全部", "已归档"]);
    });
    it("搜索空白视同无搜索", () => {
        expect(buildListQuery(stateOf({ search: "  " })).Search).toBeUndefined();
        expect(buildListQuery(stateOf({ search: " bug " })).Search).toBe("bug");
    });
    it("条件超限截断到 10", () => {
        const conds = Array.from({ length: 12 }, (_, i) => ({ field: `f${i}`, op: "empty" }));
        expect(buildListQuery(stateOf({ conds })).Filters?.length).toBe(10);
    });
    it("排序键仅在非空时携带", () => {
        expect(buildListQuery(stateOf({ sortField: "due_at", sortDesc: true })).Sort).toEqual([{ Field: "due_at", Desc: true }]);
        expect(buildListQuery(stateOf({ sortField: "", sortDesc: true })).Sort).toBeUndefined();
        expect(buildListQuery(stateOf({ groupBy: "priority" })).GroupBy).toBe("priority");
        expect(buildListQuery(stateOf({})).Limit).toBe(1000);
    });
    it("condNeedsValue", () => {
        expect(condNeedsValue("empty")).toBe(false);
        expect(condNeedsValue("not_empty")).toBe(false);
        expect(condNeedsValue("eq")).toBe(true);
        expect(condNeedsValue("after")).toBe(true);
    });
});
