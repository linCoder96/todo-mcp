<script setup lang="ts">
// 轻量弹层：锚点按钮下方对齐起始边；点击外部/Esc 关闭。
// open 由父组件托管（保证同排面板互斥）。
import { onBeforeUnmount, onMounted, ref } from "vue";

const props = defineProps<{ open: boolean }>();
const emit = defineEmits<{ close: [] }>();

const root = ref<HTMLElement | null>(null);

function onDocMousedown(e: MouseEvent) {
    if (props.open && root.value && !root.value.contains(e.target as Node)) emit("close");
}

function onKey(e: KeyboardEvent) {
    if (e.key === "Escape" && props.open) emit("close");
}

onMounted(() => {
    document.addEventListener("mousedown", onDocMousedown, true);
    document.addEventListener("keydown", onKey);
});
onBeforeUnmount(() => {
    document.removeEventListener("mousedown", onDocMousedown, true);
    document.removeEventListener("keydown", onKey);
});
</script>

<template>
    <div ref="root" class="popover-root">
        <slot name="trigger" />
        <div v-if="open" class="panel">
            <slot />
        </div>
    </div>
</template>

<style scoped>
.popover-root { position: relative; }
.panel {
    position: absolute;
    top: calc(100% + 6px);
    left: 0;
    z-index: 50;
    min-width: 250px;
    max-width: 480px;
    max-height: min(420px, 60vh);
    overflow: auto;
    background: color-mix(in srgb, var(--card) 90%, transparent);
    backdrop-filter: var(--blur);
    border: 1px solid var(--border);
    border-radius: 12px;
    box-shadow: var(--shadow-md);
    padding: 14px;
    transform-origin: top left;
    animation: panel-in 160ms cubic-bezier(0.22, 1, 0.36, 1);
}
@keyframes panel-in {
    from { opacity: 0; transform: translateY(-4px) scale(0.98); }
    to { opacity: 1; transform: translateY(0) scale(1); }
}
@media (prefers-reduced-motion: reduce) {
    .panel { animation: none; }
}
</style>
