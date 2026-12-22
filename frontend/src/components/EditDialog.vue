<script setup lang="ts">
// 编辑任务弹窗（M2 核心）：用 web 原生 <input type="date/datetime-local">
// 替代 Viva 的内联日历面板——这正是本次重写的动机（Popover-in-Modal 指针
// 路由缺口使编辑弹窗里放不下常规日期控件）。
// 保存口径逐字移植 saveEdit：标题压空白、三态补丁、未改字段不写、全校验后落库。
import { computed, ref } from "vue";
import { fields, result, flatTasks } from "../state";
import { edit, editSaving, editError, cancelEdit, saveEdit, editFmt } from "../detail";
import { PRIORITY_LABELS, type Field } from "../format";
import { describeCron } from "../recurrence";
import ScheduleEditor from "./ScheduleEditor.vue";

const currentTask = computed(() => {
    const id = edit.value?.id;
    if (!id) return null;
    return flatTasks().find((t) => t.ID === id)
        ?? result.value.Groups?.flatMap((g) => g.Tasks).find((t) => t.ID === id)
        ?? null;
});

// 控制值访问（编辑缓冲是 ref，模板里需显式解包后再双向绑定）。
function val(name: keyof NonNullable<typeof edit.value>): string {
    const buf = edit.value;
    if (!buf) return "";
    const v = buf[name];
    return typeof v === "string" ? v : "";
}
function setVal(name: keyof NonNullable<typeof edit.value>, value: string) {
    const buf = edit.value;
    if (buf && typeof buf[name] === "string") (buf as unknown as Record<string, string>)[name] = value;
}

function fieldKind(f: Field): string {
    if (f.type === "date") return "date";
    if (f.type === "number") return "number";
    return "text";
}

// 日期控件 ↔ 缓冲（原生 value = yyyy-MM-ddTHH:mm / yyyy-MM-dd）。
const dueInput = computed({
    get: () => editFmt.toLocalInput(edit.value?.dueMs ?? null),
    set: (v: string) => { if (edit.value) edit.value.dueMs = editFmt.fromLocalInput(v); },
});
const startInput = computed({
    get: () => editFmt.toLocalInput(edit.value?.startMs ?? null).slice(0, 10),
    set: (v: string) => { if (edit.value) edit.value.startMs = v ? editFmt.fromLocalInput(v + "T00:00") : null; },
});

// 定时规则桥接（编辑缓冲 ↔ ScheduleEditor v-model）；展开态是纯 UI 开关。
const showSchedule = ref(false);
const recurrenceInput = computed({
    get: () => edit.value?.recurrence ?? "",
    set: (v: string) => { if (edit.value) edit.value.recurrence = v; },
});
const runAtInput = computed({
    get: () => edit.value?.runAt ?? null,
    set: (v: number | null) => { if (edit.value) edit.value.runAt = v; },
});
const scheduleLabel = computed(() => {
    if (runAtInput.value) return `单次执行：${editFmt.fmtDateTime(runAtInput.value)}`;
    return recurrenceInput.value ? (describeCron(recurrenceInput.value) || recurrenceInput.value) : "未定时";
});
</script>

