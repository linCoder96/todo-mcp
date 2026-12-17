<script setup lang="ts">
// 日历三视图（日/周/月）：按 [开始, 到期] 闭区间上历 + 完成日额外上历。
// 点日期格 → 日视图；点任务块/议程行 → 详情抽屉（编辑/动态/附件）。
// 日视图是专门的议程版式（日期栏 + 分状态列表，不限条数）；月/周沿用格子。
import { computed, onMounted, onUnmounted, ref } from "vue";
import type { Task } from "../format";
import { dueFlags, PRIORITY_LABELS } from "../format";
import { formatClock } from "../chat-logic";
import { CalendarRange } from "../wailsjs/todo-mcp/app/guiweb/taskservice";
import {
    CAL_VIEWS, CAL_VIEW_LABELS, WEEKDAYS, bucketTasks, clockLabel, dayMoment, hasClock, monthTitle,
    packLanes, rangeMs, rangeTitle, visibleDays, type CalView,
} from "../calendar";
import { openDetail } from "../detail";
import { setCalendarView, state, toast } from "../state";

// 当前锚定日 / 月（本地零点）。
const selected = ref(new Date());
const month = ref(new Date());
// 视图档位与 ViewPrefs 双向：切换时存偏好。
// 视图档位存 ViewPrefs（state 加载后回填），computed 读状态。
const view = computed<CalView>({
    get: () => (state.calendarView === "day" || state.calendarView === "week" ? state.calendarView : "month"),
    set: (v) => setCalendarView(v),
});

const days = computed(() => visibleDays(view.value, selected.value, month.value));
const tasks = ref<Task[]>([]);
const loading = ref(false);
const MAX_PER_CELL = 5;

let loadSeq = 0;
async function load() {
    const seq = ++loadSeq;
    loading.value = true;
    try {
        const [from, to] = rangeMs(days.value);
        const list = await CalendarRange(from, to);
        if (seq !== loadSeq) return; // 期间又发了新请求，丢弃旧响应（防快速 shift 时旧数据回填）
        tasks.value = (list ?? []).filter(Boolean) as unknown as Task[];
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        if (seq === loadSeq) loading.value = false; // 只有最新一次请求负责收蒙层，旧的提前返回时别把新请求的蒙层提前拆了
    }
}

const buckets = computed(() => bucketTasks(days.value, tasks.value));
const title = computed(() => {
    if (view.value === "week") return rangeTitle(days.value);
    // 月/日都以月为标题：日视图的具体日期由议程版式的日期栏承载，标题不重复念一遍。
    return monthTitle(view.value === "month" ? month.value : day.value);
});

// 当天负荷：按未完成任务数分三档 → 闲/一般/忙碌（像素风图标 + 数量角标）。
// 未完成 = 待开始(0) 或 进行中(1)，即 Status !== 2；阈值 0-2 闲 / 3-5 一般 / 6+ 忙碌。
type Load = "idle" | "normal" | "busy";
const LOAD_LABEL: Record<Load, string> = { idle: "闲", normal: "一般", busy: "忙碌" };
interface DayLoad { level: Load; label: string; count: number }
const dayLoads = computed<DayLoad[]>(() =>
    buckets.value.map((b) => {
        const count = b.filter((t) => t.Status !== 2).length;
        const level: Load = count <= 2 ? "idle" : count <= 5 ? "normal" : "busy";
        return { level, label: LOAD_LABEL[level], count };
    }),
);

// ---------- 日视图议程 ----------

// 三态字形与用色，对齐任务表的三态按钮（○ 待开始 / ◐ 进行中 / ✓ 已完成）。
const ST_GLYPH = ["○", "◐", "✓"] as const;
const ST_CLS = ["pending", "active", "done"] as const;

const day = computed(() => days.value[0] ?? new Date());
const dayTasks = computed(() => buckets.value[0] ?? []);

