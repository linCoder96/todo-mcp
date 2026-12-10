<script setup lang="ts">
// AI 聊天侧板（M2 纯对话链路）：右侧抽屉（非模态，边看任务边对话），
// 会话切换/新建/重命名/删除、流式渲染（ai:delta 事件缓冲 + 打字光标）、
// Markdown 回复（marked + DOMPurify 消毒）。M3 将叠加工具调用卡片。
import { computed, nextTick, ref, watch } from "vue";
import { marked } from "marked";
import DOMPurify from "dompurify";
import {
    chatOpen, chatSessions, chatSessionId, chatLoading, chatSending,
    chatStreaming, chatStreamingText, chatReady, chatViewMessages,
    isStreamingHere, closeChat, selectSession, newSession, send, cancelChat,
    renameSession, deleteSession,
} from "../chat";
import { confirmAction } from "../confirm";

// Markdown 渲染：marked 解析 + DOMPurify 消毒（模型输出不可信），链接统一
// 新开标签。hook 只注册一次（模块级）。
DOMPurify.addHook("afterSanitizeAttributes", (node) => {
    if (node.tagName === "A") {
        node.setAttribute("target", "_blank");
        node.setAttribute("rel", "noopener noreferrer");
    }
});
function renderMD(text: string): string {
    const html = marked.parse(text, { async: false }) as string;
    return DOMPurify.sanitize(html);
}

const view = computed(() => chatViewMessages());
const currentSession = computed(() => chatSessions.value.find((s) => s.ID === chatSessionId.value) ?? null);

// 自动滚动到底部：新消息或流式增量时（用户手动上滚时不打扰——简化处理：
// 仅当本来就贴近底部时跟随）。
const bodyEl = ref<HTMLElement | null>(null);
watch(
    () => [view.value.length, chatStreamingText.value],
    () => {
        void nextTick(() => {
            const el = bodyEl.value;
            if (!el) return;
            const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 120;
            if (nearBottom) el.scrollTop = el.scrollHeight;
        });
    },
);

const draft = ref("");
async function doSend(e?: KeyboardEvent) {
    if (e?.isComposing) return; // 中文输入法选词回车不发送
    const text = draft.value;
    if (!text.trim() || isStreamingHere() || chatSending.value) return;
    if (await send(text)) draft.value = "";
}

// ---------- 会话管理 ----------

const renaming = ref(false);
const renameDraft = ref("");
function startRename() {
    if (!currentSession.value) return;
    renameDraft.value = currentSession.value.Title;
    renaming.value = true;
}
async function saveRename() {
    if (chatSessionId.value && renameDraft.value.trim()) {
        await renameSession(chatSessionId.value, renameDraft.value);
    }
    renaming.value = false;
}

async function removeSession() {
    const s = currentSession.value;
    if (!s) return;
    if (!(await confirmAction(`删除会话「${s.Title}」及其全部消息？`, "删除"))) return;
    await deleteSession(s.ID);
}

function onSessionChange(e: Event) {
    void selectSession((e.target as HTMLSelectElement).value);
}
</script>

<template>
    <div v-if="chatOpen" class="chat-panel">
        <header class="chat-header">
            <div class="chat-title-row">
                <h2>AI 助手</h2>
                <button class="small ghost" title="关闭" @click="closeChat">✕</button>
            </div>
            <div class="chat-session-row">
                <template v-if="renaming">
                    <input
                        v-model="renameDraft"
                        class="rename-input"
                        placeholder="会话名称"
                        @keydown.enter.prevent="saveRename"
                        @keydown.esc="renaming = false"
                        @blur="saveRename"
                    />
                </template>
                <template v-else>
                    <select
                        class="session-select"
                        :value="chatSessionId"
                        @change="onSessionChange"
                    >
                        <option v-for="s in chatSessions" :key="s.ID" :value="s.ID">{{ s.Title }}</option>
                    </select>
                    <button class="small ghost" title="新建会话" @click="newSession">＋</button>
                    <button class="small ghost" title="重命名" :disabled="!currentSession" @click="startRename">✎</button>
                    <button class="small ghost danger-text" title="删除会话" :disabled="!currentSession" @click="removeSession">🗑</button>
                </template>
            </div>
        </header>

        <div ref="bodyEl" class="chat-body">
            <p v-if="chatReady === false" class="chat-banner">
                尚未配置 AI 模型：请到「设置 → AI 模型」填好协议与密钥后再对话。
            </p>
            <p v-if="view.length === 0 && !chatLoading" class="chat-empty">
                问点什么，比如「今天有什么到期任务？」
            </p>
            <div v-for="m in view" :key="m.ID" class="msg" :class="m.Role">
                <div v-if="m.Role === 'user'" class="bubble user-bubble">{{ m.Content }}</div>
                <div v-else-if="m.Role === 'assistant'" class="bubble assistant-bubble">
                    <div class="md" v-html="renderMD(m.Content)"></div>
                    <span v-if="m.ID === '__streaming__'" class="cursor">▌</span>
                </div>
                <!-- tool 消息（M3 工具卡片）暂以低调样式占位 -->
                <div v-else class="tool-line">⚙ {{ m.ToolName }} 执行完成</div>
            </div>
            <p v-if="chatLoading && view.length === 0" class="chat-empty">加载中…</p>
        </div>

        <footer class="chat-footer">
            <textarea
                v-model="draft"
                rows="2"
                placeholder="问点什么…（回车发送，Shift+回车换行）"
                @keydown.enter.exact.prevent="doSend($event)"
            />
            <button
                v-if="isStreamingHere()"
                class="primary small stop-btn"
                title="停止生成"
                @click="cancelChat"
            >停止</button>
            <button
                v-else
                class="primary small"
                :disabled="chatSending || chatStreaming || !draft.trim()"
                @click="doSend()"
            >发送</button>
        </footer>
    </div>
