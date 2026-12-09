<script setup lang="ts">
// 通用确认对话框：Esc/取消 = false，确认 = true；焦点落在确认键。
import { ref, watch, nextTick } from "vue";
import { confirmState, answer } from "../confirm";

const okBtn = ref<HTMLButtonElement | null>(null);

watch(confirmState, async (v) => {
    if (v) {
        await nextTick();
        okBtn.value?.focus();
    }
});

function onKeydown(e: KeyboardEvent) {
    if (e.key === "Escape" && confirmState.value) answer(false);
}
</script>

<template>
    <div v-if="confirmState" class="scrim" @keydown="onKeydown" @click.self="answer(false)">
        <div class="dialog" role="alertdialog" aria-modal="true" :aria-label="confirmState.okLabel">
            <p class="text">{{ confirmState.text }}</p>
            <div class="actions">
                <button class="ghost" @click="answer(false)">取消</button>
                <button ref="okBtn" class="primary danger" @click="answer(true)">{{ confirmState.okLabel }}</button>
            </div>
        </div>
    </div>
</template>

<style scoped>
.scrim {
    position: fixed;
    inset: 0;
    background: rgba(0, 0, 0, 0.4);
    display: grid;
    place-items: center;
    z-index: 200;
}
.dialog {
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 8px;
    padding: 18px;
    width: 340px;
    box-shadow: 0 8px 30px rgba(0, 0, 0, 0.3);
}
.text { margin: 0 0 16px; line-height: 1.5; white-space: pre-wrap; }
.actions { display: flex; justify-content: flex-end; gap: 8px; }
.primary.danger { background: var(--danger); border-color: var(--danger); color: #fff; }
</style>
