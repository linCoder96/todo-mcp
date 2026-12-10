// tab 五分（2026-12-10）的查询映射测试：页签语义全部下推 store.ListQuery。
import { describe, expect, it } from "vitest";
import { buildListQuery, TABS, localEndOfDayRFC3339, type QueryState } from "../query";

const baseState = (tab: QueryState["tab"]): QueryState => ({
    tab,
    conds: [],
    sortField: "",
    sortDesc: false,
    groupBy: "",
    search: "",
});

// 固定参考时刻：2026-12-10 10:00 本地
const NOW = new Date(2026, 11, 10, 10, 0, 0, 0).getTime();

describe("TABS 五分口径", () => {
    it("页签顺序与文案", () => {
        expect([...TABS]).toEqual(["待开始", "进行中", "已完成", "全部", "已归档"]);
    });
});

describe("buildListQuery tab 映射", () => {
    it("待开始 = status 0，无页签附加条件", () => {
        const q = buildListQuery(baseState("待开始"), NOW);
        expect(q.Status).toBe(0);
        expect(q.Filters).toBeUndefined();
    });

    it("进行中 = status 1，无页签附加条件", () => {
        const q = buildListQuery(baseState("进行中"), NOW);
        expect(q.Status).toBe(1);
        expect(q.Filters).toBeUndefined();
    });

    it("已完成 = status 2，无页签附加条件", () => {
        const q = buildListQuery(baseState("已完成"), NOW);
        expect(q.Status).toBe(2);
        expect(q.Filters).toBeUndefined();
    });

    it("全部 = 无页签过滤（store 默认口径=未归档）", () => {
        const q = buildListQuery(baseState("全部"), NOW);
        expect(q.Status).toBeUndefined();
        expect(q.Archived).toBeUndefined();
        expect(q.Filters).toBeUndefined();
    });

    it("已归档 = archived true", () => {
        expect(buildListQuery(baseState("已归档"), NOW).Archived).toBe(true);
    });

    it("页签条件与用户筛选条件叠加（页签条件在前，上限截断）", () => {
        const s = baseState("进行中");
        s.conds = [{ field: "priority", op: "eq", value: 3 }];
        const q = buildListQuery(s, NOW);
        expect(q.Filters?.length).toBe(1);
        expect(q.Filters?.[0]).toEqual({ field: "priority", op: "eq", value: 3 });
    });
});

describe("localEndOfDayRFC3339", () => {
    it("为本地当天 23:59:59.999，带时区偏移", () => {
        const text = localEndOfDayRFC3339(NOW);
        expect(text).toMatch(/^\d{4}-\d{2}-\d{2}T23:59:59\.999[+-]\d{2}:\d{2}$/);
        // 与 store 同口径可解析回毫秒（Date.parse 接受带偏移 RFC3339）
        const ms = Date.parse(text);
        expect(ms).toBe(new Date(2026, 11, 10, 23, 59, 59, 999).getTime());
    });
});
