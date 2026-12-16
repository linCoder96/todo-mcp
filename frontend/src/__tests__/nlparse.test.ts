// nlparse.ts 纯函数单测（2026-12-09 方向B1）。注入固定 now 保证确定性：
// now = 2026-12-09 10:00:00 本地（周三，getDay()=3）。
import { describe, it, expect } from "vitest";
import { parseNL, parseNLBatch, parseNLBatchSegments } from "../nlparse";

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

describe("parseNLBatchSegments 拆分实现（代码保留，总开关见下）", () => {
    it("顿号分隔 → 两条各自带日期", () => {
        const r = parseNLBatchSegments("明天交周报、周五缴电话费", NOW);
        expect(r).toHaveLength(2);
        expect(r[0].title).toBe("交周报");
        expect(r[0].dueAt).toBe(endOfDay(1));
        expect(r[1].title).toBe("缴电话费");
        expect(r[1].dueAt).toBe(endOfDay(2));
    });

    it("逗号 / 分号 / 换行 / 然后 都是分隔符", () => {
        const r = parseNLBatchSegments("买菜，做饭；洗碗\n然后拖地", NOW);
        expect(r.map((d) => d.title)).toEqual(["买菜", "做饭", "洗碗", "拖地"]);
    });

    it("每条独立解析优先级与日期", () => {
        const r = parseNLBatchSegments("交周报 !!!, 缴费 !", NOW);
        expect(r).toHaveLength(2);
        expect(r[0].priority).toBe(3);
        expect(r[1].priority).toBe(1);
    });

    it("空段 / 连续分隔符 / 首尾分隔符被丢弃", () => {
        const r = parseNLBatchSegments("、交周报,,；；缴费、", NOW);
        expect(r.map((d) => d.title)).toEqual(["交周报", "缴费"]);
    });

    it("空输入 → 空数组", () => {
        expect(parseNLBatchSegments("  ", NOW)).toEqual([]);
        expect(parseNLBatchSegments("", NOW)).toEqual([]);
    });

    it("语音转写残留标点与句尾句号被清掉", () => {
        const r = parseNLBatchSegments("明天交周报。、后天缴费。", NOW);
        expect(r.map((d) => d.title)).toEqual(["交周报", "缴费"]);
        expect(r[0].dueAt).toBe(endOfDay(1));
        expect(r[1].dueAt).toBe(endOfDay(2));
    });
});

// 2026-12-16 屏蔽期回归（todo 01a27cbd）：拆分规则实测效果差，生效入口短路——
// 一条输入只产出一条任务；若恢复 BATCH_SPLIT_ENABLED，这批断言将失效，属预期。
describe("parseNLBatch 屏蔽期：一条输入只产出一条任务", () => {
    it("多段输入不再拆多条 → 整句 1 条，标题含原文全句", () => {
        const r = parseNLBatch("明天交周报、周五缴电话费", NOW);
        expect(r).toHaveLength(1);
        expect(r[0]).toEqual(parseNL("明天交周报、周五缴电话费", NOW));
        expect(r[0].title).toContain("、");
    });

    it("逗号/分号/换行/然后也不再拆 → 仍 1 条", () => {
        const r = parseNLBatch("买菜，做饭；洗碗\n然后拖地", NOW);
        expect(r).toHaveLength(1);
        expect(r[0].title).toBe(parseNL("买菜，做饭；洗碗 然后拖地", NOW).title);
    });

    it("屏蔽期不误伤日期语义：整句的日期/优先级照常解析", () => {
        const r = parseNLBatch("明天下午3点交周报 !!!", NOW);
        expect(r).toHaveLength(1);
        expect(r[0].dueAt).toBe(new Date(2026, 11, 10, 15, 0, 0, 0).getTime());
        expect(r[0].priority).toBe(3);
        expect(r[0].title).toBe("交周报");
    });

    it("单条输入与屏蔽前一致（1 条，同 parseNL）", () => {
        const r = parseNLBatch("明天下午3点交周报 !!", NOW);
        expect(r).toHaveLength(1);
        expect(r[0]).toEqual(parseNL("明天下午3点交周报 !!", NOW));
    });

    it("空输入 → 空数组（与原口径一致）", () => {
        expect(parseNLBatch("  ", NOW)).toEqual([]);
        expect(parseNLBatch("", NOW)).toEqual([]);
    });
});

