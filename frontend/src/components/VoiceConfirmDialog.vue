<script setup lang="ts">
// 语音识别二次确认弹窗（2026-12-28-voice-input-confirm）：桌面与移动端共用。
// 展示转写文本 + 候选任务（AI 提取优先，不可用降级本地规则解析）；每条候选
// 可勾选、改标题、改/清截止；确认后由调用方逐条创建。语义收口在
// voice-confirm.ts，本组件只做交互编排。
import { computed, onMounted, onUnmounted, ref } from "vue";
import { fmtDateTime, fromDatetimeLocal, toDatetimeLocal, PRIORITY_LABELS } from "../format";
import {
    buildVoiceInputs,
    resolveVoiceCandidates,
    type RawVoiceCandidate,
    type VoiceCandidate,
    type VoiceCreateInput,
} from "../voice-confirm";

const props = defineProps<{
    transcript: string;
    // extract 提取函数（桌面走 Wails 绑定、移动端走 HTTP），失败由
    // resolveVoiceCandidates 统一降级规则解析。
    extract: (text: string) => Promise<RawVoiceCandidate[]>;
    // create 确认后逐条创建（调用方负责 refresh 与错误上抛）。
    create: (inputs: VoiceCreateInput[]) => Promise<void>;
}>();

const emit = defineEmits<{ close: []; created: [] }>();

const loading = ref(true);
const extracting = ref(false);
const creating = ref(false);
const candidates = ref<VoiceCandidate[]>([]);
const source = ref<"ai" | "rule">("rule");
const note = ref("");
const error = ref("");

const selectedCount = computed(() => buildVoiceInputs(candidates.value).length);
const allSelected = computed(() => candidates.value.length > 0 && candidates.value.every((c) => c.selected));

// runExtract 执行一次提取（AI 优先、失败/为空降级规则解析）。弹窗打开即自动
// 跑一次；用户可点「重新识别」重试 AI（例如模型临时失败后）。
async function runExtract() {
    if (creating.value) return;
    extracting.value = true;
    error.value = "";
    try {
        const res = await resolveVoiceCandidates(props.transcript, props.extract);
        candidates.value = res.candidates;
        source.value = res.source;
        note.value = res.note;
    } finally {
        extracting.value = false;
        loading.value = false;
    }
}

function toggleAll() {
    const next = !allSelected.value;
    for (const c of candidates.value) c.selected = next;
}

function setDue(c: VoiceCandidate, value: string) {
    c.dueAt = fromDatetimeLocal(value);
}

function clearDue(c: VoiceCandidate) {
    c.dueAt = null;
}

async function confirm() {
    if (creating.value || extracting.value) return;
    const inputs = buildVoiceInputs(candidates.value);
    if (inputs.length === 0) return;
    creating.value = true;
    error.value = "";
    try {
        await props.create(inputs);
        emit("created");
        emit("close");
    } catch (err) {
        error.value = err instanceof Error ? err.message : String(err);
    } finally {
        creating.value = false;
    }
}

function onKeydown(e: KeyboardEvent) {
    if (e.key === "Escape" && !creating.value) emit("close");
}

onMounted(() => {
    window.addEventListener("keydown", onKeydown);
    void runExtract();
});
onUnmounted(() => window.removeEventListener("keydown", onKeydown));
</script>

<template>
    <div class="vc-scrim" @click.self="!creating && emit('close')">
        <div class="vc-dialog" role="dialog" aria-modal="true" aria-label="语音识别确认">
            <header class="vc-head">
                <h2>语音识别确认</h2>
                <button class="vc-x" aria-label="关闭" :disabled="creating" @click="emit('close')">×</button>
            </header>

            <div class="vc-body">
                <div class="vc-transcript">
                    <span class="vc-label">识别文本</span>
                    <p>{{ transcript }}</p>
                </div>

                <p v-if="loading || extracting" class="vc-status vc-loading" aria-live="polite">
                    <span class="vc-dot"></span>AI 识别中……
                </p>
                <p v-else class="vc-status" :class="source === 'ai' ? 'vc-ai' : 'vc-rule'" aria-live="polite">
                    {{ note }}
                </p>

                <div v-if="!loading && candidates.length > 0" class="vc-list">
                    <label v-for="c in candidates" :key="c.localId" class="vc-row">
                        <input v-model="c.selected" type="checkbox" :disabled="creating" />
                        <div class="vc-fields">
                            <input
                                v-model="c.title"
                                class="vc-title"
                                type="text"
                                placeholder="任务标题"
                                :disabled="creating"
                            />
                            <div class="vc-meta">
                                <input
                                    class="vc-due"
                                    type="datetime-local"
                                    :value="toDatetimeLocal(c.dueAt)"
                                    :disabled="creating"
                                    @input="setDue(c, ($event.target as HTMLInputElement).value)"
                                />
                                <button
                                    v-if="c.dueAt !== null"
                                    type="button"
                                    class="vc-clear"
                                    :disabled="creating"
                                    @click="clearDue(c)"
                                >清除截止</button>
                                <span v-if="c.dueAt !== null" class="vc-due-hint">{{ fmtDateTime(c.dueAt) }}</span>
                                <span v-if="c.priority > 0" class="vc-priority">
                                    优先级：{{ PRIORITY_LABELS[c.priority] ?? c.priority }}
                                </span>
                            </div>
                        </div>
                    </label>
                </div>
                <p v-else-if="!loading" class="vc-empty">没有可用的候选任务，可取消后重试说话。</p>

                <p v-if="error" class="vc-error">{{ error }}</p>
            </div>

            <footer class="vc-foot">
                <label v-if="candidates.length > 0" class="vc-all">
                    <input type="checkbox" :checked="allSelected" :disabled="creating || extracting" @change="toggleAll" />
                    全选
                </label>
                <span v-if="candidates.length > 0" class="vc-count">已选 {{ selectedCount }}</span>
                <button class="vc-btn" :disabled="creating || extracting" @click="runExtract">
                    {{ extracting ? "识别中…" : "重新识别" }}
                </button>
                <button class="vc-btn" :disabled="creating" @click="emit('close')">取消</button>
                <button
                    class="vc-btn vc-primary"
                    :disabled="creating || extracting || selectedCount === 0"
                    @click="confirm"
                >
                    {{ creating ? "创建中…" : `确认创建（${selectedCount}）` }}
                </button>
            </footer>
        </div>
    </div>
