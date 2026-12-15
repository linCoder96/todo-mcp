// chat-logic 纯函数测试（nlparse.test.ts 同款纪律：零 IO、确定性）。
import { describe, expect, it } from "vitest";
import { appendDelta, deriveTitle, badgeText, formatClock, formatDuration, mergeWireMessages, STREAMING_ID, toolCallNames, bottomGap, CHAT_BOTTOM_SNAP_PX } from "../chat-logic";
import type { ChatMessage } from "../chat-logic";

describe("appendDelta", () => {
    it("拼接增量", () => {
        expect(appendDelta("你好", "，世界")).toBe("你好，世界");
    });
    it("空增量原样返回", () => {
        expect(appendDelta("已有序文", "")).toBe("已有序文");
        expect(appendDelta("", "首片")).toBe("首片");
    });
});

describe("deriveTitle", () => {
    it("折行与连续空白折叠为单空格", () => {
        expect(deriveTitle("帮我看看\n  今天   有什么任务")).toBe("帮我看看 今天 有什么任务");
    });
    it("超长截断加省略号", () => {
        const long = "一".repeat(30);
        expect(deriveTitle(long)).toBe("一".repeat(20) + "…");
        expect(deriveTitle(long, 10)).toBe("一".repeat(10) + "…");
    });
    it("恰好等于上限不截断", () => {
        expect(deriveTitle("一".repeat(20))).toBe("一".repeat(20));
    });
    it("空白回落新会话", () => {
        expect(deriveTitle("   ")).toBe("新会话");
        expect(deriveTitle("")).toBe("新会话");
    });
});

describe("toolCallNames", () => {
    it("解出调用名单", () => {
        const json = JSON.stringify([
            { id: "c1", name: "list_tasks", arguments: "{}" },
            { id: "c2", name: "complete_task", arguments: '{"id":"t1"}' },
        ]);
        expect(toolCallNames(json)).toEqual(["list_tasks", "complete_task"]);
    });
    it("空/非法输入返回空数组", () => {
        expect(toolCallNames("")).toEqual([]);
        expect(toolCallNames(undefined)).toEqual([]);
        expect(toolCallNames("{bad")).toEqual([]);
        expect(toolCallNames('{"not":"array"}')).toEqual([]);
    });
});

describe("mergeWireMessages", () => {
    const base: ChatMessage = { ID: "m1", SessionID: "s1", Role: "user", Content: "hi", CreatedAt: 1 };

    it("无流式缓冲时原样返回（拷贝）", () => {
        const out = mergeWireMessages([base], "");
        expect(out).toHaveLength(1);
        expect(out[0]).not.toBe(base); // 浅拷贝，不共享引用
        expect(out[0].Content).toBe("hi");
    });
    it("有流式缓冲时追加 assistant 占位", () => {
        const out = mergeWireMessages([base], "正在生成的回");
        expect(out).toHaveLength(2);
        expect(out[1].ID).toBe(STREAMING_ID);
        expect(out[1].Role).toBe("assistant");
        expect(out[1].Content).toBe("正在生成的回");
    });
    it("只有思考流时也生成占位（正文未到不空白）", () => {
        const out = mergeWireMessages([base], "", "正在推理…");
        expect(out).toHaveLength(2);
        expect(out[1].Content).toBe("");
        expect(out[1].Reasoning).toBe("正在推理…");
    });
    it("思考与正文并存（推理结束后正文开始流式）", () => {
        const out = mergeWireMessages([base], "答案开头", "推理全文");
        expect(out[1].Content).toBe("答案开头");
        expect(out[1].Reasoning).toBe("推理全文");
    });
    it("无思考流时占位不带 Reasoning 字段", () => {
        const out = mergeWireMessages([], "正文");
        expect(out[0].Reasoning).toBeUndefined();
    });
    it("流式占位永远在末尾（打字光标位置正确）", () => {
        const out = mergeWireMessages([base, { ...base, ID: "m2", Role: "assistant", Content: "前一条" }], "新");
        expect(out[out.length - 1].ID).toBe(STREAMING_ID);
    });
});

describe("formatDuration", () => {
    it("亚秒取整到毫秒", () => {
        expect(formatDuration(0)).toBe("0ms");
        expect(formatDuration(820)).toBe("820ms");
        expect(formatDuration(999)).toBe("999ms");
    });
    it("秒级保留一位小数", () => {
        expect(formatDuration(1000)).toBe("1.0s");
        expect(formatDuration(3450)).toBe("3.5s");
        expect(formatDuration(59999)).toBe("60.0s");
    });
    it("分钟级为 m+两位秒", () => {
        expect(formatDuration(60000)).toBe("1m00s");
        expect(formatDuration(125000)).toBe("2m05s");
    });
    it("null/非法/负数隐藏（空串）", () => {
        expect(formatDuration(null)).toBe("");
        expect(formatDuration(undefined)).toBe("");
        expect(formatDuration(-5)).toBe("");
        expect(formatDuration(Number.NaN)).toBe("");
    });
});

describe("formatClock", () => {
    // 固定「现在」= 2026-12-11 15:30 本地
    const now = new Date(2026, 11, 11, 15, 30, 0, 0).getTime();
    it("当天只显示时分", () => {
        const t = new Date(2026, 11, 11, 9, 5, 0, 0).getTime();
        expect(formatClock(t, now)).toBe("09:05");
    });
    it("同年异日补月日", () => {
        const t = new Date(2026, 11, 10, 14, 32, 0, 0).getTime();
        expect(formatClock(t, now)).toBe("12-10 14:32");
    });
    it("跨年补年份", () => {
        const t = new Date(2025, 11, 10, 14, 32, 0, 0).getTime();
        expect(formatClock(t, now)).toBe("2025-12-10 14:32");
    });
    it("0/无效返回空串", () => {
        expect(formatClock(0)).toBe("");
        expect(formatClock(null)).toBe("");
    });
});

describe("bottomGap", () => {
    it("返回内容底与可视底的距离（scrollHeight - scrollTop - clientHeight）", () => {
        expect(bottomGap({ scrollHeight: 1000, scrollTop: 200, clientHeight: 300 })).toBe(500);
    });
    it("贴底（差值为 0）按 0 处理", () => {
        expect(bottomGap({ scrollHeight: 600, scrollTop: 300, clientHeight: 300 })).toBe(0);
    });
    it("负差值（滚动越界，不可能但防御）归零", () => {
        expect(bottomGap({ scrollHeight: 100, scrollTop: 50, clientHeight: 200 })).toBe(0);
    });
    it("null / 非有限值按 0（元素未挂载时不该亮回底按钮）", () => {
        expect(bottomGap(null)).toBe(0);
        expect(bottomGap(undefined)).toBe(0);
        expect(bottomGap({ scrollHeight: Number.NaN, scrollTop: 0, clientHeight: 100 })).toBe(0);
    });
    it("贴底阈值常量为 120（与流式跟随共用口径）", () => {
        expect(CHAT_BOTTOM_SNAP_PX).toBe(120);
    });
});

describe("badgeText", () => {
    it("0 与负数隐藏（空串，不渲染徽标）", () => {
        expect(badgeText(0)).toBe("");
        expect(badgeText(-1)).toBe("");
        expect(badgeText(Number.NaN)).toBe("");
    });
    it("1~9 显示数字", () => {
        expect(badgeText(1)).toBe("1");
        expect(badgeText(9)).toBe("9");
    });
    it("超过 9 折叠为 9+，防止撑破按钮", () => {
        expect(badgeText(10)).toBe("9+");
        expect(badgeText(99)).toBe("9+");
    });
});
