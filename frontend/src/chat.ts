// AI 聊天状态（detail.ts 同款模块级单例）：会话列表、当前会话、消息、
// 流式缓冲与发送动作。流式增量来自 Go 侧 ai:delta 事件（initChat 注册监听，
// main.ts 在 wails 环境调用一次）。
import { computed, reactive, ref } from "vue";
import { Events } from "@wailsio/runtime";
import * as api from "./wailsjs/todo-mcp/app/guiweb/taskservice";
import type { ChatAttachment as StoreChatAttachment } from "./wailsjs/todo-mcp/app/store";
import { toast, pushNotification } from "./state";
import { summarize, lastUserContent } from "./notification-logic";
import { appendDelta, deriveTitle, mergeWireMessages } from "./chat-logic";
import type { ChatMessage, ChatSession } from "./chat-logic";
import { bytesToBase64, classifyPaste, MAX_PASTE_BYTES } from "./clipboard";

export const chatOpen = ref(false);

// ---------- 草稿文本通道（2026-12-22 笔记「助手直接引用」） ----------
// draft 真源收口在这里：ChatPanel 的 textarea 直接绑定 chatDraftText，笔记板块
// 通过 appendDraftText 跨组件插入引用文本（如 @笔记:folder/name.md），无需事件总线。
export const chatDraftText = ref("");

/** appendDraftText 把一段文本追加到聊天草稿；已有非空内容时另起一行，不覆盖。 */
export function appendDraftText(text: string): void {
    const cur = chatDraftText.value;
    chatDraftText.value = cur.trim() ? `${cur.replace(/\s+$/, "")}\n${text}` : text;
}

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
// 发送在途按会话记：会话 A 上传附件/发请求不再阻塞会话 B 发送。
const pendingSends = reactive(new Set<string>());
export function isSendingHere(): boolean { return pendingSends.has(chatSessionId.value); }
// 会话运行态（2026-12-16 多会话并发）：由 Go 的 ai:status 事件驱动。idle=
// 无记录；done/error 保留到下次发送或删会话，切回后台会话也能看到结果。
export type AgentStatus = "working" | "done" | "error" | "idle";
export const chatSessionStatus = reactive(new Map<string, AgentStatus>());
export function agentStatus(id: string): AgentStatus { return chatSessionStatus.get(id) ?? "idle"; }
function setAgentStatus(id: string, status: AgentStatus) {
    if (!id) return;
    if (status === "idle") chatSessionStatus.delete(id);
    else chatSessionStatus.set(id, status);
}
// 任意会话在生成（App 徽标用）；当前会话是否生成为 isStreamingHere。
export const chatStreaming = computed(() => [...chatSessionStatus.values()].some((s) => s === "working"));
export const chatStreamingText = ref(""); // 当前会话的流式缓冲（跨会话切换时各自独立渲染）
export const chatReasoningText = ref(""); // 当前会话的思考流缓冲（推理模型「思考中」暗色块）
export const chatReady = ref<boolean | null>(null); // 模型配置是否齐备（null=未知）
// chatUnread 未读回复提醒：面板关闭时收到 AI 回复/出错即 +1，打开面板清零。
// App 侧 AI 入口按钮据此亮徽标 + 脉冲——回复就绪/出错不再无人知晓。
export const chatUnread = ref(0);

// ToolRun 是一次工具调用的实时状态（ai:tool 事件；持久化后的卡片以消息
// 为准，live 卡片只负责「执行中」的即时反馈）。按会话分开存，后台会话的
// 工具事件不串进当前视图。
export interface ToolRun {
    callId: string;
    name: string;
    args: string;
    phase: "start" | "end";
    ok?: boolean;
    result?: string;
    elapsedMs?: number;
}
const toolRunsBySession = reactive(new Map<string, Record<string, ToolRun>>());
export const chatToolRuns = computed<Record<string, ToolRun>>(
    () => toolRunsBySession.get(chatSessionId.value) ?? {},
);
function setToolRun(sid: string, run: ToolRun) {
    toolRunsBySession.set(sid, { ...(toolRunsBySession.get(sid) ?? {}), [run.callId]: run });
}
function clearToolRuns(sid: string) {
    toolRunsBySession.delete(sid);
}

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
    return agentStatus(chatSessionId.value) === "working";
}

