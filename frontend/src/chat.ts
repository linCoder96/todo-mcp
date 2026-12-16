// AI 聊天状态（detail.ts 同款模块级单例）：会话列表、当前会话、消息、
// 流式缓冲与发送动作。流式增量来自 Go 侧 ai:delta 事件（initChat 注册监听，
// main.ts 在 wails 环境调用一次）。
import { reactive, ref } from "vue";
import { Events } from "@wailsio/runtime";
import * as api from "./wailsjs/todo-mcp/app/guiweb/taskservice";
import type { ChatAttachment as StoreChatAttachment } from "./wailsjs/todo-mcp/app/store";
import { toast, pushNotification } from "./state";
import { summarize, lastUserContent } from "./notification-logic";
import { appendDelta, deriveTitle, mergeWireMessages } from "./chat-logic";
import type { ChatMessage, ChatSession } from "./chat-logic";
import { bytesToBase64, classifyPaste, MAX_PASTE_BYTES } from "./clipboard";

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
// chatFailedSession 记录最近出错的会话 id（2026-12-15：ai:error 不落库失败
// 消息，重试入口靠这个状态驱动，而非消息正文前缀）。发送成功即清空。
export const chatFailedSession = ref("");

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

// sessionTitle reply 通知标题取会话标题，找不到回落「AI 助手」。
function sessionTitle(sid: string): string {
    return chatSessions.value.find((s) => s.ID === sid)?.Title || "AI 助手";
}

// pushReplyNotice 面板关闭时的回复就绪提醒（2026-12-15）：常驻 reply 通知，
// 含会话标题 + 内容摘要 + 「查看回复」入口，点击打开面板并直达该会话。
// reply 类型天然去重（只保留最新一条），无需 dedupeKey；cancelled 不调用此函数。
function pushReplyNotice(sid: string, text: string) {
    if (!sid || chatOpen.value) return;
    pushNotification({
        kind: "reply",
        title: sessionTitle(sid),
        text,
        action: {
            label: "查看回复",
            run: () => {
                void openChat().then(() => {
                    // 会话可能已被删——仍在列表里才切，否则留在当前会话。
                    if (chatSessions.value.some((s) => s.ID === sid) && sid !== chatSessionId.value) {
                        void selectSession(sid);
                    }
                });
            },
        },
    });
}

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
        if (ev?.data?.cancelled) return; // 取消：不落 assistant 消息，无需刷新、不发提醒
        if (sid === chatSessionId.value) chatFailedSession.value = ""; // 本回合成功：清掉失败态
        // 面板关着时回复就绪：入口徽标 + 常驻 reply 通知（含摘要、点击直达）。
        if (!chatOpen.value) {
            chatUnread.value += 1;
            const content = String(ev?.data?.message?.Content ?? "");
            pushReplyNotice(sid, summarize(content) || "回复已完成");
        }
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
        // 面板关着时出错：徽标 + 常驻 reply 通知（含错误摘要、点击直达）。
        // 面板开着则就地 toast（用户正看着，不需要常驻通知）。
        const errText = String(ev?.data?.error ?? "未知错误");
        if (sid === chatSessionId.value) chatFailedSession.value = sid; // 失败态：驱动重试入口
        if (!chatOpen.value) {
            chatUnread.value += 1;
            pushReplyNotice(sid, `回复出错：${summarize(errText)}`);
        } else {
            toast(`AI 回复出错：${errText}`, "error");
        }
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

// ---------- 草稿附件（2026-12-15 聊天附件） ----------
// 输入框随消息待发的附件。来源三路：粘贴 / 系统选择器 / 原生拖放。bytes
// 来自浏览器 File（粘贴/选择），path 来自原生文件选择器与拖放（WebView 拿
// 不到内容，只有系统路径）；previewUrl 是本地对象 URL（图片缩略图，仅展示）。
export interface DraftAttachment {
    localId: string;
    name: string;
    kind: "image" | "file";
    bytes?: Uint8Array;
    path?: string;
    previewUrl?: string;
    size: number;
}
export const chatDraftAttachments = ref<DraftAttachment[]>([]);
const MAX_DRAFT_ATTACHMENTS = 6; // 与 Go 侧 MaxChatAttachmentsPerMsg 对齐

let draftSeq = 0;

// addDraftFiles 粘贴 / 浏览器文件来源的草稿附件（File 内容读成字节，
// 超限或超量拒绝并提示）。
export async function addDraftFiles(files: File[]): Promise<void> {
    for (const f of files) {
        if (chatDraftAttachments.value.length >= MAX_DRAFT_ATTACHMENTS) {
            toast(`一条消息最多 ${MAX_DRAFT_ATTACHMENTS} 个附件`, "error");
            return;
        }
        if (f.size > MAX_PASTE_BYTES) {
            toast(`附件 ${f.name} 超过 50 MiB 上限`, "error");
            continue;
        }
        const bytes = new Uint8Array(await f.arrayBuffer());
        chatDraftAttachments.value = [...chatDraftAttachments.value, {
            localId: `draft-${Date.now()}-${draftSeq++}`,
            name: f.name || "附件",
            kind: f.type.startsWith("image/") ? "image" : "file",
            bytes,
            previewUrl: f.type.startsWith("image/") ? URL.createObjectURL(f) : undefined,
            size: f.size,
        }];
    }
}