// 行元信息：到期口径同 dueFlags——逾期红、今天靛蓝、未来灰、完成行显示完成时刻。
function dueMeta(t: Task): { text: string; cls: "danger" | "primary" | "muted" | "faint" } {
    if (t.Status === 2) return { text: t.CompletedAt ? formatClock(t.CompletedAt) : "", cls: "faint" };
    if (t.DueAt == null) return { text: "无到期", cls: "faint" };
    const { overdue, dueToday } = dueFlags(t);
    if (overdue) return { text: `已逾期 · ${formatClock(t.DueAt)}`, cls: "danger" };
    if (dueToday) return { text: `今天 · ${formatClock(t.DueAt)}`, cls: "primary" };
    return { text: formatClock(t.DueAt), cls: "muted" };
}

interface AgendaRow {
    task: Task;
    glyph: string;
    stCls: string;
    metaText: string;
    metaCls: string;
}
function rowsOf(status: number): AgendaRow[] {
    return dayTasks.value
        .filter((t) => t.Status === status)
        .map((t) => {
            const meta = dueMeta(t);
            return {
                task: t,
                glyph: ST_GLYPH[t.Status] ?? "",
                stCls: ST_CLS[t.Status] ?? "",
                metaText: meta.text,
                metaCls: meta.cls,
            };
        });
}
// 议程分组：进行中 → 待开始 → 已完成（空组不渲染）。
const dayGroups = computed(() => ([
    { key: "active", label: "进行中", rows: rowsOf(1) },
    { key: "pending", label: "待开始", rows: rowsOf(0) },
    { key: "done", label: "已完成", rows: rowsOf(2) },
]));
// 顶部状态构成（与底部状态条同一套点色语言）。
const dayStats = computed(() => {
    const list = dayTasks.value;
    const now = Date.now();
    return {
        pending: list.filter((t) => t.Status === 0).length,
        active: list.filter((t) => t.Status === 1).length,
        done: list.filter((t) => t.Status === 2).length,
        overdue: list.filter((t) => t.DueAt !== null && t.Status !== 2 && t.DueAt < now).length,
    };
});

function priorityClass(priority: number): string {
    return ["", "low", "mid", "high"][priority] ?? "";
}

function switchView(v: CalView) {
    view.value = v; // setter 写 state + 持久化偏好
    void load();
}

function shift(delta: number) {
    if (view.value === "month") {
        month.value = new Date(month.value.getFullYear(), month.value.getMonth() + delta, 1);
        selected.value = new Date(month.value.getFullYear(), month.value.getMonth(), 1);
    } else if (view.value === "week") {
        selected.value = new Date(selected.value.getFullYear(), selected.value.getMonth(), selected.value.getDate() + delta * 7);
    } else {
        selected.value = new Date(selected.value.getFullYear(), selected.value.getMonth(), selected.value.getDate() + delta);
    }
    void load();
}

function gotoDay(d: Date) {
    selected.value = d;
    month.value = d;
    if (view.value !== "day") switchView("day");
    else void load();
}

function today() {
    selected.value = new Date();
    month.value = new Date();
    void load();
}

const isToday = (d: Date) => d.toDateString() === new Date().toDateString();
const isSelected = (d: Date) => d.toDateString() === selected.value.toDateString();
const inMonth = (d: Date) => d.getMonth() === month.value.getMonth() && d.getFullYear() === month.value.getFullYear();
const isWeekend = (d: Date) => d.getDay() === 0 || d.getDay() === 6;

// 周视图「现在」红线：每分钟校准一次。
const nowPct = ref(0);
let nowTimer: number | undefined;
function tickNow() {
    const n = new Date();
    nowPct.value = Math.round(((n.getHours() * 60 + n.getMinutes()) / (24 * 60)) * 10000) / 100;
}

