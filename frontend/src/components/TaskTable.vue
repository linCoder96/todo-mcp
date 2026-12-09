<script setup lang="ts">
// 任务清单表格（M1 主体）：列模型 = 序号 + 完成 + 待办事项 + 备注 + 自定义字段列
// + 优先级 + 截止时间 + 时间 + 创建/归档/完成时间 + 操作（gridCols 口径）。
// 行内编辑、两连击删除、分组头、逾期着色、多选（含 Shift 连选）全在此组件。
import { computed, ref } from "vue";
import type { Field, Task } from "../format";
import { decodeFieldValue, dueFlags, encodeFieldValue, fieldValueLabel, fmtDateTime, PRIORITY_LABELS, remainingLabel } from "../format";
import { fields, flatTasks, isColHidden, removeTask, result, selectAll, selectRange, selection, setFieldValue, state, toggleDone, toggleSelect, toggleSort, archiveTask } from "../state";
import { openDetail } from "../detail";

// ---------- 列模型 ----------

interface Col {
    key: string;
    label: string;
    width: number;
    custom?: Field;
    align?: "left" | "center" | "right";
}

const WIDTHS: Record<string, number> = {
    index: 64, done: 52, title: 200, description: 120, priority: 76,
    due_at: 130, remaining: 84, created_at: 130, archived_at: 130, completed_at: 130, action: 150,
};

const cols = computed<Col[]>(() => {
    const list: Col[] = [
        { key: "index", label: "序号", width: WIDTHS.index, align: "center" },
        { key: "done", label: "✓", width: WIDTHS.done, align: "center" },
        { key: "title", label: "待办事项", width: WIDTHS.title },
    ];
    if (!isColHidden("description")) list.push({ key: "description", label: "备注", width: WIDTHS.description });
    for (const f of fields.value) {
        if (!isColHidden(f.name)) list.push({ key: f.name, label: f.name, width: 128, custom: f });
    }
    if (!isColHidden("priority")) list.push({ key: "priority", label: "优先级", width: WIDTHS.priority });
    if (!isColHidden("due_at")) list.push({ key: "due_at", label: "截止时间", width: WIDTHS.due_at });
    if (!isColHidden("remaining")) list.push({ key: "remaining", label: "时间", width: WIDTHS.remaining });
    if (!isColHidden("created_at")) list.push({ key: "created_at", label: "创建时间", width: WIDTHS.created_at });
    if (!isColHidden("archived_at") || state.tab === "归档") list.push({ key: "archived_at", label: "归档时间", width: WIDTHS.archived_at });
    if (!isColHidden("completed_at")) list.push({ key: "completed_at", label: "完成时间", width: WIDTHS.completed_at });
    list.push({ key: "action", label: "操作", width: WIDTHS.action });
    return list;
});

// 可排序键（内置池 + 自定义字段名）；done/index/remaining/action 不可排。
function sortable(key: string): boolean {
    if (["index", "done", "remaining", "action"].includes(key)) return false;
    return true; // title/description/priority/due_at/created_at/completed_at/archived_at + 自定义字段名
}

const colTotalWidth = computed(() => cols.value.reduce((sum, c) => sum + c.width, 0));

// ---------- 行数据 ----------

const groups = computed(() => result.value.Groups ?? []);
const hasGroups = computed(() => groups.value.length > 0);

interface Row {
    task: Task;
    index: number;
    overdue: boolean;
    dueToday: boolean;
}

function taskRow(task: Task, index: number): Row {
    const flags = dueFlags(task);
    return { task, index: index + 1, overdue: flags.overdue, dueToday: flags.dueToday };
}

const rows = computed<Row[]>(() => flatTasks().map((t, i) => taskRow(t, i)));

// 分组模式：[组头, 行…] 交错序列，供模板 v-for。
const groupedRows = computed(() => {
    return groups.value.map((g) => ({
        label: g.Label,
        count: g.Tasks.length,
        rows: g.Tasks.map((t, i) => taskRow(t, i)),
    }));
});

// ---------- 选择 ----------

const allSelected = computed(() => rows.value.length > 0 && rows.value.every((r) => selection.value.has(r.task.ID)));
const someSelected = computed(() => rows.value.some((r) => selection.value.has(r.task.ID)));

let anchorId: string | null = null;

