// voice-confirm.ts 纯函数单测（2026-12-28 语音确认弹窗）。
import { describe, expect, it } from "vitest";
import {
    MAX_VOICE_CANDIDATES,
    buildVoiceInputs,
    normalizeVoiceCandidates,
    resolveVoiceCandidates,
    ruleVoiceCandidates,
} from "../voice-confirm";

const NOW = new Date(2026, 11, 28, 10, 0, 0).getTime();

describe("normalizeVoiceCandidates", () => {
    it("丢弃 null 与空白标题，默认全选且优先级为 0", () => {
        const got = normalizeVoiceCandidates([
            { title: " 交周报 ", dueAt: 123 },
            null,
            { title: "   ", dueAt: null },
            { title: "采购礼品" },
        ]);
        expect(got).toHaveLength(2);
        expect(got[0]).toMatchObject({ title: "交周报", dueAt: 123, priority: 0, selected: true });
        expect(got[1]).toMatchObject({ title: "采购礼品", dueAt: null, priority: 0, selected: true });
    });

    it("超量截断到上限", () => {
        const raw = Array.from({ length: MAX_VOICE_CANDIDATES + 5 }, (_, i) => ({ title: `任务${i}`, dueAt: null }));
        expect(normalizeVoiceCandidates(raw)).toHaveLength(MAX_VOICE_CANDIDATES);
    });
});

describe("ruleVoiceCandidates", () => {
    it("保留规则解析出的优先级与截止时间", () => {
        const got = ruleVoiceCandidates("明天下午3点交周报 !!", NOW);
        expect(got).toHaveLength(1);
        expect(got[0].title).toBe("交周报");
        expect(got[0].priority).toBe(2);
        expect(got[0].dueAt).not.toBeNull();
        expect(got[0].selected).toBe(true);
    });

    it("无标记文本保留原句且优先级 0", () => {
        const got = ruleVoiceCandidates("记得买牛奶", NOW);
        expect(got).toHaveLength(1);
        expect(got[0]).toMatchObject({ title: "记得买牛奶", priority: 0, dueAt: null });
    });
});

describe("resolveVoiceCandidates", () => {
    it("AI 成功返回候选时用 AI 结果，不带优先级", async () => {
        const res = await resolveVoiceCandidates("明天交周报", async () => [
            { title: "交周报", dueAt: 999 },
        ], NOW);
        expect(res.source).toBe("ai");
        expect(res.candidates).toHaveLength(1);
        expect(res.candidates[0]).toMatchObject({ title: "交周报", dueAt: 999, priority: 0 });
    });

    it("AI 返回空列表时降级规则解析并说明原因", async () => {
        const res = await resolveVoiceCandidates("明天交周报 !!", async () => [], NOW);
        expect(res.source).toBe("rule");
        expect(res.candidates).toHaveLength(1);
        expect(res.candidates[0].priority).toBe(2);
        expect(res.note).toContain("本地规则解析");
    });

    it("AI 报错时降级规则解析并带上错误说明", async () => {
        const res = await resolveVoiceCandidates("明天交周报", async () => {
            throw new Error("未配置 AI 模型");
        }, NOW);
        expect(res.source).toBe("rule");
        expect(res.candidates).toHaveLength(1);
        expect(res.note).toContain("未配置 AI 模型");
        expect(res.note).toContain("本地规则解析");
    });

    it("AI 错误文案过长时截断到 40 字再拼进说明", async () => {
        const longMsg = "E".repeat(80);
        const res = await resolveVoiceCandidates("交周报", async () => {
            throw new Error(longMsg);
        }, NOW);
        expect(res.source).toBe("rule");
        expect(res.note).toContain("…");
        expect(res.note).not.toContain(longMsg);
        expect(res.note).toContain("本地规则解析");
    });

    it("空白文本不调用 AI、不产生候选", async () => {
        let called = false;
        const res = await resolveVoiceCandidates("   ", async () => {
            called = true;
            return [];
        }, NOW);
        expect(called).toBe(false);
        expect(res.candidates).toHaveLength(0);
    });
});

describe("buildVoiceInputs", () => {
    it("只取勾选且标题非空的候选，标题去空白并保留优先级", () => {
        const inputs = buildVoiceInputs([
            { localId: 1, title: "  交周报 ", dueAt: 100, priority: 2, selected: true },
            { localId: 2, title: "未勾选", dueAt: null, priority: 0, selected: false },
            { localId: 3, title: "   ", dueAt: null, priority: 0, selected: true },
            { localId: 4, title: "买牛奶", dueAt: null, priority: 0, selected: true },
        ]);
        expect(inputs).toEqual([
            { title: "交周报", dueAt: 100, priority: 2 },
            { title: "买牛奶", dueAt: null, priority: 0 },
        ]);
    });
});
