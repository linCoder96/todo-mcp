// AI 聊天的纯逻辑（零 IO、零 Vue 依赖）：增量文本拼接、会话标题推导、
// wire 消息与流式缓冲的视图归并、时间与耗时展示格式化、输入历史回溯。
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
    AttachmentsJSON?: string;
    CreatedAt: number;
    /** 该消息对应生成的毫秒耗时；null/undefined = 无耗时（user 消息或存量） */
    DurationMs?: number | null;
    Reasoning?: string;
}

// ChatAttachment 与 Go store.ChatAttachment 的 wire 形状一致（消息
// AttachmentsJSON 数组里的一项）。
export interface ChatAttachment {
    ID: string;
    SessionID: string;
    FileName: string;
    Mime: string;
    Size: number;
    StoredName: string;
    Kind: "image" | "file";
    CreatedAt: number;
}

// parseAttachments 宽容解析消息的 AttachmentsJSON（非法 JSON / 空串 /
// 非数组返回空；缺字段的项按零值保留——展示层只看 fileName/storedName）。
export function parseAttachments(json: string | undefined | null): ChatAttachment[] {
    if (!json) return [];
    try {
        const raw = JSON.parse(json) as unknown;
        if (!Array.isArray(raw)) return [];
        const out: ChatAttachment[] = [];
        for (const a of raw) {
            const item = a as Record<string, unknown>;
            if (typeof item?.storedName !== "string" || !item.storedName) continue;
            out.push({
                ID: typeof item.id === "string" ? item.id : "",
                SessionID: typeof item.sessionId === "string" ? item.sessionId : "",
                FileName: typeof item.fileName === "string" ? item.fileName : "附件",
                Mime: typeof item.mime === "string" ? item.mime : "",
                Size: typeof item.size === "number" ? item.size : 0,
                StoredName: item.storedName,
                Kind: item.kind === "image" ? "image" : "file",
                CreatedAt: typeof item.createdAt === "number" ? item.createdAt : 0,
            });
        }
        return out;
    } catch {
        return [];
    }
}

// chatAttachmentURL 聊天附件回放 URL（/chat-attachment 路由，Go 侧流式回文件）。
export function chatAttachmentURL(sessionID: string, storedName: string): string {
    return `/chat-attachment/${encodeURIComponent(sessionID)}/${encodeURIComponent(storedName)}`;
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

// ToolCallInfo 是 assistant 消息 ToolCallsJSON 里的一次调用。
export interface ToolCallInfo {
    id: string;
    name: string;
    arguments: string;
}

// toolCalls 从 ToolCallsJSON 解出调用数组（id / name / arguments）；非法
// JSON 或非数组返回空。
export function toolCalls(json: string | undefined | null): ToolCallInfo[] {
    if (!json) return [];
    try {
        const raw = JSON.parse(json) as { id?: unknown; name?: unknown; arguments?: unknown }[];
        if (!Array.isArray(raw)) return [];
        const out: ToolCallInfo[] = [];
        for (const c of raw) {
            const name = typeof c?.name === "string" ? c.name : "";
            if (!name) continue;
            out.push({
                id: typeof c?.id === "string" ? c.id : "",
                name,
                arguments: typeof c?.arguments === "string" ? c.arguments : "",
            });
        }
        return out;
    } catch {
        return [];
    }
}

// toolCallNames 从 assistant 消息的 ToolCallsJSON 解出工具名列表（渲染
// 「调用 list_tasks、complete_task」 announcing 行用）；非法 JSON 返回空。
export function toolCallNames(json: string | undefined | null): string[] {
    return toolCalls(json).map((c) => c.name);
}

// foldLine 展示用单行折叠：首尾空白去掉、连续空白（含换行）压成单空格。
function foldLine(text: string): string {
    return text.trim().split(/\s+/).filter(Boolean).join(" ");
}

// toolCallDescription 由工具名与参数 JSON 推导一行展示文案：run_command
// 用命令行本身，web_search 用查询词，其余同 title 参数拼接，兜底工具名。
export function toolCallDescription(name: string, argsJSON: string): string {
    let args: Record<string, unknown> = {};
    try {
        const parsed = JSON.parse(argsJSON) as unknown;
        if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
            args = parsed as Record<string, unknown>;
        }
    } catch {
        // 参数不是合法 JSON：回落工具名
    }
    if (name === "run_command" && typeof args.command === "string" && args.command.trim()) {
        return foldLine(args.command);
    }
    if (name === "web_search" && typeof args.query === "string" && args.query.trim()) {
        return `搜索 ${foldLine(args.query)}`;
    }
    if (typeof args.title === "string" && args.title.trim()) {
        return `${name} · ${foldLine(args.title)}`;
    }
    return name;
}

