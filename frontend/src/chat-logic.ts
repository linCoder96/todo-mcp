// AI 聊天的纯逻辑（零 IO、零 Vue 依赖）：增量文本拼接、会话标题推导、
// wire 消息与流式缓冲的视图归并。测试见 __tests__/chat-logic.test.ts。
// 与 nlparse.ts 同一套纪律：入口只依赖入参，不碰 store/网络/DOM。

// ChatMessage 与 Go store.AIMessage 的 wire 形状一致（字段名 = Go 字段名，
// 可选字段为数据库 NULL 时 bindings 返回 undefined）。Reasoning 是流式
// 占位专有的展示字段（推理模型的思考流，不落库）。
export interface ChatMessage {
    ID: string;
    SessionID: string;
    Role: "user" | "assistant" | "tool";
    Content: string;
    ToolCallsJSON?: string;
    ToolCallID?: string;
    ToolName?: string;
    CreatedAt: number;
    Reasoning?: string;
}

// ChatSession 与 Go store.AISession 的 wire 形状一致。
export interface ChatSession {
    ID: string;
    Title: string;
    CreatedAt: number;
    UpdatedAt: number;
}

// appendDelta 流式增量拼接（纯字符串，无副作用；空增量原样返回）。
export function appendDelta(existing: string, delta: string): string {
    if (!delta) return existing;
    return existing + delta;
}

// deriveTitle 由首条用户消息推导会话标题：换行折成空格、连续空白折叠、
// 截断到 max 字符（超出加 …）；空白输入回落「新会话」。
export function deriveTitle(text: string, max = 20): string {
    const folded = text.trim().split(/\s+/).filter(Boolean).join(" ");
    if (!folded) return "新会话";
    if (folded.length <= max) return folded;
    return folded.slice(0, max) + "…";
}

// 视图层的流式占位消息 id（持久化消息不会与其冲突：Go 侧是 UUIDv7）。
export const STREAMING_ID = "__streaming__";

// toolCallNames 从 assistant 消息的 ToolCallsJSON 解出工具名列表（渲染
// 「调用 list_tasks、complete_task」 announcing 行用）；非法 JSON 返回空。
export function toolCallNames(json: string | undefined | null): string[] {
    if (!json) return [];
    try {
        const calls = JSON.parse(json) as { name?: unknown }[];
        if (!Array.isArray(calls)) return [];
        return calls.map((c) => (typeof c?.name === "string" ? c.name : "")).filter(Boolean);
    } catch {
        return [];
    }
}

// mergeWireMessages 归并视图消息列表：持久化消息 + 正在生成的流式占位
//（streamingText / reasoningText 任一非空即追加 assistant 占位——思考流先
// 到、正文后到，占位两者都带；渲染层据此画暗色思考块与打字光标）。
// tool 消息透传，渲染层自行决定展示方式。
export function mergeWireMessages(list: ChatMessage[], streamingText: string, reasoningText = ""): ChatMessage[] {
    const out = list.map((m) => ({ ...m }));
    if (streamingText !== "" || reasoningText !== "") {
        out.push({
            ID: STREAMING_ID,
            SessionID: "",
            Role: "assistant",
            Content: streamingText,
            Reasoning: reasoningText === "" ? undefined : reasoningText,
            CreatedAt: 0,
        });
    }
    return out;
}
