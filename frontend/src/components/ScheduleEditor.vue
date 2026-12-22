<script setup lang="ts">
// 定时配置面板（2026-12-15，2026-12-22 增「单次」）：两种配置形式——
//   「简易」：频率预置（每天/工作日/每周几/每月几号/单次）+ 时间选择器；
//   「Cron」：直接手写 5 段表达式（分 时 日 月 周）。
// 周期档位落库为 cron（modelValue）；「单次」档位落库为 run_at（毫秒时间戳，
// 到点由 GUI 调起 AI 助手会话执行），并清空 cron。打开时按 run_at/cron 还原档位。
//
// 纯展示/编辑组件：不自己开 Popover（表格里由 TaskTable 包 Popover，编辑弹窗里
// 内联展开——该弹窗有「Popover-in-Modal 指针路由」历史坑，见 EditDialog 头注释）。
import { computed, ref, watch } from "vue";
import {
    WEEKDAY_NAMES, describeCron, nextOccurrence, parseCron, specToCron, cronToSpec,
    SIMPLE_KIND_LABELS, type SimpleKind, type SimpleSpec,
} from "../recurrence";
import { fmtDateTime, fromDatetimeLocal, toDatetimeLocal } from "../format";

const props = defineProps<{ modelValue: string; runAt?: number | null; firedAt?: number | null }>();
const emit = defineEmits<{ "update:modelValue": [value: string]; "update:runAt": [value: number | null] }>();

// mode 严格由当前值推导：单次执行或能还原为简易规格用简易页，否则 Cron 页。
// 用户手动切换只改 mode，不改变 modelValue（切到 Cron 页时把当前简易结果填入文本框，
// 实现「在简易基础上微调」）。
const mode = ref<"simple" | "cron">(initialMode());
function initialMode(): "simple" | "cron" {
    if (props.runAt) return "simple";
    const v = props.modelValue?.trim() ?? "";
    if (!v) return "simple";
    return cronToSpec(v) ? "simple" : "cron";
}

// 简易缓冲：单次执行从 runAt 还原；否则从 cron 还原，失败用默认（每天 09:00）。
function initialSimple(): SimpleSpec {
    if (props.runAt) {
        const local = toDatetimeLocal(props.runAt);
        const date = local.slice(0, 10);
        const [h, m] = local.slice(11).split(":").map(Number);
        return { kind: "once", date, hour: h || 0, minute: m || 0, dows: [1], doms: [1] };
    }
    return cronToSpec(props.modelValue) ?? { kind: "daily", hour: 9, minute: 0, dows: [1], doms: [1] };
}
const simple = ref<SimpleSpec>(initialSimple());
// Cron 文本框缓冲。
const cronText = ref(props.modelValue?.trim() ?? "");
const cronError = ref("");

// 外部值变化（如切换任务）时同步内部缓冲。
watch(
    () => [props.modelValue, props.runAt] as const,
    ([v, runAt]) => {
        const t = v?.trim() ?? "";
        if (runAt) {
            const local = toDatetimeLocal(runAt);
            const [h, m] = local.slice(11).split(":").map(Number);
            simple.value = { kind: "once", date: local.slice(0, 10), hour: h || 0, minute: m || 0, dows: [1], doms: [1] };
            mode.value = "simple";
        } else {
            const spec = cronToSpec(t);
            mode.value = spec || t === "" ? "simple" : "cron";
            if (spec) simple.value = spec;
        }
        cronText.value = t;
        cronError.value = "";
    },
);

// 时间选择（简易）的 <input type="time"> 桥接。
const timeInput = computed({
    get: () => `${pad2(simple.value.hour)}:${pad2(simple.value.minute)}`,
    set: (v: string) => {
        const [h, m] = v.split(":");
        simple.value.hour = clamp(Number(h), 0, 23, 9);
        simple.value.minute = clamp(Number(m), 0, 59, 0);
        pushSimple();
    },
});
const domInput = computed({
    get: () => simple.value.doms.join(","),
    set: (v: string) => {
        simple.value.doms = v.split(/[,，\s]+/).map((s) => Number(s)).filter((n) => Number.isInteger(n) && n >= 1 && n <= 31);
        pushSimple();
    },
});

// 切到「单次」时默认下一整点（跨天自动落到明天），避免下午点选就写入
// 已过去的时刻、被调度器下一轮立刻触发。
function defaultOnceLocal(): { date: string; hour: number; minute: number } {
    const now = new Date();
    const next = new Date(now);
    next.setHours(now.getHours() + 1, 0, 0, 0);
    const p = (n: number) => String(n).padStart(2, "0");
    return { date: `${next.getFullYear()}-${p(next.getMonth() + 1)}-${p(next.getDate())}`, hour: next.getHours(), minute: 0 };
}

