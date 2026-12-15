// 任务定时（recurrence）纯逻辑测试（2026-12-15）：
// 解析/匹配/下次发生/简易↔cron 互转/人话描述/日历展开。
import { describe, expect, it } from "vitest";
import {
    cronMatches, cronMatchesDay, cronToSpec, describeCron, expandOccurrences, nextOccurrence,
    parseCron, specToCron, type SimpleSpec,
} from "../recurrence";
import { visibleDays, dateKey } from "../calendar";

describe("parseCron", () => {
    it("星号与单值/范围/步长/列表", () => {
        const f = parseCron("0 9 * * 1-5")!;
        expect(f.minute).toEqual([0]);
        expect(f.hour).toEqual([9]);
        expect(f.domStar).toBe(true);
        expect(f.dow).toEqual([1, 2, 3, 4, 5]);
    });
    it("周 7 归一为 0（周日）", () => {
        expect(parseCron("0 9 * * 7")!.dow).toEqual([0]);
    });
    it("步长 */15 展开分钟", () => {
        expect(parseCron("*/15 * * * *")!.minute).toEqual([0, 15, 30, 45]);
    });
    it("段数不是 5 → null", () => {
        expect(parseCron("0 9 * *")).toBeNull();
        expect(parseCron("0 9 * * 1 extra")).toBeNull();
        expect(parseCron("")).toBeNull();
    });
    it("越界值 → null", () => {
        expect(parseCron("60 9 * * *")).toBeNull();
        expect(parseCron("0 9 * * 8")).toBeNull();
    });
});

describe("cronMatchesDay 日/周 OR 语义", () => {
    it("daily 每天命中", () => {
        const f = parseCron("0 9 * * *")!;
        expect(cronMatchesDay(f, new Date(2026, 11, 15))).toBe(true); // 周二
    });
    it("工作日：周一命中、周日不命中", () => {
        const f = parseCron("0 9 * * 1-5")!;
        expect(cronMatchesDay(f, new Date(2026, 11, 14))).toBe(true);  // 周一
        expect(cronMatchesDay(f, new Date(2026, 11, 13))).toBe(false); // 周日
    });
    it("日与周同时限定：OR（每月 1 号 或 周一）", () => {
        const f = parseCron("0 9 1 * 1")!;
        expect(cronMatchesDay(f, new Date(2026, 11, 1))).toBe(true);  // 12-01 命中（日）
        expect(cronMatchesDay(f, new Date(2026, 11, 14))).toBe(true); // 周一命中（周）
        expect(cronMatchesDay(f, new Date(2026, 11, 15))).toBe(false); // 周二且非 1 号
    });
    it("月份限定", () => {
        const f = parseCron("0 9 * 12 *")!;
        expect(cronMatchesDay(f, new Date(2026, 11, 15))).toBe(true);
        expect(cronMatchesDay(f, new Date(2026, 0, 15))).toBe(false);
    });
});

describe("nextOccurrence", () => {
    it("当天时分已过则顺延次日", () => {
        const from = new Date(2026, 11, 15, 10, 0); // 周二 10:00
        const next = nextOccurrence("0 9 * * *", from)!;
        expect(dateKey(next)).toBe("2026-12-16");
        expect(next.getHours()).toBe(9);
        expect(next.getMinutes()).toBe(0);
    });
    it("当天时分未到则当天", () => {
        const from = new Date(2026, 11, 15, 8, 0);
        const next = nextOccurrence("0 9 * * *", from)!;
        expect(dateKey(next)).toBe("2026-12-15");
    });
    it("工作日：周五晚 → 下周一", () => {
        const from = new Date(2026, 11, 18, 20, 0); // 周五
        const next = nextOccurrence("0 9 * * 1-5", from)!;
        expect(dateKey(next)).toBe("2026-12-21"); // 周一
    });
});

describe("简易 ↔ cron 互转", () => {
    it("每日/工作日/每周/每月 生成", () => {
        const base = { hour: 9, minute: 30, dows: [1, 3], doms: [1, 15] };
        expect(specToCron({ kind: "daily", ...base })).toBe("30 9 * * *");
        expect(specToCron({ kind: "weekday", ...base })).toBe("30 9 * * 1-5");
        expect(specToCron({ kind: "weekly", ...base })).toBe("30 9 * * 1,3");
        expect(specToCron({ kind: "monthly", ...base })).toBe("30 9 1,15 * *");
    });
    it("可还原的规则 round-trip", () => {
        const daily: SimpleSpec = { kind: "daily", hour: 8, minute: 5, dows: [1], doms: [1] };
        expect(cronToSpec(specToCron(daily))).toEqual(daily);
        const weekday: SimpleSpec = { kind: "weekday", hour: 9, minute: 0, dows: [1], doms: [1] };
        expect(cronToSpec(specToCron(weekday))).toEqual(weekday);
        const monthly: SimpleSpec = { kind: "monthly", hour: 0, minute: 0, dows: [1], doms: [1, 15] };
        expect(cronToSpec(specToCron(monthly))).toEqual(monthly);
    });
    it("无法简易表达的复杂 cron → null（UI 切 Cron 页）", () => {
        expect(cronToSpec("*/15 * * * *")).toBeNull();       // 多分钟
        expect(cronToSpec("0 9 1 * 1")).toBeNull();           // 日与周同时限定
        expect(cronToSpec("0 9 1,15 * *")).not.toBeNull();     // 每月多日可简易
    });
});

describe("describeCron", () => {
    it("人话描述", () => {
        expect(describeCron("0 9 * * *")).toBe("每天 09:00");
        expect(describeCron("0 9 * * 1-5")).toBe("工作日 09:00");
        expect(describeCron("30 8 * * 1,3")).toContain("每周");
        expect(describeCron("0 0 1 * *")).toContain("每月");
    });
    it("自定义 cron 原样展示", () => {
        expect(describeCron("*/15 * * * *")).toBe("cron */15 * * * *");
    });
});

describe("expandOccurrences 日历展开", () => {
    it("一周窗口内工作日命中 5 天；锚点之前不发生", () => {
        const days = visibleDays("week", new Date(2026, 11, 14), new Date(2026, 11, 14)); // 周一~周日
        // 锚点 = 周三 12-16：周一/周二不命中。
        const hits = expandOccurrences("0 9 * * 1-5", days, new Date(2026, 11, 16));
        expect(hits).toEqual(["2026-12-16", "2026-12-17", "2026-12-18"]);
    });
    it("无锚点（null）→ 窗口内全量命中", () => {
        const days = visibleDays("week", new Date(2026, 11, 14), new Date(2026, 11, 14));
        const hits = expandOccurrences("0 9 * * 1-5", days, null);
        expect(hits).toEqual(["2026-12-14", "2026-12-15", "2026-12-16", "2026-12-17", "2026-12-18"]);
    });
});

describe("cronMatches 含时分", () => {
    it("命中具体时刻", () => {
        expect(cronMatches("0 9 * * *", new Date(2026, 11, 15, 9, 0))).toBe(true);
        expect(cronMatches("0 9 * * *", new Date(2026, 11, 15, 9, 1))).toBe(false);
    });
});
