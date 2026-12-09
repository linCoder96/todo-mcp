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
.tabs {
    display: flex;
    gap: 2px;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 2px;
}
.tab {
    border: none;
    background: transparent;
    color: var(--muted);
    padding: 4px 12px;
    border-radius: 4px;
}
.tab:hover { background: var(--hover); color: var(--text); }
.tab.active {
    background: var(--primary);
    color: var(--primary-text);
}
</style>
