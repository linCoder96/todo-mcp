<script setup lang="ts">
// 从 IM 聊天记录导入任务对话框（2026-12-23-chat-import-tasks）：
// 粘贴 → AI 提取 → 候选卡片勾选确认 → 批量创建。语义收口在 chat-import.ts
// 与 Go 侧 AIExtractChatTasks，本组件只做交互编排。
// AI 未配置（与 chat.ts chatReady 同口径判定）：禁用提取，引导去设置页配置。
import { computed, nextTick, onMounted, ref } from "vue";
import * as api from "../wailsjs/todo-mcp/app/guiweb/taskservice";
import { classifyPaste, fileToBytes, MAX_PASTE_BYTES } from "../clipboard";
import { fmtDateTime } from "../format";
import { attachToTask, navigate, toast, type StagedAttach } from "../state";
import {
    buildCreateInputs, dedupeAttachments, htmlToText, isBareFileName, isConfigReady,
    MAX_IMPORT_CHARS, normalizeCandidates, trimImportText, type ImportCandidate,
} from "../chat-import";

const emit = defineEmits<{ close: [] }>();

// initialText 来自 QuickAdd 多行粘贴路由（chat-import.routeImportText）的预填，
// 打开时直接进入 textarea，省一次手动粘贴。
const props = defineProps<{ initialText?: string }>();

const textEl = ref<HTMLTextAreaElement | null>(null);
const configReady = ref<boolean | null>(null); // null = 检查中
const extracting = ref(false);
const creating = ref(false);
const text = ref("");
const candidates = ref<ImportCandidate[]>([]);
// 对话框自有粘贴附件暂存（不复用全局 stagedAttachments，避免串进快捷新建）。
const importAttachments = ref<StagedAttach[]>([]);

const trimmed = computed(() => trimImportText(text.value));
const hasCandidates = computed(() => candidates.value.length > 0);
const selectedCount = computed(() => buildCreateInputs(candidates.value).length);
const allSelected = computed(() => candidates.value.length > 0 && candidates.value.every((c) => c.selected));

onMounted(async () => {
    if (props.initialText) {
        text.value = props.initialText.replace(/\r\n?/g, "\n");
    }
    void nextTick(() => textEl.value?.focus());
    try {
        configReady.value = isConfigReady(await api.AIConfig());
    } catch {
        configReady.value = false;
    }
});

// extract 手动触发提取（不自动调用模型，省 token 且允许先编辑文本）。
async function extract() {
    const { text: t } = trimmed.value;
    if (!t.trim() || extracting.value || creating.value) return;
    extracting.value = true;
    try {
        const cands = normalizeCandidates(await api.AIExtractChatTasks(t));
        if (cands.length === 0) {
            toast("未识别到明确的待办事项，可补充上下文后重试");
            return;
        }
        candidates.value = cands;
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err));
    } finally {
        extracting.value = false;
    }
}

// onPaste 接管对话框内的图片/文件粘贴（App.vue 的全局 onPaste 已豁免
// .chat-import-dialog）。纯文本走原生粘贴；混合剪贴板（IM 文本+图片）两边都保住。
// lastPasteStamp 同一粘贴事件去重：部分环境 paste 可能触发两次，用 e.timeStamp
// 保证同一事件只处理一次（防止附件/文本重复）。
let lastPasteStamp = -1;

async function onPaste(e: ClipboardEvent) {
    const dt = e.clipboardData;
    if (!dt) return;
    if (e.timeStamp === lastPasteStamp) return;
    lastPasteStamp = e.timeStamp;
    const { images, files } = classifyPaste(dt);
    if (images.length === 0 && files.length === 0) return;
    const all = [...images, ...files];
    const names = all.map((f) => f.name);
    let plain = dt.getData("text/plain") ?? "";
    // IM 复制带图消息常只给 text/html（text/plain 空或只是文件名）：html 转纯文本兜底。
    if (!plain.trim() || isBareFileName(plain, names)) {
        plain = htmlToText(dt.getData("text/html") ?? "");
    }
    if (plain.trim() && !isBareFileName(plain, names)) {
        // 剪贴板自带文本：交原生粘贴插入（手动插会与原生双插），这里只暂存附件。
        void stagePastedItems(all);
        return;
    }
    // 文本不可得（WebView2 有图时 getData 恒空/仅文件名）：拦截后 Go 读 OS 剪贴板兜底。
    e.preventDefault();
    void stagePastedItems(all);
    try {
        // 让出粘贴事件栈，WebView2 释放剪贴板后再读（否则 OpenClipboard 失败）。
        await new Promise((r) => setTimeout(r, 60));
        const t = await api.ClipboardText();
        if (t.trim() && !isBareFileName(t, names)) insertTextAtCaret(t);
    } catch { /* 忽略，保持空 */ }
}

// insertTextAtCaret 把混合剪贴板里的聊天文本插到 textarea 光标处。
function insertTextAtCaret(insert: string) {
    const ta = textEl.value;
    if (!ta) {
        text.value += insert;
        return;
    }
    const start = ta.selectionStart ?? text.value.length;
    const end = ta.selectionEnd ?? start;
    text.value = text.value.slice(0, start) + insert + text.value.slice(end);
    void nextTick(() => { ta.selectionStart = ta.selectionEnd = start + insert.length; });
}

