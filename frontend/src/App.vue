<script setup lang="ts">
// M1 清单页骨架：状态页签 + 搜索 + 工具栏面板 → 快捷新建 → 表格 → 批量条/状态栏。
import { computed, onMounted, onBeforeUnmount, ref } from "vue";
import StatusTabs from "./components/StatusTabs.vue";
import QuickAdd from "./components/QuickAdd.vue";
import TaskTable from "./components/TaskTable.vue";
import ToolbarPanels from "./components/ToolbarPanels.vue";
import BatchBar from "./components/BatchBar.vue";
import Toasts from "./components/Toasts.vue";
import ConfirmModal from "./components/ConfirmModal.vue";
import CalendarView from "./components/CalendarView.vue";
import DashboardView from "./components/DashboardView.vue";
import NotesView from "./components/NotesView.vue";
import SettingsView from "./components/SettingsView.vue";
import EditDialog from "./components/EditDialog.vue";
import DetailDrawer from "./components/DetailDrawer.vue";
import ChatPanel from "./components/ChatPanel.vue";
import { loading, result, state, flatTasks, setSearch, clearSelection, selection, stageAttachments, attachToTask, toast, savePrefsSoon, setNavHandler, type StagedAttach } from "./state";
import { mode, resolvedTheme, toggleMode } from "./theme";
import { detailTaskId } from "./detail";
import { chatOpen, chatUnread, chatStreaming, openChat, closeChat } from "./chat";
import { badgeText } from "./chat-logic";
import { confirmState } from "./confirm";
import { classifyPaste, fileToBytes, MAX_PASTE_BYTES } from "./clipboard";

// 左侧主导航（navSections 移植：任务清单 / 日历 / 仪表盘 / 设置）。
const sections = ["任务清单", "日历", "仪表盘", "笔记", "设置"] as const;
const activeSection = ref<(typeof sections)[number]>("任务清单");

// Esc：确认框开着时归它自己管；AI 面板开着先关面板；否则取消行选择。
function onKeydown(e: KeyboardEvent) {
    if (e.key !== "Escape" || confirmState.value) return;
    if (chatOpen.value) {
        closeChat();
        return;
    }
    clearSelection();
}

// ---------- 主题快捷切换（2026-12-11-theme-quick-toggle） ----------
// topbar 一键翻转：图标反映当前生效主题（深色显示 ☀ 可切浅，反之 🌙）。
// 持久化复用 state.savePrefsSoon（其 theme_mode 字段从 data-theme 读，翻转即落库）。
const themeGlyph = computed(() => (resolvedTheme() === "dark" ? "☀" : "🌙"));
const themeTitle = computed(
    () => `切换主题（当前${resolvedTheme() === "dark" ? "深色" : "浅色"}${mode.value === "system" ? "，跟随系统" : ""}）`,
);
function onToggleTheme() {
    toggleMode();
    savePrefsSoon();
}

