<script setup lang="ts">
// 任务清单表格（M1 主体）：列模型 = 序号 + 完成 + 待办事项 + 描述 + 自定义字段列
// + 优先级 + 截止时间 + 创建/归档/完成时间 + 操作（gridCols 口径）。
// 行内编辑、两连击删除、分组头、逾期着色、多选（含 Shift 连选）全在此组件。
import { computed, nextTick, onUnmounted, ref, watch } from "vue";
import type { Field, Task } from "../format";
import { decodeFieldValue, dueFlags, encodeFieldValue, fieldValueLabel, fmtDateTime, fromDatetimeLocal, PRIORITY_LABELS, toDatetimeLocal } from "../format";
import { colOrder, sortByColOrder } from "../colorder";
import { fieldLabel } from "../query";
import { fields, flatTasks, isColHidden, patchTask, removeTask, result, selectIds, selection, setFieldValue, startTask, state, toast, toggleDone, toggleSelect, toggleSort, archiveTask, createSubtask, clearSelection } from "../state";
import { childProgressByParent, groupSubtaskRows } from "../subtask";
import { describeCron } from "../recurrence";
import { openDetail } from "../detail";
import { appendDraftText, openChat } from "../chat";
import { taskRefToken } from "../chat-logic";
import { fontScale, menuStyleAt } from "../appearance";
import ScheduleEditor from "./ScheduleEditor.vue";

// ---------- 列模型 ----------

interface Col {
    key: string;
    label: string;
    width: number;
    custom?: Field;
    align?: "left" | "center" | "right";
    /** 弹性列：未被拖拽过时自适应填满剩余宽度（主内容列 title） */
    flex?: boolean;
}

const WIDTHS: Record<string, number> = {
    select: 44, done: 52, title: 200, description: 120, priority: 76,
    due_at: 130, created_at: 130, archived_at: 130, completed_at: 130, action: 150,
};

// ---------- 列宽拖拽（localStorage 持久化，与列显隐同模式） ----------

const COLW_STORAGE_KEY = "todo-mcp.colWidths";
const MIN_COL_WIDTH = 56;

function loadColWidths(): Record<string, number> {
    try {
        const raw = localStorage.getItem(COLW_STORAGE_KEY);
        if (raw) return JSON.parse(raw) as Record<string, number>;
    } catch { /* 损坏/不可用 → 用默认宽 */ }
    return {};
}
const colWidths = ref<Record<string, number>>(loadColWidths());
function persistColWidths() {
    try { localStorage.setItem(COLW_STORAGE_KEY, JSON.stringify(colWidths.value)); } catch { /* 静默 */ }
}

// col.width：拖拽过的列用持久化宽，否则用默认
function colW(key: string, base: number): number {
    return colWidths.value[key] ?? base;
}

// 表头列宽样式：弹性列（title）未被用户拖拽过 → 只设 minWidth，由表格自适应填满；
// 拖拽过或非弹性列 → 固定宽。table-layout:fixed 下未指定宽的列吸收剩余空间。
function thStyle(col: Col): Record<string, string> {
    if (col.flex && colWidths.value[col.key] == null) {
        return { minWidth: col.width + "px" };
    }
    return { width: col.width + "px", minWidth: col.width + "px" };
}

// ---------- 拖拽拉伸（Pointer Events：直接操纵，apple-design §2/§3） ----------

let resizing: { key: string; startX: number; startW: number } | null = null;
const resizingKey = ref<string | null>(null);

function onResizeStart(e: PointerEvent, key: string, base: number) {
    e.preventDefault();
    e.stopPropagation(); // 别触发列头排序
    resizing = { key, startX: e.clientX, startW: colW(key, base) };
    resizingKey.value = key;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
}
function onResizeMove(e: PointerEvent) {
    if (!resizing) return;
    // 拖拽位移是视口 px，列宽是缩放前的布局 px，须除掉 UI 缩放才算长度一致。
    const w = Math.max(MIN_COL_WIDTH, resizing.startW + (e.clientX - resizing.startX) / fontScale.value);
    colWidths.value = { ...colWidths.value, [resizing.key]: Math.round(w) };
}
function onResizeEnd(e: PointerEvent) {
    if (!resizing) return;
    (e.currentTarget as HTMLElement).releasePointerCapture(e.pointerId);
    resizing = null;
    resizingKey.value = null;
    document.body.style.cursor = "";
    document.body.style.userSelect = "";
    persistColWidths();
}

const cols = computed<Col[]>(() => {
    // 可排序列：title 为弹性主列（常显，沿用原有行为，仅位置跟随列顺序）；
    // 其余按列设置持久化顺序 colOrder 排列（未记录的列保持默认相对顺序）。
    const optional: Col[] = [
        { key: "title", label: "待办事项", width: colW("title", WIDTHS.title), flex: true },
        { key: "description", label: fieldLabel("description"), width: colW("description", WIDTHS.description) },
        ...fields.value.map((f): Col => ({ key: f.name, label: f.name, width: colW(f.name, 128), custom: f })),
        { key: "priority", label: "优先级", width: colW("priority", WIDTHS.priority) },
        { key: "due_at", label: "截止时间", width: colW("due_at", WIDTHS.due_at) },
        { key: "created_at", label: "创建时间", width: colW("created_at", WIDTHS.created_at) },
        { key: "archived_at", label: "归档时间", width: colW("archived_at", WIDTHS.archived_at) },
        { key: "completed_at", label: "完成时间", width: colW("completed_at", WIDTHS.completed_at) },
    ];
    const list: Col[] = [
        { key: "select", label: "", width: colW("select", WIDTHS.select), align: "center" },
        { key: "done", label: "✓", width: colW("done", WIDTHS.done), align: "center" },
    ];
    for (const col of sortByColOrder(optional, colOrder.value, (c) => c.key)) {
        if (col.key === "title") {
            list.push(col); // 主列恒显
            continue;
        }
        // 归档时间/完成时间只在对应页签展示：已归档 → 归档时间，已完成 → 完成时间；
        // 其它页签一律不显示（仍尊重用户的列显隐设置）。
        const tabOnly = col.key === "archived_at" ? "已归档" : col.key === "completed_at" ? "已完成" : "";
        const visible = tabOnly ? !isColHidden(col.key) && state.tab === tabOnly : !isColHidden(col.key);
        if (visible) list.push(col);
    }
    list.push({ key: "action", label: "操作", width: colW("action", WIDTHS.action) });
    return list;
});

// 可排序键（内置池 + 自定义字段名）；done/index/action 不可排。
function sortable(key: string): boolean {
    if (["index", "done", "action"].includes(key)) return false;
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
    /** 缩进层级：0=顶层 1=子任务 */
    depth: 0 | 1;
    hasChildren: boolean;
    progress: { done: number; total: number } | null;
}

// 父行子任务进度（平铺/分组共用；父不在结果集时不计，与 groupSubtaskRows 同口径）。
// 2026-12-14：分组行补「＋子」入口——此前分组模式的模板没有该按钮，手动
// 创建子任务无路可走（用户实测反馈）。
const childStats = computed(() => childProgressByParent(flatTasks()));

// canAddChild 入口可见性对齐 store 挂靠校验（app/store/parent.go checkParentUsable）：
// 只有「顶层 + 未完成 + 未归档」才给＋子，否则点击必然报错。
function canAddChild(task: Task): boolean {
    return task.ParentID === null && task.Status !== 2 && task.ArchivedAt === null;
}

