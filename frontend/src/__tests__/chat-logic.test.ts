// chat-logic 纯函数测试（nlparse.test.ts 同款纪律：零 IO、确定性）。
import { describe, expect, it } from "vitest";
import { appendDelta, deriveTitle, mergeWireMessages, STREAMING_ID, toolCallNames } from "../chat-logic";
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