// ---------- 全局粘贴（2026-12-10 图片/文件，旧 GUI paste.go 的 web 版三入口） ----------
// 目标判定：快捷新建输入框聚焦 → 暂存 chips（回车建任务一并入库）；
// 详情抽屉开着 → 直接入该任务；恰选中一行 → 入该行任务。其余（含纯文本）走原生粘贴。
async function onPaste(e: ClipboardEvent) {
    const dt = e.clipboardData;
    if (!dt) return;
    const { images, files } = classifyPaste(dt);
    if (images.length === 0 && files.length === 0) return; // 纯文本 → 原生粘贴
    const target = e.target as HTMLElement | null;
    const inTextField = !!target?.closest?.("input, textarea, [contenteditable]");
    // 纯文本进文本框：交给原生（不拦）。图片/文件任何时候都接管。
    if (inTextField && images.length === 0 && files.length === 0) return;

    const items = await Promise.all([...images, ...files].map(async (f) => {
        const data = await fileToBytes(f);
        return { kind: (f.type.startsWith("image/") ? "image" : "file") as "image" | "file", name: f.name || (f.type.startsWith("image/") ? "粘贴图片.png" : "粘贴文件"), data };
    }));
    const oversized = items.filter((i) => i.data.byteLength > MAX_PASTE_BYTES);
    const fitting = items.filter((i) => i.data.byteLength <= MAX_PASTE_BYTES);
    if (oversized.length > 0) toast(`附件超过 50 MiB 上限：${oversized.map((i) => i.name).join("、")}`, "error");
    if (fitting.length === 0) { e.preventDefault(); return; }

    // 快捷新建输入框聚焦 → 暂存 chips（QuickAdd 提交时一并入库）
    if (inTextField && target?.closest?.(".quickadd")) {
        e.preventDefault();
        stageAttachments(fitting as StagedAttach[]);
        toast(`已暂存 ${fitting.length} 个粘贴项，回车随任务入库`, "ok");
        return;
    }
    // 详情抽屉开着 → 直接入该任务
    if (detailTaskId.value) {
        e.preventDefault();
        await attachToTask(detailTaskId.value, fitting as StagedAttach[]);
        toast(`已粘贴 ${fitting.length} 个附件到当前任务`, "ok");
        return;
    }
    // 恰选中一行 → 入该行任务
    if (selection.value.size === 1) {
        const taskId = [...selection.value][0];
        e.preventDefault();
        await attachToTask(taskId, fitting as StagedAttach[]);
        toast(`已粘贴 ${fitting.length} 个附件到选中任务`, "ok");
        return;
    }
    // 无目标：在快捷新建上方暂存（提示用户回车或先建任务）——与旧 GUI「无处可贴也给出路」一致
    e.preventDefault();
    stageAttachments(fitting as StagedAttach[]);
    toast(`已暂存 ${fitting.length} 个粘贴项：输入标题回车即随新任务入库`, "ok");
}
onMounted(() => {
    document.addEventListener("keydown", onKeydown);
    document.addEventListener("paste", onPaste);
    // 通知操作入口（如「发现新版本 → 去更新」）经 state.navigate 回调切页签；
    // 注册/注销成对，避免热重载残留旧闭包。
    setNavHandler((section) => {
        if ((sections as readonly string[]).includes(section)) activeSection.value = section as typeof activeSection.value;
    });
});
onBeforeUnmount(() => {
    document.removeEventListener("keydown", onKeydown);
    document.removeEventListener("paste", onPaste);
    setNavHandler(null);
});

// 底部状态条数据：当前视图（筛选后 flatTasks 同一口径）的状态构成 + 右侧上下文。
// 三态用色与表格三态按钮一致（faint=待开始 / primary=进行中 / ok=已完成），逾期用 danger。
const footerStats = computed(() => {
    const tasks = flatTasks();
    const now = Date.now();
    return {
        total: result.value.Total,
        pending: tasks.filter((t) => t.Status === 0).length,
        active: tasks.filter((t) => t.Status === 1).length,
        done: tasks.filter((t) => t.Status === 2).length,
        overdue: tasks.filter((t) => t.DueAt !== null && t.Status !== 2 && t.DueAt < now).length,
        conds: state.conds.length,
        search: state.search.trim(),
    };
});
</script>