function taskRow(task: Task, index: number): Row {
    const flags = dueFlags(task);
    const progress = childStats.value.get(task.ID) ?? null;
    return { task, index: index + 1, overdue: flags.overdue, dueToday: flags.dueToday, depth: 0, hasChildren: progress !== null, progress };
}

// 子任务视图（2026-12-11 父子任务）：平铺/分组序列都重排为「父 + 子」，默认收起
//（拍板语义②），expanded 记录已展开的父 id。
const expanded = ref<Set<string>>(new Set());

function toggleExpand(id: string) {
    const next = new Set(expanded.value);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    expanded.value = next;
}

const rows = computed<Row[]>(() => {
    return groupSubtaskRows(flatTasks())
        .filter((r) => r.depth === 0 || (r.parent !== null && expanded.value.has(r.parent.ID)))
        .map((r, i) => ({
            ...taskRow(r.task, i),
            depth: r.depth,
            hasChildren: r.progress !== null,
            progress: r.progress,
        }));
});

// 分组模式：[组头, 行…] 交错序列，供模板 v-for。
// 包含关系优先于分组维度：子任务跟随父所在的组（父在哪个组，子就在哪个组，
// 紧随父后并缩进），而非按分组字段独立成行——此前分组模式直接平铺，子任务
// 既独立参与组内排序、不缩进，父有子任务时也不显示展开箭头（用户实测反馈）。
// 父不在结果集（搜索/筛选命中不到）时，子任务留在自己组内平铺（不追父链，
// 与平铺模式 groupSubtaskRows 的孤儿口径一致）。
const groupedRows = computed(() => {
    const all = flatTasks();
    const byId = new Map(all.map((t) => [t.ID, t]));
    const childIds = new Set<string>();
    for (const t of all) if (t.ParentID && byId.has(t.ParentID)) childIds.add(t.ID);

    return groups.value.map((g) => {
        // 本组的父任务（含父在本组、子在他组的全部子任务）。
        const parents = g.Tasks.filter((t) => !childIds.has(t.ID));
        const rows: Row[] = [];
        parents.forEach((p, i) => {
            rows.push({ ...taskRow(p, i), depth: 0 });
            const kids = all
                .filter((t) => t.ParentID === p.ID)
                .sort((a, b) => (a.ID < b.ID ? -1 : 1));
            if (kids.length === 0) return;
            rows[rows.length - 1].hasChildren = true;
            rows[rows.length - 1].progress = {
                done: kids.filter((k) => k.Status === 2).length,
                total: kids.length,
            };
            if (!expanded.value.has(p.ID)) return;
            for (const k of kids) rows.push({ ...taskRow(k, i), depth: 1, hasChildren: false, progress: null });
        });
        return {
            label: g.Label,
            // 组头计数含随父过来的子任务（它们显示在本组里）。
            count: rows.length,
            rows,
        };
    });
});

// ---------- 选择 ----------

const allSelected = computed(() => rows.value.length > 0 && rows.value.every((r) => selection.value.has(r.task.ID)));
const someSelected = computed(() => rows.value.some((r) => selection.value.has(r.task.ID)));

let anchorId: string | null = null;

/** onRowClick 行 Ctrl/⌘+点击快捷加选/减选（捕获阶段拦截，避免标题/状态按钮等动作叠加）；
 *  复选框与输入框自身保留原生交互。 */
function onRowClick(task: Task, e: MouseEvent) {
    if (!(e.ctrlKey || e.metaKey)) return;
    const target = e.target as HTMLElement | null;
    if (target?.closest("input, textarea, select, [contenteditable]")) return;
    e.preventDefault();
    e.stopPropagation();
    toggleSelect(task.ID, !selection.value.has(task.ID));
}

function onRowCheck(task: Task, checked: boolean, shift: boolean) {
    if (shift && anchorId) {
        // 范围选择按可见行序（2026-12-11 父子任务：折叠的子任务不可被波及）。
        const ids = rows.value.map((r) => r.task.ID);
        const a = ids.indexOf(anchorId);
        const b = ids.indexOf(task.ID);
        if (a >= 0 && b >= 0) {
            const next = new Set(selection.value);
            for (let i = Math.min(a, b); i <= Math.max(a, b); i++) next.add(ids[i]);
            selection.value = next;
        }
    } else {
        toggleSelect(task.ID, checked);
        anchorId = task.ID;
    }
}

function onHeaderCheck(checked: boolean) {
    // 全选只选可见行（含已展开的子任务；折叠子任务不可见即不可被批量操作）。
    if (checked) selectIds(rows.value.map((r) => r.task.ID));
    else clearSelection();
}

// ---------- 行内编辑（自定义字段 + 描述/优先级/截止，2026-12-10 扩展） ----------
// 旧 GUI 口径：自定义字段与描述单元格原地改（cell_edit.go / beginRemarkCellEdit）；
// 扩展：优先级下拉、截止时间 datetime-local，Enter 提交、Esc 取消、失焦提交。
// 清空文本提交 = 删除该值（协议显式 null 三态）。

type EditTarget =
    | { kind: "custom"; field: Field }
    | { kind: "description" }
    | { kind: "priority" }
    | { kind: "due_at" };

const editing = ref<{ taskId: string; target: EditTarget; text: string; initial: string } | null>(null);

function beginCellEdit(task: Task, target: EditTarget) {
    const text =
        target.kind === "custom" ? decodeFieldValue(target.field, task.Values?.[target.field.name])
        : target.kind === "description" ? (task.Description ?? "")
        : target.kind === "priority" ? String(task.Priority)
        : toDatetimeLocal(task.DueAt);
    // initial 记录进入编辑态时的原值：失焦时「没改就不提交」，避免把历史遗留的
    // 非法值（如不在可选集里的单选项）原样再提一次而被 store 拒绝、弹错误 toast。
    editing.value = { taskId: task.ID, target, text, initial: text };
}

function cancelEdit() {
    editing.value = null;
}

// isEditingCell 模板判定：该任务该单元格是否处于编辑态（custom 按字段名匹配）。
function isEditingCell(taskId: string, kind: EditTarget["kind"], fieldName?: string): boolean {
    const e = editing.value;
    if (!e || e.taskId !== taskId || e.target.kind !== kind) return false;
    if (kind === "custom") return e.target.kind === "custom" && e.target.field.name === fieldName;
    return true;
}

// committing 是提交重入保护：change / blur / Enter 可能在同一轮交互里同时到达，
// 同一编辑态只提交一次，避免后到的提交带着旧值覆盖刚落库的新值。
let committing = false;

async function commitEdit() {
    if (committing) return;
    committing = true;
    try {
        await commitEditOnce();
    } finally {
        committing = false;
    }
}

