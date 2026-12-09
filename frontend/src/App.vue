<script setup lang="ts">
// M1 清单页骨架：状态页签 + 搜索 + 工具栏面板 → 快捷新建 → 表格 → 批量条/状态栏。
import { computed, onMounted, onBeforeUnmount, ref } from "vue";
import StatusTabs from "./components/StatusTabs.vue";
import QuickAdd from "./components/QuickAdd.vue";
import TaskTable from "./components/TaskTable.vue";
import ToolbarPanels from "./components/ToolbarPanels.vue";
import BatchBar from "./components/BatchBar.vue";
import Toasts from "./components/Toasts.vue";
import ConfirmModal from "./components/ConfirmModal.vue";
import CalendarView from "./components/CalendarView.vue";
import DashboardView from "./components/DashboardView.vue";
import SettingsView from "./components/SettingsView.vue";
import EditDialog from "./components/EditDialog.vue";
import DetailDrawer from "./components/DetailDrawer.vue";
import { loading, result, state, flatTasks, setSearch, clearSelection } from "./state";
import { confirmState } from "./confirm";

// 左侧主导航（navSections 移植：任务清单 / 日历 / 仪表盘 / 设置）。
const sections = ["任务清单", "日历", "仪表盘", "设置"] as const;
const activeSection = ref<(typeof sections)[number]>("任务清单");

// Esc：确认框开着时归它自己管；否则取消行选择（批量条提示的口径）。
function onKeydown(e: KeyboardEvent) {
    if (e.key === "Escape" && !confirmState.value) clearSelection();
}
onMounted(() => document.addEventListener("keydown", onKeydown));
onBeforeUnmount(() => document.removeEventListener("keydown", onKeydown));

const footerText = computed(() => {
    const parts: string[] = [];
    const overdue = flatTasks().filter((t) => t.DueAt !== null && t.Status === 0 && t.DueAt < Date.now()).length;
    if (overdue > 0) parts.push(`${overdue} 项已逾期`);
    if (state.conds.length > 0) parts.push(`已按 ${state.conds.length} 个条件筛选`);
    if (state.search.trim() !== "") parts.push(`搜索 "${state.search.trim()}"`);
    return parts.length > 0 ? `共 ${result.value.Total} 条任务，${parts.join("，")}` : `共 ${result.value.Total} 条任务`;
});
</script>

<template>
    <div class="app">
        <nav class="sidebar">
            <div class="sidebar-brand">待办</div>
            <button
                v-for="sec in sections"
                :key="sec"
                class="nav-btn"
                :class="{ active: activeSection === sec }"
                @click="activeSection = sec"
            >{{ sec }}</button>
        </nav>
        <div v-if="activeSection === '任务清单'" class="main-panel">
        <header class="topbar">
            <div class="topbar-row">
                <h1 class="brand">待办</h1>
                <StatusTabs />
                <input
                    class="search"
                    type="search"
                    placeholder="搜标题或备注"
                    :value="state.search"
                    @input="setSearch(($event.target as HTMLInputElement).value)"
                />
            </div>
            <div class="topbar-row">
                <ToolbarPanels />
            </div>
        </header>
        <QuickAdd />
        <TaskTable class="table-area" />
        <footer class="statusbar">
            <span v-if="loading">加载中…</span>
            <span v-else>{{ footerText }}</span>
        </footer>
        <BatchBar />
        </div>
        <CalendarView v-else-if="activeSection === '日历'" class="main-panel" />
        <DashboardView v-else-if="activeSection === '仪表盘'" class="main-panel" />
        <SettingsView v-else class="main-panel" />
        <DetailDrawer />
        <EditDialog />
        <Toasts />
        <ConfirmModal />
    </div>
</template>