<template>
    <div class="app">
        <nav class="sidebar">
            <div class="sidebar-brand">待办</div>
            <button
                v-for="sec in sections"
                :key="sec"
                class="nav-btn"
                :class="{ active: activeSection === sec }"
                @click="activeSection = sec"
            >{{ sec }}</button>
            <button
                class="nav-btn ai-btn"
                :class="{ active: chatOpen, busy: chatStreaming && !chatOpen }"
                title="AI 助手（对话操作待办）"
                @click="chatOpen ? closeChat() : openChat()"
            >
                ✦ AI 助手
                <!-- 面板关着时收到回复/出错：徽标 + 脉冲，明显提醒回来看 -->
                <span v-if="chatUnread > 0" class="ai-badge" aria-label="有新回复">{{ badgeText(chatUnread) }}</span>
            </button>
        </nav>
        <div v-if="activeSection === '任务清单'" class="main-panel">
        <header class="topbar">
            <div class="topbar-row">
                <!-- 品牌只在侧栏出现一次（sidebar-brand）；顶栏直接页签起头，
                     避免与侧栏、窗口标题三处重复「待办」。 -->
                <StatusTabs />
                <div class="search-box">
                    <svg class="search-icon" viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
                        <circle cx="7" cy="7" r="5" fill="none" stroke="currentColor" stroke-width="1.8"/>
                        <line x1="10.5" y1="10.5" x2="14" y2="14" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/>
                    </svg>
                    <input
                        class="search"
                        type="search"
                        placeholder="搜标题或备注"
                        :value="state.search"
                        @input="setSearch(($event.target as HTMLInputElement).value)"
                    />
                    <button
                        v-if="state.search.trim()"
                        class="search-clear"
                        aria-label="清空搜索"
                        @click="setSearch('')"
                    >×</button>
                </div>
                <button class="theme-toggle" :title="themeTitle" :aria-label="themeTitle" @click="onToggleTheme">
                    {{ themeGlyph }}
                </button>
            </div>
            <div class="topbar-row">
                <ToolbarPanels />
            </div>
        </header>
        <QuickAdd />
        <TaskTable class="table-area" />
        <footer class="statusbar">
            <span v-if="loading" class="sb-loading">加载中…</span>
            <template v-else>
                <div class="sb-left">
                    <span class="sb-total">共 {{ footerStats.total }} 条</span>
                    <span v-if="footerStats.pending > 0" class="sb-stat"><i class="dot d-pending" aria-hidden="true"></i>待开始 {{ footerStats.pending }}</span>
                    <span v-if="footerStats.active > 0" class="sb-stat"><i class="dot d-active" aria-hidden="true"></i>进行中 {{ footerStats.active }}</span>
                    <span v-if="footerStats.done > 0" class="sb-stat"><i class="dot d-done" aria-hidden="true"></i>已完成 {{ footerStats.done }}</span>
                    <span v-if="footerStats.overdue > 0" class="sb-stat sb-overdue"><i class="dot" aria-hidden="true"></i>{{ footerStats.overdue }} 逾期</span>
                </div>
                <div class="sb-right">
                    <span v-if="footerStats.conds > 0" class="sb-chip">已按 {{ footerStats.conds }} 个条件筛选</span>
                    <span v-if="footerStats.search" class="sb-chip">搜索 “{{ footerStats.search }}”</span>
                </div>
            </template>
        </footer>
        <BatchBar />
        </div>
        <CalendarView v-else-if="activeSection === '日历'" class="main-panel" />
        <DashboardView v-else-if="activeSection === '仪表盘'" class="main-panel" />
        <NotesView v-else-if="activeSection === '笔记'" class="main-panel" />
        <SettingsView v-else-if="activeSection === '设置'" class="main-panel" />
        <DetailDrawer />
        <ChatPanel />
        <EditDialog />
        <Toasts />
        <ConfirmModal />
    </div>
</template>

<style>
/* ============================================================================
   全局基底（2026-12-10 UI 设计优化）
   主题：靛蓝主色（冷静专注）+ 深空蓝黑深色主题，跟随系统，设置页可手动三态。
   类型：系统字体，负 tracking 标题 / 近 0 正文（apple-design §15）。
   材质：玻璃 chrome（侧栏/表头/浮条用 backdrop-filter）。
   动效：只在用户动作上——按压 pointer-down 反馈 + 过渡，尊重 reduced-motion。
   ============================================================================ */
