<script setup lang="ts">
// 快捷新建：输入一句话回车或点按钮；空输入不动作。
// 2026-12-09 方向B1：走 nlCreate——一句话可带时间/优先级（如「明天下午3点交周报 !!」），
// 解析结果一次建全；纯标题退回原快捷新建。
// 2026-12-10 语音输入：🎤 按钮按特性探测显隐（Linux WebKitGTK 无 SpeechRecognition
// 自动隐藏）。点击开始听写——中间结果实时回填输入框（可边听边看），识别结束把
// 最终文字经 nlCreate 提交（听写口径与手输一致，时间/优先级同路解析）。
// spike 实测依据：memory voice-input-webview-speech-spike（WebView2 zh-CN 端到端通过）。
import { computed, ref } from "vue";
import { nlCreate, toast, state, stagedAttachments, removeStagedAttachment, clearStagedAttachments, attachToTask } from "../state";
import { pickRecognitionCtor, extractTranscript, composeDictation, type SREventLike } from "../voice";

const title = ref("");
const listening = ref(false);

// 特性探测：无识别器（如 Linux WebKitGTK）→ 不渲染按钮。
const srCtor = pickRecognitionCtor(globalThis as never) as
    | (new () => {
        lang: string;
        interimResults: boolean;
        continuous: boolean;
        start(): void;
        stop(): void;
        onresult: ((e: SREventLike) => void) | null;
        onerror: ((e: { error: string }) => void) | null;
        onend: (() => void) | null;
      })
    | null;
const voiceAvailable = srCtor !== null;

let rec: InstanceType<NonNullable<typeof srCtor>> | null = null;

// startDictation 开听：中间结果回填输入框（final 累计 + interim），结束即提交。
// 定稿策略：识别自然结束（静音/标点）或用户再点 🎤 停止 → 把已定稿文字喂 nlCreate；
// 没有定稿（纯噪音/中途打断）→ 只保留中间文本，不提交，用户可手改。
function startDictation() {
    if (!srCtor || listening.value) return;
    rec = new srCtor();
    rec.lang = "zh-CN";
    rec.interimResults = true;
    rec.continuous = false;
    // 最新定稿替换（不累加）：SR 可能把一次发声拆成多个 final（E2E 实测），
    // 单次听写以最后一份为准，避免标题重复。
    let lastFinal = "";
    rec.onresult = (e: SREventLike) => {
        const cur = extractTranscript(e);
        if (cur.final) lastFinal = cur.final;
        title.value = composeDictation(lastFinal, cur.interim);
    };
    rec.onerror = (e: { error: string }) => {
        // not-allowed=权限被拒；network=识别服务不可达；no-speech=没说话——都提示但不打断流程
        if (e.error !== "aborted") toast(`语音识别失败（${e.error}）`, "error");
    };
    rec.onend = () => {
        listening.value = false;
        const text = title.value.trim();
        if (lastFinal.trim() && text) {
            // 有定稿 → 自动提交（与手输回车同一条 nlCreate 路径）
            title.value = "";
            nlCreate(text);
        }
    };
    listening.value = true;
    try {
        rec.start();
    } catch {
        listening.value = false;
        toast("语音识别启动失败", "error");
    }
}

// stopDictation 手动停止（再点 🎤）：触发 onend 走同一提交口径。
function stopDictation() {
    try { rec?.stop(); } catch { /* 已结束 */ }
}

function toggleDictation() {
    if (listening.value) stopDictation();
    else startDictation();
}

async function submit() {
    const text = title.value.trim();
    if (!text) return;
    const id = await nlCreate(text);
    if (id) {
        title.value = "";
        // 粘贴暂存的 chips 随新任务一并入库（旧 GUI quick-add staging 口径）。
        if (stagedAttachments.value.length > 0) {
            const items = [...stagedAttachments.value];
            clearStagedAttachments();
            await attachToTask(id, items);
        }
    }
}

const placeholder = computed(() => {
    if (listening.value) return "正在听写……（再点 🎤 结束）";
    if (state.search.trim()) return "搜索中——清空搜索框再新建";
    return voiceAvailable
        ? "一句话新建：可写时间/优先级，如「明天下午3点交周报 !!」；或点 🎤 说"
        : "一句话新建：可写时间/优先级，如「明天下午3点交周报 !!」";
});
</script>

<template>
    <div class="quickadd-wrap">
        <!-- 粘贴暂存 chips（截图 / 资源管理器复制文件；回车随任务入库） -->
        <div v-if="stagedAttachments.length > 0" class="staged">
            <span v-for="(item, i) in stagedAttachments" :key="i" class="chip" :title="item.name">
                {{ item.kind === "image" ? "🖼" : "📎" }} {{ item.name.length > 24 ? item.name.slice(0, 24) + "…" : item.name }}
                <button class="chip-x" :aria-label="`移除 ${item.name}`" @click="removeStagedAttachment(i)">×</button>
            </span>
            <span class="staged-hint">回车随任务入库</span>
        </div>
        <div class="quickadd">
            <input
                v-model="title"
                type="text"
                :placeholder="placeholder"
                @keydown.enter.prevent="submit"
            />
            <button v-if="voiceAvailable" class="mic" :class="{ active: listening }" :title="listening ? '结束听写' : '语音输入'" @click="toggleDictation">🎤</button>
            <button class="primary" @click="submit">新建</button>
        </div>
    </div>
</template>

<style scoped>
.quickadd-wrap {
    padding: 12px 16px 0;
}
.staged {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-bottom: 6px;
    align-items: center;
}
.chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    background: var(--primary-soft);
    border: 1px solid color-mix(in srgb, var(--primary) 25%, transparent);
    border-radius: 999px;
    padding: 2px 10px;
    font-size: 12px;
    color: var(--primary);
}
.chip-x {
    border: none;
    background: transparent;
    color: var(--primary);
    cursor: pointer;
    padding: 0 2px;
    font-size: 13px;
    opacity: 0.7;
}
.chip-x:hover { opacity: 1; color: var(--danger, #d33); }
.staged-hint { color: var(--faint); font-size: 12px; }
.quickadd {
    display: flex;
    gap: 8px;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 12px;
    padding: 8px;
    box-shadow: var(--shadow-sm);
    transition: box-shadow 150ms ease, border-color 150ms ease;
}
.quickadd:focus-within {
    border-color: var(--primary);
    box-shadow: 0 0 0 3px var(--primary-soft), var(--shadow-md);
}
.quickadd input {
    flex: 1;
    border: none;
    background: transparent;
    padding: 6px 8px;
    font-size: 13px;
}
.quickadd input:focus-visible { outline: none; }
.quickadd .mic {
    flex: none;
    border: 1px solid var(--border);
    background: var(--hover);
    border-radius: 8px;
    width: 32px;
    height: 32px;
    padding: 0;
    font-size: 15px;
    display: flex;
    align-items: center;
    justify-content: center;
}
.quickadd .mic:hover { border-color: var(--border-strong); }
.quickadd .mic.active {
    border-color: var(--primary);
    color: var(--primary);
    background: var(--primary-soft);
    animation: mic-pulse 1.4s ease-in-out infinite;
}
@keyframes mic-pulse {
    0%, 100% { box-shadow: 0 0 0 0 var(--primary-soft); }
    50% { box-shadow: 0 0 0 5px var(--primary-soft); }
}
.quickadd .primary {
    border: none;
    background: linear-gradient(180deg, var(--primary), var(--primary-strong));
    border-radius: 8px;
    padding: 6px 16px;
    font-weight: 600;
}
@media (prefers-reduced-motion: reduce) {
    .quickadd .mic.active { animation: none; }
}
</style>
