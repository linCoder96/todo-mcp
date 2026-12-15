// 中央状态（M1 清单页）：偏好、字段、查询结果、行选择、列显隐、错误提示。
// 旧 GUI 的 model 单例对应物；写操作后统一经 notify 广播回路刷新。
import { reactive, ref, watch } from "vue";
import { Events } from "@wailsio/runtime";
import * as api from "./wailsjs/todo-mcp/app/guiweb/taskservice";
import type { Field, Task } from "./format";
import { buildListQuery, type QueryState, type Tab, TABS, type FilterCond } from "./query";
import { initFromPrefs } from "./theme";
import { fontFamily, fontScale, initAppearance } from "./appearance";
import { LAST_CHECK_KEY, shouldCheckToday, updateDone, updateProgress } from "./updater";
import { parseNL, parseNLBatch } from "./nlparse";
import { bytesToBase64 } from "./clipboard";

export interface Group {
    Key: string;
    Label: string;
    Tasks: Task[];
}

export interface ListResult {
    Total: number;
    Tasks: Task[];
    Groups: Group[] | null;
}

const COLS_STORAGE_KEY = "todo-mcp.hiddenCols";

// prefsStatusTab 初始从后端偏好读出后再应用到 tab（init 时序）。
const state = reactive({
    booted: false,
    tab: "全部" as Tab,
    conds: [] as FilterCond[],
    sortField: "",
    sortDesc: false,
    groupBy: "",
    search: "",
    calendarView: "month" as string,
});

const fields = ref<Field[]>([]);
const result = ref<ListResult>({ Total: 0, Tasks: [], Groups: null });
const loading = ref(false);
const toasts = ref<{ id: number; text: string; kind: "error" | "ok" }[]>([]);
const selection = ref<Set<string>>(new Set());
const hiddenCols = ref<Set<string>>(loadHiddenCols());

let toastSeq = 0;
let saveTimer: ReturnType<typeof setTimeout> | null = null;
let searchTimer: ReturnType<typeof setTimeout> | null = null;

function loadHiddenCols(): Set<string> {
    try {
        const raw = localStorage.getItem(COLS_STORAGE_KEY);
        if (raw) return new Set(JSON.parse(raw) as string[]);
    } catch {
        // 损坏的本地偏好按全显处理
    }
    return new Set();
}

function persistHiddenCols() {
    try {
        localStorage.setItem(COLS_STORAGE_KEY, JSON.stringify([...hiddenCols.value]));
    } catch {
        // localStorage 不可用时静默（列显隐是会话级体验，非关键数据）
    }
}

export function toast(text: string, kind: "error" | "ok" = "error") {
    const id = ++toastSeq;
    toasts.value.push({ id, text, kind });
    setTimeout(() => {
        toasts.value = toasts.value.filter((t) => t.id !== id);
    }, kind === "error" ? 6000 : 2000);
}

function report(err: unknown, prefix = "") {
    const text = err instanceof Error ? err.message : String(err);
    toast(prefix ? `${prefix}: ${text}` : text);
}

// ---------- 查询 ----------

export async function refresh() {
    loading.value = true;
    try {
        const res = await api.QueryTasks(buildListQuery(state) as never);
        result.value = res as unknown as ListResult;
        pruneSelection();
    } catch (err) {
        report(err, "查询失败");
    } finally {
        loading.value = false;
    }
}

// ---------- 偏好（防抖保存） ----------

function schedulePrefsSave() {
    if (saveTimer) clearTimeout(saveTimer);
    saveTimer = setTimeout(async () => {
        try {
            await api.SavePrefs({
                status_tab: state.tab === "全部" ? "" : state.tab,
                conds: state.conds,
                sort_field: state.sortField,
                sort_desc: state.sortDesc && state.sortField !== "",
                group_by: state.groupBy,
                calendar_view: state.calendarView,
                theme_mode: (document.documentElement.dataset.theme ?? "system"),
                // 外观（2026-12-14）：字体/字号真源在 appearance.ts，与主题同一次全量落库。
                font_family: fontFamily.value,
                font_scale: fontScale.value,
            } as never);
        } catch (err) {
            report(err, "保存偏好失败");
        }
    }, 400);
}

