<script setup lang="ts">
// AI 聊天面板：抽屉（drawer）/ 左右分栏（split）/ 全屏（fullscreen）三形态。
// 仅全屏把会话管理放到左侧列表栏（空间充裕）；抽屉与左右分栏宽度有限，
// 都在顶部下拉管理会话。消息展示发送时间，助手与工具消息另标生成/执行耗时。
// 视觉口径：沿用 App 的靛蓝玻璃 token；助手回复不带气泡盒（正文直出），
// 工具活动收敛为状态点 chip；图标统一 20 viewBox 线性 SVG（禁字形/emoji）。
import { computed, nextTick, onUnmounted, ref, watch } from "vue";
import { renderMD } from "../markdown";
import {
    chatOpen, chatSessions, chatSessionId, chatMessages, chatLoading,
    chatStreamingText, chatReasoningText, chatReady, chatViewMessages, chatToolRuns,
    agentStatus, isSendingHere, isStreamingHere, closeChat, selectSession, newSession, send, cancelChat,
    renameSession, deleteSession, chatLayout, setChatLayout,
    chatDraftAttachments, addDraftPaths, removeDraftAttachment,
    classifyDraftPaste, canRetry, retryLastUser, copyToClipboard, chatDraftText,
    aiPermissionRequests, respondAiPermission, discardAiPermission,
} from "../chat";
import type { AiPermissionDecision, AiPermissionRequest } from "../chat";
import { formatToolArgs } from "../toolPermissions";
import { toast } from "../state";
import { Dialogs } from "@wailsio/runtime";
import { STREAMING_ID, toolCallNames, formatClock, formatDuration, bottomGap, CHAT_BOTTOM_SNAP_PX, groupToolActivity, parseAttachments, chatAttachmentURL, chatInputHistory, historyStep } from "../chat-logic";
import type { ChatMessage, ToolActivityItem, ToolState } from "../chat-logic";
import type { ChatSession } from "../chat-logic";
import { confirmAction } from "../confirm";
import { menuStyleAt } from "../appearance";

// Markdown 渲染共用 frontend/src/markdown.ts（与笔记预览同一口径）。

// 线性图标公共属性（stroke 继承 currentColor）；填色图形单独在 path 上覆盖。
const svgAttrs = {
    viewBox: "0 0 20 20", fill: "none", stroke: "currentColor",
    "stroke-width": "1.5", "stroke-linecap": "round", "stroke-linejoin": "round",
    "aria-hidden": true,
} as const;

// 空会话引导：点击即发送。措辞用任务板真实口径（查询/统计），不发明功能。
const suggestions = [
    "今天有什么到期任务？",
    "未完成的任务有哪些",
    "统计一下各状态的任务数",
] as const;

const view = computed(() => chatViewMessages());
const currentSession = computed(() => chatSessions.value.find((s) => s.ID === chatSessionId.value) ?? null);

// 会话状态 chip（ai:status 驱动）：生成中/已完成/出错才显示，idle 不占位。
const AGENT_STATUS_LABEL: Record<string, string> = { working: "生成中", done: "已完成", error: "出错", idle: "" };
function agentStatusOf(id: string): string { return agentStatus(id); }
function statusLabel(id: string): string { return AGENT_STATUS_LABEL[agentStatusOf(id)] ?? ""; }

// ---------- 工具权限确认弹窗（ai:permission；confirm 策略的工具调用） ----------
// 倒计时 = receivedAt + timeoutMs；0.5s 心跳仅在有待确认项时跳动。到点禁用
// 三个按钮（后端已自动拒绝），留「关闭」就地丢弃；未超时按 decision 应答。
const permNow = ref(Date.now());
let permTicker = 0;
watch(
    () => aiPermissionRequests.value.length,
    (n) => {
        if (n > 0 && permTicker === 0) {
            permTicker = window.setInterval(() => { permNow.value = Date.now(); }, 500);
        } else if (n === 0 && permTicker !== 0) {
            clearInterval(permTicker);
            permTicker = 0;
        }
    },
);
onUnmounted(() => {
    if (permTicker !== 0) clearInterval(permTicker);
});

function permRemainingSec(req: AiPermissionRequest): number {
    return Math.max(0, Math.ceil((req.receivedAt + req.timeoutMs - permNow.value) / 1000));
}
function permExpired(req: AiPermissionRequest): boolean {
    return permRemainingSec(req) <= 0;
}
function answerPerm(req: AiPermissionRequest, decision: AiPermissionDecision): void {
    if (permExpired(req)) return;
    void respondAiPermission(req.requestId, decision);
}

// 仅全屏用左侧会话列表栏（空间充裕）；抽屉与左右分栏都在顶部管理会话。
const fullscreen = computed(() => chatLayout.value === "fullscreen");

// live 工具卡片：ai:tool 事件里还没落库成消息的那部分（避免与持久化卡片重复）。
const liveTools = computed(() =>
    Object.values(chatToolRuns.value).filter((r) => !chatMessages.value.some((m) => m.ToolCallID === r.callId)),
);

// 工具结果展开集合（默认收起；点卡片切换）。
const expandedTools = ref(new Set<string>());
function toggleTool(id: string | undefined) {
    if (!id) return;
    const next = new Set(expandedTools.value);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    expandedTools.value = next;
}

// 视图渲染单元：普通消息 + 连续工具调用折叠组（live 工具事件并入末尾组）。
const viewEntries = computed(() => groupToolActivity(view.value, liveTools.value));

// 时间轴日期头：消息按天分节；tools 组与 CreatedAt=0（流式中）沿用上一节，
// 不产生新日期头。
const WEEK_LABELS = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"] as const;

function dateLabel(ms: number): string {
    const d = new Date(ms);
    return `${d.getMonth() + 1}月${d.getDate()}日 (${WEEK_LABELS[d.getDay()]})`;
}

type TimelineEntry =
    | { kind: "date"; label: string; key: string }
    | { kind: "message"; key: string; message: ChatMessage }
    | { kind: "tools"; key: string; title: string; items: ToolActivityItem[] };

// 模板内判别收窄（vue-tsc 对 v-else-if 链）不可靠，工具组访问走这两个 helper。
function isTimelineGroupOpen(entry: TimelineEntry): boolean {
    return entry.kind === "tools" && isGroupOpen(entry);
}

function groupItemsOf(entry: TimelineEntry): ToolActivityItem[] {
    return entry.kind === "tools" ? entry.items : [];
}

function firstToolOf(entry: TimelineEntry): ToolActivityItem | null {
    return entry.kind === "tools" && entry.items.length > 0 ? entry.items[0] : null;
}

function groupTitleOf(entry: TimelineEntry): string {
    return entry.kind === "tools" ? entry.title : "";
}

const datedEntries = computed<TimelineEntry[]>(() => {
    const out: TimelineEntry[] = [];
    let last = "";
    for (const entry of viewEntries.value) {
        const ms = entry.kind === "message" ? entry.message.CreatedAt : 0;
        if (ms > 0) {
            const label = dateLabel(ms);
            if (label !== last) {
                last = label;
                out.push({ kind: "date", label, key: `date-${label}` });
            }
        }
        out.push(entry);
    }
    return out;
});
// 折叠组展开集合（2026-12-15：默认收起，长对话减负；点击组头展开看明细）。
// 存「已展开」的 key 集合，默认空 = 全收起；含运行中工具的组强制展开（下方
// isGroupOpen），让用户实时看到执行进度。
const expandedGroups = ref(new Set<string>());
function toggleGroup(key: string) {
    const next = new Set(expandedGroups.value);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    expandedGroups.value = next;
}
function isGroupOpen(entry: { key: string; items: { state: ToolState }[] }): boolean {
    // 有工具正在执行时强制展开，结束前不让用户误收起看不到进度。
    return expandedGroups.value.has(entry.key) || entry.items.some((it) => it.state === "running");
}
function toolStateLabel(state: ToolState): string {
    if (state === "running") return "执行中";
    if (state === "failed") return "执行失败";
    return "已执行";
}

// 消息尾注：助手/工具标耗时，用户只标时间；无内容（如流式占位）不显示。
function msgDuration(m: ChatMessage): string {
    if (m.Role === "user") return "";
    return formatDuration(m.DurationMs);
}
function msgClock(m: ChatMessage): string {
    return formatClock(m.CreatedAt);
}
function hasMeta(m: ChatMessage): boolean {
    return !!msgClock(m) || !!msgDuration(m);
}

// 复制助手正文（纯文本，不含工具 announce）；流式占位不提供复制。
async function copyMessage(m: ChatMessage) {
    if (m.ID === STREAMING_ID || !m.Content) return;
    const ok = await copyToClipboard(m.Content);
    toast(ok ? "已复制回复内容" : "复制失败，请手动选择文本", ok ? "ok" : "error");
}

