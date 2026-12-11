<script setup lang="ts">
// 右下角错误/成功提示条。
import { toasts } from "../state";
</script>

<template>
    <div class="toasts" role="status" aria-live="polite">
        <div v-for="t in toasts" :key="t.id" class="toast" :class="t.kind">{{ t.text }}</div>
    </div>
</template>

<style scoped>
.toasts {
    position: fixed;
    right: 16px;
    bottom: 40px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    z-index: 140; /* 高于 AI 面板（drawer/fullscreen z=125），低于编辑弹窗(150)与确认(200) */
    max-width: 420px;
}
.toast {
    padding: 10px 14px;
    border-radius: var(--radius);
    font-size: 13px;
    background: var(--card);
    border: 1px solid var(--border);
    box-shadow: 0 4px 16px rgba(0, 0, 0, 0.18);
}
.toast.error { border-left: 3px solid var(--danger); }
.toast.ok { border-left: 3px solid var(--ok); }
</style>