// savePrefsSoon 供外部模块（如顶栏主题快捷按钮）触发一次防抖保存——
// 主题翻转已写 data-theme，这里按既有全量口径落库（theme_mode 从 dataset 读）。
export function savePrefsSoon() {
    schedulePrefsSave();
}

// ---------- 选择 ----------

function pruneSelection() {
    const alive = new Set(result.value.Tasks.map((t) => t.ID));
    for (const g of result.value.Groups ?? []) {
        for (const t of g.Tasks) alive.add(t.ID);
    }
    const next = new Set([...selection.value].filter((id) => alive.has(id)));
    if (next.size !== selection.value.size) selection.value = next;
}

export function toggleSelect(id: string, checked: boolean) {
    const next = new Set(selection.value);
    if (checked) next.add(id);
    else next.delete(id);
    selection.value = next;
}

// selectIds 按给定 id 集合设置选中（2026-12-11 父子任务：全选/范围选择只作用于
// 可见行——折叠的子任务不该被批量操作波及，见 TaskTable 的可见行序列）。
export function selectIds(ids: string[]) {
    selection.value = new Set(ids);
}

export function clearSelection() {
    selection.value = new Set();
}

// flatTasks 展平视图行（分组模式按组序；平铺模式即 Tasks）。
export function flatTasks(): Task[] {
    if (result.value.Groups && result.value.Groups.length > 0) {
        return result.value.Groups.flatMap((g) => g.Tasks);
    }
    return result.value.Tasks;
}

// ---------- 列显隐 ----------

export function isColHidden(key: string): boolean {
    return hiddenCols.value.has(key);
}

export function toggleCol(key: string, show: boolean) {
    const next = new Set(hiddenCols.value);
    if (show) next.delete(key);
    else next.add(key);
    hiddenCols.value = next;
    persistHiddenCols();
}

// ---------- 状态与偏好写入（供面板调用） ----------

export function viewState(): QueryState {
    return { ...state };
}

export function setTab(tab: Tab) {
    if (state.tab === tab) return;
    state.tab = tab;
    // 归档页签保证归档时间列可见（该列只在归档语境有意义）。
    if (tab === "已归档" && hiddenCols.value.has("archived_at")) {
        toggleCol("archived_at", true);
    }
    clearSelection();
    schedulePrefsSave();
    refresh();
}

export function setConds(conds: FilterCond[]) {
    state.conds = conds;
    schedulePrefsSave();
    refresh();
}

export function setSort(field: string, desc: boolean) {
    state.sortField = field;
    state.sortDesc = desc && field !== "";
    schedulePrefsSave();
    refresh();
}

// toggleSort 列头点击循环：无 → 升序 → 降序 → 无。
export function toggleSort(field: string) {
    if (state.sortField !== field) {
        setSort(field, false);
    } else if (!state.sortDesc) {
        setSort(field, true);
    } else {
        setSort("", false);
    }
}

// setCalendarView 日历档位（与 ViewPrefs.CalendarView 持久化）。
export function setCalendarView(view: string) {
    state.calendarView = view;
    schedulePrefsSave();
}

export function setGroupBy(field: string) {
    state.groupBy = field;
    schedulePrefsSave();
    refresh();
}

export function setSearch(text: string) {
    state.search = text;
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(refresh, 200);
}

// ---------- 写操作 ----------

export async function quickCreate(title: string): Promise<string | null> {
    try {
        const task = await api.QuickCreate(title);
        await refresh();
        return task?.ID ?? null;
    } catch (err) {
        report(err, "新建失败");
        return null;
    }
}

