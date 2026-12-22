<script setup lang="ts">
// 工具栏面板：列设置（列显隐 + 字段管理）/ 筛选 / 排序 / 分组。
// 打开一个收起其它（旧 GUI fieldToolbar 口径）；按钮带计数（「筛选 1」）。
import { computed, reactive, ref } from "vue";
import { encodeFieldValue, fromDatetimeLocal } from "../format";
import {
    BUILTIN_FIELD_KEYS, OPS_BY_TYPE, PRIORITY_CHOICES, STATUS_CHOICES, condNeedsValue, fieldLabel,
    type FilterCond,
} from "../query";
import { colOrder, moveKey, setColOrder, sortByColOrder } from "../colorder";
import { fields, isColHidden, setConds, setGroupBy, setSort, state, toggleCol, toast } from "../state";
import FieldManager from "./FieldManager.vue";
import Popover from "./Popover.vue";

const openPanel = ref<"cols" | "filter" | "sort" | "group" | null>(null);
function togglePanel(name: "cols" | "filter" | "sort" | "group") {
    openPanel.value = openPanel.value === name ? null : name;
}

// ---------- 列显隐 + 显示顺序 ----------

// 可隐藏列：固定三列（序号/完成/操作）不在此列。
const TOGGLE_COLS = [
    { key: "title", label: "待办事项" },
    { key: "description", label: fieldLabel("description") },
    { key: "priority", label: "优先级" },
    { key: "due_at", label: "截止时间" },
    { key: "created_at", label: "创建时间" },
    { key: "archived_at", label: "归档时间（仅「已归档」页签显示）" },
    { key: "completed_at", label: "完成时间（仅「已完成」页签显示）" },
];

// 列设置列表：内置列 + 自定义字段，每行一列；展示顺序跟随持久化的 colOrder
// （新字段未记录时按稳定排序落在末尾）。
const colRows = computed(() =>
    sortByColOrder(
        [...TOGGLE_COLS.map((c) => ({ key: c.key, label: c.label })), ...fields.value.map((f) => ({ key: f.name, label: f.name }))],
        colOrder.value,
        (c) => c.key,
    ),
);

// 拖拽排序（HTML5 DnD，仅手柄可拖）：dragover 到目标行即实时换位并落盘，
// dragend 收尾。拖拽中的行加 .dragging 半透明提示。
// dragColKey 全程固定为被拖项：换位后 DOM 重排、光标落在被拖行上，顶部
// dragKey===overKey 守卫直接跳过；若改成跟随悬停目标，两次相邻 dragover
// 会来回翻转（振荡，见 colorder.moveKey 注释）。
const dragColKey = ref<string | null>(null);

function onColDragStart(key: string) {
    dragColKey.value = key;
}

function onColDragOver(overKey: string) {
    const dragKey = dragColKey.value;
    if (!dragKey || dragKey === overKey) return;
    setColOrder(moveKey(colRows.value.map((c) => c.key), dragKey, overKey));
}

function onColDragEnd() {
    dragColKey.value = null;
}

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
    else if (cond.field === "status") valueText = STATUS_LABEL_OF(Number(cond.value));
    else if (typeof cond.value === "string" && /^\d{4}-\d{2}-\d{2}T/.test(cond.value)) valueText = cond.value.slice(0, 16).replace("T", " ");
    else if (Array.isArray(cond.value)) valueText = cond.value.join("、");
    else valueText = String(cond.value ?? "");
    return `${label} ${opLabel} ${valueText}`;
}