// ---------- 周视图时间轴 ----------
// 周视图格子纵向按一天 24h 排：任务条用其「当天时刻」算 top%（时刻源
// 开始 → 到期 → 完成，取第一个落在当天的，见 calendar.dayMoment；完成日
// 上历的任务只有完成时刻，也要按完成时刻排）。当天无时刻的（跨天但当天
// 非起止）落顶；时刻相邻的任务条按车道并排（calendar.packLanes）防重叠。
function dayTop(t: Task, day: Date): number {
    const ms = dayMoment(t, day);
    if (ms === null) return 0;
    const d = new Date(ms);
    return Math.round(((d.getHours() * 60 + d.getMinutes()) / (24 * 60)) * 100);
}

// 每个可见日的任务条布局（与 buckets 同构，超出 MAX_PER_CELL 的不参与）：
// top=顶部百分比，lane/lanes=车道位与车道总数（宽度按 1/lanes 均分）。
const weekLayout = computed(() =>
    days.value.map((d, i) => {
        const tops = buckets.value[i].slice(0, MAX_PER_CELL).map((t) => dayTop(t, d));
        const packed = packLanes(tops.map((top) => ({ top })));
        return tops.map((top, j) => ({ top, lane: packed[j].lane, lanes: packed[j].lanes }));
    }),
);

function chipStyle(i: number, j: number) {
    if (view.value !== "week") return undefined;
    const c = weekLayout.value[i]?.[j];
    if (!c) return undefined;
    const w = 100 / c.lanes;
    return { top: `${c.top}%`, left: `calc(${c.lane * w}% + 1px)`, width: `calc(${w}% - 2px)` };
}

// 任务块上的时间标签：带钟点才显示（本地 00:00 视为全天）；周视图车道
// ≥3 时列宽太窄，时间标签会把标题挤没，此时不显示。
function chipTime(t: Task, d: Date, i?: number, j?: number): string {
    const ms = dayMoment(t, d);
    if (ms === null || !hasClock(ms)) return "";
    if (i !== undefined && j !== undefined && view.value === "week") {
        const c = weekLayout.value[i]?.[j];
        if (c && c.lanes >= 3) return "";
    }
    return clockLabel(ms);
}

onMounted(() => {
    tickNow();
    nowTimer = window.setInterval(tickNow, 60_000);
    void load();
});
onUnmounted(() => window.clearInterval(nowTimer));
</script>