:root {
    --bg: #f3f4f8;
    --bg-grad-a: #eef0f7;
    --bg-grad-b: #f6f7fb;
    --card: #ffffff;
    --text: #1a1d27;
    --muted: #5d6472;
    --faint: #9299a8;
    --border: #dcdfe8;
    --border-strong: #c9cdd9;
    --hover: #eceef5;
    --primary: #5b5bd6;
    --primary-strong: #4a4ac9;
    --primary-soft: rgba(91, 91, 214, 0.10);
    --primary-text: #ffffff;
    --danger: #d64545;
    --danger-bg: #fdecec;
    --ok: #1e9e57;
    --ok-bg: #e2f6ea;
    --warn-bg: #fdf3d8;
    --warn-text: #9a6b00;
    --selection: #e6e6fb;
    --shadow-sm: 0 1px 2px rgba(16, 20, 40, 0.05), 0 1px 3px rgba(16, 20, 40, 0.04);
    --shadow-md: 0 4px 14px rgba(16, 20, 40, 0.08);
    --radius: 8px;
    --radius-sm: 6px;
    --blur: blur(18px) saturate(160%);
}
@media (prefers-color-scheme: dark) {
    :root {
        --bg: #0b0e17;
        --bg-grad-a: #0b0e17;
        --bg-grad-b: #10131f;
        --card: #151827;
        --text: #e8eaf2;
        --muted: #9aa1b4;
        --faint: #666d80;
        --border: #262b3d;
        --border-strong: #343a52;
        --hover: #1d2133;
        --primary: #7d7cf0;
        --primary-strong: #9291f5;
        --primary-soft: rgba(125, 124, 240, 0.16);
        --primary-text: #0b0e17;
        --danger: #ff6b6b;
        --danger-bg: #3a1d22;
        --ok: #4cc38a;
        --ok-bg: #123224;
        --warn-bg: #3a2f14;
        --warn-text: #e0b64c;
        --selection: #23264a;
        --shadow-sm: 0 1px 2px rgba(0, 0, 0, 0.4), 0 1px 3px rgba(0, 0, 0, 0.3);
        --shadow-md: 0 6px 20px rgba(0, 0, 0, 0.5);
    }
}
/* 手动主题覆盖：data-theme 由设置页写入，覆盖 prefers-color-scheme 默认值 */
:root[data-theme="light"] {
    --bg: #f3f4f8; --bg-grad-a: #eef0f7; --bg-grad-b: #f6f7fb;
    --card: #ffffff; --text: #1a1d27; --muted: #5d6472;
    --faint: #9299a8; --border: #dcdfe8; --border-strong: #c9cdd9; --hover: #eceef5;
    --primary: #5b5bd6; --primary-strong: #4a4ac9; --primary-soft: rgba(91, 91, 214, 0.10);
    --primary-text: #ffffff; --danger: #d64545; --danger-bg: #fdecec;
    --ok: #1e9e57; --ok-bg: #e2f6ea; --warn-bg: #fdf3d8; --warn-text: #9a6b00;
    --selection: #e6e6fb; --shadow-sm: 0 1px 2px rgba(16, 20, 40, 0.05), 0 1px 3px rgba(16, 20, 40, 0.04);
    --shadow-md: 0 4px 14px rgba(16, 20, 40, 0.08);
}
:root[data-theme="dark"] {
    --bg: #0b0e17; --bg-grad-a: #0b0e17; --bg-grad-b: #10131f;
    --card: #151827; --text: #e8eaf2; --muted: #9aa1b4;
    --faint: #666d80; --border: #262b3d; --border-strong: #343a52; --hover: #1d2133;
    --primary: #7d7cf0; --primary-strong: #9291f5; --primary-soft: rgba(125, 124, 240, 0.16);
    --primary-text: #0b0e17; --danger: #ff6b6b; --danger-bg: #3a1d22;
    --ok: #4cc38a; --ok-bg: #123224; --warn-bg: #3a2f14; --warn-text: #e0b64c;
    --selection: #23264a; --shadow-sm: 0 1px 2px rgba(0, 0, 0, 0.4), 0 1px 3px rgba(0, 0, 0, 0.3);
    --shadow-md: 0 6px 20px rgba(0, 0, 0, 0.5);
}
* { box-sizing: border-box; }
html, body { height: 100%; }
body {
    margin: 0;
    /* 字体可在设置页「外观」配置（appearance.ts 写 --app-font），空则系统默认栈 */
    font-family: var(--app-font, "Segoe UI", "Microsoft YaHei", system-ui, sans-serif);
    font-size: 13px;
    letter-spacing: 0;
    background:
        radial-gradient(1200px 500px at 15% -10%, var(--bg-grad-a), transparent),
        radial-gradient(1000px 600px at 110% 110%, var(--bg-grad-b), transparent),
        var(--bg);
    background-attachment: fixed;
    color: var(--text);
    overflow: hidden;
    -webkit-font-smoothing: antialiased;
}
#app { height: 100vh; }
/* 字号档位 = 整体缩放（appearance.ts 写 --ui-scale）：先按 1/scale 排版再用
   transform 放大，视觉刚好铺满窗口；transform 同时把 fixed 浮层（抽屉/弹窗/
   toast）的包含块收到 .app 上，遮罩与居中仍按缩放后的界面计算。 */