function onRowCheck(task: Task, checked: boolean, shift: boolean) {
    if (shift && anchorId) {
        selectRange(anchorId, task.ID);
    } else {
        toggleSelect(task.ID, checked);
        anchorId = task.ID;
    }
}

function onHeaderCheck(checked: boolean) {
    selectAll(checked);
}

// ---------- 行内编辑（自定义字段） ----------

const editing = ref<{ taskId: string; fieldName: string; text: string } | null>(null);

function fieldOf(name: string): Field | undefined {
    return fields.value.find((f) => f.name === name);
}

function beginEdit(task: Task, field: Field) {
    editing.value = { taskId: task.ID, fieldName: field.name, text: decodeFieldValue(field, task.Values?.[field.name]) };
}

function cancelEdit() {
    editing.value = null;
}

async function commitEdit() {
    const edit = editing.value;
    if (!edit) return;
    const field = fieldOf(edit.fieldName);
    const task = rows.value.find((r) => r.task.ID === edit.taskId)?.task;
    if (!field || !task) {
        cancelEdit();
        return;
    }
    let value: unknown;
    try {
        // 清空文本 = 删除该字段值（显式 null，协议三态）。
        value = edit.text.trim() === "" ? null : encodeFieldValue(field, edit.text);
    } catch {
        // 值不合法：保留编辑态，原因已 toast。
        return;
    }
    const ok = await setFieldValue(task.ID, field.name, value);
    if (ok) editing.value = null;
}

function editorPlaceholder(field: Field): string {
    switch (field.type) {
        case "number": return "数字";
        case "multi_select": return "选项1,选项2";
        case "date": return "yyyy-MM-dd HH:mm";
        case "single_select": return "选择或输入";
        default: return "输入内容";
    }
}

function onEditKeydown(e: KeyboardEvent) {
    if (e.key === "Enter") {
        e.preventDefault();
        void commitEdit();
    } else if (e.key === "Escape") {
        cancelEdit();
    }
}

// ---------- 删除（两连击确认，同旧 GUI confirmID 口径） ----------

const confirmId = ref("");

async function clickDelete(id: string) {
    if (confirmId.value !== id) {
        confirmId.value = id;
        // 3 秒不点第二下则复位
        setTimeout(() => {
            if (confirmId.value === id) confirmId.value = "";
        }, 3000);
        return;
    }
    confirmId.value = "";
    await removeTask(id);
}

// ---------- 空态 ----------

const emptyText = computed(() => {
    if (state.search.trim() !== "") return "没有匹配当前搜索的任务；换个关键词，或清空搜索框";
    switch (state.tab) {
        case "进行中": return "没有进行中的任务；新建一条，或切回「全部」查看已完成项";
        case "已完成": return "还没有完成任何任务；勾选一条任务后它会出现在这里";
        case "归档": return "还没有归档任务；在「已完成」里点「归档」，任务会移到这里";
        default: return "在上方输入标题，回车即可新建第一条任务";
    }
});

function priorityClass(priority: number): string {
    return ["", "low", "mid", "high"][priority] ?? "";
}

function dueCellClass(row: Row): string {
    if (row.overdue) return "danger-text";
    if (row.dueToday) return "primary-text";
    return "muted";
}
</script>