// ToolState 单次工具调用的展示状态。
export type ToolState = "running" | "ok" | "failed";

// ToolActivityItem 折叠组里的一行工具调用（持久化 tool 消息或进行中的事件）。
export interface ToolActivityItem {
    callId: string;
    name: string;
    description: string;
    state: ToolState;
    result?: string;
    elapsedMs?: number | null;
    /** 持久化 tool 消息（渲染时间/尾注用）；live 事件项无 */
    message?: ChatMessage;
}

// LiveToolActivity 与 chat.ts 的 ToolRun 结构兼容的最小 live 事件形状。
export interface LiveToolActivity {
    callId: string;
    name: string;
    args: string;
    phase: "start" | "end";
    ok?: boolean;
    result?: string;
    elapsedMs?: number;
}

// ChatEntry 聊天视图的渲染单元：普通消息，或连续工具调用折叠组。
export type ChatEntry =
    | { kind: "message"; key: string; message: ChatMessage }
    | { kind: "tools"; key: string; title: string; items: ToolActivityItem[] };

// isAnnouncementOnly 仅含工具调用数组、无正文无思考的 assistant 消息
//（「调用 xxx」announce 行），有后续工具结果时并入折叠组不再单独渲染。
function isAnnouncementOnly(m: ChatMessage): boolean {
    if (m.Role !== "assistant") return false;
    if ((m.Content ?? "").trim() !== "") return false;
    if ((m.Reasoning ?? "").trim() !== "") return false;
    return toolCalls(m.ToolCallsJSON).length > 0;
}

// hasToolResultAfter 该消息之后、下一个普通消息之前是否存在 tool 消息
//（中间允许夹着其他 announce-only assistant 消息）。
function hasToolResultAfter(list: ChatMessage[], idx: number): boolean {
    for (let j = idx + 1; j < list.length; j++) {
        const n = list[j];
        if (n.Role === "tool") return true;
        if (isAnnouncementOnly(n)) continue;
        return false;
    }
    return false;
}

function toolItemFromMessage(m: ChatMessage, calls: Map<string, ToolCallInfo>): ToolActivityItem {
    const call = m.ToolCallID ? calls.get(m.ToolCallID) : undefined;
    const name = m.ToolName || call?.name || "工具";
    return {
        callId: m.ToolCallID || m.ID,
        name,
        description: call ? toolCallDescription(call.name, call.arguments) : name,
        state: !!m.Content && m.Content.startsWith("工具执行失败") ? "failed" : "ok",
        result: m.Content,
        elapsedMs: m.DurationMs,
        message: m,
    };
}

function liveToolItem(r: LiveToolActivity): ToolActivityItem {
    const state: ToolState = r.phase === "start" ? "running" : r.ok ? "ok" : "failed";
    return {
        callId: r.callId,
        name: r.name,
        description: toolCallDescription(r.name, r.args),
        state,
        result: r.phase === "end" ? r.result : undefined,
        elapsedMs: r.elapsedMs,
    };
}

// toolGroupTitle 折叠组标题：全部是 run_command 时按「执行 N 命令」，
// 其余按「调用 N 个工具」。
export function toolGroupTitle(items: ToolActivityItem[]): string {
    if (items.length > 0 && items.every((it) => it.name === "run_command")) {
        return `执行 ${items.length} 命令`;
    }
    return `调用 ${items.length} 个工具`;
}