// nlCreate 自然语言快速新建（2026-12-09 方向B1）：先用 nlparse 把一句话拆成
// 草稿（标题 + 可选优先级 + 可选到期），再决定走哪条创建路径——纯标题复用
// QuickCreate（原路径），带时间/优先级则经 CreateTask 一次建全，省一次更新往返。
// 语音输入复用同一入口：将来 ASR 把语音转文字后调本函数即可，解析语义集中在此。
// 返回新建任务 id（2026-12-10 粘贴暂存 chips 回车后随任务入库需要），失败 null。
export async function nlCreate(text: string): Promise<string | null> {
    const draft = parseNL(text);
    const title = draft.title.trim();
    if (!title) return null;
    // 无附加字段 → 原快捷新建（保持旧行为，仅填标题，其余字段后续补）
    if (draft.priority === undefined && draft.dueAt === null) {
        return quickCreate(title);
    }
    try {
        const task = await api.CreateTask({
            Title: title,
            Description: null,
            Priority: draft.priority ?? 0,
            DueAt: draft.dueAt,
            StartAt: null,
            Values: undefined,
        } as never);
        await refresh();
        return task?.ID ?? null;
    } catch (err) {
        report(err, "新建失败");
        return null;
    }
}

// nlCreateBatch 一句话建多条（2026-12-15 方向B1）：parseNLBatch 拆段后逐条
// 复用 nlCreate 的创建口径（纯标题 quickCreate / 带字段 CreateTask），单条失败
// 经 nlCreate 内部 report 提示但不阻断其余；末尾统一 refresh 一次。返回本次
// 新建成功的 id 列表（供 QuickAdd 报「已建 N 条」与粘贴附件挂到首条）。
export async function nlCreateBatch(text: string): Promise<string[]> {
    const drafts = parseNLBatch(text);
    const ids: string[] = [];
    for (const draft of drafts) {
        const title = draft.title.trim();
        if (!title) continue;
        // 单条草稿直接走 CreateTask/quickCreate，与 nlCreate 同口径；
        // 此处不调用 nlCreate(text)（它会整段重解析），而是按已拆好的 draft 建。
        try {
            let task;
            if (draft.priority === undefined && draft.dueAt === null) {
                task = await api.QuickCreate(title);
            } else {
                task = await api.CreateTask({
                    Title: title,
                    Description: null,
                    Priority: draft.priority ?? 0,
                    DueAt: draft.dueAt,
                    StartAt: null,
                    Values: undefined,
                } as never);
            }
            if (task?.ID) ids.push(task.ID);
        } catch (err) {
            report(err, "新建失败");
        }
    }
    if (ids.length > 0) await refresh();
    return ids;
}

// createSubtask 在父任务下新建子任务（2026-12-11 父子任务，TaskTable 行内
// 输入行入口）：仅传标题 + ParentID，其余字段默认（新建默认待开始）。
// 单层口径校验在 store（父须顶层/未完成/未归档），违规经 toast 报中文错误。
export async function createSubtask(parentId: string, title: string): Promise<boolean> {
    const trimmed = title.trim();
    if (!trimmed) return false;
    try {
        await api.CreateTask({
            Title: trimmed,
            Description: null,
            ParentID: parentId,
            Priority: 0,
            DueAt: null,
            StartAt: null,
            Values: undefined,
        } as never);
        await refresh();
        return true;
    } catch (err) {
        report(err, "新建子任务失败");
        return false;
    }
}

// ---------- 剪贴板粘贴暂存（2026-12-10 图片/文件粘贴，旧 GUI paste.go 的 web 版） ----------

// StagedAttach 暂存的粘贴项：快捷新建里先挂 chips，回车建任务后一并入库。
export interface StagedAttach {
    kind: "image" | "file";
    name: string;
    data: Uint8Array;
}

export const stagedAttachments = ref<StagedAttach[]>([]);

export function stageAttachments(items: StagedAttach[]) {
    if (items.length > 0) stagedAttachments.value.push(...items);
}

export function removeStagedAttachment(index: number) {
    stagedAttachments.value.splice(index, 1);
}

export function clearStagedAttachments() {
    stagedAttachments.value = [];
}