.app {
    width: calc(100% / var(--ui-scale, 1));
    height: calc(100% / var(--ui-scale, 1));
    transform: scale(var(--ui-scale, 1));
    transform-origin: top left;
    display: flex;
    flex-direction: row;
}
.sidebar {
    width: 148px;
    flex-shrink: 0;
    background: color-mix(in srgb, var(--card) 78%, transparent);
    backdrop-filter: var(--blur);
    border-right: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    padding: 14px 10px;
    gap: 2px;
}
.sidebar-brand {
    font-weight: 700;
    font-size: 16px;
    letter-spacing: -0.02em;
    padding: 6px 12px 16px;
    display: flex;
    align-items: center;
    gap: 8px;
}
.sidebar-brand::before {
    content: "";
    width: 10px;
    height: 10px;
    border-radius: 3px;
    background: linear-gradient(135deg, var(--primary), var(--primary-strong));
    box-shadow: 0 0 0 3px var(--primary-soft);
    flex-shrink: 0;
}
.nav-btn {
    text-align: left;
    border-color: transparent;
    background: transparent;
    color: var(--muted);
    border-radius: var(--radius-sm);
    padding: 7px 12px;
    position: relative;
    transition: background 120ms ease, color 120ms ease;
}
.nav-btn:hover { background: var(--hover); color: var(--text); }
.nav-btn.active {
    background: var(--primary-soft);
    color: var(--primary);
    font-weight: 600;
}
.nav-btn.active::before {
    content: "";
    position: absolute;
    left: -10px;
    top: 50%;
    transform: translateY(-50%);
    width: 3px;
    height: 18px;
    border-radius: 999px;
    background: var(--primary);
}
/* AI 助手入口：与导航同列但视觉上稍微跳出来（主色描边，激活时填充） */
.nav-btn.ai-btn {
    position: relative;
    margin-top: auto;
    border: 1px solid color-mix(in srgb, var(--primary) 40%, transparent);
    color: var(--primary);
    font-weight: 600;
}
.nav-btn.ai-btn.active {
    background: var(--primary);
    color: var(--primary-text);
}
.nav-btn.ai-btn.active::before { display: none; }
/* 未读回复徽标：右上角主色圆点，脉冲放大吸引注意；数字 ≤9 显示，超出 9+。 */
.ai-badge {
    position: absolute; top: -6px; right: -6px;
    min-width: 16px; height: 16px;
    padding: 0 4px;
    display: grid; place-items: center;
    border-radius: 999px;
    background: var(--primary);
    color: var(--primary-text);
    font-size: 10px; font-weight: 700; line-height: 1;
    box-shadow: 0 0 0 2px var(--card);
    animation: ai-badge-pulse 1.4s ease-in-out infinite;
}
@keyframes ai-badge-pulse {
    0%, 100% { transform: scale(1); box-shadow: 0 0 0 2px var(--card); }
    50% { transform: scale(1.18); box-shadow: 0 0 0 2px var(--card), 0 0 10px color-mix(in srgb, var(--primary) 55%, transparent); }
}
/* 生成中（面板关着）：按钮呼吸，表示助手还在干活。 */
.nav-btn.ai-btn.busy {
    animation: ai-busy-breath 1.6s ease-in-out infinite;
}
@keyframes ai-busy-breath {
    0%, 100% { border-color: color-mix(in srgb, var(--primary) 40%, transparent); }
    50% { border-color: color-mix(in srgb, var(--primary) 85%, transparent); box-shadow: 0 0 8px color-mix(in srgb, var(--primary) 35%, transparent); }
}
.main-panel { flex: 1; min-width: 0; display: flex; flex-direction: column; }

/* 底部状态条：当前视图（筛选后）的任务构成 + 右侧上下文 chips。
   玻璃细条与顶栏页签同语言；三态用色对齐表格三态按钮。 */