const PRIORITY_LABEL_OF = (v: number) => PRIORITY_CHOICES.find((c) => c.value === v)?.label ?? String(v);
const STATUS_LABEL_OF = (v: number) => STATUS_CHOICES.find((c) => c.value === v)?.label ?? String(v);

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
                <button class="panel-btn" :class="{ open: openPanel === 'cols' }" @click="togglePanel('cols')">列设置</button>
            </template>
            <div class="panel-body">
                <p class="panel-title">显示列（拖动手柄调整顺序）</p>
                <div class="col-list">
                    <div
                        v-for="col in colRows"
                        :key="col.key"
                        class="col-row"
                        :class="{ dragging: dragColKey === col.key }"
                        @dragover.prevent="onColDragOver(col.key)"
                        @drop.prevent="onColDragEnd"
                    >
                        <span class="drag-handle" draggable="true" title="拖拽调整顺序" @dragstart="onColDragStart(col.key)" @dragend="onColDragEnd">⠿</span>
                        <label class="check-row">
                            <input type="checkbox" :checked="!isColHidden(col.key)" @change="toggleCol(col.key, ($event.target as HTMLInputElement).checked)" />
                            {{ col.label }}
                        </label>
                    </div>
                </div>
                <FieldManager />
            </div>
        </Popover>

        <!-- 筛选 -->
        <Popover :open="openPanel === 'filter'" @close="openPanel = null">
            <template #trigger>
                <button class="panel-btn" :class="{ open: openPanel === 'filter' }" @click="togglePanel('filter')">
                    筛选
                    <span v-if="state.conds.length > 0" class="count">{{ state.conds.length }}</span>
                </button>
            </template>
            <div class="panel-body">
                <p class="panel-title">生效条件（同时满足）</p>
                <div v-if="state.conds.length === 0" class="muted small-text">还没有筛选条件</div>
                <div v-else class="cond-list">
                    <div v-for="(cond, i) in state.conds" :key="i" class="cond-row">
                        <span class="cond-text">{{ condText(cond) }}</span>
                        <button class="cond-x" title="移除该条件" :aria-label="`移除条件 ${condText(cond)}`" @click="removeCond(i)">✕</button>
                    </div>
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
                            {{ draft.field === "priority" ? PRIORITY_LABEL_OF(Number(c)) : draft.field === "status" ? STATUS_LABEL_OF(Number(c)) : c }}
                        </option>
                    </select>
                    <input v-else-if="draftFieldType === 'date'" v-model="draft.value" type="datetime-local" class="grow" />
                    <input v-else v-model="draft.value" type="text" class="grow" :placeholder="draftFieldType === 'number' ? '数字' : '内容'" />
                </div>
                <div class="draft-row">
                    <button class="panel-btn" :disabled="!draft.field" @click="addCond">添加条件</button>
                    <button v-if="state.conds.length > 0" class="panel-btn" @click="setConds([])">清空全部</button>
                </div>
            </div>
        </Popover>

        <!-- 排序 -->
        <Popover :open="openPanel === 'sort'" @close="openPanel = null">
            <template #trigger>
                <button class="panel-btn" :class="{ open: openPanel === 'sort' }" @click="togglePanel('sort')">
                    排序
                    <span v-if="state.sortField" class="dir">{{ state.sortDesc ? "↓" : "↑" }}</span>
                </button>
            </template>
            <div class="panel-body">
                <p class="panel-title">按字段排序</p>
                <div class="choice-grid">
                    <button
                        v-for="k in sortKeys"
                        :key="k || 'none'"
                        class="choice"
                        :class="{ active: state.sortField === k, none: k === '' }"
                        @click="chooseSort(k)"
                    >
                        {{ k === "" ? "默认排序" : fieldLabel(k) }}
                    </button>
                </div>
                <div v-if="state.sortField" class="draft-row">
                    <button class="panel-btn" @click="toggleSortDir">{{ state.sortDesc ? "当前降序 → 切升序" : "当前升序 → 切降序" }}</button>
                    <button class="panel-btn" @click="chooseSort('')">清除排序</button>
                </div>
            </div>
        </Popover>

        <!-- 分组 -->
        <Popover :open="openPanel === 'group'" @close="openPanel = null">
            <template #trigger>
                <button class="panel-btn" :class="{ open: openPanel === 'group' }" @click="togglePanel('group')">
                    分组
                    <span v-if="state.groupBy" class="dir">{{ fieldLabel(state.groupBy) }}</span>
                </button>
            </template>
            <div class="panel-body">
                <p class="panel-title">按字段分组</p>
                <div class="choice-grid">
                    <button
                        v-for="k in groupKeys"
                        :key="k || 'none'"
                        class="choice"
                        :class="{ active: state.groupBy === k, none: k === '' }"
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
/* 工具栏：触发按钮统一玻璃胶囊，带计数徽标；面板内元素精致化 */
.panels { display: flex; gap: 6px; align-items: center; }