function setKind(kind: SimpleKind) {
    simple.value.kind = kind;
    if (kind === "once" && !simple.value.date) {
        Object.assign(simple.value, defaultOnceLocal());
    }
    pushSimple();
}

function toggleDow(d: number) {
    const set = new Set(simple.value.dows);
    if (set.has(d)) set.delete(d);
    else set.add(d);
    simple.value.dows = [...set].sort((a, b) => a - b);
    if (simple.value.dows.length === 0) simple.value.dows = [d]; // 至少留一个
    pushSimple();
}

// 单次执行的 datetime-local 桥接（本地时区展示，落库为 UTC epoch 毫秒）。
const runAtInput = computed({
    get: () => `${simple.value.date || toDatetimeLocal(Date.now()).slice(0, 10)}T${pad2(simple.value.hour)}:${pad2(simple.value.minute)}`,
    set: (v: string) => {
        const date = v.slice(0, 10);
        const [h, m] = v.slice(11).split(":").map(Number);
        simple.value.date = date;
        simple.value.hour = clamp(Number(h), 0, 23, 9);
        simple.value.minute = clamp(Number(m), 0, 59, 0);
        pushSimple();
    },
});

function pushSimple() {
    if (simple.value.kind === "once") {
        emit("update:modelValue", "");
        emit("update:runAt", fromDatetimeLocal(runAtInput.value));
        return;
    }
    emit("update:runAt", null);
    emit("update:modelValue", specToCron(simple.value));
}

// Cron 页：输入时即时校验（与 Go 侧 ValidateRecurrence 同口径的结构校验）。
function onCronInput(v: string) {
    cronText.value = v;
    const t = v.trim();
    if (t === "") {
        cronError.value = "";
        emit("update:modelValue", "");
        return;
    }
    if (parseCron(t)) {
        cronError.value = "";
        emit("update:modelValue", t);
    } else {
        cronError.value = "须为 5 段 cron「分 时 日 月 周」，如 0 9 * * 1-5";
    }
}

// 切到 Cron 页：把当前有效规则填进文本框，便于在简易基础上微调。
function switchMode(next: "simple" | "cron") {
    if (next === mode.value) return;
    if (next === "cron") {
        const spec = cronToSpec(props.modelValue);
        cronText.value = spec ? specToCron(spec) : props.modelValue?.trim() ?? "";
        cronError.value = "";
        if (props.runAt) emit("update:runAt", null);
    } else {
        const spec = cronToSpec(props.modelValue);
        if (spec) simple.value = spec;
    }
    mode.value = next;
}

function clear() {
    emit("update:modelValue", "");
    emit("update:runAt", null);
    simple.value = { kind: "daily", hour: 9, minute: 0, dows: [1], doms: [1] };
    cronText.value = "";
    cronError.value = "";
    mode.value = "simple";
}

const summary = computed(() => {
    if (props.runAt) return `${props.firedAt ? "已执行" : "单次执行"}：${fmtDateTime(props.runAt)}`;
    return describeCron(props.modelValue);
});
const runAtPast = computed(() => !!props.runAt && !props.firedAt && props.runAt <= Date.now());
const next = computed(() => {
    if (props.runAt) return "";
    const d = nextOccurrence(props.modelValue, new Date());
    return d ? fmtDateTime(d.getTime()) : "";
});

function pad2(n: number): string { return String(n).padStart(2, "0"); }
function clamp(n: number, lo: number, hi: number, fallback: number): number {
    if (!Number.isFinite(n)) return fallback;
    return Math.min(hi, Math.max(lo, Math.trunc(n)));
}
</script>