<template>
    <div class="table-wrap">
        <div v-if="rows.length === 0" class="empty">
            <p class="empty-title">暂无任务</p>
            <p class="empty-hint">{{ emptyText }}</p>
        </div>

        <table v-else class="grid" :style="{ minWidth: colTotalWidth + 'px' }">
            <thead>
                <tr>
                    <th v-for="col in cols" :key="col.key" :style="{ width: col.width + 'px', minWidth: col.width + 'px' }" :class="col.align === 'center' ? 'ta-center' : ''">
                        <template v-if="col.key === 'index'">
                            <input
                                type="checkbox"
                                title="全选"
                                :checked="allSelected"
                                :indeterminate="someSelected && !allSelected"
                                @change="onHeaderCheck(($event.target as HTMLInputElement).checked)"
                            />
                        </template>
                        <template v-else-if="sortable(col.key)">
                            <button class="th-sort" :class="{ sorted: state.sortField === col.key }" :title="`按 ${col.label} 排序`" @click="toggleSort(col.key)">
                                {{ col.label }}
                                <span v-if="state.sortField === col.key" class="arrow">{{ state.sortDesc ? "↓" : "↑" }}</span>
                            </button>
                        </template>
                        <template v-else>{{ col.label }}</template>
                    </th>
                </tr>
            </thead>
            <tbody v-if="!hasGroups">
                <tr v-for="row in rows" :key="row.task.ID" :class="{ 'row-done': row.task.Status === 1, 'row-overdue': row.overdue, 'row-selected': selection.has(row.task.ID) }">
                    <template v-for="col in cols" :key="col.key">
                        <!-- 序号 + 复选框 -->
                        <td v-if="col.key === 'index'" class="ta-center">
                            <input
                                type="checkbox"
                                :aria-label="`选择 ${row.task.Title}`"
                                :checked="selection.has(row.task.ID)"
                                @change="onRowCheck(row.task, ($event.target as HTMLInputElement).checked, ($event as Event & { shiftKey: boolean }).shiftKey)"
                            />
                            <span class="rownum">{{ row.index }}</span>
                        </td>
                        <!-- 完成圆钮 -->
                        <td v-else-if="col.key === 'done'" class="ta-center">
                            <input
                                type="checkbox"
                                class="done-check"
                                :aria-label="row.task.Status === 1 ? `重开 ${row.task.Title}` : `完成 ${row.task.Title}`"
                                :checked="row.task.Status === 1"
                                @change="toggleDone(row.task.ID, ($event.target as HTMLInputElement).checked)"
                            />
                        </td>
                        <!-- 标题 + 徽标 -->
                        <td v-else-if="col.key === 'title'" class="title-cell">
                            <button class="title-text title-link" title="查看详情（动态与附件）" @click="openDetail(row.task)">{{ row.task.Title }}</button>
                            <span v-if="row.task.CommentCount > 0" class="badge" title="任务动态条数">评{{ row.task.CommentCount }}</span>
                            <span v-if="row.task.Images && row.task.Images.length > 0" class="badge" title="图片附件">图{{ row.task.Images.length }}</span>
                            <span v-if="row.task.Files && row.task.Files.length > 0" class="badge" title="文件附件">文{{ row.task.Files.length }}</span>
                        </td>
                        <!-- 备注 -->
                        <td v-else-if="col.key === 'description'" class="muted desc" :title="row.task.Description ?? ''">{{ row.task.Description ?? "" }}</td>
                        <!-- 自定义字段（可行内编辑） -->
                        <td v-else-if="col.custom" class="custom-cell" @click="beginEdit(row.task, col.custom)">
                            <input
                                v-if="editing && editing.taskId === row.task.ID && editing.fieldName === col.custom.name"
                                v-model="editing.text"
                                class="cell-editor"
                                :type="col.custom.type === 'date' ? 'datetime-local' : 'text'"
                                :list="col.custom.type === 'single_select' ? `dl-${col.custom.id}` : undefined"
                                :placeholder="editorPlaceholder(col.custom)"
                                @keydown="onEditKeydown"
                                @blur="commitEdit"
                                @click.stop
                            />
                            <span v-else-if="fieldValueLabel(col.custom, row.task.Values?.[col.custom.name]) !== ''" class="muted">
                                {{ fieldValueLabel(col.custom, row.task.Values?.[col.custom.name]) }}
                            </span>
                            <span v-else class="placeholder">—</span>
                            <datalist v-if="col.custom.type === 'single_select'" :id="`dl-${col.custom.id}`">
                                <option v-for="c in col.custom.choices" :key="c" :value="c" />
                            </datalist>
                        </td>
                        <!-- 优先级 -->
                        <td v-else-if="col.key === 'priority'">
                            <span v-if="row.task.Priority > 0" class="pill" :class="priorityClass(row.task.Priority)">{{ PRIORITY_LABELS[row.task.Priority] }}</span>
                            <span v-else class="placeholder">—</span>
                        </td>
                        <!-- 截止时间 -->
                        <td v-else-if="col.key === 'due_at'" :class="dueCellClass(row)">
                            {{ row.task.DueAt ? fmtDateTime(row.task.DueAt) : "—" }}
                        </td>
                        <!-- 时间（逾期/今天） -->
                        <td v-else-if="col.key === 'remaining'" :class="dueCellClass(row)">
                            {{ remainingLabel(row.task) }}
                        </td>
                        <!-- 创建/归档/完成时间 -->
                        <td v-else-if="col.key === 'created_at'" class="muted">{{ fmtDateTime(row.task.CreatedAt) }}</td>
                        <td v-else-if="col.key === 'archived_at'" class="muted">{{ row.task.ArchivedAt ? fmtDateTime(row.task.ArchivedAt) : "—" }}</td>
                        <td v-else-if="col.key === 'completed_at'" class="muted">{{ row.task.CompletedAt ? fmtDateTime(row.task.CompletedAt) : "—" }}</td>
                        <!-- 操作 -->
                        <td v-else-if="col.key === 'action'" class="action-cell">
                            <button v-if="row.task.Status === 1 && row.task.ArchivedAt === null" class="small ghost" @click="archiveTask(row.task.ID, true)">归档</button>
                            <button v-if="row.task.ArchivedAt !== null" class="small ghost" @click="archiveTask(row.task.ID, false)">取消归档</button>
                            <button class="small danger-text" @click="clickDelete(row.task.ID)">{{ confirmId === row.task.ID ? "确认删除？" : "删除" }}</button>
                        </td>
                    </template>
                </tr>
            </tbody>
            <tbody v-for="group in groupedRows" v-else :key="group.label">
                <tr class="group-head">
                    <td :colspan="cols.length">{{ group.label }} · {{ group.count }} 条</td>
                </tr>
                <tr v-for="row in group.rows" :key="row.task.ID" :class="{ 'row-done': row.task.Status === 1, 'row-overdue': row.overdue, 'row-selected': selection.has(row.task.ID) }">
                    <template v-for="col in cols" :key="col.key">
                        <td v-if="col.key === 'index'" class="ta-center">
                            <input
                                type="checkbox"
                                :aria-label="`选择 ${row.task.Title}`"
                                :checked="selection.has(row.task.ID)"
                                @change="onRowCheck(row.task, ($event.target as HTMLInputElement).checked, ($event as Event & { shiftKey: boolean }).shiftKey)"
                            />
                            <span class="rownum">{{ row.index }}</span>
                        </td>
                        <td v-else-if="col.key === 'done'" class="ta-center">
                            <input type="checkbox" :aria-label="`完成 ${row.task.Title}`" :checked="row.task.Status === 1" @change="toggleDone(row.task.ID, ($event.target as HTMLInputElement).checked)" />
                        </td>
                        <td v-else-if="col.key === 'title'" class="title-cell">
                            <span class="title-text">{{ row.task.Title }}</span>
                            <span v-if="row.task.CommentCount > 0" class="badge">评{{ row.task.CommentCount }}</span>
                        </td>
                        <td v-else-if="col.key === 'description'" class="muted desc" :title="row.task.Description ?? ''">{{ row.task.Description ?? "" }}</td>
                        <td v-else-if="col.custom" class="custom-cell" @click="beginEdit(row.task, col.custom)">
                            <input
                                v-if="editing && editing.taskId === row.task.ID && editing.fieldName === col.custom.name"
                                v-model="editing.text"
                                class="cell-editor"
                                :type="col.custom.type === 'date' ? 'datetime-local' : 'text'"
                                :list="col.custom.type === 'single_select' ? `dl-${col.custom.id}` : undefined"
                                :placeholder="editorPlaceholder(col.custom)"
                                @keydown="onEditKeydown"
                                @blur="commitEdit"
                                @click.stop
                            />
                            <span v-else-if="fieldValueLabel(col.custom, row.task.Values?.[col.custom.name]) !== ''" class="muted">{{ fieldValueLabel(col.custom, row.task.Values?.[col.custom.name]) }}</span>
                            <span v-else class="placeholder">—</span>
                        </td>
                        <td v-else-if="col.key === 'priority'">
                            <span v-if="row.task.Priority > 0" class="pill" :class="priorityClass(row.task.Priority)">{{ PRIORITY_LABELS[row.task.Priority] }}</span>
                            <span v-else class="placeholder">—</span>
                        </td>
                        <td v-else-if="col.key === 'due_at'" :class="dueCellClass(row)">{{ row.task.DueAt ? fmtDateTime(row.task.DueAt) : "—" }}</td>
                        <td v-else-if="col.key === 'remaining'" :class="dueCellClass(row)">{{ remainingLabel(row.task) }}</td>
                        <td v-else-if="col.key === 'created_at'" class="muted">{{ fmtDateTime(row.task.CreatedAt) }}</td>
                        <td v-else-if="col.key === 'archived_at'" class="muted">{{ row.task.ArchivedAt ? fmtDateTime(row.task.ArchivedAt) : "—" }}</td>
                        <td v-else-if="col.key === 'completed_at'" class="muted">{{ row.task.CompletedAt ? fmtDateTime(row.task.CompletedAt) : "—" }}</td>
                        <td v-else-if="col.key === 'action'" class="action-cell">
                            <button v-if="row.task.Status === 1 && row.task.ArchivedAt === null" class="small ghost" @click="archiveTask(row.task.ID, true)">归档</button>
                            <button v-if="row.task.ArchivedAt !== null" class="small ghost" @click="archiveTask(row.task.ID, false)">取消归档</button>
                            <button class="small danger-text" @click="clickDelete(row.task.ID)">{{ confirmId === row.task.ID ? "确认删除？" : "删除" }}</button>
                        </td>
                    </template>
                </tr>
            </tbody>
        </table>
    </div>