async function commitEditOnce() {
    const edit = editing.value;
    if (!edit) return;
    const { target, text } = edit;

    if (target.kind === "custom") {
        const field = target.field;
        const task = rows.value.find((r) => r.task.ID === edit.taskId)?.task;
        if (!task) {
            cancelEdit();
            return;
        }
        let value: unknown;
        try {
            // 清空文本 = 删除该字段值（显式 null，协议三态）。
            value = text.trim() === "" ? null : encodeFieldValue(field, text);
        } catch {
            // 值不合法：保留编辑态，原因已 toast。
            return;
        }
        if (await setFieldValue(task.ID, field.name, value)) editing.value = null;
        return;
    }

    if (target.kind === "description") {
        const trimmed = text.trim();
        if (await patchTask(edit.taskId, { description: trimmed === "" ? null : trimmed })) editing.value = null;
        return;
    }

    if (target.kind === "priority") {
        const n = Number(text);
        if (!Number.isInteger(n) || n < 0 || n > 3) return; // select 不会产出非法值；兜底保留编辑态
        if (await patchTask(edit.taskId, { priority: n })) editing.value = null;
        return;
    }

    // due_at：空 = 清除到期；非法保留编辑态并提示。
    const trimmed = text.trim();
    if (trimmed === "") {
        if (await patchTask(edit.taskId, { due_at: null })) editing.value = null;
        return;
    }
    const ms = fromDatetimeLocal(trimmed);
    if (ms === null) {
        toast("时间格式不正确（yyyy-MM-dd HH:mm）", "error");
        return;
    }
    if (await patchTask(edit.taskId, { due_at: new Date(ms).toISOString() })) editing.value = null;
}

function editorPlaceholder(target: EditTarget): string {
    if (target.kind === "custom") {
        switch (target.field.type) {
            case "number": return "数字";
            case "multi_select": return "选项1,选项2";
            case "date": return "yyyy-MM-dd HH:mm";
            case "single_select": return "选择或输入";
            default: return "输入内容";
        }
    }
    if (target.kind === "description") return "描述（清空=删除）";
    if (target.kind === "due_at") return "yyyy-MM-dd HH:mm（清空=无期限）";
    return "";
}

// 单选/优先级下拉：change 即提交，值直接取事件里的 select.value。
// 不能靠 blur 提交——Windows WebView2 的原生下拉弹层在部分版本上会先夺焦触发
// blur，此时 editing.text 还是旧值；提交旧值并 refresh 卸载 select 后，用户这次
// 的选择就丢了（现象：界面看着选中了新值，库里和 MCP 侧读到还是旧值/空）。
async function onSingleSelectChange(e: Event) {
    const select = e.target as HTMLSelectElement;
    if (!editing.value) return;
    editing.value.text = select.value;
    await commitEdit();
}

// 下拉失焦收尾：延迟一轮事件循环，让同一交互里稍后到达的 change 先落进
// editing.text，再从 DOM 真值兜底（blur 先于 change 时也能取到用户选中的值）；
// 与进入编辑态时的原值相同则直接关闭，不提交。
function onSelectBlur(e: Event) {
    const select = e.target as HTMLSelectElement;
    const snapshot = editing.value;
    if (!snapshot) return;
    setTimeout(() => {
        const current = editing.value;
        if (!current || current !== snapshot) return; // 已提交或已切换编辑目标
        if (select.isConnected) {
            current.text = select.multiple
                ? Array.from(select.selectedOptions).map((option) => option.value).join(",")
                : select.value;
        }
        if (current.text.trim() === snapshot.initial.trim()) {
            cancelEdit();
            return;
        }
        void commitEdit();
    }, 0);
}

// 多选下拉：change 时把选中项累积成逗号分隔文本，由 Enter/失焦统一提交；
// 若每次 change 都 commit，选第一项就关闭编辑态，无法继续选多项。
// 不在可选集里的历史项不累积（store 会拒绝整批提交，导致这次修改也落不了库）。
function onMultiSelectChange(e: Event) {
    const select = e.target as HTMLSelectElement;
    const current = editing.value;
    if (!current || current.target.kind !== "custom") return;
    const choices = current.target.field.choices ?? [];
    current.text = Array.from(select.selectedOptions)
        .map((option) => option.value)
        .filter((value) => choices.includes(value))
        .join(",");
}

