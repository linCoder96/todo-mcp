// AI 聊天状态（detail.ts 同款模块级单例）：会话列表、当前会话、消息、
// 流式缓冲与发送动作。流式增量来自 Go 侧 ai:delta 事件（initChat 注册监听，
// main.ts 在 wails 环境调用一次）。
import { reactive, ref } from "vue";
import { Events } from "@wailsio/runtime";
import * as api from "./wailsjs/todo-mcp/app/guiweb/taskservice";
import { toast } from "./state";
import { appendDelta, deriveTitle, mergeWireMessages } from "./chat-logic";
import type { ChatMessage, ChatSession } from "./chat-logic";

export const chatOpen = ref(false);

// ---------- 面板布局（2026-12-11-chat-layouts） ----------
// 三种平铺形态：drawer=右侧抽屉（浮层，边看任务边对话）、split=左右分栏
// （作为 .app 行 flex 的末位子项挤压主内容，非浮层）、fullscreen=整页铺满。
// 用户点名要抽屉之外的平铺布局（左右 / 全屏），这里统一收口布局真源并持久化。
export type ChatLayout = "drawer" | "split" | "fullscreen";
const CHAT_LAYOUT_KEY = "todo-mcp.chatLayout";
function loadChatLayout(): ChatLayout {
    try {
        const raw = localStorage.getItem(CHAT_LAYOUT_KEY);
        if (raw === "drawer" || raw === "split" || raw === "fullscreen") return raw;
    } catch { /* localStorage 不可用忽略（会话级体验） */ }
    return "drawer";
}
export const chatLayout = ref<ChatLayout>(loadChatLayout());
export function setChatLayout(l: ChatLayout) {
    chatLayout.value = l;
    try { localStorage.setItem(CHAT_LAYOUT_KEY, l); } catch { /* 忽略 */ }
}

export const chatSessions = ref<ChatSession[]>([]);
export const chatSessionId = ref("");
export const chatMessages = ref<ChatMessage[]>([]); // 当前会话持久化消息
export const chatLoading = ref(false); // 消息/会话加载中
export const chatSending = ref(false); // 发送请求在途
export const chatStreaming = ref(false); // 有生成回合在进行（全局）
export const chatStreamingSession = ref(""); // 正在生成的会话 id
export const chatStreamingText = ref(""); // 当前会话的流式缓冲（跨会话切换时各自独立渲染）
export const chatReasoningText = ref(""); // 当前会话的思考流缓冲（推理模型「思考中」暗色块）
export const chatReady = ref<boolean | null>(null); // 模型配置是否齐备（null=未知）
// chatUnread 未读回复提醒：面板关闭时收到 AI 回复/出错即 +1，打开面板清零。
// App 侧 AI 入口按钮据此亮徽标 + 脉冲——回复就绪/出错不再无人知晓。
export const chatUnread = ref(0);

// ToolRun 是一次工具调用的实时状态（ai:tool 事件；持久化后的卡片以消息
// 为准，live 卡片只负责「执行中」的即时反馈）。
export interface ToolRun {
    callId: string;
    name: string;
    args: string;
    phase: "start" | "end";
    ok?: boolean;
    result?: string;
    elapsedMs?: number;
}
export const chatToolRuns = ref<Record<string, ToolRun>>({});

// 各会话独立的流式缓冲：切换会话时保留另一会话的进行中文本。
// 必须是响应式 Map：chatViewMessages() 里的 .get 会被视图 computed 追踪，
// 普通 Map 不触发依赖收集 → ai:delta 到达视图不失效，回复憋到 ai:done
// 一次性出现（表现为「非流式」）。
const streamBuffers = reactive(new Map<string, string>());
// 思考流缓冲（ai:reasoning；只在生成中存在，轮次边界/结束即清）。
const reasoningBuffers = reactive(new Map<string, string>());

// 视图消息 = 持久化消息 + 当前会话的流式占位（含思考流）。
export function chatViewMessages(): ChatMessage[] {
    return mergeWireMessages(
        chatMessages.value,
        streamBuffers.get(chatSessionId.value) ?? "",
        reasoningBuffers.get(chatSessionId.value) ?? "",
    );
}

export function isStreamingHere(): boolean {
    return chatStreaming.value && chatStreamingSession.value === chatSessionId.value;
}

let inited = false;