// stagePastedItems 读字节入对话框暂存，上限与全局粘贴一致（50 MiB/项）。
async function stagePastedItems(files: File[]) {
    const items = await Promise.all(files.map(async (f) => ({
        kind: (f.type.startsWith("image/") ? "image" : "file") as "image" | "file",
        name: f.name || (f.type.startsWith("image/") ? "粘贴图片.png" : "粘贴文件"),
        data: await fileToBytes(f),
    })));
    const oversized = items.filter((i) => i.data.byteLength > MAX_PASTE_BYTES);
    // 一张图可能被展开成多个 File（CF_DIB/PNG/Bitmap）：按名+大小+前缀去重。
    const fitting = dedupeAttachments(items.filter((i) => i.data.byteLength <= MAX_PASTE_BYTES));
    if (oversized.length > 0) {
        toast(`附件超过 50 MiB 上限：${oversized.map((i) => i.name).join("、")}`, "error");
    }
    if (fitting.length === 0) return;
    importAttachments.value.push(...fitting);
    toast(`已暂存 ${fitting.length} 个粘贴项，创建任务时一并带上`, "ok");
}

// createSelected 逐条创建（失败即停并按序号提示；store 层校验标题等）。
// 粘贴附件按 QuickAdd 批量口径挂到首条创建出的任务（chat-import 无逐条分配 UI）。
async function createSelected() {
    const inputs = buildCreateInputs(candidates.value);
    if (inputs.length === 0 || creating.value) return;
    creating.value = true;
    const createdIds: string[] = [];
    try {
        for (let i = 0; i < inputs.length; i++) {
            const task = await api.CreateTask({
                Title: inputs[i].Title,
                Description: null,
                Priority: 0,
                DueAt: inputs[i].DueAt,
                StartAt: null,
                Values: undefined,
            } as never);
            if (!task) throw new Error(`第 ${i + 1} 条创建失败`);
            createdIds.push(task.ID);
        }
        if (importAttachments.value.length > 0 && createdIds.length > 0) {
            const pending = [...importAttachments.value];
            importAttachments.value = [];
            await attachToTask(createdIds[0], pending);
        }
        toast(`已创建 ${inputs.length} 条任务`, "ok");
        emit("close");
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err));
    } finally {
        creating.value = false;
    }
}

function toggleAll() {
    const next = !allSelected.value;
    for (const c of candidates.value) c.selected = next;
}

function goSettings() {
    navigate("设置");
    emit("close");
}

function onKeydown(e: KeyboardEvent) {
    if (e.key === "Escape") emit("close");
}
</script>

<template>
    <div class="scrim" @keydown="onKeydown" @click.self="emit('close')">
        <div class="dialog chat-import-dialog" role="dialog" aria-modal="true" aria-label="从聊天记录导入任务" @paste="onPaste">
            <header class="head">
                <h2>从聊天记录导入任务</h2>
                <button class="x" aria-label="关闭" @click="emit('close')">×</button>
            </header>

            <template v-if="configReady === false">
                <div class="noconfig">
                    <p>还没有配置 AI 模型，无法自动提取待办。</p>
                    <button class="primary" @click="goSettings">去设置页配置</button>
                </div>
            </template>

            <template v-else>
                <p class="hint">把微信 / 钉钉 / QQ 等聊天记录复制后粘贴到下面，AI 提取其中的待办事项（{{ MAX_IMPORT_CHARS }} 字以内）。</p>
                <textarea
                    ref="textEl"
                    v-model="text"
                    class="paste-area"
                    :class="{ shrunk: hasCandidates }"
                    :maxlength="MAX_IMPORT_CHARS"
                    placeholder="粘贴聊天记录……"
                    :disabled="extracting"
                ></textarea>
                <div v-if="importAttachments.length" class="att-row">
                    <span v-for="(a, i) in importAttachments" :key="i" class="att-chip" :title="a.name">
                        <span class="att-ico">{{ a.kind === "image" ? "🖼" : "📎" }}</span>
                        <span class="att-name">{{ a.name }}</span>
                        <button class="att-x" :aria-label="`移除 ${a.name}`" @click="importAttachments.splice(i, 1)">×</button>
                    </span>
                </div>
                <div v-if="hasCandidates" class="cards">
                    <label v-for="c in candidates" :key="c.localId" class="card">
                        <input v-model="c.selected" type="checkbox" />
                        <input v-model="c.title" class="title-input" type="text" />
                        <span v-if="c.dueAt" class="due">
                            {{ fmtDateTime(c.dueAt) }}
                            <button class="due-x" :aria-label="`清除 ${c.title} 的截止时间`" @click.prevent="c.dueAt = null">×</button>
                        </span>
                        <span v-else class="due none">无截止</span>
                    </label>
                </div>
                <div class="foot">
                    <span class="count" :class="{ over: trimmed.truncated }">
                        {{ trimmed.truncated ? "已截断到" : "" }} {{ text.length }}/{{ MAX_IMPORT_CHARS }} 字
                    </span>
                    <label v-if="hasCandidates" class="all"><input type="checkbox" :checked="allSelected" @change="toggleAll" /> 全选</label>
                    <button :class="hasCandidates ? 'ghost' : 'primary'" :disabled="extracting || !trimmed.text.trim()" @click="extract">
                        {{ extracting ? "识别中…" : hasCandidates ? "重新识别" : "AI 提取" }}
                    </button>
                    <button v-if="hasCandidates" class="primary create" :disabled="creating || selectedCount === 0" @click="createSelected">
                        {{ creating ? "创建中…" : `创建所选（${selectedCount}）` }}
                    </button>
                </div>
            </template>
        </div>
    </div>
