<script setup lang="ts">
// 字段管理（列设置面板底部）：字段列表 + 新增/修改/删除。
// 语义对齐旧 GUI：type 创建后不可变；选择类需选项（逗号分隔）；删除需确认。
import { computed, ref } from "vue";
import { confirmAction } from "../confirm";
import { createField, fields, removeField, updateField } from "../state";

const TYPES = [
    { value: "text", label: "文本" },
    { value: "single_select", label: "单选" },
    { value: "multi_select", label: "多选" },
    { value: "number", label: "数字" },
    { value: "date", label: "日期" },
];

const DISPLAYS = [
    { value: "plain", label: "默认" },
    { value: "percent", label: "百分比" },
    { value: "currency", label: "货币" },
    { value: "progress", label: "进度" },
];

const adding = ref(false);
const editingId = ref("");

const draft = ref({ name: "", type: "text", display: "plain", choices: "" });

function startAdd() {
    draft.value = { name: "", type: "text", display: "plain", choices: "" };
    adding.value = true;
    editingId.value = "";
}

function startEdit(id: string) {
    const f = fields.value.find((x) => x.id === id);
    if (!f) return;
    draft.value = {
        name: f.name,
        type: f.type,
        display: f.display,
        choices: (f.choices ?? []).join(","),
    };
    editingId.value = id;
    adding.value = false;
}

function cancel() {
    adding.value = false;
    editingId.value = "";
}

const isChoiceType = computed(() => draft.value.type === "single_select" || draft.value.type === "multi_select");

async function submit() {
    const name = draft.value.name.trim();
    if (!name) return;
    if (adding.value) {
        const ok = await createField({
            name,
            type: draft.value.type,
            display: draft.value.display,
            choices: isChoiceType.value
                ? draft.value.choices.split(",").map((s) => s.trim()).filter(Boolean)
                : [],
        });
        if (ok) cancel();
    } else if (editingId.value) {
        const patch: Record<string, unknown> = { name };
        if (isChoiceType.value) {
            patch.options = draft.value.choices.split(",").map((s) => s.trim()).filter(Boolean);
        }
        const ok = await updateField(editingId.value, patch);
        if (ok) cancel();
    }
}

async function del(id: string) {
    const f = fields.value.find((x) => x.id === id);
    if (!f) return;
    const ok = await confirmAction(`删除字段「${f.name}」？所有任务的该字段值会一并清除。`, "删除字段");
    if (ok) await removeField(id);
}
</script>

<template>
    <div class="field-manager">
        <p class="section-title">自定义字段</p>

        <template v-if="!adding && !editingId">
            <div v-if="fields.length === 0" class="muted small-text">还没有自定义字段</div>
            <div v-for="f in fields" :key="f.id" class="field-row">
                <span class="field-name">{{ f.name }}</span>
                <span class="field-type">{{ TYPES.find((t) => t.value === f.type)?.label ?? f.type }}</span>
                <button class="small ghost" @click="startEdit(f.id)">修改</button>
                <button class="small ghost danger-text" @click="del(f.id)">删除</button>
            </div>
            <button class="small" @click="startAdd">新增字段</button>
        </template>

        <template v-else>
            <div class="form-grid">
                <label class="form-row">
                    <span>名称</span>
                    <input v-model="draft.name" type="text" maxlength="50" placeholder="字段名" />
                </label>
                <label class="form-row">
                    <span>类型</span>
                    <select v-model="draft.type" :disabled="editingId !== ''">
                        <option v-for="t in TYPES" :key="t.value" :value="t.value">{{ t.label }}</option>
                    </select>
                </label>
                <p v-if="editingId" class="form-hint">类型创建后不可改</p>
                <label v-if="draft.type === 'number'" class="form-row">
                    <span>显示</span>
                    <select v-model="draft.display">
                        <option v-for="d in DISPLAYS" :key="d.value" :value="d.value">{{ d.label }}</option>
                    </select>
                </label>
                <label v-if="isChoiceType" class="form-row">
                    <span>选项</span>
                    <input v-model="draft.choices" type="text" placeholder="选项1,选项2,选项3" />
                </label>
            </div>
            <div class="form-actions">
                <button class="small primary" @click="submit">{{ adding ? "创建字段" : "保存修改" }}</button>
                <button class="small ghost" @click="cancel">取消</button>
            </div>
        </template>
    </div>
</template>

<style scoped>
.field-manager {
    border-top: 1px solid var(--border);
    margin-top: 10px;
    padding-top: 8px;
    display: flex;
    flex-direction: column;
    gap: 6px;
}
.section-title { margin: 0; color: var(--muted); font-size: 12px; font-weight: 600; }
.field-row { display: flex; align-items: center; gap: 8px; }
.field-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.field-type { color: var(--faint); font-size: 12px; }
.form-grid { display: flex; flex-direction: column; gap: 6px; }
.form-row { display: flex; align-items: center; gap: 8px; }
.form-row span { width: 36px; color: var(--muted); font-size: 12px; flex-shrink: 0; }
.form-row input, .form-row select { flex: 1; min-width: 0; }
.form-actions { display: flex; align-items: center; gap: 8px; }
/* 按钮文字不折行：弹窗宽度有限时「保存修改/取消」并排一行 */
.form-actions button { white-space: nowrap; flex-shrink: 0; }
.form-hint { margin: -2px 0 0 44px; color: var(--faint); font-size: 12px; }
.muted { color: var(--muted); }
.small-text { font-size: 12px; }
.danger-text { color: var(--danger); }
</style>