// 重试：重发最后一条用户输入。仅在存在失败回合、非流式中可用。
async function retry() {
    if (!canRetry()) return;
    const ok = await retryLastUser();
    if (!ok) toast("重试失败：请检查输入后手动发送", "error");
}

// 自动滚动到底部：新消息或流式增量时（用户手动上滚时不打扰——简化处理：
// 仅当本来就贴近底部时跟随）。贴底口径与「回到底部」按钮共用 bottomGap 阈值。
const bodyEl = ref<HTMLElement | null>(null);
// atBottom 用户是否贴近内容底部；false 时亮出回底按钮。
const atBottom = ref(true);
// pendingBottom 会话切换/面板打开后强制回底标记：此时消息可能还没加载完，
// 由下方 view 长度 watch 在内容到达时消费（避免停留在旧滚动位置）。
let pendingBottom = false;

// forceScrollToBottom 强制定位到最新消息。打开面板/切换会话时消息列表是异步
// 拉取 + v-if 刚挂载的，nextTick 一次滚动可能在布局完成前执行而停在旧位置；
// 追加两帧 requestAnimationFrame 兜底（DOM 稳定后复滚一次），确保最终停在最新。
function forceScrollToBottom() {
    void nextTick(() => {
        const el = bodyEl.value;
        if (!el) return;
        el.scrollTop = el.scrollHeight;
        atBottom.value = true;
        requestAnimationFrame(() => requestAnimationFrame(() => {
            const cur = bodyEl.value;
            if (!cur) return;
            // 用户在两帧间隙手动上滚则不再打扰（滚动事件已把 atBottom 置 false）。
            if (!atBottom.value) return;
            cur.scrollTop = cur.scrollHeight;
        }));
    });
}
// 面板打开（组件常驻，不随开关重挂载）：直接定位到底部；消息若仍在异步
// 拉取，下方 chatMessages 替换时会再滚一次。
watch(chatOpen, (open) => { if (open) { pendingBottom = true; forceScrollToBottom(); } });
// 切换会话（含新建）：消息先清空再异步拉取，同样可能未就绪——置标记待消费。
watch(chatSessionId, () => { pendingBottom = true; forceScrollToBottom(); });
// 会话消息列表整体替换（reload 完成 / 新消息落库）：消息已就绪，强制回底。
// 兜住「两个会话条数相同」导致 view.length 不变、pending 无法消费的边界。
watch(chatMessages, () => { pendingBottom = false; forceScrollToBottom(); });

watch(
    () => [view.value.length, chatStreamingText.value, chatReasoningText.value, Object.keys(chatToolRuns.value).length],
    () => {
        void nextTick(() => {
            const el = bodyEl.value;
            if (!el) return;
            if (pendingBottom) {
                // 会话切换/打开后首次内容到达：无条件定位底部，消费标记。
                pendingBottom = false;
                el.scrollTop = el.scrollHeight;
                atBottom.value = true;
            } else if (bottomGap(el) < CHAT_BOTTOM_SNAP_PX) {
                el.scrollTop = el.scrollHeight;
            }
            // 思考块限高内滚，增量到达时跟随最新内容
            const reasoning = el.querySelector(".reasoning");
            if (reasoning) reasoning.scrollTop = reasoning.scrollHeight;
        });
    },
);

// onBodyScroll 跟踪用户手动滚动位置：滚离底部（超过贴底阈值）时亮出回底按钮；
// scroll 事件只读，无需阻止默认。
function onBodyScroll() {
    atBottom.value = bottomGap(bodyEl.value) < CHAT_BOTTOM_SNAP_PX;
}
// scrollToBottom 快速回到最新回答：prefers-reduced-motion 用户退化为直接跳底
//（不做平滑动画）。
function scrollToBottom() {
    const el = bodyEl.value;
    if (!el) return;
    const reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    el.scrollTo({ top: el.scrollHeight, behavior: reduce ? "auto" : "smooth" });
    atBottom.value = true;
}

// draft 绑定 chat.ts 的模块级 ref（笔记「助手直接引用」可跨组件插入文本）。
const draft = chatDraftText;
const footerEl = ref<HTMLTextAreaElement | null>(null);
async function sendText(text: string): Promise<boolean> {
    if (isStreamingHere() || isSendingHere()) return false;
    if (!text.trim() && chatDraftAttachments.value.length === 0) return false;
    const ok = await send(text);
    if (ok) void nextTick(() => autoGrow());
    return ok;
}
async function doSend(e?: KeyboardEvent) {
    if (e?.isComposing) return; // 中文输入法选词回车不发送
    if (await sendText(draft.value)) {
        draft.value = "";
        historyIndex.value = -1; // 新输入已入历史，回溯态归位
    }
}

// ---------- 输入历史回溯（2026-12-16：↑/↓ 快速填回已发送消息） ----------
// 输入框为空（或正处于回溯态）时 ↑/↓ 在当前会话已发送的用户消息间游走：
// ↑ 取更旧一条、↓ 取更新一条，到两端不动；回填后可继续编辑再发送。手动
// 编辑输入即退出回溯态，此后 ↑/↓ 恢复默认光标移动，不打扰多行编辑。
const historyIndex = ref(-1); // 当前历史游标；-1 = 未在回溯态

// onDraftInput 用户手动编辑：退出回溯态（程序回填 draft 不触发 input 事件，
// 不会误清回溯态）。
function onDraftInput() {
    historyIndex.value = -1;
    autoGrow();
}

// caretToEnd 回填后把光标放到文末（多行历史同样适用）。
function caretToEnd() {
    const el = footerEl.value;
    if (!el) return;
    const len = el.value.length;
    el.setSelectionRange(len, len);
}