</template>

<style scoped>
.scrim {
    position: fixed;
    inset: 0;
    background: rgba(0, 0, 0, 0.4);
    display: grid;
    place-items: center;
    z-index: 200;
}
.dialog {
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 8px;
    padding: 18px;
    width: min(620px, calc(100vw - 48px));
    max-height: 88vh;
    overflow-y: auto;
    box-shadow: 0 8px 30px rgba(0, 0, 0, 0.3);
}
.head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 8px;
}
.head h2 { margin: 0; font-size: 15px; }
.x {
    border: none;
    background: transparent;
    color: var(--muted);
    font-size: 18px;
    cursor: pointer;
    padding: 0 4px;
}
.x:hover { color: var(--text); }
.hint { margin: 0 0 10px; color: var(--muted); font-size: 12.5px; line-height: 1.5; }
.noconfig {
    text-align: center;
    padding: 26px 0 18px;
}
.noconfig p { margin: 0 0 14px; color: var(--muted); }
.paste-area {
    width: 100%;
    height: 200px;
    resize: vertical;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: color-mix(in srgb, var(--card) 88%, transparent);
    font-size: 12.5px;
    line-height: 1.55;
    /* 长 URL/无空格串也折行，避免横向滚动（「内容要自动换行」口径） */
    white-space: pre-wrap;
    word-break: break-word;
    overflow-wrap: anywhere;
}
.paste-area.shrunk { height: 120px; }
.paste-area:focus {
    outline: none;
    border-color: var(--primary);
    box-shadow: 0 0 0 3px var(--primary-soft);
}
.cards {
    max-height: 260px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin: 4px 0 10px;
    padding-right: 2px;
}
.card {
    display: flex;
    align-items: center;
    gap: 8px;
    border: 1px solid var(--border);
    border-radius: 8px;
    padding: 6px 10px;
    cursor: pointer;
}
.card:hover { border-color: var(--border-strong, var(--border)); }
.title-input {
    flex: 1;
    min-width: 0;
    border: none;
    background: transparent;
    font-size: 12.5px;
    padding: 2px 0;
}
.title-input:focus { outline: none; border-bottom: 1px dashed var(--primary); }
.due {
    flex-shrink: 0;
    font-size: 11.5px;
    color: var(--muted);
    display: inline-flex;
    align-items: center;
    gap: 2px;
}
.due.none { opacity: 0.6; }
.due-x {
    border: none;
    background: transparent;
    color: var(--muted);
    font-size: 13px;
    cursor: pointer;
    padding: 0 2px;
}
.due-x:hover { color: var(--danger, #d33); }
.att-row {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 8px;
}
.att-chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    background: var(--primary-soft);
    border: 1px solid color-mix(in srgb, var(--primary) 25%, transparent);
    border-radius: 999px;
    padding: 2px 8px 2px 10px;
    font-size: 11.5px;
    color: var(--primary);
    max-width: 240px;
}
/* 文件名过长只截断名称本身，× 删除按钮始终固定可见可点 */
.att-ico { flex: none; }
.att-name {
    min-width: 0;
    flex: 1 1 auto;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
}
.att-x {
    flex: none;
    border: none;
    background: transparent;
    color: var(--primary);
    font-size: 13px;
    cursor: pointer;
    padding: 0 2px;
    opacity: 0.7;
}
.att-x:hover { opacity: 1; color: var(--danger, #d33); }
.foot {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 10px;
    margin-top: 10px;
}
.foot .count { margin-right: auto; font-size: 11.5px; color: var(--faint); }
.foot .count.over { color: var(--warning, #c80); }
.foot .all {
    margin-right: auto;
    font-size: 12.5px;
    color: var(--muted);
    display: inline-flex;
    align-items: center;
    gap: 4px;
    cursor: pointer;
}
.foot .all + .ghost { margin-right: 0; }
.foot .all ~ .primary { margin-left: 0; }
button.primary {
    border: none;
    background: linear-gradient(180deg, var(--primary), var(--primary-strong));
    color: #fff;
    border-radius: 8px;
    padding: 6px 16px;
    font-weight: 600;
    font-size: 12.5px;
    cursor: pointer;
}
button.primary:disabled { opacity: 0.5; cursor: not-allowed; }
button.ghost {
    border: 1px solid var(--border);
    background: var(--hover);
    border-radius: 8px;
    padding: 6px 12px;
    font-size: 12.5px;
    cursor: pointer;
}
</style>
