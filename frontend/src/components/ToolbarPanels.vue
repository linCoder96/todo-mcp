<script setup lang="ts">
// 工具栏面板：列设置（列显隐 + 字段管理）/ 筛选 / 排序 / 分组。
// 打开一个收起其它（旧 GUI fieldToolbar 口径）；按钮带计数（「筛选 1」）。
import { computed, reactive, ref } from "vue";
import { encodeFieldValue, fromDatetimeLocal } from "../format";
import {
    BUILTIN_FIELD_KEYS, OPS_BY_TYPE, PRIORITY_CHOICES, STATUS_CHOICES, condNeedsValue, fieldLabel,
    type FilterCond,
} from "../query";
import { fields, hiddenCols, isColHidden, setConds, setGroupBy, setSort, state, toggleCol, toast } from "../state";
import FieldManager from "./FieldManager.vue";
import Popover from "./Popover.vue";

const openPanel = ref<"cols" | "filter" | "sort" | "group" | null>(null);
function togglePanel(name: "cols" | "filter" | "sort" | "group") {
    openPanel.value = openPanel.value === name ? null : name;
}

// ---------- 列显隐 ----------

// 可隐藏列：固定三列（序号/完成/操作）不在此列。
const TOGGLE_COLS = [
    { key: "title", label: "待办事项" },
    { key: "description", label: "备注" },
    { key: "priority", label: "优先级" },
    { key: "due_at", label: "截止时间" },
    { key: "remaining", label: "时间" },
    { key: "created_at", label: "创建时间" },
    { key: "archived_at", label: "归档时间" },
    { key: "completed_at", label: "完成时间" },
];

// ---------- 筛选 ----------

const draft = reactive({ field: "", op: "", value: "" });

const draftFieldType = computed(() => {
    if (!draft.field) return "";
    if ((BUILTIN_FIELD_KEYS as readonly string[]).includes(draft.field)) {
        switch (draft.field) {
            case "priority": return "single_select"; // 语义上是档位选择
            case "status": return "single_select";
            case "due_at": return "date";
            default: return "text";
        }
    }
    return fields.value.find((f) => f.name === draft.field)?.type ?? "";
});

const draftOps = computed(() => OPS_BY_TYPE[draftFieldType.value] ?? []);

const draftChoices = computed<string[]>(() => {
    if (draft.field === "priority") return PRIORITY_CHOICES.map((c) => String(c.value));
    if (draft.field === "status") return STATUS_CHOICES.map((c) => String(c.value));
    return fields.value.find((f) => f.name === draft.field)?.choices ?? [];
});

function condText(cond: FilterCond): string {
    const ops = OPS_BY_TYPE[fieldTypeOf(cond.field)] ?? [];
    const opLabel = ops.find((o) => o.op === cond.op)?.label ?? cond.op;
    const label = fieldLabel(cond.field);
    if (!condNeedsValue(cond.op)) return `${label} ${opLabel}`;
    let valueText = "";
    if (cond.field === "priority") valueText = PRIORITY_LABEL_OF(Number(cond.value));
    else if (cond.field === "status") valueText = Number(cond.value) === 1 ? "已完成" : "进行中";
    else if (typeof cond.value === "string" && /^\d{4}-\d{2}-\d{2}T/.test(cond.value)) valueText = cond.value.slice(0, 16).replace("T", " ");
    else if (Array.isArray(cond.value)) valueText = cond.value.join("、");
    else valueText = String(cond.value ?? "");
    return `${label} ${opLabel} ${valueText}`;
}

const PRIORITY_LABEL_OF = (v: number) => PRIORITY_CHOICES.find((c) => c.value === v)?.label ?? String(v);

function fieldTypeOf(name: string): string {
    if (name === "priority" || name === "status") return "single_select";
    if (name === "due_at") return "date";
    if ((BUILTIN_FIELD_KEYS as readonly string[]).includes(name)) return "text";
    return fields.value.find((f) => f.name === name)?.type ?? "";
}

function onDraftFieldChange() {
    const ops = OPS_BY_TYPE[draftFieldType.value] ?? [];
    draft.op = ops[0]?.op ?? "";
    draft.value = "";
}