// initChat 注册流式事件监听（仅 wails 环境调用一次）。
export function initChat() {
    if (inited) return;
    inited = true;
    Events.On("ai:delta", (ev: { data?: { sessionId?: string; text?: string } }) => {
        const data = ev?.data;
        const sid = String(data?.sessionId ?? "");
        if (!sid) return;
        streamBuffers.set(sid, appendDelta(streamBuffers.get(sid) ?? "", String(data?.text ?? "")));
        if (sid === chatSessionId.value) chatStreamingText.value = streamBuffers.get(sid)!;
    });
    Events.On("ai:reasoning", (ev: { data?: { sessionId?: string; text?: string } }) => {
        const data = ev?.data;
        const sid = String(data?.sessionId ?? "");
        if (!sid) return;
        reasoningBuffers.set(sid, (reasoningBuffers.get(sid) ?? "") + String(data?.text ?? ""));
        if (sid === chatSessionId.value) chatReasoningText.value = reasoningBuffers.get(sid)!;
    });
    Events.On("ai:tool", (ev: { data?: { sessionId?: string; callId?: string; name?: string; args?: string; phase?: "start" | "end"; ok?: boolean; result?: string; elapsedMs?: number } }) => {
        const d = ev?.data;
        const sid = String(d?.sessionId ?? "");
        if (!d?.callId || !sid) return;
        if (d.phase === "start") {
            // 新一轮开始：清掉上一轮的流式文本与思考流并重拉消息——上一轮
            // assistant（含调用数组）此刻已落库，避免缓冲与持久化文本重复显示。
            streamBuffers.delete(sid);
            reasoningBuffers.delete(sid);
            if (sid === chatSessionId.value) {
                chatStreamingText.value = "";
                chatReasoningText.value = "";
                void reloadMessages(sid);
            }
        }
        if (sid !== chatSessionId.value) return;
        chatToolRuns.value = {
            ...chatToolRuns.value,
            [d.callId]: {
                callId: d.callId, name: String(d.name ?? ""), args: String(d.args ?? ""),
                phase: d.phase === "end" ? "end" : "start",
                ok: d.ok, result: d.result, elapsedMs: d.elapsedMs,
            },
        };
    });
    Events.On("ai:done", (ev: { data?: { sessionId?: string; cancelled?: boolean; message?: ChatMessage } }) => {
        const sid = String(ev?.data?.sessionId ?? "");
        streamBuffers.delete(sid);
        reasoningBuffers.delete(sid);
        if (sid === chatSessionId.value) {
            chatStreamingText.value = "";
            chatReasoningText.value = "";
            chatToolRuns.value = {}; // 持久化卡片已可见，live 卡片退场
        }
        chatStreaming.value = false;
        chatStreamingSession.value = "";
        if (ev?.data?.cancelled) return; // 取消：不落 assistant 消息，无需刷新
        // 面板关着时回复就绪：入口按钮亮未读提醒（打开面板即清零）。
        if (!chatOpen.value) chatUnread.value += 1;
        void reloadMessages(sid);
        void refreshSessionOrder();
    });
    Events.On("ai:error", (ev: { data?: { sessionId?: string; error?: string } }) => {
        const sid = String(ev?.data?.sessionId ?? "");
        streamBuffers.delete(sid);
        reasoningBuffers.delete(sid);
        if (sid === chatSessionId.value) {
            chatStreamingText.value = "";
            chatReasoningText.value = "";
            chatToolRuns.value = {};
        }
        chatStreaming.value = false;
        chatStreamingSession.value = "";
        // 面板关着时出错同样计数提醒——toast 稍纵即逝，徽标持久可点。
        if (!chatOpen.value) chatUnread.value += 1;
        toast(`AI 回复出错：${ev?.data?.error ?? "未知错误"}`, "error");
    });
}

// reloadMessages 重新拉取会话消息（ai:done 后对齐持久化真相）。
async function reloadMessages(sessionID: string) {
    if (sessionID !== chatSessionId.value) return;
    chatLoading.value = true;
    try {
        const list = await api.AIMessages(sessionID);
        if (sessionID !== chatSessionId.value) return; // 期间切走了会话
        chatMessages.value = (list ?? []) as unknown as ChatMessage[];
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        chatLoading.value = false;
    }
}