</template>

<style scoped>
.chat-panel { position: fixed; right: 0; top: 0; bottom: 0; width: min(420px, 94vw); z-index: 125; background: var(--card); border-left: 1px solid var(--border); box-shadow: -8px 0 30px rgba(0,0,0,0.18); display: flex; flex-direction: column; }
.chat-header { padding: 10px 14px; border-bottom: 1px solid var(--border); display: flex; flex-direction: column; gap: 8px; }
.chat-title-row { display: flex; align-items: center; justify-content: space-between; }
.chat-title-row h2 { font-size: 15px; margin: 0; }
.chat-session-row { display: flex; align-items: center; gap: 4px; }
.session-select {
    flex: 1; min-width: 0;
    background: var(--hover); color: var(--text);
    border: 1px solid var(--border); border-radius: 8px;
    padding: 4px 8px; font-size: 12.5px;
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.rename-input { flex: 1; min-width: 0; font-size: 12.5px; }
.chat-session-row .small { flex-shrink: 0; }
.chat-body { flex: 1; overflow: auto; padding: 14px; display: flex; flex-direction: column; gap: 10px; }
.chat-banner { font-size: 12px; color: var(--primary); background: var(--primary-soft); border: 1px solid color-mix(in srgb, var(--primary) 30%, transparent); border-radius: 8px; padding: 8px 10px; margin: 0; line-height: 1.5; }
.chat-empty { color: var(--faint); font-size: 12.5px; text-align: center; margin: auto 0; }

.msg { display: flex; flex-direction: column; }
.msg.user { align-items: flex-end; }
.msg.assistant { align-items: flex-start; }
.bubble { max-width: 92%; border-radius: 12px; padding: 8px 11px; font-size: 13px; line-height: 1.55; }
.user-bubble { background: var(--primary); color: var(--primary-text); white-space: pre-wrap; word-break: break-word; border-bottom-right-radius: 4px; }
.assistant-bubble { background: var(--hover); border: 1px solid var(--border); border-bottom-left-radius: 4px; word-break: break-word; }
.cursor { display: inline-block; color: var(--primary); animation: blink 1s steps(2) infinite; }
@keyframes blink { 50% { opacity: 0; } }
@media (prefers-reduced-motion: reduce) { .cursor { animation: none; } }

.tool-line { font-size: 11px; color: var(--muted); background: var(--hover); border: 1px dashed var(--border); border-radius: 8px; padding: 4px 8px; }

/* Markdown 内容排版（助手回复） */
.md :first-child { margin-top: 0; }
.md :last-child { margin-bottom: 0; }
.md p { margin: 0.4em 0; }
.md ul, .md ol { margin: 0.4em 0; padding-left: 1.4em; }
.md li { margin: 0.15em 0; }
.md code { font-family: ui-monospace, "Cascadia Code", Consolas, monospace; font-size: 12px; background: color-mix(in srgb, var(--card) 70%, transparent); border: 1px solid var(--border); border-radius: 4px; padding: 0 4px; }
.md pre { background: color-mix(in srgb, var(--card) 70%, transparent); border: 1px solid var(--border); border-radius: 8px; padding: 8px 10px; overflow-x: auto; margin: 0.5em 0; }
.md pre code { background: none; border: none; padding: 0; font-size: 11.5px; }
.md a { color: var(--primary); }
.md blockquote { margin: 0.5em 0; padding: 2px 10px; border-left: 3px solid var(--border); color: var(--muted); }
.md table { border-collapse: collapse; margin: 0.5em 0; font-size: 12px; }
.md th, .md td { border: 1px solid var(--border); padding: 3px 8px; }

.chat-footer { padding: 10px 14px; border-top: 1px solid var(--border); display: flex; align-items: flex-end; gap: 8px; }
.chat-footer textarea { flex: 1; min-width: 0; resize: vertical; }
.stop-btn { background: var(--danger); border-color: var(--danger); color: #fff; }
.danger-text { color: var(--danger); }
</style>