<style>
/* 全局基底：跟随系统深浅色（M3 设置页接入 theme_mode 后改为手动三态） */
:root {
    --bg: #f6f7f9;
    --card: #ffffff;
    --text: #1f2328;
    --muted: #6e7781;
    --faint: #9ea6af;
    --border: #d8dee4;
    --hover: #eef1f4;
    --primary: #0969da;
    --primary-text: #ffffff;
    --danger: #cf222e;
    --danger-bg: #ffebe9;
    --ok: #1a7f37;
    --ok-bg: #dafbe1;
    --warn-bg: #fff8c5;
    --warn-text: #9a6700;
    --selection: #dbefff;
    --radius: 6px;
}
@media (prefers-color-scheme: dark) {
    :root {
        --bg: #0d1117;
        --card: #151b23;
        --text: #e6edf3;
        --muted: #8b949e;
        --faint: #6e7681;
        --border: #30363d;
        --hover: #1d2632;
        --primary: #4493f8;
        --primary-text: #0d1117;
        --danger: #f85149;
        --danger-bg: #671e23;
        --ok: #3fb950;
        --ok-bg: #123b22;
        --warn-bg: #40340f;
        --warn-text: #d4a72c;
        --selection: #14304d;
    }
}
/* 手动主题覆盖：data-theme 由设置页写入，覆盖 prefers-color-scheme 默认值 */
:root[data-theme="light"] {
    --bg: #f6f7f9; --card: #ffffff; --text: #1f2328; --muted: #6e7781;
    --faint: #9ea6af; --border: #d8dee4; --hover: #eef1f4;
    --primary: #0969da; --primary-text: #ffffff; --danger: #cf222e;
    --danger-bg: #ffebe9; --ok: #1a7f37; --ok-bg: #dafbe1;
    --warn-bg: #fff8c5; --warn-text: #9a6700; --selection: #dbefff;
}
:root[data-theme="dark"] {
    --bg: #0d1117; --card: #151b23; --text: #e6edf3; --muted: #8b949e;
    --faint: #6e7681; --border: #30363d; --hover: #1d2632;
    --primary: #4493f8; --primary-text: #0d1117; --danger: #f85149;
    --danger-bg: #671e23; --ok: #3fb950; --ok-bg: #123b22;
    --warn-bg: #40340f; --warn-text: #d4a72c; --selection: #14304d;
}
* { box-sizing: border-box; }
html, body { height: 100%; }
body {
    margin: 0;
    font-family: "Segoe UI", "Microsoft YaHei", system-ui, sans-serif;
    font-size: 13px;
    background: var(--bg);
    color: var(--text);
    overflow: hidden;
}
#app { height: 100vh; }
.app {
    height: 100%;
    display: flex;
    flex-direction: row;
}
.sidebar {
    width: 132px;
    flex-shrink: 0;
    background: var(--card);
    border-right: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    padding: 12px 8px;
    gap: 4px;
}
.sidebar-brand { font-weight: 700; font-size: 15px; padding: 4px 10px 14px; }
.nav-btn { text-align: left; border-color: transparent; background: transparent; color: var(--muted); }
.nav-btn:hover { background: var(--hover); }
.nav-btn.active { background: var(--selection); color: var(--text); font-weight: 600; }
.main-panel { flex: 1; min-width: 0; display: flex; flex-direction: column; }
button {
    font: inherit;
    color: var(--text);
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 5px 10px;
    cursor: pointer;
}
button:hover { background: var(--hover); }
button.primary { background: var(--primary); color: var(--primary-text); border-color: var(--primary); }
button.primary:hover { filter: brightness(1.08); }
button.ghost { border-color: transparent; background: transparent; color: var(--muted); }
button.ghost:hover { background: var(--hover); color: var(--text); }
button.danger-text { border-color: transparent; background: transparent; color: var(--danger); }
button.danger-text:hover { background: var(--danger-bg); }
button.small { padding: 2px 8px; font-size: 12px; }
input, select {
    font: inherit;
    color: var(--text);
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 5px 8px;
}
input:focus-visible, select:focus-visible, button:focus-visible {
    outline: 2px solid var(--primary);
    outline-offset: -1px;
}
.pill {
    display: inline-block;
    border-radius: 999px;
    padding: 1px 9px;
    font-size: 12px;
    line-height: 18px;
    white-space: nowrap;
}
</style>
