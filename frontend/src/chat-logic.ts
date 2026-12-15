// AI 聊天的纯逻辑（零 IO、零 Vue 依赖）：增量文本拼接、会话标题推导、
// wire 消息与流式缓冲的视图归并、时间与耗时展示格式化。
// 测试见 __tests__/chat-logic.test.ts。
// 与 nlparse.ts 同一套纪律：入口只依赖入参，不碰 store/网络/DOM。

// ChatMessage 与 Go store.AIMessage 的 wire 形状一致（字段名 = Go 字段名，
// 可选字段为数据库 NULL 时 bindings 返回 undefined，指针字段返回 null）。
// Reasoning 是流式占位专有的展示字段（推理模型的思考流，不落库）。
export interface ChatMessage {
    ID: string;
    SessionID: string;
    Role: "user" | "assistant" | "tool";
    Content: string;
    ToolCallsJSON?: string;
    ToolCallID?: string;
    ToolName?: string;
    CreatedAt: number;
    /** 该消息对应生成的毫秒耗时；null/undefined = 无耗时（user 消息或存量） */
    DurationMs?: number | null;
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

// CHAT_BOTTOM_SNAP_PX 「贴底」阈值：距内容底部该像素数内视为贴底。流式增量
// 自动跟随滚动与「回到底部」按钮的显隐共用同一口径，两处判断不会打架。
export const CHAT_BOTTOM_SNAP_PX = 120;

// bottomGap 元素内容底与可视底的距离（px）。入参只取三个可读属性的最小形状，
// 便于测试；null/undefined 或任一值非有限数按 0 处理（元素未挂载时不该亮
// 回底按钮）。
export function bottomGap(
    el: { scrollHeight: number; scrollTop: number; clientHeight: number } | null | undefined,
): number {
    if (!el) return 0;
    const gap = el.scrollHeight - el.scrollTop - el.clientHeight;
    return Number.isFinite(gap) ? Math.max(0, gap) : 0;
}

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

// formatDuration 毫秒耗时 → 人读文本：<1 秒取整到毫秒位「820ms」，
// 1~60 秒保留一位小数「3.4s」，≥60 秒「2m05s」。null/undefined 返回空串
// （调用方据此隐藏）。
export function formatDuration(ms: number | null | undefined): string {
    if (ms == null || !Number.isFinite(ms) || ms < 0) return "";
    if (ms < 1000) return `${Math.round(ms)}ms`;
    const sec = ms / 1000;
    if (sec < 60) return `${sec.toFixed(1)}s`;
    const total = Math.round(sec);
    const m = Math.floor(total / 60);
    const s = total % 60;
    return `${m}m${String(s).padStart(2, "0")}s`;
}

// badgeText 未读回复徽标的展示文本：0/无效隐藏（空串）、1~9 显示数字、
// 超过 9 折叠为「9+」，避免长数字撑破 AI 入口按钮。
export function badgeText(count: number): string {
    if (!Number.isFinite(count) || count <= 0) return "";
    return count > 9 ? "9+" : String(count);
}

// formatClock 消息时间戳 → 当天时钟「14:32」，非当天补日期「12-10 14:32」，
// 跨年补年份「2025-12-10 14:32」。now 可注入便于测试。0/无效返回空串。
export function formatClock(ms: number | null | undefined, now = Date.now()): string {
    if (ms == null || !Number.isFinite(ms) || ms <= 0) return "";
    const d = new Date(ms);
    const n = new Date(now);
    const hh = String(d.getHours()).padStart(2, "0");
    const mm = String(d.getMinutes()).padStart(2, "0");
    const clock = `${hh}:${mm}`;
    const sameDay = d.getFullYear() === n.getFullYear()
        && d.getMonth() === n.getMonth() && d.getDate() === n.getDate();
    if (sameDay) return clock;
    const mo = String(d.getMonth() + 1).padStart(2, "0");
    const day = String(d.getDate()).padStart(2, "0");
    if (d.getFullYear() === n.getFullYear()) return `${mo}-${day} ${clock}`;
    return `${d.getFullYear()}-${mo}-${day} ${clock}`;
}
