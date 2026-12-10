<script setup lang="ts">
// 日历三视图（日/周/月）：按 [开始, 到期] 闭区间上历 + 完成日额外上历。
// 点日期格 → 日视图；点任务块 → 详情抽屉（编辑/动态/附件）。
import { computed, onMounted, ref } from "vue";
import type { Task } from "../format";
import { CalendarRange } from "../wailsjs/todo-mcp/app/guiweb/taskservice";
import {
    CAL_VIEWS, CAL_VIEW_LABELS, WEEKDAYS, bucketTasks, monthTitle, rangeMs, rangeTitle,
    visibleDays, type CalView,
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

async function load() {
    loading.value = true;
    try {
        const [from, to] = rangeMs(days.value);
        const list = await CalendarRange(from, to);
        tasks.value = (list ?? []).filter(Boolean) as unknown as Task[];
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        loading.value = false;
    }
}

const buckets = computed(() => bucketTasks(days.value, tasks.value));
const title = computed(() => (view.value === "month" ? monthTitle(month.value) : rangeTitle(days.value)));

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

onMounted(() => {
    void load();
});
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

        <div v-if="loading" class="loading">加载中…</div>
        <div v-else class="cal-grid" :class="`view-${view}`">
            <div v-if="view === 'month'" v-for="w in WEEKDAYS" :key="w" class="weekday-head">周{{ w }}</div>
            <div
                v-for="(d, i) in days"
                :key="d.toISOString()"
                class="day-cell"
                :class="{ 'other-month': view === 'month' && !inMonth(d), 'is-today': isToday(d), 'is-selected': isSelected(d) }"
                @click="gotoDay(d)"
            >
                <div class="day-head">
                    <span class="day-num">{{ d.getDate() }}</span>
                    <span v-if="isToday(d)" class="today-tag">今天</span>
                </div>
                <div class="day-tasks">
                    <button
                        v-for="t in buckets[i].slice(0, MAX_PER_CELL)"
                        :key="t.ID"
                        class="task-chip"
                        :class="{ done: t.Status === 2, overdue: t.DueAt !== null && t.DueAt < Date.now() && t.Status !== 2 }"
                        :title="t.Title"
                        @click.stop="openDetail(t)"
                    >{{ t.Title }}</button>
                    <button v-if="buckets[i].length > MAX_PER_CELL" class="more" @click.stop="gotoDay(d)">+{{ buckets[i].length - MAX_PER_CELL }} 更多</button>
                </div>
                <!-- 右下角：当天任务数 + 闲/一般/忙碌像素图标 -->
                <div class="day-foot">
                    <span
                        class="load-icon"
                        :class="`load-${dayLoads[i].level}`"
                        :title="`${dayLoads[i].label}：${dayLoads[i].count} 个未完成`"
                    />
                    <span class="load-text">{{ dayLoads[i].label }} · {{ dayLoads[i].count }}</span>
                </div>
            </div>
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
.loading { padding: 20px; color: var(--muted); }
.cal-grid { flex: 1; min-height: 0; overflow: auto; display: grid; gap: 1px; background: var(--border); border: 1px solid var(--border); border-radius: var(--radius); }
.cal-grid.view-month { grid-template-columns: repeat(7, minmax(120px, 1fr)); grid-auto-rows: minmax(90px, 1fr); }
.cal-grid.view-week { grid-template-columns: repeat(7, minmax(120px, 1fr)); grid-auto-rows: minmax(300px, 1fr); }
.cal-grid.view-day { grid-template-columns: 1fr; grid-auto-rows: 1fr; }
.weekday-head { background: var(--card); padding: 5px 8px; font-size: 12px; color: var(--muted); font-weight: 600; }
.day-cell { background: var(--card); padding: 5px 6px; cursor: pointer; overflow: hidden; display: flex; flex-direction: column; }
.day-cell:hover { background: var(--hover); }
.day-cell.other-month { background: color-mix(in srgb, var(--card) 85%, var(--bg)); }
.day-cell.is-today { box-shadow: inset 0 0 0 2px var(--primary); }
.day-cell.is-selected { background: var(--selection); }
.day-head { display: flex; align-items: center; gap: 6px; margin-bottom: 3px; }
.day-num { font-size: 12px; font-weight: 600; }
.today-tag { font-size: 10px; color: var(--primary); }
.day-tasks { display: flex; flex-direction: column; gap: 2px; }
.task-chip { display: block; width: 100%; text-align: left; font-size: 11px; padding: 2px 5px; border: none; border-radius: 3px; background: var(--hover); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.task-chip.done { color: var(--muted); }
.task-chip.overdue { color: var(--danger); }
.more { border: none; background: transparent; color: var(--primary); font-size: 11px; text-align: left; padding: 1px 5px; }

/* 右下角负荷角标：数量 + 闲/一般/忙碌像素图标（沉底靠右） */
.day-foot { margin-top: auto; padding-top: 3px; display: flex; align-items: center; justify-content: flex-end; gap: 4px; }
.load-text { font-size: 10px; color: var(--muted); line-height: 1; }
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
.load-busy.load-icon { color: var(--danger); }
</style>