// attachToTask 把粘贴项直接入库到既有任务（详情抽屉 / 选中行粘贴路径）。
// 图片走 AddImageBytes、文件走 AddFileBytes（service []byte = base64 字符串）。
export async function attachToTask(taskId: string, items: StagedAttach[]): Promise<boolean> {
    let ok = true;
    for (const item of items) {
        const data = bytesToBase64(item.data);
        try {
            if (item.kind === "image") await api.AddImageBytes(taskId, item.name, data);
            else await api.AddFileBytes(taskId, item.name, data);
        } catch (err) {
            report(err, `附件 ${item.name} 添加失败`);
            ok = false;
        }
    }
    if (items.length > 0) await refresh();
    return ok;
}

// setFieldValue 行内编辑提交：有值=设置，清空=显式 null 删除该字段值。
// values 补丁只带当前键，其它自定义值不受影响（store 三态语义）。
export async function setFieldValue(taskId: string, fieldName: string, value: unknown | null): Promise<boolean> {
    try {
        await api.UpdateTask(taskId, { Values: { [fieldName]: value } } as never);
        await refresh();
        return true;
    } catch (err) {
        report(err);
        return false;
    }
}

// patchTask 通用部分更新（2026-12-10 行内编辑备注/优先级/截止共用）：
// 三态补丁字段直传（description/priority/due_at 等），语义同 update_task。
export async function patchTask(taskId: string, patch: Record<string, unknown>): Promise<boolean> {
    try {
        await api.UpdateTask(taskId, patch as never);
        await refresh();
        return true;
    } catch (err) {
        report(err);
        return false;
    }
}

export async function toggleDone(id: string, done: boolean) {
    try {
        await api.ToggleDone(id, done);
        await refresh();
    } catch (err) {
        report(err);
    }
}

// startTask 把待开始任务标记为进行中（三态 status=0→1）；GUI「开始」按钮入口。
export async function startTask(id: string) {
    try {
        await api.StartTask(id);
        await refresh();
    } catch (err) {
        report(err);
    }
}

export async function archiveTask(id: string, archive: boolean) {
    try {
        if (archive) await api.Archive(id);
        else await api.Unarchive(id);
        await refresh();
    } catch (err) {
        report(err);
    }
}

export async function removeTask(id: string) {
    try {
        await api.Remove(id);
        await refresh();
    } catch (err) {
        report(err);
    }
}

export async function batch(op: "complete" | "reopen" | "archive" | "unarchive" | "remove", ids: string[]) {
    if (ids.length === 0) return;
    try {
        switch (op) {
            case "complete": await api.BatchComplete(ids); break;
            case "reopen": await api.BatchReopen(ids); break;
            case "archive": await api.BatchArchive(ids); break;
            case "unarchive": await api.BatchUnarchive(ids); break;
            case "remove": await api.BatchRemove(ids); break;
        }
        clearSelection();
        await refresh();
    } catch (err) {
        await refresh(); // 失败即停后仍要对齐真实状态
        report(err, "批量操作失败");
    }
}

// ---------- 字段管理 ----------

export async function reloadFields() {
    try {
        fields.value = (await api.ListFields()) as unknown as Field[];
    } catch (err) {
        report(err, "字段加载失败");
    }
}

export async function createField(input: { name: string; type: string; display: string; choices: string[] }) {
    try {
        await api.CreateField({ Name: input.name, Type: input.type, Display: input.display, Options: input.choices, Position: fields.value.length } as never);
        await reloadFields();
        await refresh();
        return true;
    } catch (err) {
        report(err);
        return false;
    }
}

export async function updateField(id: string, patch: Record<string, unknown>) {
    try {
        await api.UpdateField(id, patch as never);
        await reloadFields();
        await refresh();
        return true;
    } catch (err) {
        report(err);
        return false;
    }
}

export async function removeField(id: string) {
    try {
        await api.RemoveField(id);
        await reloadFields();
        await refresh();
    } catch (err) {
        report(err);
    }
}

