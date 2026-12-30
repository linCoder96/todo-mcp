<script setup lang="ts">
// 移动端 AI 聊天视图（2026-12-29）：与桌面聊天面板同源——同一份 agent 引擎、
// 同一套 ai:* 事件，经 /api/ai/sessions/* 端点 + SSE 流式回传。工具调用卡片
// 与流式占位复用桌面 chat-logic 纯函数，Markdown 复用 markdown.ts（已消毒）。
// 本期只发文本（附件后续迭代）；AI 配置仍在桌面设置页。
import { computed, nextTick, onMounted, ref } from "vue";
import {
    aiCancel,
    aiDeleteSession,
    aiMessages,
    aiNewSession,
    aiSendStream,
    aiSessions,
    ApiError,
    type ChatStreamEvent,
} from "./api";
import {
    formatDuration,
    groupToolActivity,
    mergeWireMessages,
    type ChatEntry,
    type ChatMessage,
    type ChatSession,
    type LiveToolActivity,
} from "../chat-logic";
import { renderMD } from "../markdown";

const sessions = ref<ChatSession[]>([]);
const activeID = ref("");
const messages = ref<ChatMessage[]>([]);
const streamingText = ref("");
const reasoningText = ref("");
const liveTools = ref<LiveToolActivity[]>([]);
const draft = ref("");
const loading = ref(false);
const sending = ref(false);
const error = ref("");
const bodyEl = ref<HTMLElement | null>(null);

let abort: AbortController | null = null;

// entries 渲染单元：持久化消息 + 流式占位，工具调用折成折叠组。
const entries = computed<ChatEntry[]>(() =>
    groupToolActivity(mergeWireMessages(messages.value, streamingText.value, reasoningText.value), liveTools.value),
);

function errText(e: unknown): string {
    return e instanceof ApiError ? e.message : String(e);
}

async function scrollToBottom() {
    await nextTick();
    if (bodyEl.value) bodyEl.value.scrollTop = bodyEl.value.scrollHeight;
}

async function reloadSessions() {
    try {
        sessions.value = await aiSessions();
    } catch (e) {
        error.value = errText(e);
    }
}

async function reloadMessages() {
    if (!activeID.value) {
        messages.value = [];
        return;
    }
    try {
        messages.value = await aiMessages(activeID.value);
        await scrollToBottom();
    } catch (e) {
        error.value = errText(e);
    }
}

// 下拉切换会话：value 变化时选中对应会话
function onPickSession(e: Event) {
    const id = (e.target as HTMLSelectElement).value;
    if (id && id !== activeID.value) void selectSession(id);
}

async function selectSession(id: string) {
    // 生成中不切换：流式事件按会话过滤，切走会让本轮增量无处落地。
    if (sending.value || id === activeID.value) return;
    error.value = "";
    activeID.value = id;
    streamingText.value = "";
    reasoningText.value = "";
    liveTools.value = [];
    await reloadMessages();
}

async function newSession() {
    if (sending.value) return;
    error.value = "";
    try {
        const s = await aiNewSession("");
        await reloadSessions();
        activeID.value = s.ID;
        messages.value = [];
        streamingText.value = "";
        reasoningText.value = "";
        liveTools.value = [];
    } catch (e) {
        error.value = errText(e);
    }
}

async function removeSession(id: string) {
    error.value = "";
    try {
        await aiDeleteSession(id);
        await reloadSessions();
        if (activeID.value === id) {
            activeID.value = sessions.value[0]?.ID ?? "";
            await reloadMessages();
        }
    } catch (e) {
        error.value = errText(e);
    }
}

// onToolEvent 累积 live 工具调用：start 追加，end 就地补结果与耗时。
function onToolEvent(p: Record<string, unknown>) {
    const callId = String(p.callId ?? "");
    if (!callId) return;
    if (p.phase === "end") {
        const idx = liveTools.value.findIndex((t) => t.callId === callId);
        if (idx < 0) return;
        const next = liveTools.value.slice();
        next[idx] = {
            ...next[idx],
            phase: "end",
            ok: p.ok === true,
            result: typeof p.result === "string" ? p.result : undefined,
            elapsedMs: typeof p.elapsedMs === "number" ? p.elapsedMs : undefined,
        };
        liveTools.value = next;
        return;
    }
    liveTools.value = [
        ...liveTools.value,
        { callId, name: String(p.name ?? "工具"), args: String(p.args ?? ""), phase: "start" },
    ];
}