.statusbar {
    flex-shrink: 0;
    display: flex; align-items: center; gap: 8px;
    min-height: 32px; padding: 4px 16px;
    border-top: 1px solid var(--border);
    background: color-mix(in srgb, var(--card) 82%, transparent);
    backdrop-filter: var(--blur);
    font-size: 11.5px; color: var(--muted);
    font-variant-numeric: tabular-nums;
}
.sb-left { display: flex; align-items: center; gap: 14px; min-width: 0; flex-wrap: wrap; }
.sb-total { color: var(--text); font-weight: 600; }
.sb-stat { display: inline-flex; align-items: center; gap: 5px; white-space: nowrap; }
.dot { width: 6px; height: 6px; border-radius: 50%; display: inline-block; flex-shrink: 0; }
.dot.d-pending { background: var(--faint); }
.dot.d-active { background: var(--primary); }
.dot.d-done { background: var(--ok); }
.sb-overdue { color: var(--danger); font-weight: 500; }
.sb-overdue .dot { background: var(--danger); }
.sb-right { margin-left: auto; display: flex; align-items: center; gap: 6px; min-width: 0; }
.sb-chip {
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 240px;
    border: 1px solid var(--border); border-radius: 999px;
    padding: 1px 9px; background: var(--hover);
}
button {
    font: inherit;
    color: var(--text);
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 5px 10px;
    cursor: pointer;
    transition: background 120ms ease, border-color 120ms ease, color 120ms ease, box-shadow 120ms ease;
}
button:hover { background: var(--hover); border-color: var(--border-strong); }
/* apple-design §1：反馈在 pointer-down，不是 release */
button:active { transform: scale(0.97); }
button.primary { background: var(--primary); color: var(--primary-text); border-color: var(--primary); }
button.primary:hover { background: var(--primary-strong); border-color: var(--primary-strong); }
button.ghost { border-color: transparent; background: transparent; color: var(--muted); }
button.ghost:hover { background: var(--hover); color: var(--text); border-color: transparent; }
button.danger-text { border-color: transparent; background: transparent; color: var(--danger); }
button.danger-text:hover { background: var(--danger-bg); border-color: transparent; }
button.small { padding: 2px 8px; font-size: 12px; }
input, select {
    font: inherit;
    color: var(--text);
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 5px 8px;
    transition: border-color 120ms ease, box-shadow 120ms ease;
}
input:hover, select:hover { border-color: var(--border-strong); }
input:focus-visible, select:focus-visible, button:focus-visible {
    outline: 2px solid var(--primary);
    outline-offset: -1px;
}
.pill {
    display: inline-block;
    border-radius: 999px;
    padding: 1px 9px;
    font-size: 12px;
    line-height: 18px;
    white-space: nowrap;
}
/* 顶栏：两行（品牌+页签+搜索 / 工具栏），中间留出间距 */
.topbar {
    display: flex;
    flex-direction: column;
    gap: 14px;
    padding: 14px 16px 0;
}
.topbar-row {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
}
/* 搜索框：玻璃胶囊 + 内嵌搜索图标 + 聚焦主色光环 + 有内容时清空按钮 */
.search-box {
    position: relative;
    display: inline-flex;
    align-items: center;
    flex-shrink: 0;
}
.search-box .search-icon {
    position: absolute;
    left: 10px;
    color: var(--faint);
    pointer-events: none;
    transition: color 120ms ease;
}
.search-box:focus-within .search-icon { color: var(--primary); }
.search {
    width: 168px;
    height: 32px;
    padding: 0 28px 0 30px;
    border: 1px solid var(--border);
    border-radius: 999px;
    background: color-mix(in srgb, var(--card) 82%, transparent);
    backdrop-filter: var(--blur);
    font-size: 12.5px;
    transition: border-color 150ms ease, box-shadow 150ms ease, width 180ms cubic-bezier(0.22, 1, 0.36, 1);
}
.search::placeholder { color: var(--faint); }
.search:focus {
    width: 220px;
    border-color: var(--primary);
    box-shadow: 0 0 0 3px var(--primary-soft);
    outline: none;
}
.search::-webkit-search-cancel-button { display: none; }
.search-clear {
    position: absolute;
    right: 8px;
    width: 18px;
    height: 18px;
    padding: 0;
    border: none;
    border-radius: 999px;
    background: var(--hover);
    color: var(--muted);
    font-size: 13px;
    line-height: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
}
.search-clear:hover { background: var(--border); color: var(--text); }
/* 主题快捷切换：与搜索框同高的圆形玻璃按钮，图标反映当前生效主题 */
.theme-toggle {
    flex-shrink: 0;
    width: 32px;
    height: 32px;
    padding: 0;
    border: 1px solid var(--border);
    border-radius: 999px;
    background: color-mix(in srgb, var(--card) 82%, transparent);
    backdrop-filter: var(--blur);
    font-size: 14px;
    line-height: 1;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
    transition: border-color 150ms ease, transform 120ms ease;
}
.theme-toggle:hover { border-color: var(--primary); }
.theme-toggle:active { transform: scale(0.94); }
@media (prefers-reduced-motion: reduce) {
    .search { transition: none; }
}
@media (prefers-reduced-motion: reduce) {
    * { transition: none !important; animation: none !important; }
    button:active { transform: none; }
}
</style>