// ---------- 启动 ----------

export async function init() {
    if (state.booted) return;
    state.booted = true;
    try {
        const prefs = (await api.LoadPrefs()) as { status_tab?: string; conds?: FilterCond[]; sort_field?: string; sort_desc?: boolean; group_by?: string } | null;
        if (prefs) {
            if (prefs.sort_field) {
                state.sortField = prefs.sort_field;
                state.sortDesc = prefs.sort_desc === true;
            }
            if (prefs.group_by) state.groupBy = prefs.group_by;
            const extra = prefs as { calendar_view?: string; theme_mode?: string; font_family?: string; font_scale?: number };
            if (extra.calendar_view === "day" || extra.calendar_view === "week" || extra.calendar_view === "month") state.calendarView = extra.calendar_view;
            // 主题回填走共享模块（2026-12-11-theme-quick-toggle）：与顶栏/设置页同一真源。
            initFromPrefs(extra.theme_mode);
            // 字体与字号（2026-12-14）：损坏值在模块内兜底为默认。
            initAppearance(extra.font_family, extra.font_scale);
            if (Array.isArray(prefs.conds)) state.conds = prefs.conds;
            // 旧偏好存的「归档」归一化为新五分口径的「已归档」（2026-12-10 tab 五分）。
            const savedTab = prefs.status_tab === "归档" ? "已归档" : prefs.status_tab;
            const tab = TABS.find((t) => t === savedTab);
            if (tab) state.tab = tab;
        }
    } catch (err) {
        report(err, "偏好加载失败");
    }
    await reloadFields();
    await refresh();

    // MCP 进程外部写入 → Go 侧 2 秒探测 → 此事件 → 重查（保持选中行的勾选态）。
    Events.On("tasks:changed", () => {
        refresh();
    });

    // 到期提醒（方向C1）：Go 侧 remindLoop 扫到即将到期/新逾期经此事件推来，用
    // toast 展示（web 版无平台系统通知，走应用内事件零平台耦合）。
    Events.On("due:reminder", (ev: { data?: { title?: string; body?: string } }) => {
        const d = ev.data;
        if (d && d.body) toast(`${d.title ?? "到期提醒"}：${d.body}`, "ok");
    });

    // 更新进度/完成（Go 侧 update:progress / update:done；设置页「关于」卡片
    // 读 updater.ts 的共享 ref，切页签不丢进度状态）。
    Events.On("update:progress", (ev: { data?: { received?: number; total?: number } }) => {
        updateProgress.value = {
            received: ev.data?.received ?? 0,
            total: ev.data?.total ?? 0,
        };
    });
    Events.On("update:done", (ev: { data?: { version?: string } }) => {
        updateDone.value = ev.data?.version ?? "";
    });

    // 启动静默更新检查（R5）：每日至多一次（localStorage 节流），有新版 toast
    // 一次；开发构建/无网/限流等一律静默。手动检查（设置页按钮）不受节流限制。
    void silentUpdateCheck();
}

// silentUpdateCheck 后台执行：先记「本次已查」（防中途崩溃重复打扰），检查失败静默。
async function silentUpdateCheck() {
    const last = localStorage.getItem(LAST_CHECK_KEY);
    if (!shouldCheckToday(last, new Date())) return;
    try {
        localStorage.setItem(LAST_CHECK_KEY, new Date().toISOString());
        const appVersion = await api.AppVersion();
        if (!appVersion) return; // 开发构建：后端会拒检查，直接跳过
        const st = await api.CheckUpdate();
        if (st && st.has_update) {
            toast(`发现新版本 ${st.latest}：设置 → 关于 可一键更新`, "ok");
        }
    } catch {
        // 静默：无网/限流/后端异常都不打扰用户
    }
}

// watch 便于组件响应 selection 变化做批量条显隐（Vue 响应式集合）。
watch(selection, () => {}, { deep: true });

// 导出只读视图（组件用 computed 包装）。
export { state, fields, result, loading, toasts, selection, hiddenCols };