function addCond() {
    if (!draft.field || !draft.op) {
        toast("先选择筛选字段", "error");
        return;
    }
    if (state.conds.length >= 10) {
        toast("筛选条件不能超过 10 条", "error");
        return;
    }
    let value: unknown;
    if (condNeedsValue(draft.op)) {
        const type = draftFieldType.value;
        try {
            if (type === "single_select") {
                value = draft.field === "priority" || draft.field === "status" ? Number(draft.value) : draft.value;
                if (draft.value === "") throw new Error("选一个值");
            } else if (type === "number") {
                value = encodeFieldValue({ id: "", name: "", type: "number", display: "plain", position: 0 }, draft.value);
            } else if (type === "date") {
                const ms = fromDatetimeLocal(draft.value);
                if (ms === null) throw new Error("选一个日期时间");
                value = new Date(ms).toISOString();
            } else if (type === "multi_select") {
                value = draft.value; // has 单选项
                if (draft.value === "") throw new Error("选一个选项");
            } else {
                value = draft.value;
                if (draft.value === "") throw new Error("输入一个值");
            }
        } catch (err) {
            toast(err instanceof Error ? err.message : String(err), "error");
            return;
        }
    }
    const next = [...state.conds, { field: draft.field, op: draft.op, ...(condNeedsValue(draft.op) ? { value } : {}) }];
    setConds(next);
    draft.field = "";
    draft.op = "";
    draft.value = "";
}

function removeCond(index: number) {
    const next = state.conds.slice();
    next.splice(index, 1);
    setConds(next);
}

// ---------- 排序 / 分组 ----------

// sortKeys/groupKeys：无 + 内置池 + 自定义字段（分组排除 multi_select，groupKeys 口径）。
const sortKeys = computed(() => ["", ...BUILTIN_FIELD_KEYS, ...fields.value.map((f) => f.name)]);
const groupKeys = computed(() => ["", ...BUILTIN_FIELD_KEYS, ...fields.value.filter((f) => f.type !== "multi_select").map((f) => f.name)]);

function chooseSort(key: string) {
    setSort(key, false);
}

function toggleSortDir() {
    if (!state.sortField) return;
    setSort(state.sortField, !state.sortDesc);
}
</script>