<template>
    <div v-if="edit" class="scrim" @click.self="cancelEdit" @keydown.esc="cancelEdit">
        <div class="dialog" role="dialog" aria-modal="true" aria-label="编辑任务">
            <header class="dialog-header">
                <h2>编辑任务</h2>
                <button class="ghost" title="关闭" @click="cancelEdit">✕</button>
            </header>

            <div class="dialog-body">
                <label class="form-row">
                    <span>标题</span>
                    <input :value="val('title')" type="text" maxlength="500" @input="setVal('title', ($event.target as HTMLInputElement).value)" />
                </label>
                <label class="form-row">
                    <span>描述</span>
                    <textarea :value="val('remark')" rows="3" placeholder="补充详情，可选" @input="setVal('remark', ($event.target as HTMLTextAreaElement).value)" />
                </label>
                <label class="form-row">
                    <span>优先级</span>
                    <select :value="edit.priority" @change="edit.priority = Number(($event.target as HTMLSelectElement).value)">
                        <option v-for="(label, i) in PRIORITY_LABELS" :key="i" :value="i">{{ label }}</option>
                    </select>
                </label>

                <!-- 重写动机：标准 web 日期时间控件，弹窗内直接展开原生面板 -->
                <div class="date-grid">
                    <label class="form-row">
                        <span>开始日期</span>
                        <input v-model="startInput" type="date" />
                    </label>
                    <label class="form-row">
                        <span>到期时间</span>
                        <input v-model="dueInput" type="datetime-local" />
                    </label>
                </div>

                <!-- 定时规则：点 ⏰ 内联展开配置面板（弹窗内不用 Popover——见文件头注释）。 -->
                <div class="schedule-row">
                    <button type="button" class="sch-toggle" :class="{ on: recurrenceInput !== '' || !!runAtInput }" :title="scheduleLabel === '未定时' ? '设置定时' : scheduleLabel" @click="showSchedule = !showSchedule">
                        <span class="sch-icon" aria-hidden="true">⏰</span>
                        <span class="sch-label">{{ scheduleLabel }}</span>
                    </button>
                </div>
                <div v-if="showSchedule" class="sch-panel">
                    <ScheduleEditor
                        :model-value="recurrenceInput"
                        :run-at="runAtInput"
                        @update:model-value="recurrenceInput = $event"
                        @update:run-at="runAtInput = $event"
                    />
                </div>

                <div v-if="fields.length > 0" class="custom-section">
                    <p class="section-title">自定义字段</p>
                    <label v-for="f in fields" :key="f.id" class="form-row">
                        <span :title="f.name">{{ f.name }}</span>
                        <input
                            v-if="f.type !== 'single_select'"
                            :type="fieldKind(f)"
                            :value="edit.values[f.name] ?? ''"
                            :placeholder="f.type === 'multi_select' ? '选项1,选项2' : ''"
                            @input="edit.values[f.name] = ($event.target as HTMLInputElement).value"
                        />
                        <select v-else :value="edit.values[f.name] ?? ''" @change="edit.values[f.name] = ($event.target as HTMLSelectElement).value">
                            <option value="">（空）</option>
                            <option v-for="c in f.choices" :key="c" :value="c">{{ c }}</option>
                        </select>
                    </label>
                </div>

                <p v-if="editError" class="error-text" role="alert">{{ editError }}</p>
                <p v-if="currentTask" class="meta-text">
                    创建 {{ editFmt.fmtDateTime(currentTask.CreatedAt) }}
                    <template v-if="currentTask.CompletedAt"> · 完成 {{ editFmt.fmtDateTime(currentTask.CompletedAt) }}</template>
                    <template v-if="currentTask.ArchivedAt"> · 归档 {{ editFmt.fmtDateTime(currentTask.ArchivedAt) }}</template>
                </p>
            </div>

            <footer class="dialog-footer">
                <button class="ghost" @click="cancelEdit">取消</button>
                <button class="primary" :disabled="editSaving" @click="saveEdit">{{ editSaving ? "保存中…" : "保存" }}</button>
            </footer>
        </div>
    </div>
</template>

<style scoped>
.scrim { position: fixed; inset: 0; background: rgba(0, 0, 0, 0.45); display: grid; place-items: center; z-index: 150; }
.dialog { background: var(--card); border: 1px solid var(--border); border-radius: 10px; width: min(600px, 92vw); max-height: 88vh; display: flex; flex-direction: column; box-shadow: 0 12px 40px rgba(0,0,0,0.35); }
.dialog-header { display: flex; align-items: center; justify-content: space-between; padding: 12px 18px; border-bottom: 1px solid var(--border); }
.dialog-header h2 { font-size: 15px; margin: 0; }
.dialog-body { padding: 14px 18px; overflow: auto; display: flex; flex-direction: column; gap: 10px; }
.dialog-footer { display: flex; justify-content: flex-end; gap: 8px; padding: 10px 18px; border-top: 1px solid var(--border); }
.form-row { display: flex; align-items: center; gap: 10px; }
.form-row > span { width: 76px; flex-shrink: 0; color: var(--muted); font-size: 12px; }
.form-row input, .form-row select, .form-row textarea { flex: 1; min-width: 0; }
.form-row textarea { resize: vertical; }
.date-grid { display: flex; flex-direction: column; gap: 8px; padding: 10px 0; border-top: 1px solid var(--border); border-bottom: 1px solid var(--border); }
.schedule-row { display: flex; align-items: center; }
.sch-toggle { display: inline-flex; align-items: center; gap: 8px; border: 1px solid var(--border); background: var(--hover); border-radius: 8px; padding: 6px 12px; font-size: 12.5px; cursor: pointer; color: var(--text); }
.sch-toggle.on { border-color: var(--primary); color: var(--primary); background: var(--primary-soft); }
.sch-icon { font-size: 14px; line-height: 1; }
.sch-label { max-width: 320px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sch-panel { padding: 10px 12px; border: 1px solid var(--border); border-radius: 10px; background: color-mix(in srgb, var(--bg) 45%, var(--card)); }
.custom-section { display: flex; flex-direction: column; gap: 8px; }
.section-title { margin: 0; color: var(--muted); font-size: 12px; font-weight: 600; }
.error-text { margin: 0; color: var(--danger); font-size: 12px; }
.meta-text { margin: 0; color: var(--faint); font-size: 11px; }
</style>
