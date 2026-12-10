<script setup lang="ts">
// 行多选的批量操作条（工具栏右端动作区对应物）：按钮只按当前选择里
// 出现的行类别出现（旧 GUI selectionCounts 口径）；删除走确认对话框。
import { computed } from "vue";
import { batch, selection, flatTasks, state } from "../state";
import { confirmAction } from "../confirm";

const counts = computed(() => {
    const chosen = new Set(selection.value);
    let active = 0; // 未完成（待开始+进行中）：可批量完成
    let done = 0; // 已完成未归档：可批量归档/重开
    let archived = 0; // 已归档：可批量取消归档
    for (const t of flatTasks()) {
        if (!chosen.has(t.ID)) continue;
        if (t.ArchivedAt !== null) archived++;
        else if (t.Status === 2) done++;
        else active++;
    }
    return { active, done, archived, total: chosen.size };
});

const anyOp = computed(() => counts.value.active > 0 || counts.value.done > 0 || counts.value.archived > 0);

async function doBatch(op: "complete" | "reopen" | "archive" | "unarchive" | "remove") {
    const ids = [...selection.value];
    if (op === "remove") {
        const ok = await confirmAction(`删除选中的 ${ids.length} 条任务？删除后不可恢复。`);
        if (!ok) return;
    }
    await batch(op, ids);
}
</script>

<template>
    <div v-if="selection.size > 0" class="batchbar">
        <span class="count">已选 {{ counts.total }} 条</span>
        <button v-if="counts.active > 0" class="small" @click="doBatch('complete')">批量完成 ({{ counts.active }})</button>
        <button v-if="counts.done > 0" class="small" @click="doBatch('reopen')">批量重开 ({{ counts.done }})</button>
        <button v-if="counts.done > 0 && state.tab !== '已归档'" class="small" @click="doBatch('archive')">批量归档 ({{ counts.done }})</button>
        <button v-if="counts.archived > 0" class="small" @click="doBatch('unarchive')">批量取消归档 ({{ counts.archived }})</button>
        <button v-if="anyOp" class="small danger-text" @click="doBatch('remove')">批量删除…</button>
        <span class="hint">Shift 点复选框连选；Esc 取消选择</span>
    </div>
</template>

<style scoped>
.batchbar {
    position: fixed;
    left: 50%;
    transform: translateX(-50%);
    bottom: 44px;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 16px;
    background: color-mix(in srgb, var(--card) 82%, transparent);
    backdrop-filter: var(--blur);
    border: 1px solid var(--border);
    border-radius: 999px;
    box-shadow: var(--shadow-md);
    z-index: 90;
}
.count { color: var(--text); font-weight: 600; }
.hint { color: var(--faint); font-size: 12px; }
</style>
