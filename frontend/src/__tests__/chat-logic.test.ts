// chat-logic 纯函数测试（nlparse.test.ts 同款纪律：零 IO、确定性）。
import { describe, expect, it } from "vitest";
import {
    appendDelta, badgeText, deriveTitle, formatClock, formatDuration, mergeWireMessages, STREAMING_ID,
    toolCallNames, toolCalls, toolCallDescription, groupToolActivity, bottomGap, CHAT_BOTTOM_SNAP_PX,
    parseAttachments, chatAttachmentURL, chatInputHistory, historyStep, taskRefToken,
} from "../chat-logic";
import type { ChatMessage } from "../chat-logic";

describe("taskRefToken", () => {
    it("生成 @任务:标题 标记", () => {
        expect(taskRefToken("交周报")).toBe("@任务:交周报");
    });
});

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

describe("toolCalls / toolCallDescription", () => {
    it("解出 id / name / arguments（缺参数回落空串、无 name 跳过）", () => {
        const json = JSON.stringify([
            { id: "c1", name: "run_command", arguments: '{"command":"dir"}' },
            { id: "c2", name: "list_tasks" },
            { id: "c3" },
        ]);
        expect(toolCalls(json)).toEqual([
            { id: "c1", name: "run_command", arguments: '{"command":"dir"}' },
            { id: "c2", name: "list_tasks", arguments: "" },
        ]);
        expect(toolCalls("{bad")).toEqual([]);
    });
    it("run_command 取命令行并折成单行", () => {
        expect(toolCallDescription("run_command", JSON.stringify({ command: "  git\n  status  " }))).toBe("git status");
    });
    it("web_search 取查询词，其余带 title 拼接，兜底工具名", () => {
        expect(toolCallDescription("web_search", '{"query":"今日天气"}')).toBe("搜索 今日天气");
        expect(toolCallDescription("create_task", '{"title":"写报告"}')).toBe("create_task · 写报告");
        expect(toolCallDescription("list_tasks", "{}")).toBe("list_tasks");
        expect(toolCallDescription("list_tasks", "{bad")).toBe("list_tasks");
    });
});