// refreshSessionOrder 重拉会话列表（生成完的会话按 updated_at 顶到最前）。
async function refreshSessionOrder() {
    try {
        const list = await api.AISessions();
        chatSessions.value = (list ?? []) as unknown as ChatSession[];
    } catch {
        // 列表刷新失败不打扰（下次操作会再拉）
    }
}

async function loadConfig() {
    try {
        const cfg = await api.AIConfig();
        chatReady.value = !!cfg && !!cfg.Protocol && !!cfg.Model && (cfg.Protocol === "openai" || !!cfg.APIKey);
    } catch {
        chatReady.value = false;
    }
}

// openChat 打开面板：拉会话列表与配置；无任何会话时建一个「新会话」。
export async function openChat() {
    chatOpen.value = true;
    chatUnread.value = 0; // 打开面板即视为已读，提醒徽标退场
    void loadConfig();
    try {
        const list = await api.AISessions();
        chatSessions.value = (list ?? []) as unknown as ChatSession[];
        if (chatSessions.value.length === 0) {
            await newSession();
        } else if (!chatSessions.value.some((s) => s.ID === chatSessionId.value)) {
            await selectSession(chatSessions.value[0].ID);
        }
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

export function closeChat() {
    chatOpen.value = false;
}

// selectSession 切换会话：拉消息、把流式缓冲指到该会话（live 工具卡片随
// 会话走，切走即清）。
export async function selectSession(id: string) {
    if (id === chatSessionId.value) return;
    chatSessionId.value = id;
    chatMessages.value = [];
    chatStreamingText.value = streamBuffers.get(id) ?? "";
    chatReasoningText.value = reasoningBuffers.get(id) ?? "";
    chatToolRuns.value = {};
    await reloadMessages(id);
}

// newSession 新建并切入（当前会话为空且无流式时复用，避免堆积空会话）。
export async function newSession() {
    const current = chatMessages.value;
    if (!chatStreaming.value && chatSessionId.value && current.length === 0) {
        return; // 已在空会话里，不再新建
    }
    try {
        const created = await api.AINewSession("");
        const s = created as unknown as ChatSession | null;
        if (!s) return;
        chatSessions.value = [s, ...chatSessions.value];
        await selectSession(s.ID);
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

// send 发送一条消息：落库 + 启动生成（流式回包走事件）。
export async function send(text: string): Promise<boolean> {
    const content = text.trim();
    if (!content || chatSending.value) return false;
    if (!chatSessionId.value) {
        await newSession();
        if (!chatSessionId.value) return false;
    }
    chatSending.value = true;
    try {
        const msg = await api.AISend(chatSessionId.value, content);
        chatMessages.value = [...chatMessages.value, msg as unknown as ChatMessage];
        chatStreaming.value = true;
        chatStreamingSession.value = chatSessionId.value;
        chatStreamingText.value = "";
        // 首条消息自动命名（「新会话」且只有这一条时）
        const session = chatSessions.value.find((s) => s.ID === chatSessionId.value);
        if (session && session.Title === "新会话" && chatMessages.value.length === 1) {
            const title = deriveTitle(content);
            session.Title = title;
            void api.AIRenameSession(session.ID, title).catch(() => { /* 命名失败不打扰 */ });
        }
        return true;
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
        return false;
    } finally {
        chatSending.value = false;
    }
}

// cancel 取消当前生成。
export function cancelChat() {
    void api.AICancel().catch(() => { /* 引擎侧事件负责收尾 */ });
}

// renameSession 重命名（列表与当前选中同步）。
export async function renameSession(id: string, title: string) {
    const clean = title.trim();
    if (!clean) return;
    try {
        await api.AIRenameSession(id, clean);
        const session = chatSessions.value.find((s) => s.ID === id);
        if (session) session.Title = clean;
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

// deleteSession 删除会话（确认框由组件层发起）；删的是当前会话时切走。
export async function deleteSession(id: string) {
    try {
        await api.AIDeleteSession(id);
        streamBuffers.delete(id);
        reasoningBuffers.delete(id);
        chatSessions.value = chatSessions.value.filter((s) => s.ID !== id);
        if (chatSessionId.value === id) {
            chatSessionId.value = "";
            chatMessages.value = [];
            chatStreamingText.value = "";
            chatReasoningText.value = "";
            chatToolRuns.value = {};
            if (chatSessions.value.length > 0) {
                await selectSession(chatSessions.value[0].ID);
            } else {
                await newSession();
            }
        }
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}