<template>
    <div class="calendar">
        <div class="cal-toolbar">
            <h2 class="cal-title">{{ title }}</h2>
            <div class="spacer" />
            <button class="small" @click="today">今天</button>
            <button class="small ghost" title="上一页" @click="shift(-1)">‹</button>
            <button class="small ghost" title="下一页" @click="shift(1)">›</button>
            <div class="view-tabs">
                <button
                    v-for="v in CAL_VIEWS"
                    :key="v"
                    class="small"
                    :class="{ active: view === v }"
                    @click="switchView(v)"
                >{{ CAL_VIEW_LABELS[v] }}</button>
            </div>
        </div>

        <div class="cal-body">
            <!-- 日视图：日期栏 + 议程列表 -->
            <div v-if="view === 'day'" class="day-agenda">
            <aside class="agenda-rail" :class="{ 'is-today': isToday(day) }">
                <span v-if="isToday(day)" class="rail-today">今天</span>
                <div class="rail-date">{{ day.getDate() }}</div>
                <div class="rail-wd">周{{ WEEKDAYS[(day.getDay() + 6) % 7] }}</div>
                <div class="rail-month">{{ day.getMonth() + 1 }} 月</div>
                <div class="rail-load" :title="`${dayLoads[0].label}：${dayLoads[0].count} 个未完成`">
                    <span class="load-icon" :class="`load-${dayLoads[0].level}`" />
                    <span class="rail-load-text">{{ dayLoads[0].label }} · {{ dayLoads[0].count }}</span>
                </div>
            </aside>
            <div class="agenda-main">
                <div v-if="dayTasks.length > 0" class="agenda-stats">
                    <span class="agenda-total">共 {{ dayTasks.length }} 条</span>
                    <span v-if="dayStats.pending > 0" class="agenda-stat"><i class="dot d-pending" aria-hidden="true"></i>待开始 {{ dayStats.pending }}</span>
                    <span v-if="dayStats.active > 0" class="agenda-stat"><i class="dot d-active" aria-hidden="true"></i>进行中 {{ dayStats.active }}</span>
                    <span v-if="dayStats.done > 0" class="agenda-stat"><i class="dot d-done" aria-hidden="true"></i>已完成 {{ dayStats.done }}</span>
                    <span v-if="dayStats.overdue > 0" class="agenda-stat agenda-overdue"><i class="dot d-danger" aria-hidden="true"></i>{{ dayStats.overdue }} 逾期</span>
                </div>
                <template v-else>
                    <div class="agenda-empty">
                        <span class="load-icon load-idle" aria-hidden="true" />
                        这天没有任务
                    </div>
                </template>
                <section v-for="g in dayGroups" :key="g.key">
                    <template v-if="g.rows.length > 0">
                        <h3 class="sec-head"><i class="dot" :class="`d-${g.key === 'done' ? 'done' : g.key === 'active' ? 'active' : 'pending'}`" aria-hidden="true"></i>{{ g.label }}<em>{{ g.rows.length }}</em></h3>
                        <button
                            v-for="r in g.rows"
                            :key="r.task.ID"
                            class="agenda-row"
                            :title="r.task.Title"
                            @click="openDetail(r.task)"
                        >
                            <span class="row-st" :class="`st-${r.stCls}`" aria-hidden="true">{{ r.glyph }}</span>
                            <span v-if="r.task.Recurrence" class="row-sch" title="定时任务" aria-label="定时任务">⏰</span>
                            <span class="row-title" :class="{ done: r.task.Status === 2 }">{{ r.task.Title }}</span>
                            <span v-if="r.metaText" class="row-meta" :class="`m-${r.metaCls}`">{{ r.metaText }}</span>
                            <span v-if="r.task.Priority > 0" class="pill" :class="priorityClass(r.task.Priority)">{{ PRIORITY_LABELS[r.task.Priority] }}</span>
                        </button>
                    </template>
                </section>
            </div>
        </div>

        <div v-else class="cal-grid" :class="`view-${view}`">
            <div
                v-for="(w, wi) in WEEKDAYS"
                :key="w"
                class="weekday-head"
                :class="{ 'is-today': view === 'week' && isToday(days[wi]) }"
            >
                <template v-if="view === 'month'">周{{ w }}</template>
                <template v-else>周{{ w }} <span class="wh-date">{{ days[wi]?.getDate() }}</span></template>
            </div>
            <div
                v-for="(d, i) in days"
                :key="d.toISOString()"
                class="day-cell"
                :class="{
                    'other-month': view === 'month' && !inMonth(d),
                    'is-today': isToday(d),
                    'is-selected': isSelected(d),
                    'is-weekend': isWeekend(d) && (view === 'week' || inMonth(d)),
                }"
                @click="gotoDay(d)"
            >
                <div class="day-head">
                    <span class="day-num">{{ d.getDate() }}</span>
                    <span v-if="isToday(d)" class="today-tag">今天</span>
                    <!-- 负荷角标上移与日期同排：闲/一般/忙碌像素图标 + 未完成数 -->
                    <span class="day-load" :title="`${dayLoads[i].label}：${dayLoads[i].count} 个未完成`">
                        <span class="load-icon" :class="`load-${dayLoads[i].level}`" />
                        <span v-if="dayLoads[i].count > 0" class="day-load-n">{{ dayLoads[i].count }}</span>
                    </span>
                </div>
                <div class="day-tasks">
                    <button
                        v-for="(t, j) in buckets[i].slice(0, MAX_PER_CELL)"
                        :key="t.ID"
                        class="task-chip"
                        :class="{ done: t.Status === 2, overdue: t.DueAt !== null && t.DueAt < Date.now() && t.Status !== 2 }"
                        :style="chipStyle(i, j)"
                        :title="t.Title"
                        @click.stop="openDetail(t)"