describe("groupToolActivity", () => {
    const mk = (p: Partial<ChatMessage>): ChatMessage => ({
        ID: "m", SessionID: "s", Role: "tool", Content: "", CreatedAt: 1, ...p,
    });
    const callsJSON = JSON.stringify([
        { id: "c1", name: "run_command", arguments: '{"command":"git status"}' },
        { id: "c2", name: "run_command", arguments: '{"command":"ls -la"}' },
    ]);

    it("连续 tool 消息（含中间 announce-only assistant）折成一组", () => {
        const msgs: ChatMessage[] = [
            mk({ ID: "u1", Role: "user", Content: "看看状态" }),
            mk({ ID: "a1", Role: "assistant", ToolCallsJSON: JSON.stringify([{ id: "c1", name: "run_command", arguments: '{"command":"git status"}' }]) }),
            mk({ ID: "t1", ToolCallID: "c1", ToolName: "run_command", Content: "结果1", DurationMs: 120 }),
            mk({ ID: "a2", Role: "assistant", ToolCallsJSON: JSON.stringify([{ id: "c2", name: "run_command", arguments: '{"command":"ls -la"}' }]) }),
            mk({ ID: "t2", ToolCallID: "c2", ToolName: "run_command", Content: "工具执行失败: 超时", DurationMs: 80 }),
            mk({ ID: "a3", Role: "assistant", Content: "好了" }),
        ];
        const entries = groupToolActivity(msgs);
        expect(entries.map((e) => e.kind)).toEqual(["message", "tools", "message"]);
        const group = entries[1];
        expect(group.kind).toBe("tools");
        if (group.kind !== "tools") return;
        expect(group.title).toBe("执行 2 命令");
        expect(group.items.map((it) => it.description)).toEqual(["git status", "ls -la"]);
        expect(group.items.map((it) => it.state)).toEqual(["ok", "failed"]);
        expect(group.items[0].elapsedMs).toBe(120);
        expect(group.items[1].result).toBe("工具执行失败: 超时");
    });

    it("非 run_command 工具组标题为「调用 N 个工具」", () => {
        const msgs: ChatMessage[] = [
            mk({ ID: "t1", ToolCallID: "c1", ToolName: "list_tasks", Content: "{}" }),
            mk({ ID: "t2", ToolCallID: "c2", ToolName: "complete_task", Content: "工具执行失败: x" }),
        ];
        const entries = groupToolActivity(msgs);
        expect(entries).toHaveLength(1);
        expect(entries[0].kind === "tools" && entries[0].title).toBe("调用 2 个工具");
    });

    it("普通消息打断分组；孤立 announce 消息保留渲染", () => {
        const msgs: ChatMessage[] = [
            mk({ ID: "t1", ToolCallID: "c1", ToolName: "list_tasks", Content: "{}" }),
            mk({ ID: "a1", Role: "assistant", Content: "回答", ToolCallsJSON: callsJSON }),
            mk({ ID: "a2", Role: "assistant", ToolCallsJSON: callsJSON }),
        ];
        const entries = groupToolActivity(msgs);
        expect(entries.map((e) => e.kind)).toEqual(["tools", "message", "message"]);
    });

    it("live 工具事件并入末尾组，无组时新起一组", () => {
        const msgs: ChatMessage[] = [
            mk({ ID: "t1", ToolCallID: "c1", ToolName: "run_command", Content: "ok" }),
        ];
        const live = [
            { callId: "c2", name: "run_command", args: '{"command":"dir"}', phase: "start" as const },
        ];
        const withTail = groupToolActivity(msgs, live);
        expect(withTail).toHaveLength(1);
        if (withTail[0].kind !== "tools") throw new Error("expected tools group");
        expect(withTail[0].items).toHaveLength(2);
        expect(withTail[0].items[1].state).toBe("running");
        expect(withTail[0].items[1].description).toBe("dir");

        const alone = groupToolActivity([mk({ ID: "u1", Role: "user", Content: "hi" })], [
            { callId: "c9", name: "list_tasks", args: "{}", phase: "end", ok: true, elapsedMs: 5 },
        ]);
        expect(alone.map((e) => e.kind)).toEqual(["message", "tools"]);
        const g = alone[1];
        if (g.kind !== "tools") throw new Error("expected tools group");
        expect(g.items[0].state).toBe("ok");
        expect(g.items[0].elapsedMs).toBe(5);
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

// ---------- 附件（2026-12-15 聊天附件） ----------

describe("parseAttachments", () => {
    it("空 / undefined / 非法 JSON / 非数组返回空", () => {
        expect(parseAttachments(undefined)).toEqual([]);
        expect(parseAttachments("")).toEqual([]);
        expect(parseAttachments("{bad")).toEqual([]);
        expect(parseAttachments('{"a":1}')).toEqual([]);
    });
    it("合法数组宽容解析：缺字段按零值、kind 只认 image/file", () => {
        const json = JSON.stringify([
            { id: "a1", sessionId: "s", fileName: "截图.png", mime: "image/png", size: 12, storedName: "a1.png", kind: "image", createdAt: 1 },
            { storedName: "b2.txt", kind: "file" },
            { storedName: "c3" },
        ]);
        const list = parseAttachments(json);
        expect(list).toHaveLength(3);
        expect(list[0]).toMatchObject({ FileName: "截图.png", Kind: "image", StoredName: "a1.png" });
        expect(list[1]).toMatchObject({ FileName: "附件", Kind: "file", StoredName: "b2.txt" });
        expect(list[2].Kind).toBe("file"); // 无 kind 字段回落 file
    });
    it("缺 storedName 的项丢弃（渲染层无法回放）", () => {
        expect(parseAttachments(JSON.stringify([{ fileName: "x" }]))).toEqual([]);
    });
});

describe("chatAttachmentURL", () => {
    it("拼 /chat-attachment 路由并编码各段", () => {
        expect(chatAttachmentURL("s1", "a.png")).toBe("/chat-attachment/s1/a.png");
        expect(chatAttachmentURL("s 1", "a b.png")).toBe("/chat-attachment/s%201/a%20b.png");
    });
});

// ---------- 输入历史回溯（2026-12-16 ↑/↓ 快速填回已发送消息） ----------

describe("chatInputHistory", () => {
    it("只留有正文的 user 消息，旧→新保序", () => {
        const msgs = [
            { ID: "1", Role: "user", Content: "第一条", CreatedAt: 1 },
            { ID: "2", Role: "assistant", Content: "回复", CreatedAt: 2 },
            { ID: "3", Role: "user", Content: "   ", CreatedAt: 3 }, // 纯空白不算
            { ID: "4", Role: "tool", Content: "工具结果", CreatedAt: 4 },
            { ID: "5", Role: "user", Content: "第二条", CreatedAt: 5 },
            { ID: "6", Role: "user", Content: "", CreatedAt: 6 }, // 纯附件消息无正文
        ] as ChatMessage[];
        expect(chatInputHistory(msgs)).toEqual(["第一条", "第二条"]);
    });
    it("空列表返回空", () => {
        expect(chatInputHistory([])).toEqual([]);
    });
});

describe("historyStep", () => {
    const h = ["a", "b", "c"];
    it("空输入按上键取最新一条", () => {
        expect(historyStep(h, -1, -1)).toEqual({ index: 2, text: "c" });
    });
    it("连续按上键逐条回溯", () => {
        expect(historyStep(h, 2, -1)).toEqual({ index: 1, text: "b" });
        expect(historyStep(h, 1, -1)).toEqual({ index: 0, text: "a" });
    });
    it("到最旧一条再按上键不再变化", () => {
        expect(historyStep(h, 0, -1)).toEqual({ index: 0, text: "a" });
    });
    it("按下键返回后一条", () => {
        expect(historyStep(h, 0, 1)).toEqual({ index: 1, text: "b" });
        expect(historyStep(h, 1, 1)).toEqual({ index: 2, text: "c" });
    });
    it("到最新一条再按下键不再变化", () => {
        expect(historyStep(h, 2, 1)).toEqual({ index: 2, text: "c" });
    });
    it("未在回溯态按下键不动作", () => {
        expect(historyStep(h, -1, 1)).toEqual({ index: -1, text: "" });
    });
    it("空历史不动作", () => {
        expect(historyStep([], -1, -1)).toEqual({ index: -1, text: "" });
        expect(historyStep([], 2, 1)).toEqual({ index: -1, text: "" });
    });
    it("游标越界（回溯中消息被删/重拉变短）夹回最新一条再走", () => {
        expect(historyStep(h, 5, -1)).toEqual({ index: 1, text: "b" });
        expect(historyStep(["x"], 9, -1)).toEqual({ index: 0, text: "x" });
    });
});
