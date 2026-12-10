<script setup lang="ts">
// 仪表盘：四指标卡（进行中/已完成/已逾期/今天到期）+ 分维度柱状图。
// 统计口径逐字移植 dashboard.go（refreshDashMetrics / countByDimension），
// 维度可切换：内置状态/优先级/到期情况 + 任一自定义字段。
import { computed, onMounted, ref } from "vue";
import * as api from "../wailsjs/todo-mcp/app/guiweb/taskservice";
import type { Field, Task } from "../format";
import { allDimensions, computeMetrics, countByDimension, dimensionLabel } from "../dashboard";
import { fields, state, toast } from "../state";

const tasks = ref<Task[]>([]);
const loading = ref(false);
const dimension = ref("status");

const metrics = computed(() => computeMetrics(tasks.value));
const buckets = computed(() => countByDimension(tasks.value, dimension.value, fields.value));
const maxCount = computed(() => Math.max(1, ...buckets.value.map((b) => b.count)));
const dims = computed(() => allDimensions(fields.value));

// 切换维度也写 ViewPrefs 的 sort_field? —— 不：维度是独立 UI 态，
// 不进 store.ViewPrefs（旧 GUI 维度同样只存内存），这里仅本地记忆。
async function load() {
    loading.value = true;
    try {
        const list = await api.ListAllTasks();
        tasks.value = (list ?? []).filter(Boolean) as unknown as Task[];
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        loading.value = false;
    }
}

onMounted(() => void load());
</script>

<template>
    <div class="dashboard">
        <h2 class="dash-title">仪表盘</h2>

        <div class="metrics">
            <div class="metric-card">
                <div class="metric-title">进行中</div>
                <div class="metric-value">{{ metrics.active }}</div>
                <div class="metric-desc">未完成的任务数</div>
            </div>
            <div class="metric-card">
                <div class="metric-title">已完成</div>
                <div class="metric-value">{{ metrics.done }}</div>
                <div class="metric-desc trend-up">{{ metrics.doneRatio }}</div>
            </div>
            <div class="metric-card" :class="{ danger: metrics.overdue > 0 }">
                <div class="metric-title">已逾期</div>
                <div class="metric-value">{{ metrics.overdue }}</div>
                <div class="metric-desc">{{ metrics.overdue > 0 ? "需要关注" : "暂无逾期" }}</div>
            </div>
            <div class="metric-card">
                <div class="metric-title">今天到期</div>
                <div class="metric-value">{{ metrics.dueToday }}</div>
                <div class="metric-desc">今天截止的任务</div>
            </div>
        </div>

        <section class="chart-section">
            <div class="chart-head">
                <h3 class="chart-title">任务分布</h3>
                <label class="dim-select">
                    统计维度
                    <select v-model="dimension">
                        <option v-for="d in dims" :key="d" :value="d">{{ dimensionLabel(d, fields as Field[]) }}</option>
                    </select>
                </label>
            </div>
            <div v-if="loading" class="muted">加载中…</div>
            <div v-else-if="buckets.length === 0" class="muted chart-empty">该维度暂无数据</div>
            <div v-else class="bars">
                <div v-for="b in buckets" :key="b.label" class="bar-row">
                    <span class="bar-label" :title="b.label">{{ b.label }}</span>
                    <div class="bar-track">
                        <div class="bar-fill" :style="{ width: Math.max(b.count > 0 ? 2 : 0, b.count * 100 / maxCount) + '%' }" />
                    </div>
                    <span class="bar-count">{{ b.count }}</span>
                </div>
            </div>
        </section>
        <p class="note-text">存档 {{ state.tab === "已归档" ? "（归档页签）" : "" }}统计基于全部未归档任务，独立于任务清单的筛选。</p>
    </div>
</template>

<style scoped>
.dashboard { height: 100%; overflow: auto; padding: 14px 16px 20px; }
.dash-title { font-size: 15px; font-weight: 650; letter-spacing: -0.01em; margin: 0 0 12px; }
.metrics { display: grid; grid-template-columns: repeat(auto-fit, minmax(160px, 1fr)); gap: 12px; }
.metric-card {
    position: relative;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 14px 16px;
    box-shadow: var(--shadow-sm);
    overflow: hidden;
}
.metric-card::after {
    content: "";
    position: absolute;
    inset: 0 auto 0 0;
    width: 3px;
    background: linear-gradient(180deg, var(--primary), var(--primary-strong));
    opacity: 0.9;
}
.metric-card.danger::after { background: linear-gradient(180deg, var(--danger), color-mix(in srgb, var(--danger) 70%, transparent)); }
.metric-title { color: var(--muted); font-size: 12px; }
.metric-value { font-size: 28px; font-weight: 700; letter-spacing: -0.03em; margin: 6px 0; font-variant-numeric: tabular-nums; }
.metric-desc { font-size: 11px; color: var(--faint); }
.trend-up { color: var(--ok); }
.chart-section { margin-top: 18px; background: var(--card); border: 1px solid var(--border); border-radius: var(--radius); padding: 14px 16px; box-shadow: var(--shadow-sm); }
.chart-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 12px; }
.chart-title { font-size: 13px; font-weight: 600; margin: 0; }
.dim-select { font-size: 12px; color: var(--muted); display: flex; align-items: center; gap: 6px; }
.bars { display: flex; flex-direction: column; gap: 9px; }
.bar-row { display: flex; align-items: center; gap: 10px; }
.bar-label { width: 90px; flex-shrink: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 12px; }
.bar-track { flex: 1; height: 14px; background: var(--hover); border-radius: 999px; overflow: hidden; }
.bar-fill {
    height: 100%;
    background: linear-gradient(90deg, var(--primary), var(--primary-strong));
    border-radius: 999px;
    transition: width 220ms cubic-bezier(0.22, 1, 0.36, 1);
}
.bar-count { width: 32px; text-align: right; font-size: 12px; color: var(--muted); font-variant-numeric: tabular-nums; }
.chart-empty { padding: 16px 0; }
.note-text { color: var(--faint); font-size: 11px; margin: 12px 0 0; }
.muted { color: var(--muted); }
</style>