// ---------- 工具权限确认（ai:permission；三态闸门的 confirm 策略弹窗） ----------
// Go 侧每次工具调用前按策略准入，confirm 发本事件等用户裁决，timeoutMs
// 到点后端自动拒绝。同会话生成串行，但多会话可并发 → 允许多个待确认项，
// key=requestId。receivedAt 记本地收到时刻，弹窗按 receivedAt+timeoutMs 倒计时。
export type AiPermissionDecision = "approve" | "remember" | "reject";
export interface AiPermissionRequest {
    requestId: string;
    sessionId: string;
    tool: string;
    args: string; // JSON 字符串；展示时尝试格式化
    rememberable: boolean; // true 才显示「本会话记住」
    timeoutMs: number;
    receivedAt: number;
}
const aiPermissionMap = reactive(new Map<string, AiPermissionRequest>());
// 弹窗按收到顺序渲染（最早请求在最前）。
export const aiPermissionRequests = computed<AiPermissionRequest[]>(
    () => [...aiPermissionMap.values()].sort((a, b) => a.receivedAt - b.receivedAt),
);
// discardAiPermission 本地丢弃一条待确认：倒计时到点后端已自动拒绝，无需应答，
// 或者弹窗在超时后已被用户关闭。
export function discardAiPermission(requestId: string): void {
    aiPermissionMap.delete(requestId);
}
// respondAiPermission 应答弹窗：approve=批准 / remember=批准并本会话记住 /
// reject=拒绝。成功从待确认集合移除；requestId 不存在（已超时）等情况下后端
// 报错，toast 提示并同步丢弃本地条目（后端已裁决，弹窗再无有效应答）。
export async function respondAiPermission(requestId: string, decision: AiPermissionDecision): Promise<void> {
    if (!aiPermissionMap.has(requestId)) return;
    try {
        await api.AiPermissionRespond(requestId, decision);
        aiPermissionMap.delete(requestId);
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
        aiPermissionMap.delete(requestId);
    }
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
        setToolRun(sid, {
            callId: d.callId, name: String(d.name ?? ""), args: String(d.args ?? ""),
            phase: d.phase === "end" ? "end" : "start",
            ok: d.ok, result: d.result, elapsedMs: d.elapsedMs,
        });
    });
    Events.On("ai:done", (ev: { data?: { sessionId?: string; cancelled?: boolean; message?: ChatMessage } }) => {
        const sid = String(ev?.data?.sessionId ?? "");
        streamBuffers.delete(sid);
        reasoningBuffers.delete(sid);
        clearToolRuns(sid);
        if (sid === chatSessionId.value) {
            chatStreamingText.value = "";
            chatReasoningText.value = "";
        }
        // 只清该会话状态：其他会话仍在生成时徽标/按钮保持原样。
        setAgentStatus(sid, ev?.data?.cancelled ? "idle" : "done");
        if (ev?.data?.cancelled) return; // 取消：不落 assistant 消息，无需刷新、不发提醒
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
        clearToolRuns(sid);
        if (sid === chatSessionId.value) {
            chatStreamingText.value = "";
            chatReasoningText.value = "";
        }
        setAgentStatus(sid, "error"); // 失败态驱动该会话的重试入口
        // 面板关着时出错：徽标 + 常驻 reply 通知（含错误摘要、点击直达）。
        // 面板开着则就地 toast（用户正看着，不需要常驻通知）。
        const errText = String(ev?.data?.error ?? "未知错误");
        if (!chatOpen.value) {
            chatUnread.value += 1;
            pushReplyNotice(sid, `回复出错：${summarize(errText)}`);
        } else {
            toast(`AI 回复出错：${errText}`, "error");
        }
    });
    // Go 侧权威运行态：会话开始生成/终态时广播；面板关闭、切会话也不会漏。
    Events.On("ai:status", (ev: { data?: { sessionId?: string; status?: AgentStatus } }) => {
        const sid = String(ev?.data?.sessionId ?? "");
        if (!sid || !ev?.data?.status) return;
        setAgentStatus(sid, ev.data.status);
    });
    // 单次定时任务到点：Go 已建专用会话并投递指令，这里调起面板直达该会话。
    Events.On("schedule:fire", (ev: { data?: { sessionId?: string; title?: string } }) => {
        const sid = String(ev?.data?.sessionId ?? "");
        if (!sid) return;
        toast(`定时任务「${ev.data?.title ?? ""}」已调起 AI 执行`, "ok");
        void openChat().then(() => {
            if (chatSessions.value.some((s) => s.ID === sid) && sid !== chatSessionId.value) {
                void selectSession(sid);
            }
        });
    });
    Events.On("schedule:error", (ev: { data?: { title?: string; error?: string } }) => {
        toast(`定时任务「${ev.data?.title ?? ""}」未能执行：${ev.data?.error ?? "未知错误"}`, "error");
    });
    // 工具权限闸门：confirm 策略的工具调用等用户裁决（多会话可并发待确认）。
    Events.On("ai:permission", (ev: { data?: { requestId?: string; sessionId?: string; tool?: string; args?: string; rememberable?: boolean; timeoutMs?: number } }) => {
        const d = ev?.data;
        const id = String(d?.requestId ?? "");
        if (!id) return;
        aiPermissionMap.set(id, {
            requestId: id,
            sessionId: String(d?.sessionId ?? ""),
            tool: String(d?.tool ?? ""),
            args: String(d?.args ?? ""),
            rememberable: Boolean(d?.rememberable),
            timeoutMs: Number(d?.timeoutMs ?? 120000),
            receivedAt: Date.now(),
        });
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

// selectSession 切换会话：拉消息、把流式缓冲指到该会话（工具卡片按会话
// 分别保留，切回来还能看到后台会话的进行中工具）。
export async function selectSession(id: string) {
    if (id === chatSessionId.value) return;
    chatSessionId.value = id;
    chatMessages.value = [];
    chatStreamingText.value = streamBuffers.get(id) ?? "";
    chatReasoningText.value = reasoningBuffers.get(id) ?? "";
    await reloadMessages(id);
}

// newSession 新建并切入（当前会话为空且无流式时复用，避免堆积空会话）。
export async function newSession() {
    const current = chatMessages.value;
    if (!isStreamingHere() && !isSendingHere() && chatSessionId.value && current.length === 0) {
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
    if (!content && drafts.length === 0) return false;
    if (!chatSessionId.value) {
        await newSession();
        if (!chatSessionId.value) return false;
    }
    const sessionID = chatSessionId.value;
    if (pendingSends.has(sessionID) || agentStatus(sessionID) === "working") {
        toast("该会话已有 AI 回复正在生成", "error");
        return false;
    }
    pendingSends.add(sessionID);
    try {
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
        const firstMessage = chatMessages.value.length === 0;
        await api.AISend(sessionID, content, uploaded);
        // 生成可能在 AISend 返回前就完成（ai:done 已到）。此时不再追加本地
        // 消息/改写状态，直接重拉持久化真相，避免重复用户消息或把终态
        // 覆盖回 working。working 状态由 Go 的 ai:status 权威事件驱动。
        void reloadMessages(sessionID);
        clearDraftAttachments();
        if (sessionID === chatSessionId.value) chatStreamingText.value = "";
        // 首条消息自动命名（「新会话」且发送前无消息时）：文本优先，空文本用首个附件名
        const session = chatSessions.value.find((s) => s.ID === sessionID);
        if (session && session.Title === "新会话" && firstMessage) {
            const title = deriveTitle(content || drafts[0]?.name || "");
            session.Title = title;
            void api.AIRenameSession(session.ID, title).catch(() => { /* 命名失败不打扰 */ });
        }
        return true;
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
        return false;
    } finally {
        pendingSends.delete(sessionID);
    }
}

// cancel 停止指定会话（默认当前）的生成；其他会话不受影响。
export function cancelChat(sessionID = chatSessionId.value) {
    if (!sessionID) return;
    void api.AICancelSession(sessionID).catch(() => { /* 引擎侧事件负责收尾 */ });
}

// canRetry 当前会话是否有可重试的失败回合：最近一次出错发生在当前会话。
// ai:error 不落库失败消息，重试入口由会话运行态（error）驱动，而非消息正文。
export function canRetry(): boolean {
    return agentStatus(chatSessionId.value) === "error";
}

// retryLastUser 重发当前会话最后一条用户输入（用户拍板口径：复用 send()，
// 会新增一条用户消息；零后端改动）。无输入、或在途/流式中不动作，返回 false。
export async function retryLastUser(): Promise<boolean> {
    if (isSendingHere() || isStreamingHere()) return false;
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
        setAgentStatus(id, "idle");
        clearToolRuns(id);
        pendingSends.delete(id);
        chatSessions.value = chatSessions.value.filter((s) => s.ID !== id);
        if (chatSessionId.value === id) {
            chatSessionId.value = "";
            chatMessages.value = [];
            chatStreamingText.value = "";
            chatReasoningText.value = "";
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