<template>
    <div class="schedule-editor">
        <div class="sch-head">
            <div class="seg" role="radiogroup" aria-label="定时配置形式">
                <button type="button" class="seg-item" :class="{ active: mode === 'simple' }" role="radio" :aria-checked="mode === 'simple'" @click="switchMode('simple')">简易</button>
                <button type="button" class="seg-item" :class="{ active: mode === 'cron' }" role="radio" :aria-checked="mode === 'cron'" @click="switchMode('cron')">Cron</button>
            </div>
            <button v-if="modelValue || runAt" type="button" class="ghost clear" title="清除定时" @click="clear">清除</button>
        </div>

        <!-- 简易：频率 + 时间 -->
        <template v-if="mode === 'simple'">
            <div class="kind-row">
                <button
                    v-for="k in (['daily', 'weekday', 'weekly', 'monthly', 'once'] as SimpleKind[])"
                    :key="k"
                    type="button"
                    class="kind"
                    :class="{ active: simple.kind === k }"
                    @click="setKind(k)"
                >{{ SIMPLE_KIND_LABELS[k] }}</button>
            </div>

            <label v-if="simple.kind === 'weekly'" class="field">
                <span>周几</span>
                <div class="dow-grid">
                    <button
                        v-for="d in [1, 2, 3, 4, 5, 6, 0]"
                        :key="d"
                        type="button"
                        class="dow"
                        :class="{ active: simple.dows.includes(d) }"
                        @click="toggleDow(d)"
                    >{{ WEEKDAY_NAMES[d] }}</button>
                </div>
            </label>

            <label v-if="simple.kind === 'monthly'" class="field">
                <span>几号</span>
                <input v-model="domInput" type="text" placeholder="如 1,15" />
            </label>

            <label v-if="simple.kind === 'once'" class="field">
                <span>执行时间</span>
                <input v-model="runAtInput" type="datetime-local" />
            </label>
            <label v-if="simple.kind !== 'once'" class="field">
                <span>时间</span>
                <input v-model="timeInput" type="time" />
            </label>
            <p v-if="runAtPast" class="warn">该时间已过；保存后调度器下一轮会立即触发。</p>
        </template>

        <!-- Cron：5 段表达式 -->
        <template v-else>
            <label class="field">
                <span>表达式</span>
                <input :value="cronText" type="text" placeholder="0 9 * * 1-5" spellcheck="false" @input="onCronInput(($event.target as HTMLInputElement).value)" />
            </label>
            <p class="hint">5 段：分 时 日 月 周。例：<code>0 9 * * 1-5</code>（工作日 9:00）、<code>0 0 1 * *</code>（每月 1 号 0:00）</p>
            <p v-if="cronError" class="err" role="alert">{{ cronError }}</p>
        </template>

        <!-- 预览：当前规则的摘要 + 下次发生 -->
        <div class="preview">
            <template v-if="modelValue || runAt">
                <span class="sch-summary">{{ summary || `cron ${modelValue}` }}</span>
                <span v-if="next" class="sch-next">下次 {{ next }}</span>
            </template>
            <span v-else class="sch-empty">未定时</span>
        </div>
    </div>
</template>

<style scoped>
.schedule-editor { display: flex; flex-direction: column; gap: 10px; min-width: 260px; }
.sch-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.seg { display: flex; gap: 2px; border: 1px solid var(--border); border-radius: 999px; padding: 2px; }
.seg-item { border: none; background: transparent; border-radius: 999px; padding: 3px 14px; font-size: 12px; cursor: pointer; color: var(--muted); }
.seg-item.active { background: var(--primary); color: var(--primary-text); }
.clear { font-size: 12px; }
.kind-row { display: flex; gap: 4px; }
.kind { flex: 1; border: 1px solid var(--border); background: var(--hover); border-radius: 8px; padding: 5px 0; font-size: 12px; cursor: pointer; color: var(--text); }
.kind.active { border-color: var(--primary); color: var(--primary); background: var(--primary-soft); }
.field { display: flex; align-items: center; gap: 10px; }
.field > span { flex-shrink: 0; width: 44px; color: var(--muted); font-size: 12px; }
.field input { flex: 1; min-width: 0; }
.dow-grid { display: flex; flex-wrap: wrap; gap: 4px; }
.dow { border: 1px solid var(--border); background: var(--hover); border-radius: 6px; padding: 3px 8px; font-size: 12px; cursor: pointer; color: var(--text); }
.dow.active { border-color: var(--primary); color: var(--primary); background: var(--primary-soft); }
.hint { margin: 0; color: var(--faint); font-size: 11px; line-height: 1.5; }
.hint code { background: var(--hover); border-radius: 4px; padding: 0 4px; }
.err { margin: 0; color: var(--danger); font-size: 11.5px; }
.warn { margin: 0; color: var(--warning, var(--danger)); font-size: 11.5px; line-height: 1.5; }
.preview { display: flex; align-items: center; gap: 10px; padding-top: 8px; border-top: 1px solid var(--border); font-size: 12px; }
.sch-summary { color: var(--primary); font-weight: 600; }
.sch-next { color: var(--muted); font-variant-numeric: tabular-nums; }
.sch-empty { color: var(--faint); }
</style>