><i class="chip-dot" :class="`d-${ST_CLS[t.Status]}`" aria-hidden="true"></i><span v-if="t.Recurrence" class="chip-sch" aria-hidden="true">⏰</span><span class="chip-title">{{ t.Title }}</span><span v-if="chipTime(t, d, i, j)" class="chip-time">{{ chipTime(t, d, i, j) }}</span></button>
                    <button v-if="buckets[i].length > MAX_PER_CELL" class="more" @click.stop="gotoDay(d)">+{{ buckets[i].length - MAX_PER_CELL }} 更多</button>
                    <span
                        v-if="view === 'week' && isToday(d)"
                        class="now-line"
                        :style="{ top: nowPct + '%' }"
                        aria-hidden="true"
                    ></span>
                </div>
            </div>
        </div>
            <div v-if="loading" class="cal-loading">加载中…</div>
        </div>
    </div>
</template>

<style scoped>
.calendar { height: 100%; display: flex; flex-direction: column; padding: 10px 16px 16px; min-height: 0; }
.cal-toolbar { display: flex; align-items: center; gap: 6px; padding-bottom: 10px; }
.cal-title { font-size: 15px; margin: 0 8px 0 0; }
.spacer { flex: 1; }
.view-tabs { display: flex; gap: 2px; border: 1px solid var(--border); border-radius: var(--radius); padding: 2px; }
.view-tabs .active { background: var(--primary); color: var(--primary-text); border-color: var(--primary); }
/* 视图容器：加载时网格不再整体卸载重建，改为覆盖一层半透明蒙层防闪烁 */
.cal-body { position: relative; flex: 1; min-height: 0; display: flex; flex-direction: column; }
.cal-loading {
    position: absolute; inset: 0; z-index: 6;
    display: grid; place-items: center;
    background: color-mix(in srgb, var(--bg) 60%, transparent);
    color: var(--muted); font-size: 12px;
    border-radius: var(--radius);
    pointer-events: none;
}
.cal-grid { flex: 1; min-height: 0; overflow: auto; display: grid; gap: 1px; background: var(--border); border: 1px solid var(--border); border-radius: var(--radius); }
/* 首行是星期表头：auto 高；其余行走 minmax（原口径表头也被拉成 1fr，表头下空一大条） */
.cal-grid.view-month { grid-template-columns: repeat(7, minmax(0, 1fr)); grid-template-rows: auto; grid-auto-rows: minmax(96px, 1fr); }
.cal-grid.view-week { grid-template-columns: repeat(7, minmax(0, 1fr)); grid-template-rows: auto; grid-auto-rows: minmax(400px, 1fr); }
.weekday-head { background: var(--card); padding: 5px 8px; font-size: 12px; color: var(--muted); font-weight: 600; }
.weekday-head.is-today { color: var(--primary); }
.wh-date { color: var(--faint); font-weight: 500; margin-left: 2px; }
.day-cell { background: var(--card); padding: 5px 6px; cursor: pointer; overflow: hidden; display: flex; flex-direction: column; }
/* 周末淡色底（跨月的补齐格不加，避免和 other-month 叠色） */
.day-cell.is-weekend { background: color-mix(in srgb, var(--bg) 5%, var(--card)); }
.day-cell.other-month { background: color-mix(in srgb, var(--card) 85%, var(--bg)); }
/* hover 放在淡色底之后：等特异度下后者会盖掉 hover， weekend/other-month 也要有 hover 反馈 */
.day-cell:hover { background: var(--hover); }
.day-cell.is-today { box-shadow: inset 0 0 0 2px var(--primary); }
.day-cell.is-selected { background: var(--selection); }
/* 周视图：格子内任务条按时刻绝对定位（时间轴语义），时刻相邻按车道并排 */
.cal-grid.view-week .day-cell { position: relative; }
.cal-grid.view-week .day-tasks {
    position: absolute; inset: 28px 4px 4px;
    /* 小时网格线：24 格淡横线，让时间轴可读 */
    background: repeating-linear-gradient(
        to bottom,
        color-mix(in srgb, var(--border) 55%, transparent) 0 1px,
        transparent 1px calc(100% / 24)
    );
}
.cal-grid.view-week .task-chip {
    position: absolute;
    width: auto;
    box-shadow: 0 1px 3px rgba(16, 20, 40, 0.08);
}
.cal-grid.view-week .more { position: absolute; left: 4px; bottom: 2px; }
/* 周视图「现在」红线：落在今日列的当前时刻 */
.now-line {
    position: absolute; left: 0; right: 0; height: 2px; z-index: 3;
    background: var(--danger); border-radius: 1px;
    box-shadow: 0 1px 4px color-mix(in srgb, var(--danger) 55%, transparent);
    pointer-events: none;
}
.chip-dot { width: 5px; height: 5px; border-radius: 50%; flex-shrink: 0; background: var(--faint); }
.chip-dot.d-active { background: var(--primary); }
.chip-dot.d-done { background: var(--ok); }
.chip-title { flex: 1 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.chip-time { flex-shrink: 0; font-size: 9.5px; color: var(--faint); font-variant-numeric: tabular-nums; }
.day-head { display: flex; align-items: center; gap: 6px; margin-bottom: 3px; }
.day-num { font-size: 12px; font-weight: 600; }
.today-tag { font-size: 10px; color: var(--primary); }
.day-tasks { display: flex; flex-direction: column; gap: 2px; }
/* 任务条：状态色点 + 标题；逾期红左边框强调 */
.task-chip {
    display: flex; align-items: center; gap: 5px; width: 100%; text-align: left;
    font-size: 11px; padding: 2px 5px; border: none; border-radius: 3px;
    background: var(--hover);
    overflow: hidden; white-space: nowrap;
    transition: background .12s;
}
.task-chip:hover { background: color-mix(in srgb, var(--primary) 10%, var(--hover)); }
.task-chip.done { color: var(--muted); }
.task-chip.overdue { color: var(--danger); }
.chip-sch { margin-right: 3px; }
.row-sch { flex-shrink: 0; font-size: 12px; line-height: 1; }
.more { border: none; background: transparent; color: var(--primary); font-size: 11px; text-align: left; padding: 1px 5px; }

/* 负荷角标：与日期号同排（像素图标 + 未完成数），不再孤悬右下角 */
.day-load {
    margin-left: auto;
    display: inline-flex; align-items: center; gap: 4px;
    color: var(--muted);
}
.day-load-n { font-size: 10px; font-variant-numeric: tabular-nums; }
/* 像素图标：一个 3px 点阵，用 box-shadow 在 4x4 网格上点亮像素拼出图标。
   闲=单点（空） 一般=横条 中 忙碌=堆叠满（满） */
.load-icon {
    width: 3px;
    height: 3px;
    flex-shrink: 0;
    image-rendering: pixelated;
}
/* 闲：低位一个孤点 */
.load-idle { background: transparent; box-shadow: 3px 6px 0 currentColor; color: var(--ok); }
/* 一般：中间横排三点 */
.load-normal { background: transparent; box-shadow:
    0 6px 0 currentColor, 3px 6px 0 currentColor, 6px 6px 0 currentColor; color: var(--warn-text); }
/* 忙碌：两层堆叠（上 3 + 下 3）填满 */
.load-busy { background: transparent; box-shadow:
    0 3px 0 currentColor, 3px 3px 0 currentColor, 6px 3px 0 currentColor,
    0 6px 0 currentColor, 3px 6px 0 currentColor, 6px 6px 0 currentColor; color: var(--danger); }

/* ---------- 日视图：日期栏 + 议程列表 ---------- */
.day-agenda {
    flex: 1; min-height: 0;
    display: flex;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    overflow: hidden;
}
.agenda-rail {
    flex: 0 0 138px;
    display: flex; flex-direction: column; align-items: center; justify-content: center;
    gap: 2px; padding: 16px 10px;
    border-right: 1px solid var(--border);
    background: color-mix(in srgb, var(--bg) 55%, var(--card));
}
.rail-today {
    font-size: 10.5px; color: var(--primary);
    background: var(--primary-soft);
    border: 1px solid color-mix(in srgb, var(--primary) 40%, transparent);
    border-radius: 999px; padding: 1px 9px; margin-bottom: 4px;
}
.rail-date {
    font-size: 42px; font-weight: 700; letter-spacing: -0.02em; line-height: 1.1;
    color: var(--text);
    font-variant-numeric: tabular-nums;
}
.agenda-rail.is-today .rail-date { color: var(--primary); }
.rail-wd { font-size: 13px; font-weight: 600; color: var(--text); }
.rail-month { font-size: 11.5px; color: var(--faint); }
.rail-load {
    display: inline-flex; align-items: center; gap: 6px;
    margin-top: 14px; padding: 3px 10px;
    border: 1px solid var(--border); border-radius: 999px;
    background: var(--hover);
    font-size: 10.5px; color: var(--muted);
}
.rail-load-text { line-height: 1; }
.agenda-main { flex: 1; min-width: 0; overflow-y: auto; padding: 12px 16px 16px; display: flex; flex-direction: column; }
.agenda-stats {
    display: flex; align-items: center; gap: 14px;
    font-size: 11.5px; color: var(--muted);
    font-variant-numeric: tabular-nums;
    padding: 2px 2px 10px;
    border-bottom: 1px solid var(--border);
    margin-bottom: 4px;
}
.agenda-total { color: var(--text); font-weight: 600; }
.agenda-stat { display: inline-flex; align-items: center; gap: 5px; white-space: nowrap; }
/* d-* 点色复用 App 全局 .dot 系列；逾期红是本页补的档位 */
.dot.d-danger { background: var(--danger); }
.agenda-overdue { color: var(--danger); font-weight: 500; }
.sec-head {
    display: flex; align-items: center; gap: 6px;
    margin: 12px 2px 4px;
    font-size: 11.5px; font-weight: 600; color: var(--muted);
}
.sec-head:first-of-type { margin-top: 8px; }
.sec-head em { font-style: normal; color: var(--faint); font-variant-numeric: tabular-nums; }
.agenda-row {
    display: flex; align-items: center; gap: 10px;
    width: 100%; text-align: left;
    padding: 8px 10px; border-radius: 9px;
    border: 1px solid transparent; background: none; cursor: pointer;
    transition: background .12s ease, border-color .12s ease;
}
.agenda-row:hover { background: var(--hover); border-color: var(--border); }
.row-st { width: 18px; text-align: center; font-size: 14px; line-height: 1; flex-shrink: 0; color: var(--faint); }
.row-st.st-active { color: var(--primary); }
.row-st.st-done { color: var(--ok); }
.row-title {
    flex: 1; min-width: 0;
    font-size: 13px; color: var(--text);
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.row-title.done { color: var(--muted); }
.row-meta { font-size: 11.5px; font-variant-numeric: tabular-nums; flex-shrink: 0; }
.m-danger { color: var(--danger); font-weight: 500; }
.m-primary { color: var(--primary); }
.m-muted { color: var(--muted); }
.m-faint { color: var(--faint); }
.pill.high { background: var(--danger-bg); color: var(--danger); }
.pill.mid { background: var(--warn-bg); color: var(--warn-text); }
.pill.low { background: var(--primary-soft); color: var(--primary); }
.agenda-empty {
    margin: auto;
    display: flex; flex-direction: column; align-items: center; gap: 12px;
    color: var(--faint); font-size: 12.5px;
}
@media (max-width: 620px) { .agenda-rail { display: none; } }
</style>