// addDraftPaths 原生路径来源的草稿附件（系统选择器 / files-dropped 拖放）。
export function addDraftPaths(paths: string[]): void {
    for (const p of paths) {
        if (chatDraftAttachments.value.length >= MAX_DRAFT_ATTACHMENTS) {
            toast(`一条消息最多 ${MAX_DRAFT_ATTACHMENTS} 个附件`, "error");
            return;
        }
        const name = p.split(/[\\/]/).pop() || "附件";
        chatDraftAttachments.value = [...chatDraftAttachments.value, {
            localId: `draft-${Date.now()}-${draftSeq++}`,
            name,
            kind: /\.(png|jpe?g|gif|webp|bmp)$/i.test(name) ? "image" : "file",
            path: p,
            size: 0,
        }];
    }
}

export function removeDraftAttachment(localId: string): void {
    const list = chatDraftAttachments.value;
    const hit = list.find((d) => d.localId === localId);
    if (hit?.previewUrl) URL.revokeObjectURL(hit.previewUrl);
    chatDraftAttachments.value = list.filter((d) => d.localId !== localId);
}

export function clearDraftAttachments(): void {
    for (const d of chatDraftAttachments.value) {
        if (d.previewUrl) URL.revokeObjectURL(d.previewUrl);
    }
    chatDraftAttachments.value = [];
}

// classifyDraftPaste 把粘贴事件分类成草稿附件（图片/文件），返回是否有附件。
// 纯文本返回 false 不劫持（交给输入框默认行为）。
export async function classifyDraftPaste(e: ClipboardEvent): Promise<boolean> {
    const dt = e.clipboardData;
    if (!dt) return false;
    const { images, files } = classifyPaste(dt);
    const all = [...images, ...files];
    if (all.length === 0) return false;
    e.preventDefault();
    await addDraftFiles(all);
    return true;
}

// send 发送一条消息（文本与草稿附件任一非空即可）：先逐个上传附件，
// 再落库 + 启动生成（流式回包走事件）。上传失败保留草稿附件供重试。
export async function send(text: string): Promise<boolean> {
    const content = text.trim();
    const drafts = chatDraftAttachments.value;
    if ((!content && drafts.length === 0) || chatSending.value) return false;
    if (!chatSessionId.value) {
        await newSession();
        if (!chatSessionId.value) return false;
    }
    chatSending.value = true;
    try {
        const sessionID = chatSessionId.value;
        const uploaded: StoreChatAttachment[] = [];
        for (const d of drafts) {
            if (d.path) {
                const att = await api.AIPutChatAttachmentFromPath(sessionID, d.path);
                if (!att) throw new Error(`附件 ${d.name} 上传失败`);
                uploaded.push(att);
            } else if (d.bytes) {
                if (d.bytes.length > MAX_PASTE_BYTES) throw new Error(`附件 ${d.name} 超过 50 MiB 上限`);
                const att = await api.AIPutChatAttachment(sessionID, d.name, bytesToBase64(d.bytes));
                if (!att) throw new Error(`附件 ${d.name} 上传失败`);
                uploaded.push(att);
            }
        }
        const msg = await api.AISend(sessionID, content, uploaded);
        chatMessages.value = [...chatMessages.value, msg as unknown as ChatMessage];
        clearDraftAttachments();
        chatStreaming.value = true;
        chatStreamingSession.value = chatSessionId.value;
        chatStreamingText.value = "";
        chatFailedSession.value = ""; // 新一轮开始：清掉上一轮的失败态
        // 首条消息自动命名（「新会话」且只有这一条时）：文本优先，空文本用首个附件名
        const session = chatSessions.value.find((s) => s.ID === chatSessionId.value);
        if (session && session.Title === "新会话" && chatMessages.value.length === 1) {
            const title = deriveTitle(content || drafts[0]?.name || "");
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

// canRetry 当前会话是否有可重试的失败回合：最近一次出错发生在当前会话。
// ai:error 不落库失败消息，故用 chatFailedSession 状态驱动，而非消息正文。
export function canRetry(): boolean {
    return !!chatFailedSession.value && chatFailedSession.value === chatSessionId.value;
}

// retryLastUser 重发当前会话最后一条用户输入（用户拍板口径：复用 send()，
// 会新增一条用户消息；零后端改动）。无输入、或在途/流式中不动作，返回 false。
export async function retryLastUser(): Promise<boolean> {
    if (chatSending.value || chatStreaming.value) return false;
    const content = lastUserContent(chatMessages.value as unknown as { Role: string; Content: string }[]);
    if (!content.trim()) return false;
    // 复用 send：走同一条上传/落库/启动生成路径，草稿附件此时为空。
    return send(content);
}

// copyToClipboard 复制文本到系统剪贴板；WebView 里 navigator.clipboard 可能
// 不可用，失败返回 false 由调用方提示手动复制。
export async function copyToClipboard(text: string): Promise<boolean> {
    try {
        if (navigator.clipboard?.writeText) {
            await navigator.clipboard.writeText(text);
            return true;
        }
    } catch {
        // 权限/上下文不可用：下方降级
    }
    return false;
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
