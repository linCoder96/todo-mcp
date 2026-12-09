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
    min-width: 240px;
    max-width: 480px;
    max-height: min(420px, 60vh);
    overflow: auto;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 8px;
    box-shadow: 0 8px 28px rgba(0, 0, 0, 0.22);
    padding: 12px;
}
</style>
