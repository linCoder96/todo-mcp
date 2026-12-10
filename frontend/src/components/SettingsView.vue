<script setup lang="ts">
// 设置页：主题（跟随系统/浅色/深色，写 ViewPrefs.ThemeMode 持久化）+
// MCP 接入介绍（19 工具、--mcp stdio 双模式、AI 协作回路）。
// 主题以 data-theme 覆盖 CSS 变量；"system" 移除覆盖、由 prefers-color-scheme 决定。
import { computed, onMounted, ref } from "vue";
import * as api from "../wailsjs/todo-mcp/app/guiweb/taskservice";
import { state, toast } from "../state";

type ThemeMode = "system" | "light" | "dark";
const MODES: { value: ThemeMode; label: string; hint: string }[] = [
    { value: "system", label: "跟随系统", hint: "随 Windows 外观实时切换" },
    { value: "light", label: "浅色", hint: "固定浅色，不随系统变化" },
    { value: "dark", label: "深色", hint: "固定深色，不随系统变化" },
];

const mode = ref<ThemeMode>("system");

function apply(m: ThemeMode) {
    if (m === "system") delete document.documentElement.dataset.theme;
    else document.documentElement.dataset.theme = m;
}

async function choose(m: ThemeMode) {
    mode.value = m;
    apply(m);
    try {
        await api.SavePrefs({
            status_tab: state.tab === "全部" ? "" : state.tab,
            conds: state.conds,
            sort_field: state.sortField,
            sort_desc: state.sortDesc && state.sortField !== "",
            group_by: state.groupBy,
            calendar_view: state.calendarView,
            theme_mode: m,
        } as never);
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

onMounted(async () => {
    try {
        const prefs = await api.LoadPrefs();
        const m = (prefs as unknown as { theme_mode?: ThemeMode } | null)?.theme_mode;
        mode.value = m === "light" || m === "dark" ? m : "system";
        apply(mode.value);
    } catch {
        // 偏好损坏按跟随系统处理（store.LoadPrefs 同样容错）
    }
});

const intro = computed(() => [
    { k: "双模式", v: "同一个 exe：无参数启动 GUI；加 --mcp 以 stdio 运行 MCP server，共享同一 SQLite。" },
    { k: "AI 协作", v: "AI 客户端通过 MCP 工具创建/更新任务与写动态；GUI 每 2 秒探测外部写入并自动刷新。" },
    { k: "数据位置", v: "%APPDATA%\\todo-mcp\\todo.db（图片/文件附件在同目录 images/、files/ 下）。" },
]);

// 本地接入：可复制的 MCP 客户端配置（Claude Desktop / ZCode 通用形状）。
// exe 路径用占位（前端拿不到真实路径），用户复制后改成自己机器上的绝对路径。
const mcpConfig = JSON.stringify(
    { mcpServers: { "todo-mcp": { command: "D:\\apps\\todo-mcp\\todo-mcp.exe", args: ["--mcp"] } } },
    null,
    2,
);
const copied = ref(false);
async function copyConfig() {
    try {
        await navigator.clipboard.writeText(mcpConfig);
        copied.value = true;
        setTimeout(() => (copied.value = false), 1600);
    } catch {
        toast("复制失败，请手动选中配置文本", "error");
    }
}
</script>

<template>
    <div class="settings">
        <h2 class="settings-title">设置</h2>
        <section class="card">
            <h3 class="section-title">外观</h3>
            <p class="section-hint">主题选择会保存到本地偏好，下次启动沿用。</p>
            <div class="theme-seg" role="radiogroup" aria-label="主题">
                <button
                    v-for="m in MODES"
                    :key="m.value"
                    class="theme-seg-item"
                    :class="{ active: mode === m.value }"
                    role="radio"
                    :aria-checked="mode === m.value"
                    @click="choose(m.value)"
                >
                    <span class="theme-name">{{ m.label }}</span>
                    <span class="theme-hint">{{ m.hint }}</span>
                </button>
            </div>
        </section>

        <section class="card">
            <h3 class="section-title">MCP 接入</h3>
            <div v-for="row in intro" :key="row.k" class="intro-row">
                <span class="intro-key">{{ row.k }}</span>
                <span class="intro-value">{{ row.v }}</span>
            </div>
            <p class="section-hint">24 个工具涵盖任务（含 start_task 开始 / reopen_task 重开）、字段、附件、归档与协作动态；详情见 docs/mcp.md。</p>

            <div class="install">
                <h4 class="install-title">本地接入 AI 客户端</h4>
                <ol class="install-steps">
                    <li>
                        <span class="step-no">1</span>
                        <span class="step-body">把 <code>todo-mcp.exe</code> 放到一个固定目录（如 <code>D:\apps\todo-mcp\</code>）。GUI 与 MCP 同一个 exe，双击开窗口，加 <code>--mcp</code> 给 AI 用。</span>
                    </li>
                    <li>
                        <span class="step-no">2</span>
                        <span class="step-body">在 AI 客户端的 MCP 配置里加一条服务器，<code>command</code> 填 exe 的<b>绝对路径</b>，<code>args</code> 填 <code>["--mcp"]</code>。下方 JSON 直接复制，改成本机的 exe 路径即可：</span>
                    </li>
                </ol>
                <div class="cfg">
                    <pre class="cfg-code"><code>{{ mcpConfig }}</code></pre>
                    <button class="small copy-btn" :class="{ copied }" @click="copyConfig">{{ copied ? "已复制" : "复制" }}</button>
                </div>
                <p class="section-hint">Claude Desktop、ZCode（<code>mcp.servers</code>）等支持「stdio + command」的客户端通用此配置；Windows 路径反斜杠写成 <code>\\</code> 或用正斜杠 <code>/</code>。配置后重启客户端，新建的任务约 2 秒内会同步到 GUI。</p>
            </div>
        </section>
    </div>
</template>

<style scoped>
.settings { height: 100%; overflow: auto; padding: 14px 16px 20px; }
.settings-title { font-size: 15px; font-weight: 650; letter-spacing: -0.01em; margin: 0 0 12px; }
.card {
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    padding: 14px 16px;
    margin-bottom: 14px;
    box-shadow: var(--shadow-sm);
}
.section-title { font-size: 13px; font-weight: 600; margin: 0 0 4px; }
.section-hint { color: var(--muted); font-size: 12px; margin: 0 0 10px; line-height: 1.5; }

/* 外观：分段胶囊控件（与页签同风格）——三选一，active 段主色填充 */
.theme-seg {
    display: inline-flex;
    gap: 2px;
    background: color-mix(in srgb, var(--hover) 70%, transparent);
    border: 1px solid var(--border);
    border-radius: 999px;
    padding: 3px;
}
.theme-seg-item {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    min-width: 132px;
    padding: 8px 14px;
    border: none;
    border-radius: 999px;
    background: transparent;
    text-align: left;
    transition: background 130ms ease, color 130ms ease, box-shadow 130ms ease;
}
.theme-seg-item:hover { background: color-mix(in srgb, var(--hover) 70%, transparent); }
.theme-seg-item.active {
    background: var(--primary);
    color: var(--primary-text);
    box-shadow: 0 1px 3px color-mix(in srgb, var(--primary) 45%, transparent);
}
.theme-name { font-size: 13px; font-weight: 600; }
.theme-hint { font-size: 11px; color: var(--muted); }
.theme-seg-item.active .theme-hint { color: color-mix(in srgb, var(--primary-text) 75%, transparent); }

/* MCP 信息：左侧 key 用主色小标签，右侧 value 分行 */
.intro-row {
    display: flex;
    gap: 12px;
    padding: 8px 0;
    border-bottom: 1px solid var(--border);
    line-height: 1.55;
    align-items: baseline;
}
.intro-row:last-of-type { border-bottom: none; }
.intro-key {
    width: 76px;
    flex-shrink: 0;
    color: var(--primary);
    font-size: 12px;
    font-weight: 600;
}
.intro-value { font-size: 12px; color: var(--text); }
.intro-value code, .intro-value { font-variant-numeric: tabular-nums; }
.card .section-hint:last-child { margin-bottom: 0; margin-top: 8px; color: var(--faint); }

/* 本地接入安装说明：步骤编号 + 可复制 JSON 配置块 */
.install { margin-top: 12px; padding-top: 12px; border-top: 1px solid var(--border); }
.install-title { font-size: 12.5px; font-weight: 600; margin: 0 0 8px; color: var(--text); }
.install-steps { list-style: none; margin: 0 0 10px; padding: 0; display: flex; flex-direction: column; gap: 7px; }
.install-steps li { display: flex; gap: 9px; align-items: flex-start; }
.step-no {
    flex-shrink: 0;
    width: 18px;
    height: 18px;
    border-radius: 999px;
    background: var(--primary-soft);
    color: var(--primary);
    font-size: 11px;
    font-weight: 700;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    margin-top: 1px;
}
.step-body { font-size: 12px; line-height: 1.55; color: var(--text); }
.step-body code, .section-hint code {
    font-family: ui-monospace, "Cascadia Code", Consolas, monospace;
    font-size: 11.5px;
    background: var(--hover);
    border: 1px solid var(--border);
    border-radius: 4px;
    padding: 0 4px;
}
.cfg { position: relative; display: flex; align-items: stretch; gap: 8px; }
.cfg-code {
    flex: 1;
    margin: 0;
    padding: 10px 12px;
    background: var(--hover);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    font-family: ui-monospace, "Cascadia Code", Consolas, monospace;
    font-size: 11.5px;
    line-height: 1.6;
    color: var(--text);
    overflow-x: auto;
    white-space: pre;
}
.cfg-code code { font: inherit; }
.copy-btn { flex-shrink: 0; align-self: flex-start; min-width: 52px; }
.copy-btn.copied { color: var(--ok); border-color: var(--ok); }

@media (prefers-reduced-motion: reduce) {
    .theme-seg-item { transition: none; }
}
</style>
