// chat.ts 流式回路的响应性回归：initChat 注册的 ai:delta / ai:reasoning
// 处理器写「流式缓冲」，而视图层 ChatPanel 的 computed 经 chatViewMessages()
// 直接读缓冲——曾因缓冲是普通 Map（Vue 不收集 Map.get 依赖）导致增量到达
// computed 不失效，回复憋到 ai:done 重拉消息才一次性出现（表现为「非流式」）。
// 本测试 watch 视图消息，普通 Map 下恒不触发，reactive Map 下每条增量各一次。
// state.ts / wails runtime / 生成的 bindings 全部 mock（纯 node 环境）。
import { beforeAll, describe, expect, it, vi } from "vitest";
import { nextTick, watch } from "vue";

// Events.On 抓住 initChat 注册的处理器，供测试直接驱动事件。
const onHandlers = new Map<string, (ev: unknown) => void>();
vi.mock("@wailsio/runtime", () => ({
    Events: {
        On: vi.fn((name: string, handler: (ev: unknown) => void) => {
            onHandlers.set(name, handler);
            return () => onHandlers.delete(name);
        }),
        Emit: vi.fn(),
    },
}));

vi.mock("../wailsjs/todo-mcp/app/guiweb/taskservice", () => ({
    AISend: vi.fn(async () => null),
    AISessions: vi.fn(async () => []),
    AINewSession: vi.fn(async () => null),
    AIRenameSession: vi.fn(async () => null),
    AIDeleteSession: vi.fn(async () => null),
    AIMessages: vi.fn(async () => []),
    AICancel: vi.fn(async () => null),
    AICancelSession: vi.fn(async () => null),
    AIConfig: vi.fn(async () => null),
}));

vi.mock("../state", () => ({ toast: vi.fn(), pushNotification: vi.fn() }));

import * as api from "../wailsjs/todo-mcp/app/guiweb/taskservice";
import {
    chatSessionId, chatSessions, chatMessages, chatStreamingText, chatViewMessages, initChat, selectSession,
    agentStatus, chatStreaming, isStreamingHere, canRetry, cancelChat, chatToolRuns, send, deleteSession,
    chatDraftText, appendDraftText,
} from "../chat";
import { STREAMING_ID } from "../chat-logic";

// initChat 有幂等守卫（模块级 inited），只在套件开头调一次。
beforeAll(() => initChat());

// 驱动一条已注册的事件。
function emit(event: string, data: unknown) {
    const handler = onHandlers.get(event);
    if (!handler) throw new Error(`事件 ${event} 未注册`);
    handler({ data });
}

// 视图消息里流式占位的文本（ChatPanel 渲染的正是这条）。
function streamingText(): string {
    return chatViewMessages().find((m) => m.ID === STREAMING_ID)?.Content ?? "";
}

describe("AI 流式缓冲的响应性（回归：普通 Map 吞增量）", () => {
    it("ai:delta 每条增量都让视图消息失效（非响应式 Map 下恒不触发）", async () => {
        chatSessionId.value = "rs-1";
        const seen: string[] = [];
        const stop = watch(() => streamingText(), (v) => seen.push(v));
        emit("ai:delta", { sessionId: "rs-1", text: "你好" });
        await nextTick();
        emit("ai:delta", { sessionId: "rs-1", text: "，世界" });
        await nextTick();
        stop();
        // 响应式 Map：每条增量各触发一次；普通 Map：seen 恒为空
        expect(seen).toEqual(["你好", "你好，世界"]);
        expect(streamingText()).toBe("你好，世界");
        expect(chatStreamingText.value).toBe("你好，世界");
    });

    it("ai:reasoning 思考流同样驱动视图失效", async () => {
        chatSessionId.value = "rs-2";
        const seen: string[] = [];
        const stop = watch(
            () => chatViewMessages().find((m) => m.ID === STREAMING_ID)?.Reasoning ?? "",
            (v) => seen.push(v),
        );
        emit("ai:reasoning", { sessionId: "rs-2", text: "先想想" });
        await nextTick();
        stop();
        expect(seen).toEqual(["先想想"]);
    });

    it("其他会话的增量不进当前视图", async () => {
        chatSessionId.value = "rs-3";
        let triggers = 0;
        const stop = watch(() => streamingText(), () => { triggers++; });
        emit("ai:delta", { sessionId: "other", text: "别的会话" });
        await nextTick();
        stop();
        expect(triggers).toBe(0);
        expect(streamingText()).toBe("");
    });

    it("切换会话把另一会话的流式缓冲带进视图", async () => {
        emit("ai:delta", { sessionId: "rs-4", text: "另一会话进行中" });
        await nextTick();
        await selectSession("rs-4");
        expect(streamingText()).toBe("另一会话进行中");
    });
});

