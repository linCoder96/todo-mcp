<script setup lang="ts">
// 状态页签（全部/进行中/已完成/归档）：文案与过滤映射与旧 GUI filterTabs 一致。
import { TABS } from "../query";
import { state, setTab } from "../state";
</script>

<template>
    <nav class="tabs" role="tablist">
        <button
            v-for="tab in TABS"
            :key="tab"
            role="tab"
            :aria-selected="state.tab === tab"
            class="tab"
            :class="{ active: state.tab === tab }"
            @click="setTab(tab)"
        >
            {{ tab }}
        </button>
    </nav>
</template>

<style scoped>
/* 分段胶囊控件（segmented control）：容器胶囊 + active 段主色填充。
   apple-design：单一大胆元素，其余安静；transition 只在用户切换时发生。 */
.tabs {
    display: inline-flex;
    gap: 2px;
    background: color-mix(in srgb, var(--card) 82%, transparent);
    backdrop-filter: var(--blur);
    border: 1px solid var(--border);
    border-radius: 999px;
    padding: 3px;
    box-shadow: var(--shadow-sm);
}
.tab {
    border: none;
    background: transparent;
    color: var(--muted);
    padding: 4px 14px;
    border-radius: 999px;
    font-weight: 500;
    white-space: nowrap;
}
.tab:hover { background: var(--hover); color: var(--text); }
.tab.active {
    background: var(--primary);
    color: var(--primary-text);
    font-weight: 600;
    box-shadow: 0 1px 3px color-mix(in srgb, var(--primary) 45%, transparent);
}
</style>