function onStreamEvent(ev: ChatStreamEvent) {
    const p = ev.payload;
    switch (ev.name) {
        case "ai:delta":
            // 非流式：不逐帧渲染增量，最终以 reloadMessages 的落库消息为准（防丢帧截断）。
            break;
        case "ai:reasoning":
            break;
        case "ai:tool":
            onToolEvent(p);
            break;
        case "ai:error":
            error.value = String(p.error ?? "生成失败");
            break;
        default:
            // ai:done / ai:status：终态统一由 send 的 finally 刷新落库消息兜底
            break;
    }
}

async function send() {
    const text = draft.value.trim();
    if (!text || sending.value || !activeID.value) return;
    error.value = "";
    sending.value = true;
    streamingText.value = "";
    reasoningText.value = "";
    liveTools.value = [];
    draft.value = "";
    abort = new AbortController();
    try {
        await aiSendStream(activeID.value, text, onStreamEvent, abort.signal);
    } catch (e) {
        // 本地中止（点停止）不算错误；服务端取消后流正常结束。
        if ((e as Error)?.name !== "AbortError") error.value = errText(e);
    } finally {
        sending.value = false;
        abort = null;
        // 非流式：一次拉完整落库消息显示（不逐帧渲染增量）。
        await reloadMessages();
        streamingText.value = "";
        reasoningText.value = "";
        liveTools.value = [];
        await reloadSessions();
    }
}

async function stop() {
    if (!activeID.value) return;
    try {
        await aiCancel(activeID.value);
    } catch {
        // 取消失败不阻塞：本地 abort 断开连接即可
    }
    abort?.abort();
}

onMounted(async () => {
    loading.value = true;
    await reloadSessions();
    activeID.value = sessions.value[0]?.ID ?? "";
    await reloadMessages();
    loading.value = false;
});
</script>

<template>
    <section class="mc">
        <!-- 会话条：一行布局 = 左侧下拉切换会话 + 右侧删除当前会话（选中时）/新增按钮 -->
        <div class="mc-sessions">
            <select class="mc-select" :value="activeID" :disabled="sending" aria-label="切换会话" @change="onPickSession">
                <option value="" disabled>选择会话</option>
                <option v-for="s in sessions" :key="s.ID" :value="s.ID">{{ s.Title || "新会话" }}</option>
            </select>
            <button
                v-if="activeID"
                type="button"
                class="mc-session-del"
                aria-label="删除当前会话"
                :disabled="sending"
                @click="removeSession(activeID)"
            >×</button>
            <button class="m-btn m-btn-primary mc-new" :disabled="sending" @click="newSession">＋</button>
        </div>

        <p v-if="error" class="m-error">{{ error }}</p>
        <p v-if="loading" class="m-hint">加载中…</p>

        <!-- 消息体 -->
        <div ref="bodyEl" class="mc-body">
            <p v-if="!loading && !activeID" class="m-hint">新建一个会话开始对话</p>
            <template v-for="entry in entries" :key="entry.key">
                <div v-if="entry.kind === 'message'" class="mc-msg" :class="entry.message.Role">
                    <div v-if="entry.message.Role === 'user'" class="mc-bubble user">{{ entry.message.Content }}</div>
                    <div v-else class="mc-bubble assistant">
                        <div v-if="entry.message.Reasoning" class="mc-reasoning">{{ entry.message.Reasoning }}</div>
                        <!-- eslint-disable-next-line vue/no-v-html -- renderMD 已 DOMPurify 消毒 -->
                        <div class="mc-md" v-html="renderMD(entry.message.Content)"></div>
                        <span v-if="entry.message.DurationMs != null" class="mc-meta">
                            {{ formatDuration(entry.message.DurationMs) }}
                        </span>
                    </div>
                </div>
                <details v-else class="mc-tools">
                    <summary class="mc-tools-title">{{ entry.title }}</summary>
                    <div v-for="it in entry.items" :key="it.callId" class="mc-tool" :class="it.state">
                        <span class="mc-tool-state">{{ it.state === "running" ? "…" : it.state === "ok" ? "✓" : "✗" }}</span>
                        <span class="mc-tool-desc">{{ it.description }}</span>
                        <span v-if="it.elapsedMs != null" class="mc-meta">{{ formatDuration(it.elapsedMs) }}</span>
                    </div>
                </details>
            </template>
            <!-- 非流式：生成中显示占位，完成后一次显示完整回答 -->
            <div v-if="sending" class="mc-msg assistant">
                <div class="mc-bubble assistant mc-pending">生成中…</div>
            </div>
        </div>

        <!-- 输入 -->
        <div class="mc-composer">
            <textarea v-model="draft" class="mc-input" rows="1" placeholder="问点什么…" :disabled="sending"></textarea>
            <button v-if="sending" class="m-btn" @click="stop">停止</button>
            <button
                v-else
                class="m-btn m-btn-primary"
                :disabled="!draft.trim() || !activeID"
                @click="send"
            >发送</button>
        </div>
    </section>