describe("多会话并发：运行态与事件隔离", () => {
    it("每会话独立 working/done/error，其他会话仍跑时全局保持忙碌", async () => {
        emit("ai:status", { sessionId: "multi-a", status: "working" });
        emit("ai:status", { sessionId: "multi-b", status: "working" });
        chatSessionId.value = "multi-a";
        expect(agentStatus("multi-a")).toBe("working");
        expect(agentStatus("multi-b")).toBe("working");
        expect(isStreamingHere()).toBe(true);
        expect(chatStreaming.value).toBe(true);

        emit("ai:done", { sessionId: "multi-a", message: { Content: "A 完成" } });
        await nextTick();
        expect(agentStatus("multi-a")).toBe("done");
        expect(agentStatus("multi-b")).toBe("working");
        expect(chatStreaming.value).toBe(true); // B 还在生成，不能整体转空闲

        chatSessionId.value = "multi-b";
        emit("ai:error", { sessionId: "multi-b", error: "挂了" });
        expect(agentStatus("multi-b")).toBe("error");
        expect(chatStreaming.value).toBe(false);
        expect(canRetry()).toBe(true); // 失败态按会话，当前会话可重试
        // 清场，避免影响后续用例
        emit("ai:status", { sessionId: "multi-a", status: "idle" });
        emit("ai:status", { sessionId: "multi-b", status: "idle" });
    });

    it("后台会话的工具事件不串进当前视图，切回后可见", async () => {
        chatSessionId.value = "tool-a";
        emit("ai:tool", { sessionId: "tool-b", callId: "call-b", name: "统计", args: "{}", phase: "start" });
        expect(Object.keys(chatToolRuns.value)).toEqual([]);
        await selectSession("tool-b");
        expect(chatToolRuns.value["call-b"]?.name).toBe("统计");
    });

    it("停止生成按会话调用 AICancelSession", () => {
        cancelChat("cancel-a");
        expect(api.AICancelSession).toHaveBeenCalledWith("cancel-a");
    });

    it("新会话首条消息仍自动命名（重拉取消息前就判定）", async () => {
        chatSessionId.value = "name-test";
        chatSessions.value = [{ ID: "name-test", Title: "新会话", CreatedAt: 0, UpdatedAt: 0 }];
        chatMessages.value = [];
        await send("今天有什么到期任务");
        expect(api.AIRenameSession).toHaveBeenCalledWith("name-test", "今天有什么到期任务");
    });

    it("删除会话清掉其运行态与 live 工具卡片", async () => {
        chatSessionId.value = "del-a";
        chatSessions.value = [{ ID: "del-a", Title: "待删", CreatedAt: 0, UpdatedAt: 0 }];
        emit("ai:status", { sessionId: "del-a", status: "working" });
        emit("ai:tool", { sessionId: "del-a", callId: "del-call", name: "查询", args: "{}", phase: "start" });
        expect(agentStatus("del-a")).toBe("working");
        expect(chatToolRuns.value["del-call"]).toBeDefined();
        await deleteSession("del-a");
        expect(agentStatus("del-a")).toBe("idle");
        expect(chatToolRuns.value["del-call"]).toBeUndefined();
    });
});

describe("appendDraftText（笔记助手引用注入草稿）", () => {
    it("空草稿直接写入引用文本", () => {
        chatDraftText.value = "";
        appendDraftText("@笔记:标题.md");
        expect(chatDraftText.value).toBe("@笔记:标题.md");
    });

    it("纯空白草稿直接写入引用文本，不留前导换行", () => {
        chatDraftText.value = "  \n\t";
        appendDraftText("@笔记:标题.md");
        expect(chatDraftText.value).toBe("@笔记:标题.md");
    });

    it("非空草稿另起一行追加，不覆盖原文", () => {
        chatDraftText.value = "帮我总结";
        appendDraftText("@笔记:工作/方案.md");
        expect(chatDraftText.value).toBe("帮我总结\n@笔记:工作/方案.md");
    });

    it("已有尾部空白时先去掉再换行，留下相邻多行引用", () => {
        chatDraftText.value = "看看这篇  \n";
        appendDraftText("@笔记:a.md");
        expect(chatDraftText.value).toBe("看看这篇\n@笔记:a.md");
        appendDraftText("@笔记:b.md");
        expect(chatDraftText.value).toBe("看看这篇\n@笔记:a.md\n@笔记:b.md");
    });
});
