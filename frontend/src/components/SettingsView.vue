<script setup lang="ts">
// 设置页：主题（跟随系统/浅色/深色，写 ViewPrefs.ThemeMode 持久化）+
// MCP 接入介绍（19 工具、--mcp stdio 双模式、AI 协作回路）。
// 主题以 data-theme 覆盖 CSS 变量；"system" 移除覆盖、由 prefers-color-scheme 决定。
import { computed, onMounted, ref } from "vue";
import * as api from "../wailsjs/todo-mcp/app/guiweb/taskservice";
import { state, toast } from "../state";

type ThemeMode = "system" | "light" | "dark";
const MODES: { value: ThemeMode; label: string; hint: string }[] = [
    { value: "system", label: "跟随系统", hint: "随 Windows 外观实时切换" },
    { value: "light", label: "浅色", hint: "固定浅色，不随系统变化" },
    { value: "dark", label: "深色", hint: "固定深色，不随系统变化" },
];

const mode = ref<ThemeMode>("system");

function apply(m: ThemeMode) {
    if (m === "system") delete document.documentElement.dataset.theme;
    else document.documentElement.dataset.theme = m;
}

async function choose(m: ThemeMode) {
    mode.value = m;
    apply(m);
    try {
        await api.SavePrefs({
            status_tab: state.tab === "全部" ? "" : state.tab,
            conds: state.conds,
            sort_field: state.sortField,
            sort_desc: state.sortDesc && state.sortField !== "",
            group_by: state.groupBy,
            calendar_view: state.calendarView,
            theme_mode: m,
        } as never);
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

onMounted(async () => {
    try {
        const prefs = await api.LoadPrefs();
        const m = (prefs as unknown as { theme_mode?: ThemeMode } | null)?.theme_mode;
        mode.value = m === "light" || m === "dark" ? m : "system";
        apply(mode.value);
    } catch {
        // 偏好损坏按跟随系统处理（store.LoadPrefs 同样容错）
    }
});

const intro = computed(() => [
    { k: "双模式", v: "同一个 exe：无参数启动 GUI；加 --mcp 以 stdio 运行 MCP server，共享同一 SQLite。" },
    { k: "AI 协作", v: "AI 客户端通过 MCP 工具创建/更新任务与写动态；GUI 每 2 秒探测外部写入并自动刷新。" },
    { k: "数据位置", v: "%APPDATA%\\todo-mcp\\todo.db（图片/文件附件在同目录 images/、files/ 下）。" },
]);
</script>

<template>
    <div class="settings">
        <h2 class="settings-title">设置</h2>
        <section class="card">
            <h3 class="section-title">外观</h3>
            <p class="section-hint">主题选择会保存到本地偏好，下次启动沿用。</p>
            <div class="theme-options">
                <button
                    v-for="m in MODES"
                    :key="m.value"
                    class="theme-option"
                    :class="{ active: mode === m.value }"
                    @click="choose(m.value)"
                >
                    <span class="theme-name">{{ m.label }}</span>
                    <span class="theme-hint">{{ m.hint }}</span>
                </button>
            </div>
        </section>

        <section class="card">
            <h3 class="section-title">MCP 接入</h3>
            <div v-for="row in intro" :key="row.k" class="intro-row">
                <span class="intro-key">{{ row.k }}</span>
                <span class="intro-value">{{ row.v }}</span>
            </div>
            <p class="section-hint">19 个工具涵盖任务、字段、附件、归档与协作动态；详情见 docs/mcp.md。</p>
        </section>
    </div>
</template>

<style scoped>
.settings { height: 100%; overflow: auto; padding: 12px 16px 20px; }
.settings-title { font-size: 15px; margin: 0 0 12px; }
.card { background: var(--card); border: 1px solid var(--border); border-radius: 8px; padding: 14px 16px; margin-bottom: 14px; }
.section-title { font-size: 13px; margin: 0 0 4px; }
.section-hint { color: var(--muted); font-size: 12px; margin: 0 0 10px; line-height: 1.5; }
.theme-options { display: flex; gap: 10px; flex-wrap: wrap; }
.theme-option { display: flex; flex-direction: column; align-items: flex-start; gap: 3px; min-width: 150px; text-align: left; padding: 10px 12px; }
.theme-option.active { border-color: var(--primary); box-shadow: inset 0 0 0 1px var(--primary); }
.theme-name { font-size: 13px; font-weight: 600; }
.theme-hint { color: var(--muted); font-size: 11px; }
.intro-row { display: flex; gap: 12px; padding: 7px 0; border-bottom: 1px solid var(--border); line-height: 1.5; }
.intro-key { width: 72px; flex-shrink: 0; color: var(--muted); font-size: 12px; }
.intro-value { font-size: 12px; }
</style>