// onFooterKeydown ↑/↓ 历史回溯接管：只在输入框为空（开始回溯）或已在回溯
// 态（继续游走）时劫持按键，其余场景——有内容时的光标移动、IME 组合词
// 上下选词——一律放行，不干扰既有输入体验。
function onFooterKeydown(e: KeyboardEvent) {
    if (e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
    if (e.isComposing) return;
    // 带修饰键的上下键（Shift 选区 / Ctrl/Alt 系统快捷键）一律放行，保住
    // 「回填后可再编辑」的选区与光标操作。
    if (e.shiftKey || e.ctrlKey || e.altKey || e.metaKey) return;
    const browsing = historyIndex.value >= 0;
    if (draft.value !== "" && !browsing) return;
    const history = chatInputHistory(chatMessages.value);
    if (history.length === 0) return;
    const step = historyStep(history, historyIndex.value, e.key === "ArrowUp" ? -1 : 1);
    if (!browsing && !step.text) return; // 空输入按 ↓：没有「后一条」，不动作
    e.preventDefault();
    historyIndex.value = step.index;
    draft.value = step.text;
    void nextTick(() => {
        autoGrow();
        caretToEnd();
    });
}

// 切会话历史换一套，回溯态随之归位。
watch(chatSessionId, () => { historyIndex.value = -1; });

// 外部注入（笔记「助手直接引用」写 chatDraftText）也要让输入框增高可见；
// 只调 autoGrow、不碰 historyIndex——历史回溯的程序回填也走 draft.value，
// 在那里重置游标会打断 ↑/↓ 游走。
watch(draft, () => { void nextTick(autoGrow); });

// ---------- 附件（2026-12-15：粘贴 / 选择器 / 拖拽） ----------

// canSend 发送按钮可用口径：文本或附件任一非空。
const canSend = computed(() => !!draft.value.trim() || chatDraftAttachments.value.length > 0);

// 粘贴：图片/文件进草稿（劫持默认行为），纯文本不拦截。
function onPaste(e: ClipboardEvent) {
    void classifyDraftPaste(e);
}

// 系统文件选择器（Wails 原生对话框返回系统路径，走 store 按路径存）。
async function pickAttachment() {
    try {
        const paths = await Dialogs.OpenFile({
            Title: "选择附件",
            AllowsMultipleSelection: true,
            CanChooseFiles: true,
            Filters: [],
        });
        const list = (Array.isArray(paths) ? paths : []).map(String).filter(Boolean);
        if (list.length > 0) addDraftPaths(list);
    } catch {
        // 用户取消走 reject，静默；真实错误由 addDraftPaths 上传路径提示
    }
}

// 消息附件（用户气泡渲染）：图片缩略图 + 文件 chip。
function msgAttachments(m: ChatMessage) {
    return m.Role === "user" ? parseAttachments(m.AttachmentsJSON) : [];
}
function attURL(m: ChatMessage, storedName: string): string {
    return chatAttachmentURL(m.SessionID, storedName);
}

// 输入框随内容增高（上限 6 行），避免固定两行浪费空间。
function autoGrow() {
    const el = footerEl.value;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 132)}px`;
}

// ---------- 会话管理 ----------

const renaming = ref(false);
const renameDraft = ref("");
// 重命名目标：缺省=当前会话（非全屏顶栏入口），全屏右键菜单指定任意会话。
const renameTargetId = ref<string | null>(null);
function startRename(id?: string) {
    const target = id ? chatSessions.value.find((s) => s.ID === id) : currentSession.value;
    if (!target) return;
    renameTargetId.value = target.ID;
    renameDraft.value = target.Title;
    renaming.value = true;
}
async function saveRename() {
    const id = renameTargetId.value;
    if (id && renameDraft.value.trim()) {
        await renameSession(id, renameDraft.value);
    }
    renaming.value = false;
    renameTargetId.value = null;
}
function cancelRename() {
    renaming.value = false;
    renameTargetId.value = null;
}

async function removeSession(s?: { ID: string; Title: string }) {
    const target = s ?? currentSession.value;
    if (!target) return;
    if (!(await confirmAction(`删除会话「${target.Title}」及其全部消息？`, "删除"))) return;
    await deleteSession(target.ID);
}

// 全屏会话列表右键菜单：重命名 / 删除作用在右键的那条会话，不改选中会话。
const sessionMenu = ref<{ x: number; y: number; session: ChatSession } | null>(null);
const SESSION_MENU_W = 132;
// 坐标换算收口在 menuStyleAt（.app 缩放会让 fixed 浮层被二次放大）。
const sessionMenuStyle = computed(() => {
    const m = sessionMenu.value;
    if (!m) return {};
    return menuStyleAt(m.x, m.y, SESSION_MENU_W, 2 * 30 + 12);
});
function openSessionMenu(session: ChatSession, e: MouseEvent) {
    e.preventDefault();
    sessionMenu.value = { x: e.clientX, y: e.clientY, session };
}
function closeSessionMenu() {
    sessionMenu.value = null;
}
function onSessionMenuKeydown(e: KeyboardEvent) {
    if (e.key === "Escape") closeSessionMenu();
}
watch(sessionMenu, (m) => {
    if (m) {
        window.addEventListener("keydown", onSessionMenuKeydown);
        window.addEventListener("blur", closeSessionMenu);
    } else {
        window.removeEventListener("keydown", onSessionMenuKeydown);
        window.removeEventListener("blur", closeSessionMenu);
    }
});
onUnmounted(() => {
    window.removeEventListener("keydown", onSessionMenuKeydown);
    window.removeEventListener("blur", closeSessionMenu);
});
function renameFromMenu() {
    const s = sessionMenu.value?.session;
    closeSessionMenu();
    if (s) startRename(s.ID);
}
function removeFromMenu() {
    const s = sessionMenu.value?.session;
    closeSessionMenu();
    if (s) void removeSession(s);
}

function onSessionChange(e: Event) {
    void selectSession((e.target as HTMLSelectElement).value);
}
</script>

<template>
    <div v-if="chatOpen" class="chat-panel" :class="`layout-${chatLayout}`">
        <header class="chat-header">
            <div class="chat-title-row">
                <div class="chat-mark" aria-hidden="true">
                    <svg v-bind="svgAttrs" :width="13" :height="13">
                        <path d="M10 2.8c.7 4 2.7 6 6.7 6.7-4 .7-6 2.7-6.7 6.7-.7-4-2.7-6-6.7-6.7 4-.7 6-2.7 6.7-6.7Z" fill="currentColor" stroke="none" />
                    </svg>
                </div>
                <h2>AI 助手</h2>
                <!-- 布局切换：抽屉 / 左右分栏 / 全屏 -->
                <div class="chat-layout-switch" role="group" aria-label="面板布局">
                    <button
                        class="layout-btn"
                        :class="{ on: chatLayout === 'drawer' }"
                        title="右侧抽屉"
                        aria-label="右侧抽屉"
                        @click="setChatLayout('drawer')"
                    >
                        <svg v-bind="svgAttrs" :width="15" :height="15">
                            <rect x="2.75" y="4.25" width="14.5" height="11.5" rx="2" />
                            <path d="M12.5 4.25v11.5" />
                        </svg>
                    </button>
                    <button
                        class="layout-btn"
                        :class="{ on: chatLayout === 'split' }"
                        title="左右分栏"
                        aria-label="左右分栏"
                        @click="setChatLayout('split')"
                    >
                        <svg v-bind="svgAttrs" :width="15" :height="15">
                            <rect x="2.75" y="4.25" width="14.5" height="11.5" rx="2" />
                            <path d="M10 4.25v11.5" />
                        </svg>
                    </button>
                    <button
                        class="layout-btn"
                        :class="{ on: chatLayout === 'fullscreen' }"
                        title="全屏"
                        aria-label="全屏"
                        @click="setChatLayout('fullscreen')"
                    >
                        <svg v-bind="svgAttrs" :width="15" :height="15">
                            <path d="M7.5 4H5a1 1 0 0 0-1 1v2.5M12.5 4H15a1 1 0 0 1 1 1v2.5M7.5 16H5a1 1 0 0 1-1-1v-2.5M12.5 16H15a1 1 0 0 0 1-1v-2.5" />
                        </svg>
                    </button>
                </div>
                <button class="icon-btn" title="关闭" aria-label="关闭" @click="closeChat">
                    <svg v-bind="svgAttrs" :width="15" :height="15"><path d="M6 6l8 8M14 6l-8 8" /></svg>
                </button>
            </div>
            <!-- 抽屉与分栏（宽度有限）：顶部下拉选会话；全屏用左侧列表栏，此行为空 -->
            <div v-if="!fullscreen" class="chat-session-row">
                <template v-if="renaming">
                    <input
                        v-model="renameDraft"
                        class="rename-input"
                        placeholder="会话名称"
                        @keydown.enter.prevent="saveRename"
                        @keydown.esc.stop.prevent="cancelRename"
                        @blur="saveRename"
                    />
                </template>
                <template v-else>
                    <select class="session-select" :value="chatSessionId" @change="onSessionChange">
                        <option v-for="s in chatSessions" :key="s.ID" :value="s.ID">{{ s.Title }}{{ statusLabel(s.ID) ? ' · ' + statusLabel(s.ID) : '' }}</option>
                    </select>
                    <button class="icon-btn" title="新建会话" aria-label="新建会话" @click="newSession">
                        <svg v-bind="svgAttrs" :width="15" :height="15"><path d="M10 5v10M5 10h10" /></svg>
                    </button>
                    <button class="icon-btn" title="重命名" aria-label="重命名" :disabled="!currentSession" @click="startRename()">
                        <svg v-bind="svgAttrs" :width="15" :height="15"><path d="M4.5 15.5l.8-3 7.2-7.2a1.6 1.6 0 0 1 2.2 2.2L7.5 14.7l-3 .8Z" /></svg>
                    </button>
                    <button class="icon-btn danger-text" title="删除会话" aria-label="删除会话" :disabled="!currentSession" @click="removeSession()">
                        <svg v-bind="svgAttrs" :width="15" :height="15">
                            <path d="M4 6h12M8.5 6V4.5h3V6M6 6l.7 10h6.6L14 6M9 9.5v4M11 9.5v4" />
                        </svg>
                    </button>
                </template>
            </div>
        </header>

        <div class="chat-main">
            <!-- 会话列表栏：仅全屏出现 -->
            <aside v-if="fullscreen" class="chat-rail">
                <div class="rail-head">
                    <span class="rail-label">会话</span>
                    <button class="icon-btn" title="新建会话" aria-label="新建会话" @click="newSession">
                        <svg v-bind="svgAttrs" :width="15" :height="15"><path d="M10 5v10M5 10h10" /></svg>
                    </button>
                </div>
                <div class="rail-list">
                    <button
                        v-for="s in chatSessions"
                        :key="s.ID"
                        class="rail-item"
                        :class="{ on: s.ID === chatSessionId }"
                        @click="selectSession(s.ID)"
                        @contextmenu="openSessionMenu(s, $event)"
                    >
                        <span class="rail-title">{{ s.Title }}</span>
                        <span v-if="statusLabel(s.ID)" class="rail-status" :class="agentStatusOf(s.ID)">{{ statusLabel(s.ID) }}</span>
                        <span class="rail-time">{{ formatClock(s.UpdatedAt) }}</span>
                    </button>
                    <p v-if="chatSessions.length === 0" class="rail-empty">还没有会话</p>
                </div>
                <!-- 重命名输入只在编辑态占位；重命名/删除入口在会话项右键菜单。 -->
                <div v-if="renaming" class="rail-foot">
                    <input
                        v-model="renameDraft"
                        class="rename-input"
                        placeholder="会话名称"
                        @keydown.enter.prevent="saveRename"
                        @keydown.esc.stop.prevent="cancelRename"
                        @blur="saveRename"
                    />
                </div>
            </aside>

            <div class="chat-col">
                <div class="chat-body-wrap">
                <div ref="bodyEl" class="chat-body" :class="{ 'has-msgs': view.length > 0 }" @scroll.passive="onBodyScroll">
                    <p v-if="chatReady === false" class="chat-banner">
                        尚未配置 AI 模型：请到「设置 → AI 模型」填好协议与密钥后再对话。
                    </p>
                    <!-- 空态 hero：身份标记 + 一句能力说明 + 建议问法（点击即发） -->
                    <div v-if="view.length === 0 && !chatLoading && chatReady !== false" class="chat-empty">
                        <div class="chat-mark hero" aria-hidden="true">
                            <svg v-bind="svgAttrs" :width="22" :height="22">
                                <path d="M10 2.8c.7 4 2.7 6 6.7 6.7-4 .7-6 2.7-6.7 6.7-.7-4-2.7-6-6.7-6.7 4-.7 6-2.7 6.7-6.7Z" fill="currentColor" stroke="none" />
                            </svg>
                        </div>
                        <p class="empty-title">AI 助手</p>
                        <p class="empty-sub">我可以查任务、改状态、新建任务</p>
                        <div class="empty-chips">
                            <button v-for="s in suggestions" :key="s" class="chip" @click="sendText(s)">{{ s }}</button>
                        </div>
                    </div>
                    <template v-for="entry in datedEntries" :key="entry.key">
                        <!-- 日期分隔头：跨天会话按天分节（沿用系统时区） -->
                        <p v-if="entry.kind === 'date'" class="date-head">{{ entry.label }}</p>
                        <div v-else-if="entry.kind === 'message'" class="msg" :class="entry.message.Role">
                            <!-- 时间轴左列：助手消息挂圆头像，用户/工具行留空避让竖线 -->
                            <div class="tl-rail" aria-hidden="true">
                                <span v-if="entry.message.Role === 'assistant'" class="tl-avatar">AI</span>
                            </div>
                            <div class="msg-main">
                            <template v-if="entry.message.Role === 'user'">
                                <div class="bubble user-bubble">
                                    <template v-if="msgAttachments(entry.message).length > 0">
                                        <div class="bubble-attachments">
                                            <template v-for="att in msgAttachments(entry.message)" :key="att.ID || att.StoredName">
                                                <img
                                                    v-if="att.Kind === 'image'"
                                                    :src="attURL(entry.message, att.StoredName)"
                                                    class="bubble-image"
                                                    :alt="att.FileName"
                                                    loading="lazy"
                                                />
                                                <a v-else class="bubble-file" :href="attURL(entry.message, att.StoredName)" :download="att.FileName" :title="att.FileName">
                                                    <svg v-bind="svgAttrs" :width="13" :height="13">
                                                        <path d="M6 2.5h5.5L15 6v10.5a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1v-13a1 1 0 0 1 1-1Z" />
                                                        <path d="M11.5 2.5V6H15" />
                                                    </svg>
                                                    <span>{{ att.FileName }}</span>
                                                </a>
                                            </template>
                                        </div>
                                    </template>
                                    <span v-if="entry.message.Content">{{ entry.message.Content }}</span>
                                </div>
                            </template>
                            <template v-else-if="entry.message.Role === 'assistant'">
                                <div class="assistant-body" :class="{ streaming: entry.message.ID === STREAMING_ID }">
                                    <div v-if="toolCallNames(entry.message.ToolCallsJSON).length" class="tool-announce">
                                        调用 {{ toolCallNames(entry.message.ToolCallsJSON).join("、") }}
                                    </div>
                                    <div v-if="entry.message.Reasoning" class="reasoning">{{ entry.message.Reasoning }}</div>
                                    <div v-if="entry.message.Content" class="md" v-html="renderMD(entry.message.Content)"></div>
                                    <span v-if="entry.message.ID === STREAMING_ID && !entry.message.Content" class="cursor" aria-hidden="true"></span>
                                </div>
                            </template>
                            <div v-if="hasMeta(entry.message) || (entry.message.Role === 'assistant' && entry.message.ID !== STREAMING_ID && entry.message.Content)" class="msg-meta">
                                <span v-if="msgClock(entry.message)" class="meta-time">{{ msgClock(entry.message) }}</span>
                                <span v-if="msgDuration(entry.message)" class="meta-dur" :title="`耗时 ${msgDuration(entry.message)}`">{{ msgDuration(entry.message) }}</span>
                                <button
                                    v-if="entry.message.Role === 'assistant' && entry.message.ID !== STREAMING_ID && entry.message.Content"
                                    class="msg-action"
                                    title="复制回复"
                                    aria-label="复制回复"
                                    @click="copyMessage(entry.message)"
                                >
                                    <svg v-bind="svgAttrs" :width="12" :height="12">
                                        <rect x="6.5" y="6.5" width="9" height="9" rx="1.8" />
                                        <path d="M13.5 6.5V5a1.8 1.8 0 0 0-1.8-1.8H5A1.8 1.8 0 0 0 3.2 5v6.7a1.8 1.8 0 0 0 1.8 1.8h1.5" />
                                    </svg>
                                </button>
                            </div>
                            </div>
                        </div>
                        <!-- 单次工具调用保持原 pill 卡片形态 -->
                        <div v-else-if="entry.kind === 'tools' && entry.items.length === 1" class="tl-row">
                            <div class="tl-rail" aria-hidden="true"></div>
                            <div class="msg-main">
                                <div class="tool-block">
                            <button
                                class="tool-card"
                                :class="{ failed: firstToolOf(entry)!.state === 'failed', live: firstToolOf(entry)!.state === 'running' }"
                                @click="toggleTool(firstToolOf(entry)!.callId)"
                            >
                                <span class="tool-dot" :class="firstToolOf(entry)!.state === 'running' ? 'run' : firstToolOf(entry)!.state === 'failed' ? 'bad' : 'ok'" aria-hidden="true"></span>
                                <span class="tool-name">{{ firstToolOf(entry)!.name }}</span>
                                <span class="tool-state">{{ firstToolOf(entry)!.state === "running" ? "执行中…" : firstToolOf(entry)!.state === "failed" ? "失败" : "完成" }}</span>
                                <span v-if="firstToolOf(entry)!.elapsedMs != null" class="tool-ms">{{ formatDuration(firstToolOf(entry)!.elapsedMs) }}</span>
                                <svg v-if="firstToolOf(entry)!.state !== 'running'" v-bind="svgAttrs" class="chev" :class="{ open: expandedTools.has(firstToolOf(entry)!.callId) }" :width="12" :height="12">
                                    <path d="M6.5 8.5l3.5 3.5 3.5-3.5" />
                                </svg>
                            </button>
                                <pre v-if="firstToolOf(entry)!.result && expandedTools.has(firstToolOf(entry)!.callId)" class="tool-detail">{{ firstToolOf(entry)!.result }}</pre>
                                </div>
                            </div>
                        </div>
                        <!-- 连续多次工具调用折叠成一组：默认收起，组头汇总条数，
                             点击展开看明细；组内有工具执行中时强制展开看进度 -->
                        <div v-else-if="'items' in entry" class="tl-row">
                            <div class="tl-rail" aria-hidden="true"></div>
                            <div class="msg-main">
                                <div class="tool-group">
                            <button class="tool-group-head" @click="toggleGroup(entry.key)">
                                <svg v-bind="svgAttrs" class="group-icon" :width="14" :height="14">
                                    <rect x="3" y="4.5" width="14" height="11" rx="2.5" />
                                    <path d="M6.5 2.75v3.5M13.5 2.75v3.5M7.5 10h5" />
                                </svg>
                                <span class="tool-group-title">{{ groupTitleOf(entry) }}</span>
                                <svg v-bind="svgAttrs" class="chev" :class="{ open: isTimelineGroupOpen(entry) }" :width="12" :height="12">
                                    <path d="M6.5 8.5l3.5 3.5 3.5-3.5" />
                                </svg>
                            </button>
                            <div v-if="isTimelineGroupOpen(entry)" class="tool-group-list">
                                <div v-for="item in groupItemsOf(entry)" :key="item.callId" class="tool-item">
                                    <button class="tool-row" :class="{ failed: item.state === 'failed' }" @click="toggleTool(item.callId)">
                                        <span class="tool-check" :class="item.state" aria-hidden="true">
                                            <svg v-if="item.state === 'running'" v-bind="svgAttrs" :width="12" :height="12">
                                                <circle cx="10" cy="10" r="6.5" stroke-dasharray="24 16" />
                                            </svg>
                                            <svg v-else-if="item.state === 'failed'" v-bind="svgAttrs" :width="12" :height="12">
                                                <path d="M6 6l8 8M14 6l-8 8" />
                                            </svg>
                                            <svg v-else v-bind="svgAttrs" :width="12" :height="12">
                                                <path d="M5 10.5l3.2 3.2L15 6.5" />
                                            </svg>
                                        </span>
                                        <span class="tool-row-state">{{ toolStateLabel(item.state) }}</span>
                                        <span class="tool-row-desc">{{ item.description }}</span>
                                        <span v-if="item.elapsedMs != null" class="tool-ms">{{ formatDuration(item.elapsedMs) }}</span>
                                        <svg v-if="item.state !== 'running'" v-bind="svgAttrs" class="chev" :class="{ open: expandedTools.has(item.callId) }" :width="12" :height="12">
                                            <path d="M6.5 8.5l3.5 3.5 3.5-3.5" />
                                        </svg>
                                    </button>
                                    <pre v-if="item.result && expandedTools.has(item.callId)" class="tool-detail">{{ item.result }}</pre>
                                 </div>
                             </div>
                             </div>
                         </div>
                        </div>
                     </template>
                     <p v-if="chatLoading && view.length === 0" class="chat-loading">加载中…</p>
                    <!-- 会话级失败提示 + 重试入口：ai:error 不落库失败消息，故挂在列表末尾 -->
                    <div v-if="canRetry()" class="chat-error-bar">
                        <svg v-bind="svgAttrs" :width="14" :height="14" aria-hidden="true">
                            <circle cx="10" cy="10" r="7" /><path d="M10 6.5v4M10 13v.1" />
                        </svg>
                        <span>上次回复未完成</span>
                        <button class="retry-btn" :disabled="isSendingHere() || isStreamingHere()" @click="retry">重试</button>
                    </div>
                </div>
                <!-- 滚离底部后亮出：一键回最新回答；流式中带脉冲点提示下方有新内容 -->
                <button
                    v-if="!atBottom && view.length > 0"
                    class="jump-bottom"
                    :class="{ live: isStreamingHere() }"
                    title="回到底部"
                    aria-label="回到底部"
                    @click="scrollToBottom"
                >
                    <svg v-bind="svgAttrs" :width="14" :height="14"><path d="M10 4.5v11M5.5 11L10 15.5 14.5 11" /></svg>
                    <span v-if="isStreamingHere()" class="live-dot" aria-hidden="true"></span>
                </button>
                </div>

                <footer class="chat-footer">
                    <!-- 草稿附件条：图片缩略图 / 文件 chip，各带删除；composer 拖放目标 -->
                    <div v-if="chatDraftAttachments.length > 0" id="chat-dropzone" class="draft-att-row">
                        <div v-for="d in chatDraftAttachments" :key="d.localId" class="draft-att">
                            <img v-if="d.previewUrl" :src="d.previewUrl" class="draft-thumb" :alt="d.name" />
                            <svg v-else v-bind="svgAttrs" class="draft-file-icon" :width="14" :height="14">
                                <path d="M6 2.5h5.5L15 6v10.5a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1v-13a1 1 0 0 1 1-1Z" />
                                <path d="M11.5 2.5V6H15" />
                            </svg>
                            <span class="draft-att-name" :title="d.name">{{ d.name }}</span>
                            <button class="draft-att-x" title="移除" aria-label="移除附件" @click="removeDraftAttachment(d.localId)">✕</button>
                        </div>
                    </div>
                    <div class="composer" @paste="onPaste">
                        <button class="attach-btn" title="附加文件" aria-label="附加文件" @click="pickAttachment">
                            <svg v-bind="svgAttrs" :width="15" :height="15">
                                <path d="M11.5 11.5l-3.6 3.6a3.2 3.2 0 0 1-4.5-4.5l6-6a2.2 2.2 0 0 1 3.1 3.1l-5.7 5.7a1.2 1.2 0 0 1-1.7-1.7l5.2-5.2" />
                            </svg>
                        </button>
                        <textarea
                            ref="footerEl"
                            v-model="draft"
                            rows="1"
                            placeholder="问点什么…（回车发送，Shift+回车换行，↑↓ 填回历史，可粘贴图片或附加文件）"
                            @input="onDraftInput"
                            @keydown="onFooterKeydown"
                            @keydown.enter.exact.prevent="doSend($event)"
                        />
                        <button
                            v-if="isStreamingHere()"
                            class="send-btn stop"
                            title="停止生成"
                            aria-label="停止生成"
                            @click="cancelChat()"
                        >
                            <svg v-bind="svgAttrs" :width="14" :height="14">
                                <rect x="6" y="6" width="8" height="8" rx="1.5" fill="currentColor" stroke="none" />
                            </svg>
                        </button>
                        <button
                            v-else
                            class="send-btn"
                            title="发送"
                            aria-label="发送"
                            :disabled="isSendingHere() || isStreamingHere() || !canSend"
                            @click="doSend()"
                        >
                            <svg v-bind="svgAttrs" :width="15" :height="15"><path d="M10 15.5V4.5M5.5 9L10 4.5 14.5 9" /></svg>
                        </button>
                    </div>
                </footer>
            </div>
        </div>
        <div v-if="sessionMenu" class="session-ctx-overlay" @click="closeSessionMenu" @contextmenu.prevent="closeSessionMenu"></div>
        <div v-if="sessionMenu" class="session-ctx-menu" :style="sessionMenuStyle" role="menu">
            <button class="session-ctx-item" role="menuitem" @click="renameFromMenu">重命名</button>
            <button class="session-ctx-item danger" role="menuitem" @click="removeFromMenu">删除</button>
        </div>
        <!-- 工具权限确认：confirm 策略的工具调用等用户裁决；多个请求按收到顺序堆叠 -->
        <div v-if="aiPermissionRequests.length > 0" class="perm-scrim">
            <div
                v-for="req in aiPermissionRequests"
                :key="req.requestId"
                class="perm-dialog"
                role="alertdialog"
                aria-modal="true"
                :aria-label="`工具权限确认：${req.tool}`"
            >
                <p class="perm-title">AI 请求执行工具「<code class="perm-tool">{{ req.tool }}</code>」</p>
                <p class="perm-meta">
                    <span>需你确认后才会执行</span>
                    <span class="perm-countdown" :class="{ expired: permExpired(req) }">
                        {{ permExpired(req) ? "已超时，已自动拒绝" : `${permRemainingSec(req)}s 后自动拒绝` }}
                    </span>
                </p>
                <pre class="perm-args">{{ formatToolArgs(req.args) || "（无参数）" }}</pre>
                <div class="perm-actions">
                    <button class="primary" :disabled="permExpired(req)" @click="answerPerm(req, 'approve')">批准</button>
                    <button v-if="req.rememberable" :disabled="permExpired(req)" @click="answerPerm(req, 'remember')">本会话记住</button>
                    <button class="danger-text" :disabled="permExpired(req)" @click="answerPerm(req, 'reject')">拒绝</button>
                    <button v-if="permExpired(req)" class="ghost" @click="discardAiPermission(req.requestId)">关闭</button>
                </div>
            </div>
        </div>
    </div>
</template>

<style scoped>
/* 三种布局共用：都占满视口高（抽屉/全屏 fixed，分栏参与 .app flex 行）。
   抽屉仍走右侧浮层（z-index 压在内容上）；左右分栏是非浮层的 flex 末位子项，
   挤占主内容宽度；全屏铺满整个视口。 */
.chat-panel {
    display: flex; flex-direction: column;
    background: var(--card);
    min-width: 0;
}
.chat-panel.layout-drawer {
    position: fixed; right: 0; top: 0; bottom: 0;
    width: min(420px, 94vw); z-index: 125;
    border-left: 1px solid var(--border);
    box-shadow: -12px 0 36px rgba(8, 10, 24, 0.16);
    animation: chat-drawer-in .18s ease-out;
}
.chat-panel.layout-split {
    position: static; flex: 0 0 min(460px, 46vw); height: 100%;
    border-left: 1px solid var(--border);
    box-shadow: none;
    animation: chat-fade-in .18s ease-out;
}
.chat-panel.layout-fullscreen {
    position: fixed; inset: 0; z-index: 125;
    border: none; box-shadow: none;
    animation: chat-fullscreen-in .18s ease-out;
}
@keyframes chat-drawer-in { from { opacity: 0; transform: translateX(14px); } }
@keyframes chat-fade-in { from { opacity: 0; } }
@keyframes chat-fullscreen-in { from { opacity: 0; transform: scale(0.988); } }
@media (prefers-reduced-motion: reduce) {
    .chat-panel { animation: none; }
}

/* ---------- 头部 ---------- */
.chat-header {
    padding: 10px 14px 10px 14px;
    border-bottom: 1px solid var(--border);
    display: flex; flex-direction: column; gap: 8px;
    background: color-mix(in srgb, var(--card) 86%, transparent);
    backdrop-filter: var(--blur);
}
.chat-title-row { display: flex; align-items: center; gap: 8px; }
.chat-title-row h2 {
    font-size: 14px; margin: 0; font-weight: 650; letter-spacing: -0.01em;
}
/* 助手身份标记：靛蓝渐变圆角块 + 四角星（与侧栏头像同一渐变语言） */
.chat-mark {
    display: grid; place-items: center; flex-shrink: 0;
    width: 22px; height: 22px; border-radius: 7px;
    background: linear-gradient(135deg, var(--primary), var(--primary-strong));
    color: #fff;
}
.chat-layout-switch {
    display: inline-flex; align-items: center; gap: 2px; margin-left: auto;
    padding: 2px; border-radius: 9px;
    background: var(--hover); border: 1px solid var(--border);
}
.layout-btn {
    display: grid; place-items: center;
    border: none; background: none; cursor: pointer;
    color: var(--faint); line-height: 1;
    padding: 4px 7px; border-radius: 7px;
    transition: color .15s, background .15s;
}
.layout-btn:hover { color: var(--text); }
.layout-btn.on {
    background: var(--card); color: var(--primary);
    box-shadow: var(--shadow-sm);
}
.icon-btn {
    display: grid; place-items: center; flex-shrink: 0;
    border: none; background: none; cursor: pointer;
    color: var(--muted); line-height: 1;
    padding: 4px 6px; border-radius: 7px;
    transition: color .15s, background .15s;
}
.icon-btn svg { display: block; }
.icon-btn:hover:not(:disabled) { color: var(--text); background: var(--hover); }
.icon-btn:disabled { opacity: .4; cursor: default; }

/* 抽屉形态：顶部下拉选会话 */
.chat-session-row { display: flex; align-items: center; gap: 4px; }
.session-select {
    flex: 1; min-width: 0;
    background: var(--hover); color: var(--text);
    border: 1px solid var(--border); border-radius: 8px;
    padding: 5px 8px; font-size: 12.5px;
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.rename-input { flex: 1; min-width: 0; font-size: 12.5px; }

/* ---------- 主体：会话栏 + 对话列 ---------- */
.chat-main { flex: 1; display: flex; min-height: 0; }
.chat-col { flex: 1; display: flex; flex-direction: column; min-width: 0; }

.chat-rail {
    flex: 0 0 196px;
    display: flex; flex-direction: column; min-height: 0;
    border-right: 1px solid var(--border);
    background: color-mix(in srgb, var(--bg) 55%, var(--card));
}
.rail-head {
    display: flex; align-items: center; justify-content: space-between;
    padding: 10px 10px 6px 14px;
}
.rail-label {
    font-size: 11.5px; font-weight: 600; color: var(--muted);
    letter-spacing: .02em;
}
.rail-list { flex: 1; overflow-y: auto; padding: 2px 8px 8px; display: flex; flex-direction: column; gap: 2px; }
.rail-item {
    display: flex; flex-direction: column; gap: 1px; text-align: left;
    padding: 7px 10px; border-radius: 9px; cursor: pointer;
    border: 1px solid transparent; background: none;
    position: relative;
    transition: background .15s, border-color .15s;
}
.rail-item:hover { background: var(--hover); }
.rail-item.on {
    background: var(--primary-soft);
    border-color: color-mix(in srgb, var(--primary) 32%, transparent);
}
.rail-item.on::before {
    content: ""; position: absolute; left: 3px; top: 9px; bottom: 9px;
    width: 2.5px; border-radius: 2px; background: var(--primary);
}
.rail-title {
    font-size: 12.5px; color: var(--text); font-weight: 500;
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.rail-item.on .rail-title { color: var(--primary); font-weight: 600; }
.rail-status {
    align-self: flex-start; font-size: 10px; line-height: 1.5; padding: 0 5px;
    border-radius: 6px; border: 1px solid currentColor;
}
.rail-status.working { color: var(--primary); }
.rail-status.done { color: #2e9e6b; }
.rail-status.error { color: #d9534f; }
.rail-time { font-size: 10.5px; color: var(--faint); font-variant-numeric: tabular-nums; }
.rail-empty { color: var(--faint); font-size: 12px; text-align: center; margin: 14px 0; }
.rail-foot {
    padding: 8px; border-top: 1px solid var(--border);
}
/* 会话项右键菜单（与笔记树 .ctx-menu 同一尺寸与配色语言） */
.session-ctx-overlay {
    position: fixed;
    inset: 0;
    z-index: 90;
}
.session-ctx-menu {
    position: fixed;
    z-index: 91;
    min-width: 132px;
    padding: 4px;
    display: flex;
    flex-direction: column;
    gap: 2px;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    box-shadow: var(--shadow-md);
}
.session-ctx-item {
    height: 28px;
    padding: 0 10px;
    border: 0;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--text);
    font-size: 12.5px;
    text-align: left;
    cursor: pointer;
}
.session-ctx-item:hover { background: var(--hover); }
.session-ctx-item.danger { color: var(--danger); }

/* ---------- 对话区 ---------- */
/* 消息滚动区包裹层：为「回到底部」悬浮按钮提供定位锚点（随消息区，不碰输入框）。 */
.chat-body-wrap { flex: 1; min-height: 0; position: relative; display: flex; flex-direction: column; }
.chat-body { flex: 1; overflow-y: auto; padding: 16px; display: flex; flex-direction: column; gap: 14px; }
/* 「回到底部」悬浮按钮：滚离底部后亮出，点击平滑回最新回答；流式中加脉冲点。 */
.jump-bottom {
    position: absolute; right: 16px; bottom: 12px;
    display: grid; place-items: center;
    width: 34px; height: 34px; border-radius: 50%;
    padding: 0;
    background: var(--card);
    border: 1px solid var(--border);
    color: var(--muted); cursor: pointer;
    box-shadow: 0 4px 14px rgba(8, 10, 24, 0.16);
    transition: color .15s, border-color .15s;
    z-index: 5;
}
.jump-bottom:hover {
    color: var(--primary);
    border-color: color-mix(in srgb, var(--primary) 55%, transparent);
}
.jump-bottom.live {
    color: var(--primary);
    border-color: color-mix(in srgb, var(--primary) 45%, transparent);
}
.live-dot {
    position: absolute; top: -2px; right: -2px;
    width: 9px; height: 9px; border-radius: 50%;
    background: var(--primary);
    animation: jump-dot-pulse 1.2s ease-in-out infinite;
}
@keyframes jump-dot-pulse { 0%, 100% { opacity: .45; } 50% { opacity: 1; } }
@media (prefers-reduced-motion: reduce) {
    .jump-bottom { transition: none; }
    .live-dot { animation: none; }
}
.chat-banner {
    font-size: 12px; color: var(--primary); background: var(--primary-soft);
    border: 1px solid color-mix(in srgb, var(--primary) 30%, transparent);
    border-radius: 10px; padding: 9px 12px; margin: 0; line-height: 1.5;
}

/* 空态 hero：面板的门面——标记、一句能力说明、建议问法 */
.chat-empty {
    margin: auto; padding: 24px;
    display: flex; flex-direction: column; align-items: center;
    text-align: center;
}
.chat-mark.hero {
    width: 44px; height: 44px; border-radius: 13px;
    box-shadow: 0 6px 20px color-mix(in srgb, var(--primary) 32%, transparent);
    margin-bottom: 10px;
}
.empty-title { margin: 0; font-size: 14px; font-weight: 650; color: var(--text); }
.empty-sub { margin: 5px 0 0; font-size: 12.5px; color: var(--muted); }
.empty-chips {
    display: flex; flex-wrap: wrap; justify-content: center;
    gap: 8px; max-width: 320px; margin-top: 18px;
}
.chip {
    border-radius: 999px; padding: 6px 14px;
    font-size: 12.5px; color: var(--muted);
    background: var(--card); border: 1px solid var(--border);
    transition: color .15s, border-color .15s, background .15s;
}
.chip:hover {
    color: var(--primary);
    border-color: color-mix(in srgb, var(--primary) 40%, transparent);
    background: var(--primary-soft);
}
.chat-loading { color: var(--faint); font-size: 12.5px; text-align: center; margin: auto 0; }

/* ---------- 时间轴：左竖线 + 助手圆头像 + 日期分节 ---------- */
/* 竖线画在容器上，穿过左列头像圆心（26px 列 → 线在 13px）；空态不画。 */
.chat-body.has-msgs { position: relative; }
.chat-body.has-msgs::before {
    content: "";
    position: absolute;
    left: 29px; /* padding 16px + 列半宽 13px */
    top: 10px;
    bottom: 10px;
    width: 1px;
    background: var(--border);
}
.date-head {
    margin: 2px 0 2px 40px;
    font-size: 11px;
    color: var(--muted);
}
.msg, .tl-row { display: flex; gap: 10px; max-width: 100%; }
/* 头像列与消息卡片之间的呼吸间距（gap 10px），行距由容器 gap 14px 兜底 */
.tl-rail {
    width: 26px;
    flex-shrink: 0;
    display: flex;
    justify-content: center;
    padding-top: 2px;
    position: relative;
    z-index: 1;
}
.tl-avatar {
    width: 26px;
    height: 26px;
    border-radius: 50%;
    background: linear-gradient(135deg, var(--primary), var(--primary-strong));
    color: var(--primary-text);
    font-size: 10.5px;
    font-weight: 650;
    letter-spacing: .02em;
    display: grid;
    place-items: center;
    user-select: none;
}
.msg-main {
    display: flex;
    flex-direction: column;
    min-width: 0;
    flex: 1;
    max-width: 92%;
}
.msg.user .msg-main { align-items: flex-end; }
.msg.assistant .msg-main { align-items: flex-start; }
.tl-row .msg-main { align-items: flex-start; }
.bubble {
    max-width: 92%; border-radius: 14px; padding: 9px 13px;
    font-size: 13px; line-height: 1.6;
}
.user-bubble {
    background: linear-gradient(135deg, var(--primary), var(--primary-strong));
    color: var(--primary-text);
    white-space: pre-wrap; word-break: break-word;
    border-bottom-right-radius: 5px;
    box-shadow: 0 2px 8px color-mix(in srgb, var(--primary) 22%, transparent);
}
/* 助手不带气泡盒：正文直出，安静衬托工具 chip 与用户胶囊 */
.assistant-body {
    max-width: 92%; min-width: 0;
    font-size: 13px; line-height: 1.65; word-break: break-word;
}
/* v-html 注入的 markdown 元素不带 data-v 属性，scoped 选择器必须 :deep 穿透才能命中 */
.assistant-body.streaming :deep(.md > :last-child)::after {
    content: ""; display: inline-block;
    width: 3px; height: 13px; margin-left: 2px; vertical-align: -2px;
    border-radius: 2px; background: var(--primary);
    animation: blink 1s steps(2) infinite;
}
.cursor {
    display: inline-block; width: 3px; height: 14px;
    border-radius: 2px; background: var(--primary);
    animation: blink 1s steps(2) infinite;
}
@keyframes blink { 50% { opacity: 0; } }
@media (prefers-reduced-motion: reduce) {
    .cursor, .assistant-body.streaming :deep(.md > :last-child)::after { animation: none; }
}

/* 消息尾注：时间 + 耗时。安静的信息，不抢内容。 */
.msg-meta {
    display: flex; align-items: center; gap: 8px;
    margin: 3px 4px 0; font-size: 10.5px; color: var(--faint);
    font-variant-numeric: tabular-nums;
}
.msg.user .msg-meta { flex-direction: row-reverse; }
.meta-dur {
    color: var(--muted);
    background: var(--hover); border: 1px solid var(--border);
    border-radius: 5px; padding: 0 5px; line-height: 1.5;
}
/* 消息操作按钮（复制 / 重试）：平时淡出，hover 整条消息时显现；
   键盘聚焦时同样显现，保证可访问性。 */
.msg-action {
    display: grid; place-items: center; flex-shrink: 0;
    width: 20px; height: 20px; padding: 0;
    border: none; background: none; cursor: pointer;
    color: var(--faint); border-radius: 5px;
    opacity: 0; transition: opacity .15s, color .15s, background .15s;
}
.msg:hover .msg-action, .msg-action:focus-visible { opacity: 1; }
.msg-action:hover { color: var(--primary); background: var(--hover); }
@media (hover: none) {
    .msg-action { opacity: 1; } /* 触屏无 hover：始终可见 */
}

/* 会话级失败条：出错回合末尾的提示 + 重试入口 */
.chat-error-bar {
    display: flex; align-items: center; gap: 8px;
    align-self: flex-start;
    font-size: 12px; color: var(--danger);
    background: var(--danger-bg);
    border: 1px solid color-mix(in srgb, var(--danger) 30%, transparent);
    border-radius: 9px; padding: 6px 10px;
}
.chat-error-bar svg { flex-shrink: 0; }
.retry-btn {
    border: 1px solid color-mix(in srgb, var(--danger) 45%, transparent);
    background: transparent; color: var(--danger);
    border-radius: 6px; padding: 2px 10px;
    font-size: 11.5px; font-weight: 600; cursor: pointer;
    transition: background .15s;
}
.retry-btn:hover:not(:disabled) { background: color-mix(in srgb, var(--danger) 12%, transparent); }
.retry-btn:disabled { opacity: .4; cursor: default; }

/* 思考流（推理模型）：暗色小字，超高限高内滚——透明度优先于完整性 */
.reasoning {
    font-size: 11.5px; line-height: 1.5; color: var(--faint);
    font-style: italic;
    white-space: pre-wrap; word-break: break-word;
    max-height: 132px; overflow-y: auto;
    border-left: 2px solid var(--border);
    padding-left: 8px; margin-bottom: 6px;
}

/* 工具调用卡片：状态点 + 工具名的小 pill；点开看结果原文，失败红色调 */
.tool-block { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; max-width: 92%; }
.tool-card {
    display: inline-flex; align-items: center; gap: 7px;
    font-size: 11.5px; color: var(--muted);
    background: var(--hover); border: 1px solid var(--border);
    border-radius: 999px; padding: 4px 10px 4px 8px;
    cursor: pointer; text-align: left;
    transition: color .15s, border-color .15s;
}
.tool-card:hover { color: var(--text); border-color: color-mix(in srgb, var(--primary) 35%, transparent); }
.tool-card.failed { color: var(--danger); border-color: color-mix(in srgb, var(--danger) 40%, transparent); }
.tool-card.live { cursor: default; color: var(--primary); border-color: color-mix(in srgb, var(--primary) 35%, transparent); }
.tool-dot { width: 7px; height: 7px; border-radius: 50%; flex-shrink: 0; background: var(--faint); }
.tool-dot.bad { background: var(--danger); }
.tool-dot.run { background: var(--primary); animation: pulse 1.2s ease-in-out infinite; }
@keyframes pulse { 50% { opacity: .35; } }
@media (prefers-reduced-motion: reduce) { .tool-dot.run { animation: none; } }
.tool-name {
    font-family: ui-monospace, "Cascadia Code", Consolas, monospace;
    font-size: 11px;
}
.tool-state { color: inherit; }
.tool-card.failed .tool-state { color: var(--danger); }
.chev { transition: transform .15s ease; }
.chev.open { transform: rotate(180deg); }
.tool-ms { font-variant-numeric: tabular-nums; font-size: 10.5px; color: var(--faint); }
.tool-detail {
    width: 100%; max-height: 220px; overflow: auto;
    margin: 0; padding: 8px 10px;
    background: color-mix(in srgb, var(--card) 70%, transparent);
    border: 1px solid var(--border); border-radius: 8px;
    font-family: ui-monospace, "Cascadia Code", Consolas, monospace;
    font-size: 11px; line-height: 1.5; white-space: pre-wrap; word-break: break-word;
    color: var(--muted);
}
.tool-announce { font-size: 11px; color: var(--faint); margin-bottom: 4px; }

/* 连续工具调用折叠组：组头汇总条数，组内每项一行（默认单行省略，点开看输出） */
.tool-group { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; max-width: 92%; min-width: 0; width: 100%; }
.tool-group-head {
    display: inline-flex; align-items: center; gap: 7px;
    border: none; background: none; cursor: pointer;
    color: var(--muted); font-size: 12px; line-height: 1.5;
    padding: 2px 4px; border-radius: 6px;
    transition: color .15s;
}
.tool-group-head:hover { color: var(--text); }
.tool-group-head .chev { opacity: .6; }
.group-icon { flex-shrink: 0; color: var(--muted); }
.tool-group-title { font-weight: 600; }
.tool-group-list {
    display: flex; flex-direction: column; gap: 2px;
    margin-left: 13px; padding-left: 12px;
    border-left: 1px solid var(--border);
    width: calc(100% - 25px); min-width: 0;
}
.tool-item { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; min-width: 0; max-width: 100%; }
.tool-row {
    display: inline-flex; align-items: center; gap: 7px;
    max-width: 100%; min-width: 0;
    border: none; background: none; cursor: pointer;
    color: var(--faint); font-size: 12px; line-height: 1.5;
    padding: 2px 4px; border-radius: 6px; text-align: left;
    transition: color .15s, background .15s;
}
.tool-row:hover { color: var(--text); background: var(--hover); }
.tool-row.failed { color: var(--danger); }
.tool-check { display: grid; place-items: center; flex-shrink: 0; color: var(--faint); }
.tool-check.ok { color: var(--muted); }
.tool-check.failed { color: var(--danger); }
.tool-check.running { color: var(--primary); animation: pulse 1.2s ease-in-out infinite; }
.tool-row-state { flex-shrink: 0; color: var(--muted); }
.tool-row.failed .tool-row-state { color: var(--danger); }
.tool-row-desc { color: var(--text); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
.tool-row.failed .tool-row-desc { color: var(--danger); }
.tool-row .tool-ms { flex-shrink: 0; }
.tool-row .chev { flex-shrink: 0; margin-left: auto; opacity: .55; }
@media (prefers-reduced-motion: reduce) { .tool-check.running { animation: none; } }

/* Markdown 内容排版（助手回复）：内容经 v-html 注入，后代元素无 data-v 属性，
   scoped 选择器全部要 :deep 穿透，否则整段排版（含表格样式）静默失效 */
.md :deep(:first-child) { margin-top: 0; }
.md :deep(:last-child) { margin-bottom: 0; }
.md :deep(p) { margin: 0.4em 0; }
.md :deep(h1), .md :deep(h2), .md :deep(h3), .md :deep(h4) {
    margin: 0.8em 0 0.3em; font-weight: 650; letter-spacing: -0.01em;
    font-size: 1.05em;
}
.md :deep(h1) { font-size: 1.15em; }
.md :deep(ul), .md :deep(ol) { margin: 0.4em 0; padding-left: 1.4em; }
.md :deep(li) { margin: 0.15em 0; }
.md :deep(code) { font-family: ui-monospace, "Cascadia Code", Consolas, monospace; font-size: 12px; background: color-mix(in srgb, var(--hover) 72%, transparent); border: 1px solid var(--border); border-radius: 4px; padding: 0 4px; }
.md :deep(pre) { background: color-mix(in srgb, var(--hover) 72%, transparent); border: 1px solid var(--border); border-radius: 8px; padding: 8px 10px; overflow-x: auto; margin: 0.5em 0; }
.md :deep(pre code) { background: none; border: none; padding: 0; font-size: 11.5px; }
.md :deep(a) { color: var(--primary); }
.md :deep(blockquote) { margin: 0.5em 0; padding: 2px 10px; border-left: 3px solid color-mix(in srgb, var(--primary) 45%, transparent); color: var(--muted); }
.md :deep(table) { border-collapse: collapse; margin: 0.5em 0; font-size: 12px; max-width: 100%; }
.md :deep(th), .md :deep(td) { border: 1px solid var(--border); padding: 3px 8px; }
.md :deep(th) { background: var(--hover); font-weight: 600; }
.md :deep(tbody tr:nth-child(2n)) { background: color-mix(in srgb, var(--hover) 45%, transparent); }
.md :deep(hr) { border: none; border-top: 1px solid var(--border); margin: 0.6em 0; }

/* ---------- 底部输入：composer 卡片，聚焦起主色光环 ---------- */
.chat-footer {
    padding: 10px 14px 12px; border-top: 1px solid var(--border);
    background: color-mix(in srgb, var(--card) 86%, transparent);
    backdrop-filter: var(--blur);
}
.composer {
    display: flex; align-items: flex-end; gap: 8px;
    padding: 7px 7px 7px 12px;
    background: var(--card);
    border: 1px solid var(--border); border-radius: 14px;
    transition: border-color .15s, box-shadow .15s;
}
.composer:focus-within {
    border-color: color-mix(in srgb, var(--primary) 55%, transparent);
    box-shadow: 0 0 0 3px var(--primary-soft);
}
.composer textarea {
    flex: 1; min-width: 0; resize: none;
    border: none; background: none; outline: none;
    color: var(--text); font: inherit;
    line-height: 1.5; padding: 5px 0;
    max-height: 132px; overflow-y: auto;
}
.composer textarea::placeholder { color: var(--faint); }
.send-btn {
    display: grid; place-items: center; flex-shrink: 0;
    width: 32px; height: 32px; border-radius: 10px;
    padding: 0;
    background: linear-gradient(135deg, var(--primary), var(--primary-strong));
    border: none; color: #fff; cursor: pointer;
    transition: filter .15s, background .15s, opacity .15s;
}
.send-btn:hover:not(:disabled) { filter: brightness(1.08); }
.send-btn:disabled {
    background: var(--hover); color: var(--faint); cursor: default;
}
.send-btn.stop { background: var(--danger); }

/* ---------- 附件（草稿条 / 用户气泡） ---------- */
.draft-att-row {
    display: flex; flex-wrap: wrap; gap: 6px;
    margin-bottom: 8px;
}
.draft-att {
    display: inline-flex; align-items: center; gap: 6px;
    max-width: 220px; padding: 4px 8px;
    background: var(--card); border: 1px solid var(--border); border-radius: 8px;
    font-size: 12px;
}
.draft-thumb {
    width: 30px; height: 30px; object-fit: cover; border-radius: 4px; flex-shrink: 0;
}
.draft-file-icon { color: var(--muted); flex-shrink: 0; }
.draft-att-name {
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--muted);
}
.draft-att-x {
    flex-shrink: 0; border: none; background: none; cursor: pointer;
    color: var(--faint); font-size: 11px; padding: 2px; border-radius: 4px;
}
.draft-att-x:hover { color: var(--danger); background: var(--hover); }
.attach-btn {
    display: grid; place-items: center; flex-shrink: 0;
    width: 30px; height: 30px; border-radius: 8px;
    border: none; background: none; color: var(--muted); cursor: pointer;
    transition: background .15s, color .15s;
}
.attach-btn:hover { background: var(--hover); color: var(--text); }
.bubble-attachments {
    display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 6px;
}
.bubble-image {
    max-width: 200px; max-height: 160px; border-radius: 8px; border: 1px solid var(--border);
    display: block;
}
.bubble-file {
    display: inline-flex; align-items: center; gap: 5px;
    font-size: 12px; color: inherit; text-decoration: none;
    padding: 3px 8px; border: 1px solid var(--border); border-radius: 6px;
    background: color-mix(in srgb, var(--hover) 60%, transparent);
    max-width: 200px;
}
.bubble-file span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.bubble-file:hover { border-color: color-mix(in srgb, var(--primary) 45%, var(--border)); }

.chat-body::-webkit-scrollbar,
.rail-list::-webkit-scrollbar,
.tool-detail::-webkit-scrollbar,
.reasoning::-webkit-scrollbar,
.composer textarea::-webkit-scrollbar { width: 8px; height: 8px; }
.chat-body::-webkit-scrollbar-thumb,
.rail-list::-webkit-scrollbar-thumb,
.tool-detail::-webkit-scrollbar-thumb,
.reasoning::-webkit-scrollbar-thumb,
.composer textarea::-webkit-scrollbar-thumb {
    background: color-mix(in srgb, var(--faint) 40%, transparent);
    border-radius: 4px; border: 2px solid transparent; background-clip: content-box;
}

/* 平铺形态（分栏/全屏）空间更宽：正文放宽、留白加大 */
.layout-split .bubble, .layout-split .assistant-body, .layout-split .tool-block, .layout-split .tool-group,
.layout-fullscreen .bubble, .layout-fullscreen .assistant-body, .layout-fullscreen .tool-block, .layout-fullscreen .tool-group { max-width: min(680px, 88%); }
.layout-fullscreen .chat-body { padding: 22px; gap: 16px; }
.layout-fullscreen .chat-rail { flex-basis: 232px; }

/* 工具权限确认弹窗：scrim/dialog 沿 ConfirmModal 口径；按钮用全局 button 系 */
.perm-scrim {
    position: fixed;
    inset: 0;
    background: rgba(0, 0, 0, 0.4);
    display: grid;
    place-items: center;
    z-index: 200;
}
.perm-dialog {
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 8px;
    padding: 18px;
    width: min(420px, 92vw);
    max-height: 80vh;
    overflow: auto;
    box-shadow: 0 8px 30px rgba(0, 0, 0, 0.3);
    display: grid;
    gap: 10px;
}
.perm-title { margin: 0; line-height: 1.5; font-weight: 600; }
.perm-tool { font-family: ui-monospace, Consolas, monospace; font-size: 12px; }
.perm-meta {
    margin: 0;
    display: flex;
    justify-content: space-between;
    gap: 8px;
    font-size: 12px;
    color: var(--muted);
}
.perm-countdown.expired { color: var(--danger); }
.perm-args {
    margin: 0;
    padding: 10px;
    background: color-mix(in srgb, var(--hover) 60%, transparent);
    border: 1px solid var(--border);
    border-radius: 6px;
    font-family: ui-monospace, Consolas, monospace;
    font-size: 11.5px;
    line-height: 1.5;
    white-space: pre-wrap;
    word-break: break-all;
    max-height: 220px;
    overflow: auto;
}
.perm-actions { display: flex; justify-content: flex-end; gap: 8px; }
</style>