// isStaleChoice 判断单选项当前文本是否已不在可选集里（历史遗留的自由文本值）。
// 原生 select 找不到匹配 option 会显示空白，用户既看不到原值也没法清掉。
function isStaleChoice(field: Field, text: string): boolean {
    if (field.type !== "single_select" || text === "") return false;
    return !(field.choices ?? []).includes(text);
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

// ---------- 子任务新增弹窗（2026-12-23：行内 ＋子 改为行右键「添加子任务…」） ----------
// 弹窗只收标题，Enter 提交（createSubtask，store 校验单层口径），Esc/取消关闭；
// 提交成功自动展开父行（首个子任务落地即可见）。
const childDialogFor = ref<Task | null>(null);
const childTitle = ref("");
let childDialogInput: HTMLInputElement | null = null;

// setChildDialogInputRef 是模板 ref 回调（内联箭头会被 vue-tsc 的控制流收窄误判类型）。
function setChildDialogInputRef(el: unknown) {
    childDialogInput = (el as HTMLInputElement | null) ?? null;
}

function openAddChildDialog(task: Task) {
    childDialogFor.value = task;
    childTitle.value = "";
    if (!expanded.value.has(task.ID)) toggleExpand(task.ID);
    void nextTick(() => childDialogInput?.focus());
}

function closeAddChildDialog() {
    childDialogFor.value = null;
    childTitle.value = "";
}

async function submitChildDialog() {
    const parent = childDialogFor.value;
    const title = childTitle.value.trim();
    if (!parent || title === "") return;
    if (await createSubtask(parent.ID, title)) closeAddChildDialog();
}

function onChildDialogKeydown(e: KeyboardEvent) {
    if (e.key === "Enter") {
        e.preventDefault();
        void submitChildDialog();
    }
}

// ---------- 行右键菜单（2026-12-23；2026-12-28 增状态动作；12-31 增删除） ----------
// 状态动作（开始/完成/重开）+ 添加子任务 / 设置定时 / 引用至助手 / 删除；动作作用在右键的那条任务。
// 删除走菜单内二次确认（与行内按钮 confirmId 两连击同口径）：首次点击翻转文案不关菜单，
// 再次点击才执行；避免 window.confirm（WebView2 原生弹窗行为不可控）。
type RowMenuItem = { label: string; act: () => void; danger?: boolean; keepOpen?: boolean };
const rowMenu = ref<{ x: number; y: number; task: Task; confirmDelete: boolean } | null>(null);
const MENU_W = 148;
const MENU_W_CONFIRM = 216;

const rowMenuItems = computed<RowMenuItem[]>(() => {
    const m = rowMenu.value;
    const t = m?.task;
    if (!m || !t) return [];
    const items: RowMenuItem[] = [];
    // 状态动作与状态列按钮同语义（2026-12-28；12-28 增补：待开始也提供直接完成）：
    // 待开始→开始/完成，进行中→完成，已完成→重开；
    // 父任务有未完成子任务时完成会被 store 拒绝，报错经 report 提示。
    if (t.Status === 0) {
        items.push({ label: "开始", act: () => void startTask(t.ID) });
        items.push({ label: "完成", act: () => void toggleDone(t.ID, true) });
    } else if (t.Status === 1) items.push({ label: "完成", act: () => void toggleDone(t.ID, true) });
    else items.push({ label: "重开", act: () => void toggleDone(t.ID, false) });
    if (canAddChild(t)) items.push({ label: "添加子任务…", act: () => openAddChildDialog(t) });
    items.push({ label: "定时…", act: () => toggleSchedule(t) });
    items.push({ label: "引用至助手", act: () => void referenceTaskInChat(t) });
    // 右键删除（2026-12-31）：物理删除且父任务级联子任务——菜单内二次确认，
    // 与行内按钮 confirmId 两连击同口径。首击翻转文案（keepOpen 不关菜单），
    // 再击执行；换菜单项或重开菜单自动复位。
    items.push({
        label: m.confirmDelete ? "确认删除（子任务一并删除）" : "删除",
        danger: true,
        keepOpen: !m.confirmDelete,
        act: () => {
            if (!m.confirmDelete) {
                m.confirmDelete = true;
                return;
            }
            void removeTask(t.ID);
        },
    });
    return items;
});

const rowMenuStyle = computed<{ left?: string; top?: string }>(() => {
    const m = rowMenu.value;
    if (!m) return {};
    const w = m.confirmDelete ? MENU_W_CONFIRM : MENU_W;
    return menuStyleAt(m.x, m.y, w, rowMenuItems.value.length * 30 + 12);
});

function openRowMenu(task: Task, e: MouseEvent) {
    // 行内编辑控件（标题/描述/自定义字段的 input/select/textarea）右键保留
    // 原生复制粘贴菜单，不劫持为行菜单。
    if ((e.target as HTMLElement | null)?.closest?.("input, textarea, select, [contenteditable]")) return;
    e.preventDefault();
    rowMenu.value = { x: e.clientX, y: e.clientY, task, confirmDelete: false };
}

function closeRowMenu() {
    rowMenu.value = null;
}

function runRowMenuItem(item: RowMenuItem) {
    if (item.keepOpen) {
        item.act();
        return;
    }
    closeRowMenu();
    item.act();
}

function onRowMenuKeydown(e: KeyboardEvent) {
    if (e.key === "Escape") closeRowMenu();
}

watch(rowMenu, (m) => {
    if (m) {
        window.addEventListener("keydown", onRowMenuKeydown);
        window.addEventListener("blur", closeRowMenu);
    } else {
        window.removeEventListener("keydown", onRowMenuKeydown);
        window.removeEventListener("blur", closeRowMenu);
    }
});

onUnmounted(() => {
    window.removeEventListener("keydown", onRowMenuKeydown);
    window.removeEventListener("blur", closeRowMenu);
});

/** referenceTaskInChat 把 @任务:标题 插入聊天草稿，助手发送后先 list_tasks 定位再答。 */
async function referenceTaskInChat(task: Task): Promise<void> {
    appendDraftText(taskRefToken(task.Title));
    await openChat();
    toast("已插入任务引用，发送后助手会读取该任务", "ok");
}

/** attachmentCount 附件总数（图片 + 文件合并计数）。 */
function attachmentCount(task: Task): number {
    return (task.Images?.length ?? 0) + (task.Files?.length ?? 0);
}

/** attachmentTitle 附件徽标的悬停说明：拆分图片与文件数量。 */
function attachmentTitle(task: Task): string {
    const images = task.Images?.length ?? 0;
    const files = task.Files?.length ?? 0;
    const parts: string[] = [];
    if (images > 0) parts.push(`${images} 张图片`);
    if (files > 0) parts.push(`${files} 个文件`);
    return `附件：${parts.join("，")}`;
}

// ---------- 空态 ----------

const emptyText = computed(() => {
    if (state.search.trim() !== "") return "没有匹配当前搜索的任务；换个关键词，或清空搜索框";
    switch (state.tab) {
        case "进行中": return "没有进行中的任务；新建一条，或切回「全部」查看已完成项";
        case "已完成": return "还没有完成任何任务；勾选一条任务后它会出现在这里";
        case "已归档": return "还没有归档任务；在「已完成」里点「归档」，任务会移到这里";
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

// ---------- 定时（recurrence）行内配置 ----------
// 行内 ⏰ 图标按钮 → Popover 弹 ScheduleEditor（表格内用 Popover 有 ToolbarPanels
// 先例；编辑弹窗里则内联展开，避免 Popover-in-Modal 指针路由坑）。
// 保存走 patchTask 三态：空串 → null（清除），否则写 cron 字符串；
// 单次定时写 run_at（RFC3339，本地时间 → UTC 毫秒由前端转换），null = 清除。
const scheduleFor = ref("");
function toggleSchedule(task: Task) {
    scheduleFor.value = scheduleFor.value === task.ID ? "" : task.ID;
}
async function setRecurrence(task: Task, value: string) {
    const next = value.trim();
    await patchTask(task.ID, { recurrence: next === "" ? null : next });
}
async function setRunAt(task: Task, value: number | null) {
    await patchTask(task.ID, { run_at: value === null ? null : new Date(value).toISOString() });
}
function scheduleTitle(task: Task): string {
    if (task.RunAt) {
        const state = task.RunFiredAt ? "已执行" : "单次执行";
        return `${state}：${fmtDateTime(task.RunAt)}（点击配置）`;
    }
    if (task.Recurrence) return `定时：${describeCron(task.Recurrence) || task.Recurrence}（点击配置）`;
    return "设置定时";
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
                    <th v-for="col in cols" :key="col.key" :style="thStyle(col)" :class="col.align === 'center' ? 'ta-center' : ''">
                        <template v-if="col.key === 'select'">
                            <input
                                type="checkbox"
                                title="全选"
                                :checked="allSelected"
                                :indeterminate="someSelected && !allSelected"
                                @change="onHeaderCheck(($event.target as HTMLInputElement).checked)"
                            />
                        </template>
                        <template v-else-if="col.key === 'done'">
                            <span class="muted" title="是否完成">✓</span>
                        </template>
                        <template v-else-if="sortable(col.key)">
                            <button class="th-sort" :class="{ sorted: state.sortField === col.key }" :title="`按 ${col.label} 排序`" @click="toggleSort(col.key)">
                                {{ col.label }}
                                <span v-if="state.sortField === col.key" class="arrow">{{ state.sortDesc ? "↓" : "↑" }}</span>
                            </button>
                        </template>
                        <template v-else>{{ col.label }}</template>
                        <!-- 列宽拖拽手柄：贴右边框，pointer 直接操纵（apple-design §2） -->
                        <span
                            class="col-resizer"
                            :class="{ active: resizingKey === col.key }"
                            title="拖动调整列宽"
                            @pointerdown="onResizeStart($event, col.key, col.width)"
                            @pointermove="onResizeMove"
                            @pointerup="onResizeEnd"
                            @pointercancel="onResizeEnd"
                        />
                    </th>
                </tr>
            </thead>
            <tbody v-if="!hasGroups">
                <template v-for="row in rows" :key="row.task.ID">
                <tr
                    :class="{ 'row-done': row.task.Status === 2, 'row-overdue': row.overdue, 'row-selected': selection.has(row.task.ID), 'row-child': row.depth === 1 }"
                    @click.capture="onRowClick(row.task, $event)"
                    @contextmenu="openRowMenu(row.task, $event)"
                >
                    <template v-for="col in cols" :key="col.key">
                        <!-- 多选（行选择） -->
                        <td v-if="col.key === 'select'" class="ta-center">
                            <input
                                type="checkbox"
                                class="row-select"
                                :aria-label="`选择 ${row.task.Title}`"
                                :checked="selection.has(row.task.ID)"
                                @change="onRowCheck(row.task, ($event.target as HTMLInputElement).checked, ($event as Event & { shiftKey: boolean }).shiftKey)"
                            />
                        </td>
                        <!-- 是否完成：三态按钮 待开始○ / 进行中◐ / 已完成✓ -->
                        <td v-else-if="col.key === 'done'" class="ta-center">
                            <button
                                v-if="row.task.Status === 0"
                                class="st-btn st-pending"
                                :title="`开始「${row.task.Title}」`"
                                :aria-label="`开始 ${row.task.Title}`"
                                @click.stop="startTask(row.task.ID)"
                            >○</button>
                            <button
                                v-else-if="row.task.Status === 1"
                                class="st-btn st-active"
                                :title="`完成「${row.task.Title}」`"
                                :aria-label="`完成 ${row.task.Title}`"
                                @click.stop="toggleDone(row.task.ID, true)"
                            >◐</button>
                            <button
                                v-else
                                class="st-btn st-done"
                                :title="`重开「${row.task.Title}」`"
                                :aria-label="`重开 ${row.task.Title}`"
                                @click.stop="toggleDone(row.task.ID, false)"
                            >✓</button>
                        </td>
                        <!-- 标题 + 徽标（父子任务：展开箭头 + 进度徽标 + 添加子任务） -->
                        <td v-else-if="col.key === 'title'" class="title-cell" :class="{ 'indent-1': row.depth === 1 }">
                            <button
                                v-if="row.hasChildren"
                                class="expand-btn"
                                :title="expanded.has(row.task.ID) ? '收起子任务' : '展开子任务'"
                                :aria-label="`${expanded.has(row.task.ID) ? '收起' : '展开'} ${row.task.Title} 的子任务`"
                                @click.stop="toggleExpand(row.task.ID)"
                            >{{ expanded.has(row.task.ID) ? "▾" : "▸" }}</button>
                            <button class="title-text title-link" title="查看详情（动态与附件）" @click="openDetail(row.task)">{{ row.task.Title }}</button>
                            <button
                                v-if="!!row.task.Recurrence || !!row.task.RunAt"
                                class="sch-btn on"
                                :title="scheduleTitle(row.task)"
                                :aria-label="`设置 ${row.task.Title} 的定时`"
                                @click.stop="toggleSchedule(row.task)"
                            >
                                <svg class="sch-ico" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                                    <circle cx="10" cy="10" r="7" />
                                    <path d="M10 6.2v4l2.6 1.8" />
                                </svg>
                            </button>
                            <span v-if="row.progress" class="badge sub-progress" :class="{ 'sub-done': row.progress.done === row.progress.total }" title="子任务进度">子{{ row.progress.done }}/{{ row.progress.total }}</span>
                            <span v-if="row.task.CommentCount > 0" class="badge" title="任务动态条数">
                                <svg class="badge-ico" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                                    <path d="M3.5 5h13v8h-7l-3.5 2.6V13H3.5z" />
                                </svg>{{ row.task.CommentCount }}
                            </span>
                            <span v-if="attachmentCount(row.task) > 0" class="badge" :title="attachmentTitle(row.task)">
                                <svg class="badge-ico" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                                    <path d="M11.5 11.5l-3.6 3.6a3.2 3.2 0 0 1-4.5-4.5l6-6a2.2 2.2 0 0 1 3.1 3.1l-5.7 5.7a1.2 1.2 0 0 1-1.7-1.7l5.2-5.2" />
                                </svg>{{ attachmentCount(row.task) }}
                            </span>
                        </td>
                        <!-- 描述（行内编辑：点击原地改，清空=删除，旧 GUI beginRemarkCellEdit 口径） -->
                        <td v-else-if="col.key === 'description'" :data-col="col.key" class="muted desc editable-cell" :title="row.task.Description ?? ''" @click="beginCellEdit(row.task, { kind: 'description' })">
                            <input
                                v-if="isEditingCell(row.task.ID, 'description')"
                                v-model="editing!.text"
                                class="cell-editor"
                                type="text"
                                :placeholder="editorPlaceholder({ kind: 'description' })"
                                @keydown="onEditKeydown"
                                @blur="commitEdit"
                                @click.stop
                            />
                            <template v-else>{{ row.task.Description ?? "" }}</template>
                        </td>
                        <!-- 自定义字段（可行内编辑；单选下拉，其余文本框/datetime） -->
                        <td v-else-if="col.custom" :data-col="col.key" class="custom-cell" @click="beginCellEdit(row.task, { kind: 'custom', field: col.custom })">
                            <select
                                v-if="isEditingCell(row.task.ID, 'custom', col.custom.name) && col.custom.type === 'single_select'"
                                v-model="editing!.text"
                                class="cell-editor"
                                :placeholder="editorPlaceholder({ kind: 'custom', field: col.custom })"
                                @change="onSingleSelectChange"
                                @blur="onSelectBlur"
                                @keydown="onEditKeydown"
                                @click.stop
                            >
                                <option value="">（无）</option>
                                <option v-if="isStaleChoice(col.custom, editing!.text)" :value="editing!.text">{{ editing!.text }}（历史值）</option>
                                <option v-for="c in col.custom.choices ?? []" :key="c" :value="c">{{ c }}</option>
                            </select>
                            <select
                                v-else-if="isEditingCell(row.task.ID, 'custom', col.custom.name) && col.custom.type === 'multi_select'"
                                class="cell-editor"
                                size="3"
                                multiple
                                @change="onMultiSelectChange"
                                @blur="onSelectBlur"
                                @keydown="onEditKeydown"
                                @click.stop
                            >
                                <option
                                    v-for="c in col.custom.choices ?? []"
                                    :key="c"
                                    :value="c"
                                    :selected="editing!.text.split(',').map((s) => s.trim()).includes(c)"
                                >{{ c }}</option>
                            </select>
                            <input
                                v-else-if="isEditingCell(row.task.ID, 'custom', col.custom.name)"
                                v-model="editing!.text"
                                class="cell-editor"
                                :type="col.custom.type === 'date' ? 'datetime-local' : 'text'"
                                :placeholder="editorPlaceholder({ kind: 'custom', field: col.custom })"
                                @keydown="onEditKeydown"
                                @blur="commitEdit"
                                @click.stop
                            />
                            <span v-else-if="fieldValueLabel(col.custom, row.task.Values?.[col.custom.name]) !== ''" class="muted">
                                {{ fieldValueLabel(col.custom, row.task.Values?.[col.custom.name]) }}
                            </span>
                            <span v-else class="placeholder">—</span>
                        </td>
                        <!-- 优先级（行内编辑：下拉选） -->
                        <td v-else-if="col.key === 'priority'" :data-col="col.key" class="editable-cell" @click="beginCellEdit(row.task, { kind: 'priority' })">
                            <select
                                v-if="isEditingCell(row.task.ID, 'priority')"
                                v-model="editing!.text"
                                class="cell-editor"
                                @change="onSingleSelectChange"
                                @blur="onSelectBlur"
                                @keydown="onEditKeydown"
                                @click.stop
                            >
                                <option v-for="(label, i) in PRIORITY_LABELS" :key="i" :value="String(i)">{{ label }}</option>
                            </select>
                            <span v-else-if="row.task.Priority > 0" class="pill" :class="priorityClass(row.task.Priority)">{{ PRIORITY_LABELS[row.task.Priority] }}</span>
                            <span v-else class="placeholder">—</span>
                        </td>
                        <!-- 截止时间（行内编辑：datetime-local，清空=无期限） -->
                        <td v-else-if="col.key === 'due_at'" :data-col="col.key" :class="dueCellClass(row)" class="editable-cell" @click="beginCellEdit(row.task, { kind: 'due_at' })">
                            <input
                                v-if="isEditingCell(row.task.ID, 'due_at')"
                                v-model="editing!.text"
                                class="cell-editor"
                                type="datetime-local"
                                :placeholder="editorPlaceholder({ kind: 'due_at' })"
                                @keydown="onEditKeydown"
                                @blur="commitEdit"
                                @click.stop
                            />
                            <template v-else>{{ row.task.DueAt ? fmtDateTime(row.task.DueAt) : "—" }}</template>
                        </td>
                        <!-- 创建/归档/完成时间 -->
                        <td v-else-if="col.key === 'created_at'" class="muted">{{ fmtDateTime(row.task.CreatedAt) }}</td>
                        <td v-else-if="col.key === 'archived_at'" class="muted">{{ row.task.ArchivedAt ? fmtDateTime(row.task.ArchivedAt) : "—" }}</td>
                        <td v-else-if="col.key === 'completed_at'" class="muted">{{ row.task.CompletedAt ? fmtDateTime(row.task.CompletedAt) : "—" }}</td>
                        <!-- 操作 -->
                        <td v-else-if="col.key === 'action'" class="action-cell">
                            <button v-if="row.task.Status === 2 && row.task.ArchivedAt === null" class="small ghost" @click="archiveTask(row.task.ID, true)">归档</button>
                            <button v-if="row.task.ArchivedAt !== null" class="small ghost" @click="archiveTask(row.task.ID, false)">取消归档</button>
                            <button class="small danger-text" @click="clickDelete(row.task.ID)">{{ confirmId === row.task.ID ? "确认删除？" : "删除" }}</button>
                        </td>
                    </template>
                </tr>
                <!-- 定时行内配置（点 ⏰ 展开；表格 overflow:auto 会裁绝对定位弹层，故用内联行） -->
                <tr v-if="scheduleFor === row.task.ID" class="schedule-row">
                    <td :colspan="cols.length">
                        <div class="schedule-panel">
                            <ScheduleEditor
                                :model-value="row.task.Recurrence ?? ''"
                                :run-at="row.task.RunAt ?? null"
                                :fired-at="row.task.RunFiredAt ?? null"
                                @update:model-value="setRecurrence(row.task, $event)"
                                @update:run-at="setRunAt(row.task, $event)"
                            />
                            <button class="small ghost sch-close" title="收起" @click.stop="scheduleFor = ''">收起</button>
                        </div>
                    </td>
                </tr>
                </template>
            </tbody>
            <tbody v-for="group in groupedRows" v-else :key="group.label">
                <tr class="group-head">
                    <td :colspan="cols.length">{{ group.label }} · {{ group.count }} 条</td>
                </tr>
                <template v-for="row in group.rows" :key="row.task.ID">
                <tr
                    :class="{ 'row-done': row.task.Status === 2, 'row-overdue': row.overdue, 'row-selected': selection.has(row.task.ID), 'row-child': row.depth === 1 }"
                    @click.capture="onRowClick(row.task, $event)"
                    @contextmenu="openRowMenu(row.task, $event)"
                >
                    <template v-for="col in cols" :key="col.key">
                        <td v-if="col.key === 'select'" class="ta-center">
                            <input
                                type="checkbox"
                                class="row-select"
                                :aria-label="`选择 ${row.task.Title}`"
                                :checked="selection.has(row.task.ID)"
                                @change="onRowCheck(row.task, ($event.target as HTMLInputElement).checked, ($event as Event & { shiftKey: boolean }).shiftKey)"
                            />
                        </td>
                        <td v-else-if="col.key === 'done'" class="ta-center">
                            <!-- 分组行三态状态按钮 -->
                            <button
                                v-if="row.task.Status === 0"
                                class="st-btn st-pending"
                                :title="`开始「${row.task.Title}」`"
                                :aria-label="`开始 ${row.task.Title}`"
                                @click.stop="startTask(row.task.ID)"
                            >○</button>
                            <button
                                v-else-if="row.task.Status === 1"
                                class="st-btn st-active"
                                :title="`完成「${row.task.Title}」`"
                                :aria-label="`完成 ${row.task.Title}`"
                                @click.stop="toggleDone(row.task.ID, true)"
                            >◐</button>
                            <button
                                v-else
                                class="st-btn st-done"
                                :title="`重开「${row.task.Title}」`"
                                :aria-label="`重开 ${row.task.Title}`"
                                @click.stop="toggleDone(row.task.ID, false)"
                            >✓</button>
                        </td>
                        <td v-else-if="col.key === 'title'" class="title-cell" :class="{ 'indent-1': row.depth === 1 }">
                            <button
                                v-if="row.hasChildren"
                                class="expand-btn"
                                :title="expanded.has(row.task.ID) ? '收起子任务' : '展开子任务'"
                                :aria-label="`${expanded.has(row.task.ID) ? '收起' : '展开'} ${row.task.Title} 的子任务`"
                                @click.stop="toggleExpand(row.task.ID)"
                            >{{ expanded.has(row.task.ID) ? "▾" : "▸" }}</button>
                            <button class="title-text title-link" title="查看详情（动态与附件）" @click="openDetail(row.task)">{{ row.task.Title }}</button>
                            <button
                                v-if="!!row.task.Recurrence || !!row.task.RunAt"
                                class="sch-btn on"
                                :title="scheduleTitle(row.task)"
                                :aria-label="`设置 ${row.task.Title} 的定时`"
                                @click.stop="toggleSchedule(row.task)"
                            >
                                <svg class="sch-ico" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                                    <circle cx="10" cy="10" r="7" />
                                    <path d="M10 6.2v4l2.6 1.8" />
                                </svg>
                            </button>
                            <span v-if="row.progress" class="badge sub-progress" :class="{ 'sub-done': row.progress.done === row.progress.total }" title="子任务进度">子{{ row.progress.done }}/{{ row.progress.total }}</span>
                            <span v-if="row.task.CommentCount > 0" class="badge" title="任务动态条数">
                                <svg class="badge-ico" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                                    <path d="M3.5 5h13v8h-7l-3.5 2.6V13H3.5z" />
                                </svg>{{ row.task.CommentCount }}
                            </span>
                        </td>
                        <td v-else-if="col.key === 'description'" :data-col="col.key" class="muted desc editable-cell" :title="row.task.Description ?? ''" @click="beginCellEdit(row.task, { kind: 'description' })">
                            <input
                                v-if="isEditingCell(row.task.ID, 'description')"
                                v-model="editing!.text"
                                class="cell-editor"
                                type="text"
                                :placeholder="editorPlaceholder({ kind: 'description' })"
                                @keydown="onEditKeydown"
                                @blur="commitEdit"
                                @click.stop
                            />
                            <template v-else>{{ row.task.Description ?? "" }}</template>
                        </td>
                        <td v-else-if="col.custom" :data-col="col.key" class="custom-cell" @click="beginCellEdit(row.task, { kind: 'custom', field: col.custom })">
                            <select
                                v-if="isEditingCell(row.task.ID, 'custom', col.custom.name) && col.custom.type === 'single_select'"
                                v-model="editing!.text"
                                class="cell-editor"
                                :placeholder="editorPlaceholder({ kind: 'custom', field: col.custom })"
                                @change="onSingleSelectChange"
                                @blur="onSelectBlur"
                                @keydown="onEditKeydown"
                                @click.stop
                            >
                                <option value="">（无）</option>
                                <option v-if="isStaleChoice(col.custom, editing!.text)" :value="editing!.text">{{ editing!.text }}（历史值）</option>
                                <option v-for="c in col.custom.choices ?? []" :key="c" :value="c">{{ c }}</option>
                            </select>
                            <select
                                v-else-if="isEditingCell(row.task.ID, 'custom', col.custom.name) && col.custom.type === 'multi_select'"
                                class="cell-editor"
                                size="3"
                                multiple
                                @change="onMultiSelectChange"
                                @blur="onSelectBlur"
                                @keydown="onEditKeydown"
                                @click.stop
                            >
                                <option
                                    v-for="c in col.custom.choices ?? []"
                                    :key="c"
                                    :value="c"
                                    :selected="editing!.text.split(',').map((s) => s.trim()).includes(c)"
                                >{{ c }}</option>
                            </select>
                            <input
                                v-else-if="isEditingCell(row.task.ID, 'custom', col.custom.name)"
                                v-model="editing!.text"
                                class="cell-editor"
                                :type="col.custom.type === 'date' ? 'datetime-local' : 'text'"
                                :placeholder="editorPlaceholder({ kind: 'custom', field: col.custom })"
                                @keydown="onEditKeydown"
                                @blur="commitEdit"
                                @click.stop
                            />
                            <span v-else-if="fieldValueLabel(col.custom, row.task.Values?.[col.custom.name]) !== ''" class="muted">{{ fieldValueLabel(col.custom, row.task.Values?.[col.custom.name]) }}</span>
                            <span v-else class="placeholder">—</span>
                        </td>
                        <td v-else-if="col.key === 'priority'" :data-col="col.key" class="editable-cell" @click="beginCellEdit(row.task, { kind: 'priority' })">
                            <select
                                v-if="isEditingCell(row.task.ID, 'priority')"
                                v-model="editing!.text"
                                class="cell-editor"
                                @change="onSingleSelectChange"
                                @blur="onSelectBlur"
                                @keydown="onEditKeydown"
                                @click.stop
                            >
                                <option v-for="(label, i) in PRIORITY_LABELS" :key="i" :value="String(i)">{{ label }}</option>
                            </select>
                            <span v-else-if="row.task.Priority > 0" class="pill" :class="priorityClass(row.task.Priority)">{{ PRIORITY_LABELS[row.task.Priority] }}</span>
                            <span v-else class="placeholder">—</span>
                        </td>
                        <td v-else-if="col.key === 'due_at'" :data-col="col.key" :class="dueCellClass(row)" class="editable-cell" @click="beginCellEdit(row.task, { kind: 'due_at' })">
                            <input
                                v-if="isEditingCell(row.task.ID, 'due_at')"
                                v-model="editing!.text"
                                class="cell-editor"
                                type="datetime-local"
                                :placeholder="editorPlaceholder({ kind: 'due_at' })"
                                @keydown="onEditKeydown"
                                @blur="commitEdit"
                                @click.stop
                            />
                            <template v-else>{{ row.task.DueAt ? fmtDateTime(row.task.DueAt) : "—" }}</template>
                        </td>
                        <td v-else-if="col.key === 'created_at'" class="muted">{{ fmtDateTime(row.task.CreatedAt) }}</td>
                        <td v-else-if="col.key === 'archived_at'" class="muted">{{ row.task.ArchivedAt ? fmtDateTime(row.task.ArchivedAt) : "—" }}</td>
                        <td v-else-if="col.key === 'completed_at'" class="muted">{{ row.task.CompletedAt ? fmtDateTime(row.task.CompletedAt) : "—" }}</td>
                        <td v-else-if="col.key === 'action'" class="action-cell">
                            <button v-if="row.task.Status === 2 && row.task.ArchivedAt === null" class="small ghost" @click="archiveTask(row.task.ID, true)">归档</button>
                            <button v-if="row.task.ArchivedAt !== null" class="small ghost" @click="archiveTask(row.task.ID, false)">取消归档</button>
                            <button class="small danger-text" @click="clickDelete(row.task.ID)">{{ confirmId === row.task.ID ? "确认删除？" : "删除" }}</button>
                        </td>
                    </template>
                </tr>
                <!-- 定时行内配置（点 ⏰ 展开；表格 overflow:auto 会裁绝对定位弹层，故用内联行） -->
                <tr v-if="scheduleFor === row.task.ID" class="schedule-row">
                    <td :colspan="cols.length">
                        <div class="schedule-panel">
                            <ScheduleEditor
                                :model-value="row.task.Recurrence ?? ''"
                                :run-at="row.task.RunAt ?? null"
                                :fired-at="row.task.RunFiredAt ?? null"
                                @update:model-value="setRecurrence(row.task, $event)"
                                @update:run-at="setRunAt(row.task, $event)"
                            />
                            <button class="small ghost sch-close" title="收起" @click.stop="scheduleFor = ''">收起</button>
                        </div>
                    </td>
                </tr>
                </template>
            </tbody>
        </table>

        <!-- 行右键菜单：添加子任务 / 定时 / 引用至助手 -->
        <div v-if="rowMenu" class="row-ctx-overlay" @click="closeRowMenu" @contextmenu.prevent="closeRowMenu"></div>
        <div v-if="rowMenu" class="row-ctx-menu" :style="rowMenuStyle" role="menu">
            <button
                v-for="item in rowMenuItems"
                :key="item.label"
                class="row-ctx-item"
                :class="{ danger: item.danger }"
                role="menuitem"
                @click="runRowMenuItem(item)"
            >{{ item.label }}</button>
        </div>

        <!-- 添加子任务弹窗（右键入口） -->
        <div v-if="childDialogFor" class="child-modal-scrim" @click.self="closeAddChildDialog" @keydown.esc.stop.prevent="closeAddChildDialog">
            <div class="child-modal" role="dialog" aria-modal="true" aria-label="添加子任务">
                <p class="child-modal-title">添加子任务</p>
                <p class="child-modal-parent">父任务：{{ childDialogFor.Title }}</p>
                <input
                    :ref="setChildDialogInputRef"
                    v-model="childTitle"
                    class="child-modal-input"
                    type="text"
                    placeholder="子任务标题，回车保存，Esc 取消"
                    @keydown="onChildDialogKeydown"
                />
                <div class="child-modal-actions">
                    <button class="ghost" @click="closeAddChildDialog">取消</button>
                    <button class="primary" :disabled="!childTitle.trim()" @click="submitChildDialog">创建</button>
                </div>
            </div>
        </div>
    </div>
</template>

<style scoped>
.table-wrap {
    flex: 1;
    overflow: auto;
    margin: 10px 12px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--card);
    box-shadow: var(--shadow-sm);
}
.grid { border-collapse: collapse; width: 100%; table-layout: fixed; }
thead th {
    position: sticky;
    top: 0;
    z-index: 2;
    background: color-mix(in srgb, var(--card) 88%, transparent);
    backdrop-filter: var(--blur);
    border-bottom: 1px solid var(--border);
    text-align: left;
    color: var(--muted);
    font-weight: 600;
    font-size: 12px;
    padding: 7px 10px;
    white-space: nowrap;
}
/* 列宽拖拽手柄：贴右边框 5px，hover/拖拽时高亮主色 */
.col-resizer {
    position: absolute;
    top: 0;
    right: -3px;
    width: 6px;
    height: 100%;
    cursor: col-resize;
    background: transparent;
    transition: background 120ms ease;
    touch-action: none;
    z-index: 3;
}
.col-resizer:hover,
.col-resizer.active {
    background: var(--primary);
    opacity: 0.55;
}
.col-resizer.active {
    opacity: 1;
    width: 2px;
    right: 0;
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
    padding: 7px 10px;
    border-bottom: 1px solid var(--border);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    max-width: 320px;
    transition: background 100ms ease;
}
tbody tr:last-child td { border-bottom: none; }
tbody tr:hover td { background: var(--hover); }
.row-selected td { background: var(--selection) !important; }
.row-done .title-text { color: var(--muted); }
.row-overdue td { background: color-mix(in srgb, var(--danger) 6%, transparent); }
.row-overdue.row-selected td { background: var(--selection) !important; }
.ta-center { text-align: center; }
/* done 列：完成圆钮 + 行选择复选框并排（序号列已去掉） */
td.ta-center input[type="checkbox"] { margin: 0 3px; vertical-align: middle; }
.row-select { accent-color: var(--primary); cursor: pointer; }
.title-cell { white-space: normal; }
.title-text { margin-right: 6px; }
/* 定时图标：只给已设定时的任务显示（未定时走行右键「定时…」入口）。 */
.sch-btn {
    border: none; background: transparent; padding: 0 4px; margin-right: 6px;
    display: inline-flex; align-items: center; line-height: 1;
    cursor: pointer; color: var(--primary); vertical-align: 1px;
}
.sch-btn:hover { color: var(--primary-strong); }
.sch-ico { width: 13px; height: 13px; }
.schedule-row td { padding: 4px 10px 10px 42px; }
.schedule-panel {
    display: flex; align-items: flex-start; gap: 10px;
    padding: 10px 12px; border: 1px solid var(--border); border-radius: 10px;
    background: color-mix(in srgb, var(--bg) 45%, var(--card));
}
.sch-close { flex-shrink: 0; align-self: flex-start; margin-top: 2px; }
.title-link {
    border: none;
    background: transparent;
    padding: 0;
    font: inherit;
    color: inherit;
    cursor: pointer;
    text-align: left;
    font-weight: 500;
}
.title-link:hover { color: var(--primary); }
.badge {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    font-size: 11px;
    color: var(--primary);
    background: var(--primary-soft);
    border: none;
    border-radius: 999px;
    padding: 0 7px;
    margin-right: 4px;
    vertical-align: 1px;
}
/* 徽标内的小图标（评论气泡 / 图片 / 附件），随文字色与字号走 */
.badge-ico { width: 11px; height: 11px; flex-shrink: 0; }
.desc { white-space: nowrap; }
.muted { color: var(--muted); }
.placeholder { color: var(--faint); }
.primary-text { color: var(--primary); }
.danger-text { color: var(--danger); }
.pill.high { background: var(--danger-bg); color: var(--danger); }
.pill.mid { background: var(--warn-bg); color: var(--warn-text); }
.pill.low { background: var(--primary-soft); color: var(--primary); }
.custom-cell { cursor: text; min-width: 80px; }
.editable-cell { cursor: text; }
.editable-cell select.cell-editor,
.custom-cell select.cell-editor { cursor: pointer; }
select.cell-editor[multiple] { height: auto; padding: 2px 4px; }
.cell-editor { width: 100%; min-width: 100px; }
.action-cell { white-space: nowrap; }
.group-head td {
    background: color-mix(in srgb, var(--hover) 92%, transparent);
    color: var(--muted);
    font-weight: 600;
    font-size: 12px;
    position: sticky;
    top: 33px;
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
input[type="checkbox"] { width: 15px; height: 15px; accent-color: var(--primary); cursor: pointer; vertical-align: -2px; }
input[type="checkbox"].done-check { accent-color: var(--primary); }

/* 三态状态按钮：待开始○ / 进行中◐ / 已完成✓ */
.st-btn {
    width: 20px;
    height: 20px;
    padding: 0;
    border: 1.5px solid var(--border-strong);
    border-radius: 50%;
    background: transparent;
    color: var(--muted);
    font-size: 12px;
    line-height: 1;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
    transition: all 120ms ease;
}
.st-btn:hover { border-color: var(--primary); color: var(--primary); }
.st-btn.st-pending:hover { border-color: var(--primary); color: var(--primary); }
.st-btn.st-active {
    border-color: var(--primary);
    color: var(--primary);
    background: var(--primary-soft);
}
.st-btn.st-done {
    border-color: var(--ok);
    color: var(--ok);
    background: var(--ok-bg);
}

/* 父子任务（2026-12-11）：子行缩进、展开箭头、进度徽标、行内添加子任务 */
/* 子行归属感：浅底 + 树形引导线。竖线与父行 ▾ 箭头同心（left 19px =
   td 内边距 10 + 箭头按钮宽一半 9）；子标题文字与父标题文字同起点
  （27px ≈ 10 + 箭头按钮实测宽 17），呈现「包含」而非仅位移。 */
.row-child td { background: color-mix(in srgb, var(--hover) 45%, transparent); }
.row-child .title-cell {
    position: relative;
    padding-left: 27px;
}
.row-child .title-cell::before {
    content: "";
    position: absolute;
    left: 19px;
    top: 2px;
    bottom: 2px;
    width: 2px;
    border-radius: 1px;
    background: color-mix(in srgb, var(--primary) 24%, transparent);
}
.row-child:hover td { background: color-mix(in srgb, var(--primary) 8%, var(--hover)); }
.expand-btn {
    border: none;
    background: none;
    cursor: pointer;
    color: var(--muted);
    font-size: 11px;
    padding: 2px 4px;
    line-height: 1;
}
.expand-btn:hover { color: var(--primary); }
.sub-progress { background: var(--hover, var(--border)); color: var(--muted); }
.sub-progress.sub-done { background: var(--ok-bg); color: var(--ok); }
/* ---------- 行右键菜单 ---------- */
.row-ctx-overlay { position: fixed; inset: 0; z-index: 90; }
.row-ctx-menu {
    position: fixed;
    z-index: 91;
    min-width: 148px;
    padding: 4px;
    display: flex;
    flex-direction: column;
    gap: 2px;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    box-shadow: var(--shadow-md);
}
.row-ctx-item {
    height: 28px;
    padding: 0 10px;
    border: 0;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--text);
    font-size: 12.5px;
    text-align: left;
    cursor: pointer;
}
.row-ctx-item:hover { background: var(--hover); }
.row-ctx-item.danger { color: var(--danger, #e5484d); }
.row-ctx-item.danger:hover { background: color-mix(in srgb, var(--danger, #e5484d) 12%, transparent); }

/* ---------- 添加子任务弹窗 ---------- */
.child-modal-scrim {
    position: fixed;
    inset: 0;
    z-index: 200;
    background: rgba(0, 0, 0, 0.4);
    display: grid;
    place-items: center;
}
.child-modal {
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 10px;
    padding: 16px 18px;
    width: min(380px, 92vw);
    display: flex;
    flex-direction: column;
    gap: 10px;
    box-shadow: 0 12px 40px rgba(0, 0, 0, 0.35);
}
.child-modal-title { margin: 0; font-size: 14px; font-weight: 600; }
.child-modal-parent {
    margin: 0; font-size: 12px; color: var(--muted);
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.child-modal-input { font-size: 13px; }
.child-modal-actions { display: flex; justify-content: flex-end; gap: 8px; }
</style>