.panel-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 30px;
    padding: 0 12px;
    border: 1px solid var(--border);
    border-radius: 999px;
    background: color-mix(in srgb, var(--card) 78%, transparent);
    backdrop-filter: var(--blur);
    color: var(--text);
    font-size: 12.5px;
    cursor: pointer;
    transition: border-color 130ms ease, background 130ms ease, color 130ms ease, box-shadow 130ms ease;
}
.panel-btn:hover { border-color: var(--border-strong); background: var(--hover); }
.panel-btn:active { transform: scale(0.97); }
.panel-btn.open {
    border-color: var(--primary);
    color: var(--primary);
    background: var(--primary-soft);
    box-shadow: 0 0 0 3px var(--primary-soft);
}
.panel-btn .count {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 17px;
    height: 17px;
    padding: 0 5px;
    border-radius: 999px;
    background: var(--primary);
    color: var(--primary-text);
    font-size: 10.5px;
    font-weight: 700;
    line-height: 1;
}
.panel-btn.open .count { background: var(--primary); color: var(--primary-text); }
.panel-btn .dir { color: var(--primary); font-weight: 700; }

.panel-body { display: flex; flex-direction: column; gap: 8px; }
.panel-title {
    margin: 2px 0 0;
    color: var(--faint);
    font-size: 11px;
    font-weight: 700;
    letter-spacing: 0.04em;
    text-transform: none;
}
.small-text { font-size: 12px; }
.muted { color: var(--muted); }

/* 列显隐：单列列表，每行一列 + 拖拽手柄排序（顺序持久化到 colOrder） */
.col-list { display: flex; flex-direction: column; gap: 2px; }
.col-row {
    display: flex;
    align-items: center;
    gap: 2px;
    border-radius: 6px;
    transition: background 100ms ease;
}
.col-row:hover { background: var(--hover); }
.col-row.dragging { opacity: 0.45; }
.drag-handle {
    flex: none;
    padding: 5px 7px;
    border-radius: 6px;
    color: var(--faint);
    font-size: 12px;
    line-height: 1;
    cursor: grab;
    user-select: none;
}
.drag-handle:hover { color: var(--muted); }
.check-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: 1;
    min-width: 0;
    padding: 5px 8px 5px 2px;
    border-radius: 6px;
    cursor: pointer;
    font-size: 12.5px;
    transition: background 100ms ease;
}
.check-row input[type="checkbox"] { accent-color: var(--primary); width: 14px; height: 14px; }

/* 筛选条件行 */
.cond-list { display: flex; flex-direction: column; gap: 4px; }
.cond-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 5px 10px;
    border-radius: 8px;
    background: var(--hover);
    transition: background 100ms ease;
}
.cond-row:hover { background: color-mix(in srgb, var(--border) 55%, transparent); }
.cond-text { font-size: 12.5px; }
.cond-x {
    border: none;
    background: transparent;
    color: var(--muted);
    cursor: pointer;
    font-size: 14px;
    line-height: 1;
    padding: 0 2px;
    border-radius: 4px;
}
.cond-x:hover { color: var(--danger); background: var(--danger-bg); }

/* 草稿行 */
.draft-row { display: flex; gap: 6px; align-items: center; }
.draft-row .grow { flex: 1; min-width: 0; }
.draft-row select, .draft-row input { font-size: 12.5px; padding: 5px 8px; }

/* 排序/分组选项网格 */
.choice-grid { display: grid; grid-template-columns: repeat(2, 1fr); gap: 6px; }
.choice {
    padding: 6px 10px;
    border-radius: 8px;
    border: 1px solid var(--border);
    background: var(--card);
    color: var(--text);
    font-size: 12.5px;
    text-align: left;
    cursor: pointer;
    transition: border-color 120ms ease, background 120ms ease, color 120ms ease;
}
.choice:hover { border-color: var(--border-strong); background: var(--hover); }
.choice.active {
    background: var(--primary-soft);
    color: var(--primary);
    border-color: var(--primary);
    font-weight: 600;
}
.choice.none { grid-column: 1 / -1; }

@media (prefers-reduced-motion: reduce) {
    .panel-btn { transition: none; }
    .panel-btn:active { transform: none; }
}
</style>