</template>

<style scoped>
.mc { flex: 1; display: flex; flex-direction: column; min-height: 0; }

/* 会话条：一行布局，下拉占满剩余宽度 */
.mc-sessions { display: flex; align-items: center; gap: 8px; padding: 8px 12px; background: var(--mcard); border-bottom: 1px solid var(--mborder); }
.mc-select {
    flex: 1;
    min-width: 0;
    height: 34px;
    padding: 0 8px;
    border: 1px solid var(--mborder);
    border-radius: 8px;
    background: var(--mbg);
    color: var(--mfg);
    font-size: 13px;
    font-weight: 600;
    font-family: inherit;
    cursor: pointer;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
}
.mc-select:focus-visible { outline: 2px solid var(--mprimary); outline-offset: 2px; }
.mc-new { flex: none; width: auto; min-width: 44px; margin: 0; padding: 0 12px; height: 34px; }
/* 删除当前会话：真实 button，重置默认样式 */
.mc-session-del {
    flex: none;
    width: 28px;
    height: 34px;
    display: flex;
    align-items: center;
    justify-content: center;
    color: var(--mfaint);
    font-size: 15px;
    line-height: 1;
    padding: 0;
    border: 1px solid var(--mborder);
    border-radius: 8px;
    background: var(--mbg);
    font-family: inherit;
    cursor: pointer;
}

.mc-body { flex: 1; overflow-y: auto; padding: 12px; display: flex; flex-direction: column; gap: 10px; }
.mc-msg { display: flex; }
.mc-msg.user { justify-content: flex-end; }
.mc-bubble { max-width: 86%; padding: 9px 12px; border-radius: 12px; font-size: 14px; line-height: 1.55; word-break: break-word; }
.mc-bubble.user { background: var(--mprimary); color: #fff; white-space: pre-wrap; }
.mc-bubble.assistant { background: var(--mcard); border: 1px solid var(--mborder); color: var(--mtext); }
.mc-reasoning {
    font-size: 12px;
    color: var(--mfaint);
    border-left: 2px solid var(--mborder);
    padding-left: 8px;
    margin-bottom: 6px;
    white-space: pre-wrap;
}
.mc-md :deep(p) { margin: 0 0 8px; }
.mc-md :deep(p:last-child) { margin-bottom: 0; }
.mc-md :deep(pre) { overflow-x: auto; padding: 8px; background: var(--mbg); border-radius: 6px; font-size: 12px; }
.mc-md :deep(code) { font-size: 12px; }
.mc-md :deep(ul), .mc-md :deep(ol) { margin: 0 0 8px; padding-left: 20px; }
.mc-meta { font-size: 11px; color: var(--mfaint); margin-left: 6px; }
.mc-pending { color: var(--mfaint); font-style: italic; }

.mc-tools { background: var(--mcard); border: 1px solid var(--mborder); border-radius: 8px; padding: 6px 10px; }
.mc-tools-title { font-size: 12px; font-weight: 600; color: var(--mmuted); cursor: pointer; }
.mc-tool { display: flex; align-items: center; gap: 6px; padding: 4px 0; font-size: 12px; color: var(--mtext); }
.mc-tool-state { width: 14px; text-align: center; font-weight: 700; color: var(--mmuted); }
.mc-tool.ok .mc-tool-state { color: var(--mok); }
.mc-tool.failed .mc-tool-state { color: var(--mdanger); }
.mc-tool-desc { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.mc-composer { display: flex; gap: 8px; align-items: flex-end; padding: 10px 12px; background: var(--mcard); border-top: 1px solid var(--mborder); }
.mc-input {
    flex: 1;
    max-height: 120px;
    padding: 9px 12px;
    border: 1px solid var(--mborder);
    border-radius: var(--mradius);
    font-size: 14px;
    font-family: inherit;
    resize: vertical;
}
</style>