</template>

<style scoped>
.table-wrap {
    flex: 1;
    overflow: auto;
    margin: 8px 16px 0;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--card);
}
.grid { border-collapse: collapse; width: 100%; }
thead th {
    position: sticky;
    top: 0;
    z-index: 2;
    background: var(--card);
    border-bottom: 1px solid var(--border);
    text-align: left;
    color: var(--muted);
    font-weight: 600;
    font-size: 12px;
    padding: 6px 10px;
    white-space: nowrap;
}
th.ta-center { text-align: center; }
.th-sort {
    border: none;
    background: transparent;
    color: inherit;
    font: inherit;
    font-weight: 600;
    padding: 0;
    cursor: pointer;
}
.th-sort:hover { color: var(--text); }
.th-sort .arrow { color: var(--primary); }
tbody td {
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    max-width: 320px;
}
tbody tr:hover td { background: var(--hover); }
.row-selected td { background: var(--selection) !important; }
.row-done .title-text { color: var(--muted); text-decoration: line-through; }
.row-overdue td { background: color-mix(in srgb, var(--danger) 7%, transparent); }
.row-overdue.row-selected td { background: var(--selection) !important; }
.ta-center { text-align: center; }
.rownum { color: var(--faint); font-size: 12px; margin-left: 6px; }
.title-cell { white-space: normal; }
.title-text { margin-right: 6px; }
.title-link { border: none; background: transparent; padding: 0; font: inherit; color: inherit; cursor: pointer; text-align: left; }
.title-link:hover { color: var(--primary); text-decoration: underline; }
.badge {
    display: inline-block;
    font-size: 11px;
    color: var(--muted);
    background: var(--hover);
    border: 1px solid var(--border);
    border-radius: 999px;
    padding: 0 6px;
    margin-right: 4px;
    vertical-align: 1px;
}
.desc { white-space: nowrap; }
.muted { color: var(--muted); }
.placeholder { color: var(--faint); }
.primary-text { color: var(--primary); }
.danger-text { color: var(--danger); }
.pill.high { background: var(--danger-bg); color: var(--danger); }
.pill.mid { background: var(--warn-bg); color: var(--warn-text); }
.pill.low { background: color-mix(in srgb, var(--primary) 12%, transparent); color: var(--primary); }
.custom-cell { cursor: text; min-width: 80px; }
.cell-editor { width: 100%; min-width: 100px; }
.action-cell { white-space: nowrap; }
.group-head td {
    background: var(--hover);
    color: var(--muted);
    font-weight: 600;
    font-size: 12px;
    position: sticky;
    top: 31px;
    z-index: 1;
}
.empty {
    height: 100%;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 6px;
}
.empty-title { font-size: 16px; font-weight: 600; margin: 0; }
.empty-hint { color: var(--muted); margin: 0; max-width: 380px; text-align: center; line-height: 1.6; }
input[type="checkbox"] { width: 15px; height: 15px; accent-color: var(--ok); cursor: pointer; vertical-align: -2px; }
input[type="checkbox"].done-check { accent-color: var(--ok); }
</style>