// R4 日期扩展：固定 NOW = 2026-12-09 周三。跨月/跨年用完整日期断言避免 offset 歧义。
const ymdEnd = (y: number, m: number, d: number) =>
    new Date(y, m, d, 23, 59, 59, 999).getTime();
const ymdAt = (y: number, m: number, d: number, h: number, mi: number) =>
    new Date(y, m, d, h, mi, 0, 0).getTime();

describe("parseNL 日期扩展 R4 · 下周X", () => {
    it("下周一 → 下一周周一（12-14），无时刻兜底当天末", () => {
        const r = parseNL("下周一交周报", NOW);
        expect(r.title).toBe("交周报");
        expect(r.dueAt).toBe(ymdEnd(2026, 11, 14));
    });

    it("下周日 → 下一周周日（12-20）", () => {
        expect(parseNL("下周日聚餐", NOW).dueAt).toBe(ymdEnd(2026, 11, 20));
    });

    it("下周一上午9点 → 指定时刻，且优先于「周一」本周分支", () => {
        const r = parseNL("下周一上午9点开会", NOW);
        expect(r.dueAt).toBe(ymdAt(2026, 11, 14, 9, 0));
        expect(r.title).toBe("开会");
    });

    it("下星期五 → 兼容「星期」说法", () => {
        expect(parseNL("下星期五例会", NOW).dueAt).toBe(ymdEnd(2026, 11, 18));
    });
});

describe("parseNL 日期扩展 R4 · 月底", () => {
    it("月底 → 当月最后一天 12-31，无时刻兜底当天末", () => {
        const r = parseNL("月底交报表", NOW);
        expect(r.title).toBe("交报表");
        expect(r.dueAt).toBe(ymdEnd(2026, 11, 31));
    });

    it("月底下午3点 → 当月末指定时刻", () => {
        expect(parseNL("月底下午3点结算", NOW).dueAt).toBe(ymdAt(2026, 11, 31, 15, 0));
    });

    it("月末别名同样命中", () => {
        expect(parseNL("月末盘点", NOW).dueAt).toBe(ymdEnd(2026, 11, 31));
    });
});

describe("parseNL 日期扩展 R4 · 下个月", () => {
    it("下个月 → 下月同一天（跨年 2027-01-09），无时刻兜底当天末", () => {
        const r = parseNL("下个月交房租", NOW);
        expect(r.title).toBe("交房租");
        expect(r.dueAt).toBe(ymdEnd(2027, 0, 9));
    });

    it("下个月末日 clamp：1月31日 → 2月28日（非闰年）", () => {
        const jan31 = new Date(2026, 0, 31, 10, 0, 0, 0).getTime();
        expect(parseNL("下个月还款", jan31).dueAt).toBe(ymdEnd(2026, 1, 28));
    });

    it("下个月下午2点 → 下月同日指定时刻", () => {
        expect(parseNL("下个月下午2点复盘", NOW).dueAt).toBe(ymdAt(2027, 0, 9, 14, 0));
    });
});

describe("parseNL 日期扩展 R4 · 绝对月日", () => {
    it("12月20日 → 本年（未过）当天末", () => {
        const r = parseNL("12月20日交报告", NOW);
        expect(r.title).toBe("交报告");
        expect(r.dueAt).toBe(ymdEnd(2026, 11, 20));
    });

    it("已过的月日 → 推到明年", () => {
        const dec25 = new Date(2026, 11, 25, 10, 0, 0, 0).getTime();
        expect(parseNL("12月20日交报告", dec25).dueAt).toBe(ymdEnd(2027, 11, 20));
    });

    it("月日 + 时刻 + 优先级组合", () => {
        const r = parseNL("12月20日下午3点交报告 !!", NOW);
        expect(r.dueAt).toBe(ymdAt(2026, 11, 20, 15, 0));
        expect(r.priority).toBe(2);
        expect(r.title).toBe("交报告");
    });

    it("「号」别名与非法日期（2月30日）不误判", () => {
        expect(parseNL("3月5号提交", NOW).dueAt).toBe(ymdEnd(2027, 2, 5));
        // 2月30日非真实日期：保守起见不当作有效月日，留作标题（测试当前口径）
        expect(parseNL("2月30日开会", NOW).dueAt).toBeNull();
    });
});