// groupToolActivity 把视图消息归并为渲染单元：相邻的 tool 消息（含夹在其
// 间的 announce-only assistant 消息）折成一个 tools 组，组内每项一行；
// live 工具事件并入末尾的 tools 组（没有则新起一组）。普通消息原样保留。
export function groupToolActivity(messages: ChatMessage[], live: LiveToolActivity[] = []): ChatEntry[] {
    const calls = new Map<string, ToolCallInfo>();
    for (const m of messages) {
        for (const c of toolCalls(m.ToolCallsJSON)) {
            if (c.id) calls.set(c.id, c);
        }
    }
    const entries: ChatEntry[] = [];
    let group: { key: string; items: ToolActivityItem[] } | null = null;
    const flushGroup = () => {
        if (!group) return;
        if (group.items.length > 0) {
            entries.push({ kind: "tools", key: group.key, title: toolGroupTitle(group.items), items: group.items });
        }
        group = null;
    };
    for (let i = 0; i < messages.length; i++) {
        const m = messages[i];
        if (m.Role === "tool") {
            if (!group) group = { key: `tools-${m.ID}`, items: [] };
            group.items.push(toolItemFromMessage(m, calls));
            continue;
        }
        if (isAnnouncementOnly(m) && hasToolResultAfter(messages, i)) {
            if (!group) group = { key: `tools-${m.ID}`, items: [] };
            continue;
        }
        flushGroup();
        entries.push({ kind: "message", key: `msg-${m.ID}`, message: m });
    }
    flushGroup();
    if (live.length > 0) {
        const liveItems = live.map(liveToolItem);
        const last = entries[entries.length - 1];
        if (last && last.kind === "tools") {
            last.items.push(...liveItems);
            last.title = toolGroupTitle(last.items);
        } else {
            entries.push({
                kind: "tools",
                key: `tools-live-${liveItems[0].callId}`,
                title: toolGroupTitle(liveItems),
                items: liveItems,
            });
        }
    }
    return entries;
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

/** taskRefToken 助手引用任务的标记：@任务:标题（助手用 list_tasks 按标题定位）。 */
export function taskRefToken(title: string): string {
    return `@任务:${title}`;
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

// ---------- 输入历史回溯（2026-12-16：↑/↓ 快速填回已发送消息） ----------
// shell 风格的输入历史：输入框为空按 ↑ 取上一条已发送的用户消息、↓ 返回后
// 一条，到两端不再变化；回填后可继续编辑再发送。纯函数，组件层只管接线
//（接管时机与光标处理见 ChatPanel.vue）。

// chatInputHistory 收集会话里可回填的用户输入（旧→新，保序）：只留有正文
// 的 user 消息——纯附件消息没有可填文本，空白正文同样跳过。
export function chatInputHistory(messages: { Role: string; Content?: string }[]): string[] {
    const out: string[] = [];
    for (const m of messages) {
        if (m.Role === "user" && (m.Content ?? "").trim()) out.push(m.Content ?? "");
    }
    return out;
}

// historyStep 历史游标推进一步：dir=-1 是 ↑（取更旧一条），+1 是 ↓（取更新
// 一条）。index 为当前游标，-1 表示未在回溯态（↑ 从最新一条开始；↓ 无处可
// 去原样返回空文本）。到两端夹住不动——「到头不再变化」。
export function historyStep(history: string[], index: number, dir: -1 | 1): { index: number; text: string } {
    if (history.length === 0) return { index: -1, text: "" };
    // 游标越界（回溯中途消息被删/重拉变短）先夹回最新一条，再走这一步。
    const cur = index >= history.length ? history.length - 1 : index;
    if (dir === -1) {
        const next = cur < 0 ? history.length - 1 : Math.max(0, cur - 1);
        return { index: next, text: history[next] };
    }
    if (cur < 0) return { index: cur, text: "" };
    const next = Math.min(history.length - 1, cur + 1);
    return { index: next, text: history[next] };
}