</template>

<style scoped>
.vc-scrim {
    position: fixed;
    inset: 0;
    z-index: 260;
    background: rgba(16, 20, 40, 0.35);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 16px;
}
.vc-dialog {
    width: min(100%, 520px);
    max-height: min(84vh, 640px);
    display: flex;
    flex-direction: column;
    background: var(--mcard, var(--card, #fff));
    color: var(--mtext, var(--text, #1a1d27));
    border: 1px solid var(--mborder, var(--border, #dcdfe8));
    border-radius: var(--mradius, 12px);
    box-shadow: 0 12px 40px rgba(16, 20, 40, 0.24);
    overflow: hidden;
}
.vc-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 12px 16px;
    border-bottom: 1px solid var(--mborder, var(--border, #dcdfe8));
}
.vc-head h2 { margin: 0; font-size: 15px; font-weight: 650; }
.vc-x {
    border: none;
    background: transparent;
    font-size: 22px;
    line-height: 1;
    color: var(--mmuted, var(--muted, #5d6472));
    cursor: pointer;
    padding: 0 4px;
}
.vc-body { padding: 12px 16px; overflow-y: auto; }
.vc-label {
    display: block;
    font-size: 12px;
    font-weight: 600;
    color: var(--mmuted, var(--muted, #5d6472));
    margin-bottom: 4px;
}
.vc-transcript {
    background: var(--mbg, var(--hover, #f3f4f8));
    border: 1px solid var(--mborder, var(--border, #dcdfe8));
    border-radius: 8px;
    padding: 8px 10px;
}
.vc-transcript p { margin: 0; font-size: 13px; line-height: 1.6; word-break: break-word; }
.vc-status {
    margin: 10px 0 0;
    font-size: 12px;
    line-height: 1.5;
    color: var(--mmuted, var(--muted, #5d6472));
    display: flex;
    align-items: center;
    gap: 6px;
}
.vc-status.vc-ai { color: var(--mok, var(--ok, #1e9e57)); }
.vc-status.vc-rule { color: #9a6b00; }
.vc-status.vc-loading { color: var(--mprimary, var(--primary, #5b5bd6)); }
.vc-dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: currentColor;
    animation: vc-blink 1s ease-in-out infinite;
}
@keyframes vc-blink {
    0%, 100% { opacity: 0.25; }
    50% { opacity: 1; }
}
.vc-list { display: flex; flex-direction: column; gap: 8px; margin-top: 10px; }
.vc-row {
    display: flex;
    gap: 8px;
    align-items: flex-start;
    border: 1px solid var(--mborder, var(--border, #dcdfe8));
    border-radius: 8px;
    padding: 8px 10px;
}
.vc-row input[type="checkbox"] { margin-top: 8px; flex: none; }
.vc-fields { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 6px; }
.vc-title, .vc-due {
    border: 1px solid var(--mborder, var(--border, #dcdfe8));
    border-radius: 6px;
    padding: 5px 8px;
    font-size: 13px;
    background: var(--mcard, var(--card, #fff));
    color: inherit;
    min-width: 0;
}
.vc-title { width: 100%; }
.vc-meta { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.vc-due { flex: 1 1 160px; }
.vc-clear {
    border: 1px solid var(--mborder, var(--border, #dcdfe8));
    background: transparent;
    color: var(--mmuted, var(--muted, #5d6472));
    border-radius: 6px;
    padding: 4px 8px;
    font-size: 12px;
    cursor: pointer;
}
.vc-due-hint { font-size: 12px; color: var(--mmuted, var(--muted, #5d6472)); }
.vc-priority {
    font-size: 12px;
    font-weight: 600;
    color: var(--mprimary, var(--primary, #5b5bd6));
}
.vc-empty { margin: 12px 0 0; font-size: 13px; color: var(--mmuted, var(--muted, #5d6472)); }
.vc-error { margin: 10px 0 0; font-size: 12px; color: var(--mdanger, var(--danger, #d64545)); line-height: 1.5; }
.vc-foot {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 10px 16px;
    border-top: 1px solid var(--mborder, var(--border, #dcdfe8));
}
.vc-all { display: flex; align-items: center; gap: 4px; font-size: 12px; color: var(--mmuted, var(--muted, #5d6472)); }
.vc-count { font-size: 12px; color: var(--mmuted, var(--muted, #5d6472)); margin-right: auto; }
.vc-btn {
    padding: 7px 12px;
    border: 1px solid var(--mborder, var(--border, #dcdfe8));
    border-radius: 8px;
    background: var(--mcard, var(--card, #fff));
    color: inherit;
    font-size: 13px;
    font-weight: 600;
    cursor: pointer;
}
.vc-btn:disabled { opacity: 0.5; cursor: default; }
.vc-primary {
    border-color: transparent;
    background: var(--mprimary, var(--primary, #5b5bd6));
    color: #fff;
}
@media (prefers-reduced-motion: reduce) {
    .vc-dot { animation: none; }
}
</style>
