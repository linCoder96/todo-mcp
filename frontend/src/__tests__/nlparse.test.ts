// nlparse.ts 纯函数单测（2026-12-09 方向B1）。注入固定 now 保证确定性：
// now = 2026-12-09 10:00:00 本地（周三，getDay()=3）。
import { describe, it, expect } from "vitest";
import { parseNL } from "../nlparse";

// 固定参考时刻：本地 2026-12-09 10:00:00.000
const NOW = new Date(2026, 11, 9, 10, 0, 0, 0).getTime();

const at = (offset: number, h: number, m: number) =>
    new Date(2026, 11, 9 + offset, h, m, 0, 0).getTime();
const endOfDay = (offset: number) =>
    new Date(2026, 11, 9 + offset, 23, 59, 59, 999).getTime();

describe("parseNL 纯标题", () => {
    it("无时间无优先级 → 仅标题", () => {
        const r = parseNL("交周报", NOW);
        expect(r.title).toBe("交周报");
        expect(r.priority).toBeUndefined();
        expect(r.dueAt).toBeNull();
    });

    it("空输入 → 空标题", () => {
        expect(parseNL("  ", NOW).title).toBe("");
    });
});

describe("parseNL 优先级", () => {
    it("!! → 中(2)", () => {
        const r = parseNL("交周报 !!", NOW);
        expect(r.title).toBe("交周报");
        expect(r.priority).toBe(2);
        expect(r.dueAt).toBeNull();
    });

    it("!!! → 高(3)", () => {
        expect(parseNL("修bug !!!", NOW).priority).toBe(3);
    });

    it("单个 ! → 低(1)", () => {
        expect(parseNL("整理 !", NOW).priority).toBe(1);
    });

    it("「高优先级」字样 → 3", () => {
        const r = parseNL("交周报 高优先级", NOW);
        expect(r.priority).toBe(3);
        expect(r.title).toBe("交周报");
    });

    it("「紧急」→ 3", () => {
        expect(parseNL("抢修 紧急", NOW).priority).toBe(3);
    });
});

describe("parseNL 到期时间", () => {
    it("明天下午3点 → 明天 15:00", () => {
        const r = parseNL("明天下午3点交周报", NOW);
        expect(r.title).toBe("交周报");
        expect(r.dueAt).toBe(at(1, 15, 0));
    });

    it("今天18:30 → 今天 18:30", () => {
        const r = parseNL("今天18:30交周报", NOW);
        expect(r.title).toBe("交周报");
        expect(r.dueAt).toBe(at(0, 18, 30));
    });

    it("后天上午9点 → 后天 09:00", () => {
        const r = parseNL("后天上午9点开会", NOW);
        expect(r.dueAt).toBe(at(2, 9, 0));
    });

    it("大后天 → 大后天当天末（无时刻兜底 23:59:59.999）", () => {
        const r = parseNL("大后天交报告", NOW);
        expect(r.dueAt).toBe(endOfDay(3));
        expect(r.title).toBe("交报告");
    });

    it("3天后 → +3 天", () => {
        const r = parseNL("3天后交报告", NOW);
        expect(r.dueAt).toBe(endOfDay(3));
    });

    it("周五 → 本周五（now 是周三，+2 天）", () => {
        const r = parseNL("周五交周报", NOW);
        expect(r.dueAt).toBe(endOfDay(2));
    });

    it("只有时刻 → 今天该时刻", () => {
        const r = parseNL("18点交周报", NOW);
        expect(r.dueAt).toBe(at(0, 18, 0));
    });

    it("「下午」无时刻 → 今天 17:00", () => {
        const r = parseNL("下午交周报", NOW);
        expect(r.dueAt).toBe(at(0, 17, 0));
    });

    it("「X点半」→ 半点（下午3点半 → 15:30）", () => {
        const r = parseNL("明天下午3点半交周报", NOW);
        expect(r.dueAt).toBe(at(1, 15, 30));
    });

    it("无「下午」的「3点半」按字面 → 03:30", () => {
        const r = parseNL("明天3点半交周报", NOW);
        expect(r.dueAt).toBe(at(1, 3, 30));
    });
});

describe("parseNL 组合", () => {
    it("时间 + 优先级一起", () => {
        const r = parseNL("明天下午3点交周报 !!", NOW);
        expect(r.title).toBe("交周报");
        expect(r.priority).toBe(2);
        expect(r.dueAt).toBe(at(1, 15, 0));
    });

    it("解析不到时间 → dueAt=null，标题保留全文", () => {
        const r = parseNL("随便记一笔", NOW);
        expect(r.title).toBe("随便记一笔");
        expect(r.dueAt).toBeNull();
    });

    it("语音转写残留的句尾「。」被清掉", () => {
        const r = parseNL("明天下午3点交周报。", NOW);
        expect(r.title).toBe("交周报");
        expect(r.dueAt).toBe(at(1, 15, 0));
    });
});