<template>
    <div class="panels">
        <!-- 列设置 -->
        <Popover :open="openPanel === 'cols'" @close="openPanel = null">
            <template #trigger>
                <button class="small ghost" @click="togglePanel('cols')">列设置</button>
            </template>
            <div class="panel-body">
                <p class="panel-title">显示列</p>
                <label v-for="col in TOGGLE_COLS" :key="col.key" class="check-row">
                    <input type="checkbox" :checked="!isColHidden(col.key)" @change="toggleCol(col.key, ($event.target as HTMLInputElement).checked)" />
                    {{ col.label }}
                </label>
                <label v-for="f in fields" :key="f.id" class="check-row">
                    <input type="checkbox" :checked="!hiddenCols.has(f.name)" @change="toggleCol(f.name, ($event.target as HTMLInputElement).checked)" />
                    {{ f.name }}
                </label>
                <FieldManager />
            </div>
        </Popover>

        <!-- 筛选 -->
        <Popover :open="openPanel === 'filter'" @close="openPanel = null">
            <template #trigger>
                <button class="small ghost" @click="togglePanel('filter')">筛选{{ state.conds.length > 0 ? ` ${state.conds.length}` : "" }}</button>
            </template>
            <div class="panel-body">
                <p class="panel-title">生效条件（同时满足）</p>
                <div v-if="state.conds.length === 0" class="muted small-text">还没有筛选条件</div>
                <div v-for="(cond, i) in state.conds" :key="i" class="cond-row">
                    <span class="cond-text">{{ condText(cond) }}</span>
                    <button class="small ghost" title="移除该条件" @click="removeCond(i)">✕</button>
                </div>
                <p class="panel-title">添加条件</p>
                <div class="draft-row">
                    <select v-model="draft.field" class="grow" @change="onDraftFieldChange">
                        <option value="" disabled>选字段</option>
                        <option v-for="k in BUILTIN_FIELD_KEYS" :key="k" :value="k">{{ fieldLabel(k) }}</option>
                        <option v-for="f in fields" :key="f.id" :value="f.name">{{ f.name }}</option>
                    </select>
                    <select v-model="draft.op" class="grow" :disabled="!draft.field">
                        <option v-for="o in draftOps" :key="o.op" :value="o.op">{{ o.label }}</option>
                    </select>
                </div>
                <div v-if="draft.field && condNeedsValue(draft.op)" class="draft-row">
                    <select v-if="draftFieldType === 'single_select' || draftFieldType === 'multi_select'" v-model="draft.value" class="grow">
                        <option value="" disabled>选值</option>
                        <option v-for="c in draftChoices" :key="c" :value="c">
                            {{ draft.field === "priority" ? PRIORITY_LABEL_OF(Number(c)) : draft.field === "status" ? (Number(c) === 1 ? "已完成" : "进行中") : c }}
                        </option>
                    </select>
                    <input v-else-if="draftFieldType === 'date'" v-model="draft.value" type="datetime-local" class="grow" />
                    <input v-else v-model="draft.value" type="text" class="grow" :placeholder="draftFieldType === 'number' ? '数字' : '内容'" />
                </div>
                <div class="draft-row">
                    <button class="small" :disabled="!draft.field" @click="addCond">添加条件</button>
                    <button v-if="state.conds.length > 0" class="small ghost" @click="setConds([])">清空全部</button>
                </div>
            </div>
        </Popover>

        <!-- 排序 -->
        <Popover :open="openPanel === 'sort'" @close="openPanel = null">
            <template #trigger>
                <button class="small ghost" @click="togglePanel('sort')">排序{{ state.sortField ? (state.sortDesc ? " ↓" : " ↑") : "" }}</button>
            </template>
            <div class="panel-body">
                <p class="panel-title">按字段排序</p>
                <div class="choice-grid">
                    <button
                        v-for="k in sortKeys"
                        :key="k || 'none'"
                        class="small choice"
                        :class="{ active: state.sortField === k }"
                        @click="chooseSort(k)"
                    >
                        {{ k === "" ? "默认排序" : fieldLabel(k) }}
                    </button>
                </div>
                <div v-if="state.sortField" class="draft-row">
                    <button class="small" @click="toggleSortDir">{{ state.sortDesc ? "当前降序 → 切升序" : "当前升序 → 切降序" }}</button>
                    <button class="small ghost" @click="chooseSort('')">清除排序</button>
                </div>
            </div>
        </Popover>

        <!-- 分组 -->
        <Popover :open="openPanel === 'group'" @close="openPanel = null">
            <template #trigger>
                <button class="small ghost" @click="togglePanel('group')">分组{{ state.groupBy ? `：${fieldLabel(state.groupBy)}` : "" }}</button>
            </template>
            <div class="panel-body">
                <p class="panel-title">按字段分组</p>
                <div class="choice-grid">
                    <button
                        v-for="k in groupKeys"
                        :key="k || 'none'"
                        class="small choice"
                        :class="{ active: state.groupBy === k }"
                        @click="setGroupBy(k)"
                    >
                        {{ k === "" ? "平铺" : fieldLabel(k) }}
                    </button>
                </div>
            </div>
        </Popover>
    </div>
</template>

<style scoped>
.panels { display: flex; gap: 4px; }
.panel-body { display: flex; flex-direction: column; gap: 6px; }
.panel-title { margin: 2px 0; color: var(--muted); font-size: 12px; font-weight: 600; }
.small-text { font-size: 12px; }
.muted { color: var(--muted); }
.check-row { display: flex; align-items: center; gap: 8px; padding: 3px 2px; cursor: pointer; }
.cond-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 3px 0; }
.cond-text { font-size: 12px; }
.draft-row { display: flex; gap: 6px; align-items: center; }
.draft-row .grow { flex: 1; min-width: 0; }
.choice-grid { display: flex; flex-wrap: wrap; gap: 4px; }
.choice.active { background: var(--primary); color: var(--primary-text); border-color: var(--primary); }
</style>
