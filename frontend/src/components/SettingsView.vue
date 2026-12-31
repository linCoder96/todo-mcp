<script setup lang="ts">
// 设置页：主题（跟随系统/浅色/深色，写 ViewPrefs.ThemeMode 持久化）+
// 数据存放位置（数据库/图片/文件/技能，写 location.json 指针）+
// AI 模型接入（协议/base_url/key/model/人设，写 ai_config 单行表）+
// 移动端扫码 + MCP 接入介绍（30 工具、--mcp stdio 双模式、AI 协作回路）。
// 主题以 data-theme 覆盖 CSS 变量；"system" 移除覆盖、由 prefers-color-scheme 决定。
// 2026-12-11-theme-quick-toggle：主题状态与顶栏快捷按钮共用 theme.ts 的
// mode 真源（双向同步零额外代码），本页不再维护本地副本。
import { computed, onMounted, ref } from "vue";
import { Browser, Dialogs } from "@wailsio/runtime";
import * as api from "../wailsjs/todo-mcp/app/guiweb/taskservice";
import type { BackupInfo } from "../wailsjs/todo-mcp/app/store";
import type { McpClientInfo } from "../wailsjs/todo-mcp/app/guiweb/models";
import type { Status as UpdateStatus } from "../wailsjs/todo-mcp/app/update/models";
import { toast, savePrefsSoon } from "../state";
import { applyMode, mode, type ThemeMode } from "../theme";
import { FONT_FAMILIES, FONT_SCALES, applyAppearance, fontFamily, fontScale } from "../appearance";
import { displayVersion, formatBytes, progressPercent, updateDone, updateProgress } from "../updater";
import { formatClock } from "../chat-logic";
import { confirmAction } from "../confirm";
import { groupByCategory, isDefaultPolicy, type ToolPermissionEntry, type ToolPolicy } from "../toolPermissions";

const MODES: { value: ThemeMode; label: string; hint: string }[] = [
    { value: "system", label: "跟随系统", hint: "随 Windows 外观实时切换" },
    { value: "light", label: "浅色", hint: "固定浅色，不随系统变化" },
    { value: "dark", label: "深色", hint: "固定深色，不随系统变化" },
];

// 左侧分区导航：一次只显示一个分区的卡片（v-show 保留已取数据与未保存草稿，
// 切走再切回不丢表单）。
type SettingsTab = "appearance" | "storage" | "ai" | "toolperm" | "mobile" | "mcp" | "about";
const TABS: { id: SettingsTab; label: string }[] = [
    { id: "appearance", label: "外观" },
    { id: "storage", label: "存储" },
    { id: "ai", label: "AI 模型" },
    { id: "toolperm", label: "工具权限" },
    { id: "mobile", label: "移动端访问" },
    { id: "mcp", label: "MCP 接入" },
    { id: "about", label: "关于" },
];
const activeTab = ref<SettingsTab>("appearance");

async function choose(m: ThemeMode) {
    applyMode(m);
    // 全量偏好由 state 统一落库（theme_mode 从 data-theme 读，字体/字号读共享 ref），
    // 不再在本页手拼 ViewPrefs，避免新增外观字段时漏字段把旧值冲掉。
    savePrefsSoon();
}

// ---------- 外观：字体与字号（2026-12-14，appearance.ts 共享真源） ----------
const CUSTOM_FONT = "__custom__";
// customMode 记录用户显式选了「自定义…」——此时 fontFamily 可能仍是空串
// （等同系统默认），只看 fontFamily 无法区分，必须单独记一笔。
const customMode = ref(false);
const fontChoice = computed(() => {
    if (customMode.value) return CUSTOM_FONT;
    if (!fontFamily.value) return "";
    return FONT_FAMILIES.some((f) => f.value === fontFamily.value) ? fontFamily.value : CUSTOM_FONT;
});
const customFont = ref(fontFamily.value);

function pickFont(value: string) {
    customMode.value = value === CUSTOM_FONT;
    if (customMode.value) {
        customFont.value = fontFamily.value;
        return;
    }
    applyAppearance(value, fontScale.value);
    savePrefsSoon();
}

function applyCustomFont() {
    applyAppearance(customFont.value, fontScale.value);
    savePrefsSoon();
}

function pickScale(scale: number) {
    applyAppearance(fontFamily.value, scale);
    savePrefsSoon();
}

// ---------- 数据存放位置（location.json 指针，Go 侧快照 + 拷贝） ----------
type StorageInfo = {
    dir: string;
    default_dir: string;
    db_path: string;
    skills_dir: string;
    custom: boolean;
    db_size: number;
};

const storageInfo = ref<StorageInfo | null>(null);
const storageBusy = ref(false);

async function loadStorage() {
    try {
        storageInfo.value = await api.StorageInfo();
    } catch {
        storageInfo.value = null;
    }
}

async function openStorageDir() {
    try {
        await api.OpenStorageDir();
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

// ---------- Markdown 笔记目录（note_config，真实 .md 文件目录） ----------
const noteConfig = ref<{ dir: string; noteCount: number } | null>(null);
const noteBusy = ref(false);

async function loadNoteConfig() {
    try {
        noteConfig.value = await api.NoteConfigInfo();
    } catch {
        noteConfig.value = null;
    }
}

async function openNotesDir() {
    try {
        await api.OpenNotesDir();
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

async function changeNotesDir() {
    if (noteBusy.value) return;
    let picked: string | string[];
    try {
        picked = await Dialogs.OpenFile({
            Title: "选择笔记存放目录",
            CanChooseDirectories: true,
            CanChooseFiles: false,
            CanCreateDirectories: true,
            Directory: noteConfig.value?.dir ?? "",
        });
    } catch {
        return; // 用户取消
    }
    const dir = (Array.isArray(picked) ? picked[0] : picked) ?? "";
    if (!dir) return;
    const ok = await confirmAction(
        `把笔记目录切换为：\n\n${dir}\n\n该目录内的 .md 笔记将直接使用（不会移动当前笔记）。是否继续？`,
        "切换",
    );
    if (!ok) return;
    noteBusy.value = true;
    try {
        await api.NoteSetDir(dir);
        toast("笔记目录已切换", "ok");
        await loadNoteConfig();
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        noteBusy.value = false;
    }
}

async function changeStorage() {
    if (storageBusy.value) return;
    let picked: string | string[];
    try {
        picked = await Dialogs.OpenFile({
            Title: "选择数据存放位置",
            CanChooseDirectories: true,
            CanChooseFiles: false,
            CanCreateDirectories: true,
            Directory: storageInfo.value?.dir ?? "",
        });
    } catch {
        return; // 用户取消
    }
    const dir = (Array.isArray(picked) ? picked[0] : picked) ?? "";
    if (!dir) return;

    storageBusy.value = true;
    try {
        const st = await api.InspectStorageDir(dir);
        if (!st) throw new Error("无法读取目标目录信息");
        let useExisting = false;
        if (st.has_database) {
            useExisting = true;
            const ok = await confirmAction(
                `该目录里已有 todo.db。切换后将直接使用该目录里的数据（不会复制当前数据）。\n\n${dir}\n\n原数据位置会保留，可用于从备份恢复。确认切换？`,
                "使用该目录",
            );
            if (!ok) return;
        } else if (!st.empty) {
            toast("该目录非空：请选择空目录（复制当前数据），或选择包含 todo.db 的目录（直接使用）", "error");
            return;
        } else {
            const ok = await confirmAction(
                `将把当前全部数据（数据库、图片、文件附件、技能）复制到：\n\n${dir}\n\n复制完成后应用会自动重启。原位置数据保留，可自行删除。是否继续？`,
                "复制并切换",
            );
            if (!ok) return;
        }

        await api.ChangeStorage(dir, useExisting);
        toast("存储位置已切换，正在重启…", "ok");
        try {
            await api.RestartApp();
        } catch {
            toast("存储位置已切换，请手动重启应用生效（重启前请勿继续编辑）", "error");
        }
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        storageBusy.value = false;
    }
}

// ---------- 本地备份（2026-12-17，backup_config v20 + 数据目录 todo-*.db）----------

const backupEnabled = ref(true);
const backupKeep = ref(7);
const backupList = ref<BackupInfo[]>([]);
const backupBusy = ref(false); // 立即备份进行中
const backupSaved = ref(false); // 「已保存」闪现标记

async function loadBackup() {
    try {
        const cfg = await api.BackupConfig();
        if (cfg) {
            backupEnabled.value = cfg.Enabled;
            backupKeep.value = cfg.Keep;
        }
        backupList.value = ((await api.ListBackups()) ?? []).filter(Boolean);
    } catch {
        // 备份功能不可用：UI 保持默认值，操作时会报具体错误
    }
}

async function saveBackupConfig() {
    try {
        await api.SaveBackupConfig({
            Enabled: backupEnabled.value,
            Keep: Math.min(30, Math.max(1, Math.round(backupKeep.value) || 1)),
            UpdatedAt: 0,
        });
        backupSaved.value = true;
        setTimeout(() => (backupSaved.value = false), 1500);
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

function backupTime(at: number): string {
    const d = new Date(at);
    const p = (n: number) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

async function backupNow() {
    if (backupBusy.value) return;
    backupBusy.value = true;
    try {
        await api.BackupNow();
        toast("备份完成", "ok");
        backupList.value = ((await api.ListBackups()) ?? []).filter(Boolean);
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        backupBusy.value = false;
    }
}

async function deleteBackup(name: string) {
    const ok = await confirmAction(`删除备份 ${name}？此操作不可恢复。`, "删除");
    if (!ok) return;
    try {
        await api.DeleteBackup(name);
        backupList.value = backupList.value.filter((b) => b.name !== name);
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

onMounted(async () => {
    // 主题回填已由 state.init() 经 theme.ts 完成（启动早于本页挂载），无需重复读。
    // 数据存放位置（当前路径与数据库大小）
    await loadStorage();
    // 备份设置与备份列表（2026-12-17）
    await loadBackup();
    // 笔记目录与数量
    await loadNoteConfig();
    // 移动端连接信息（扫码卡片）：失败时静默，按未启用兜底。
    try {
        const info = await api.MobileInfo();
        if (info) applyMobileInfo(info);
    } catch {
        // 服务未启动等异常：卡片显示不可用提示
    }
    // AI 模型配置回显（未配置保持表单默认）
    await loadAIConfig();
    // AI 技能清单（目录由 Go 侧注入；不可用时区块显示兜底文案）
    await loadSkills();
    // 工具权限目录（三态闸门；失败 toast，区块显示空态）
    await loadToolPermissions();
    // 当前版本（关于 tab 展示；失败按本地构建兜底，仍允许检查更新）
    try {
        appVersion.value = await api.AppVersion();
    } catch {
        appVersion.value = "";
    }
    // 真实 exe 路径（本地接入自动识别，失败回退占位路径）
    try {
        exePath.value = await api.ExePath();
    } catch {
        exePath.value = "";
    }
    // 本机已安装的 AI 客户端（一键接入列表）
    await loadMcpClients();
});

// ---------- AI 模型接入卡片（ai_config 单行表；wire 字段名 = Go 字段名）----------

type AIProtocol = "openai" | "anthropic" | "gemini";
const AI_PROTOCOLS: { value: AIProtocol; label: string; hint: string; placeholder: string }[] = [
    {
        value: "openai", label: "OpenAI 兼容", hint: "DeepSeek / 通义 / Kimi / OpenAI，以及 Ollama、LM Studio 等本地推理（key 可空）；本机 magpie 网关：http://127.0.0.1:11111/v1",
        placeholder: "留空用 https://api.openai.com/v1；DeepSeek 填 https://api.deepseek.com；本机 magpie 网关 http://127.0.0.1:11111/v1；Ollama 填 http://localhost:11434/v1",
    },
    {
        value: "anthropic", label: "Anthropic", hint: "Claude 系列（api.anthropic.com）",
        placeholder: "留空用 https://api.anthropic.com",
    },
    {
        value: "gemini", label: "Gemini", hint: "Google AI（generativelanguage.googleapis.com）",
        placeholder: "留空用 https://generativelanguage.googleapis.com",
    },
];
const aiProtocolMeta = computed(() => AI_PROTOCOLS.find((p) => p.value === aiForm.value.protocol) ?? AI_PROTOCOLS[0]);

// 联网搜索源（2026-12-12）：关闭 / Bing（抓结果页免 key 低配）/ Tavily（API 稳定需 key）。
type SearchProvider = "" | "bing" | "tavily";
const SEARCH_PROVIDERS: { value: SearchProvider; label: string; hint: string }[] = [
    { value: "", label: "关闭", hint: "不启用联网搜索，助手只基于任务数据与自身知识回答。" },
    { value: "bing", label: "Bing（免 key）", hint: "抓取 Bing 中文搜索结果页，零配置；Bing 改版或反爬时可能失效。" },
    { value: "tavily", label: "Tavily（需 key）", hint: "Tavily 搜索 API，结果稳定、质量更好；到 tavily.com 注册拿 key（有免费额度）。" },
];
const searchProviderMeta = computed(() => SEARCH_PROVIDERS.find((p) => p.value === aiForm.value.search_provider) ?? SEARCH_PROVIDERS[0]);

// 可执行命令（2026-12-14）：助手可执行本机命令（Windows cmd），无白名单——
// 用户拍板；工程底线（超时/截断/不弹窗）在引擎侧硬约束。
const COMMAND_TOGGLE: { value: boolean; label: string; hint: string }[] = [
    { value: true, label: "开启", hint: "助手可执行本机命令（cmd）：打开应用、系统操作等；破坏性命令模型会先复述再执行。超时与输出量有硬上限。" },
    { value: false, label: "关闭", hint: "不给助手暴露命令执行能力（默认开启）。" },
];
const commandToggleMeta = computed(() => COMMAND_TOGGLE.find((p) => p.value === aiForm.value.run_command_enabled) ?? COMMAND_TOGGLE[0]);

const aiForm = ref({
    protocol: "openai" as AIProtocol,
    base_url: "",
    api_key: "",
    model: "",
    persona: "",
    search_provider: "" as SearchProvider,
    search_api_key: "",
    run_command_enabled: true,
});
const aiSaving = ref(false);
const aiTesting = ref(false);
const aiKeyVisible = ref(false);
const aiTestReply = ref("");

// aiWire 表单 → Go store.AIConfig wire 形状（PascalCase，无 json tag）。
function aiWire() {
    return {
        Protocol: aiForm.value.protocol,
        BaseURL: aiForm.value.base_url.trim(),
        APIKey: aiForm.value.api_key.trim(),
        Model: aiForm.value.model.trim(),
        Persona: aiForm.value.persona,
        ParamsJSON: "{}",
        SearchProvider: aiForm.value.search_provider,
        SearchAPIKey: aiForm.value.search_api_key.trim(),
        RunCommandEnabled: aiForm.value.run_command_enabled,
    };
}

async function loadAIConfig() {
    try {
        const cfg = await api.AIConfig();
        if (!cfg) return;
        aiForm.value = {
            protocol: (cfg.Protocol as AIProtocol) || "openai",
            base_url: cfg.BaseURL ?? "",
            api_key: cfg.APIKey ?? "",
            model: cfg.Model ?? "",
            persona: cfg.Persona ?? "",
            search_provider: (cfg.SearchProvider as SearchProvider) || "",
            search_api_key: cfg.SearchAPIKey ?? "",
            run_command_enabled: cfg.RunCommandEnabled ?? true,
        };
    } catch {
        // 读不到按未配置处理（首次使用是常态）
    }
}

async function saveAI(): Promise<boolean> {
    if (!aiForm.value.model.trim()) {
        toast("请填写模型名（如 deepseek-chat / claude-sonnet-4-5 / gemini-2.0-flash）", "error");
        return false;
    }
    if (aiForm.value.search_provider === "tavily" && !aiForm.value.search_api_key.trim()) {
        toast("Tavily 搜索需要填 API key（或改选 Bing 免 key 源）", "error");
        return false;
    }
    aiSaving.value = true;
    try {
        await api.AISaveConfig(aiWire() as never);
        toast("AI 模型配置已保存", "ok");
        return true;
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
        return false;
    } finally {
        aiSaving.value = false;
    }
}

// 测试连接：用当前表单（含未保存的草稿）发一次最小请求。
async function testAI() {
    if (!aiForm.value.model.trim()) {
        toast("请先填写模型名", "error");
        return;
    }
    aiTesting.value = true;
    aiTestReply.value = "";
    try {
        const reply = await api.AITestConfig(aiWire() as never);
        aiTestReply.value = reply || "（无内容）";
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        aiTesting.value = false;
    }
}

// ---------- AI 技能（skills/ 目录：一个 .md 文件或一个含 SKILL.md 的目录包 = 一条技能，禁用清单存 skills.json）----------

type AISkillInfo = { Name: string; Title: string; Enabled: boolean; Size: number; ModTime: number; Preview: string; FileCount: number };
const aiSkills = ref<{ Dir: string; Skills: AISkillInfo[] } | null>(null);
const skillsLoading = ref(false);

async function loadSkills() {
    if (skillsLoading.value) return;
    skillsLoading.value = true;
    try {
        aiSkills.value = await api.AISkills();
    } catch {
        aiSkills.value = null; // 技能功能不可用（极少发生），区块走空态文案
    } finally {
        skillsLoading.value = false;
    }
}

// ---------- 工具权限分区（32 工具三态闸门目录；confirm 的弹窗在 ChatPanel） ----------

const TOOL_POLICIES: { value: ToolPolicy; label: string; hint: string }[] = [
    { value: "allow", label: "允许", hint: "直接放行，不弹确认" },
    { value: "confirm", label: "需确认", hint: "每次调用前弹窗等你裁决，可「本会话记住」（记住仅当前会话内生效）" },
    { value: "deny", label: "禁止", hint: "一律拒绝调用" },
];
const toolPermEntries = ref<ToolPermissionEntry[]>([]);
const toolPermLoading = ref(false);
// 保存中的工具名：只禁用该行切换，避免整表闪烁。
const toolPermSaving = ref("");

async function loadToolPermissions() {
    toolPermLoading.value = true;
    try {
        const list = await api.ToolPermissionCatalog();
        toolPermEntries.value = (list ?? [])
            .filter((e): e is ToolPermissionEntry => e != null)
            .map((e) => ({ ...e }));
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        toolPermLoading.value = false;
    }
}

const toolPermGroups = computed(() => groupByCategory(toolPermEntries.value));

// setToolPolicy 切换即保存：成功才更新本地条目（失败 toast，UI 保持原状不回滚抖动）。
async function setToolPolicy(entry: ToolPermissionEntry, policy: ToolPolicy) {
    if (entry.policy === policy || toolPermSaving.value) return;
    toolPermSaving.value = entry.name;
    try {
        await api.SaveToolPermission(entry.name, policy);
        entry.policy = policy;
        entry.overridden = true;
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        toolPermSaving.value = "";
    }
}

// resetToolPolicy 清除覆盖回代码默认（幂等）；成功后回填默认值。
async function resetToolPolicy(entry: ToolPermissionEntry) {
    if (toolPermSaving.value) return;
    toolPermSaving.value = entry.name;
    try {
        await api.ResetToolPermission(entry.name);
        entry.policy = entry.default;
        entry.overridden = false;
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        toolPermSaving.value = "";
    }
}

// 开关即保存（skills.json 原子写）：乐观翻转，失败回滚。
async function toggleSkill(sk: AISkillInfo) {
    const want = !sk.Enabled;
    sk.Enabled = want;
    try {
        await api.AISkillToggle(sk.Name, want);
    } catch (err) {
        sk.Enabled = !want;
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

// 打开技能目录（Explorer），稍后自动刷新清单——新建的 .md 立即可见。
async function openSkillsDir() {
    try {
        await api.AISkillsOpenDir();
        setTimeout(loadSkills, 800);
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

// ---------- 移动端扫码访问卡片 ----------
const mobileUrl = ref("");
const mobileQr = ref("");
const mobileUrls = ref<{ url: string; qr: string }[]>([]);
const mobileCopy = ref(false);
const mobileIndex = ref(0);

// applyMobileInfo 把服务返回的连接信息落到卡片状态（首载与重新生成令牌共用）。
function applyMobileInfo(info: { url: string; qr_png: string; urls?: string[]; qr_pngs?: string[] }) {
    mobileUrl.value = info.url;
    mobileQr.value = info.qr_png;
    mobileUrls.value = (info.urls ?? []).map((u, i) => ({ url: u, qr: (info.qr_pngs ?? [])[i] ?? "" }));
    if (mobileUrls.value.length === 0 && mobileUrl.value) {
        mobileUrls.value = [{ url: mobileUrl.value, qr: mobileQr.value }];
    }
    mobileIndex.value = 0;
}

// 重新生成访问令牌（怀疑地址泄露时用）：旧地址/二维码立即失效，服务端
// 已切新令牌，这里只刷新卡片展示。失败 toast（服务未启动等异常）。
const regenerating = ref(false);
async function regenerateMobile() {
    if (regenerating.value) return;
    regenerating.value = true;
    try {
        const info = await api.MobileRegenerate();
        if (info) {
            applyMobileInfo(info);
            toast("已重新生成令牌，旧地址/二维码已失效，请重新扫码", "ok");
        }
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    } finally {
        regenerating.value = false;
    }
}

async function copyMobileUrl() {
    const u = mobileUrls.value[mobileIndex.value]?.url ?? mobileUrl.value;
    if (!u) return;
    try {
        await navigator.clipboard.writeText(u);
        mobileCopy.value = true;
        setTimeout(() => (mobileCopy.value = false), 1600);
    } catch {
        toast("复制失败，请手动选中 URL", "error");
    }
}

function pickMobile(i: number) {
    mobileIndex.value = i;
}

const intro = computed(() => [
    { k: "双模式", v: "同一个 exe：无参数启动 GUI；加 --mcp 以 stdio 运行 MCP server，共享同一 SQLite。" },
    { k: "AI 协作", v: "AI 客户端通过 MCP 工具创建/更新任务与写动态；GUI 每 2 秒探测外部写入并自动刷新。" },
    { k: "数据位置", v: "默认 %APPDATA%\\todo-mcp\\todo.db（图片/文件附件在同目录 images/、files/ 下）；可在「存储」分区改为任意本地目录，GUI 与 MCP 共用新位置。" },
]);

// 本地接入：一键写入 AI 客户端配置（后端探测 WorkBuddy / ZCode / Claude Desktop
// 并合并写入，不覆盖已有 server）；手动 JSON 仅给其它客户端兜底。
// exe 路径由后端 ExePath() 自动识别，无需用户手填。
const exePath = ref("");
const mcpConfig = computed(() =>
    JSON.stringify(
        { mcpServers: { "todo-mcp": { command: exePath.value || "D:\\apps\\todo-mcp\\todo-mcp.exe", args: ["--mcp"] } } },
        null,
        2,
    ),
);
const copied = ref(false);
async function copyConfig() {
    try {
        await navigator.clipboard.writeText(mcpConfig.value);
        copied.value = true;
        setTimeout(() => (copied.value = false), 1600);
    } catch {
        toast("复制失败，请手动选中配置文本", "error");
    }
}
const mcpClients = ref<McpClientInfo[]>([]);
const mcpBusy = ref("");
async function loadMcpClients() {
    try {
        mcpClients.value = (await api.McpClients()) ?? [];
    } catch {
        mcpClients.value = [];
    }
}
async function installMcpClient(c: McpClientInfo) {
    if (mcpBusy.value) return;
    mcpBusy.value = c.id;
    try {
        await api.InstallMcpClient(c.id);
        toast(`已接入 ${c.name}，请完全退出后重新打开 ${c.name}`, "ok");
        await loadMcpClients();
    } catch (err) {
        toast(`接入 ${c.name} 失败：${err instanceof Error ? err.message : String(err)}`, "error");
    } finally {
        mcpBusy.value = "";
    }
}

// ---------- 关于与更新（app/update：CNB 优先检查、GitHub 回落 + Windows zip 自替换 + 下载备源）----------
const appVersion = ref("");
const updateStatus = ref<UpdateStatus | null>(null);
const updateChecking = ref(false);
const updateError = ref("");
const installing = ref(false);
const installError = ref("");

// 下载进度来自 Go 侧 update:progress 事件（state.init 全局订阅，见 updater.ts）。
const downloadPct = computed(() =>
    progressPercent(updateProgress.value.received, updateProgress.value.total),
);
const downloadedText = computed(() => formatBytes(updateProgress.value.received));
const downloadTotalText = computed(() => formatBytes(updateProgress.value.total));
// 进度百分比文案：总量未知（无 Content-Length）时不显示数字，只留光条滚动。
const downloadPctText = computed(() => (downloadPct.value >= 0 ? `${downloadPct.value}%` : ""));

async function checkUpdate() {
    if (updateChecking.value || installing.value) return;
    updateChecking.value = true;
    updateError.value = "";
    updateStatus.value = null;
    updateDone.value = "";
    try {
        const st = await api.CheckUpdate();
        if (!st) throw new Error("未取得更新信息");
        updateStatus.value = st;
    } catch (err) {
        updateError.value = err instanceof Error ? err.message : String(err);
    } finally {
        updateChecking.value = false;
    }
}

async function installUpdate() {
    if (!updateStatus.value || installing.value) return;
    // 开发构建无版本号，无法判断新旧：安装会替换为官方发布版，显式确认防降级误操作。
    if (!appVersion.value) {
        const ok = window.confirm(
            `当前为开发构建，无法判断版本新旧。\n将下载并安装最新发布版本 ${updateStatus.value.latest}，替换程序本体（任务数据不受影响）。继续？`,
        );
        if (!ok) return;
    }
    installError.value = "";
    updateDone.value = "";
    updateProgress.value = { received: 0, total: updateStatus.value.asset_size || 0 };
    // 必须在 await 前置位：否则整个下载期间进度块（v-if=installing）不渲染，
    // 用户只看到按钮文字没变化，下载完才突然蹦出「已 100%」。
    installing.value = true;
    try {
        await api.ApplyUpdate(updateStatus.value);
        // 替换已就位：后端延迟退出，约 2 秒后由更新器拉起新版本。
        updateDone.value = updateStatus.value.latest;
    } catch (err) {
        installError.value = err instanceof Error ? err.message : String(err);
    } finally {
        installing.value = false;
    }
}

// 下载页默认给 CNB 镜像（国内直连快），GitHub 作为备用入口并列展示。
function openReleasePage() {
    void Browser.OpenURL("https://cnb.cool/progowner/todo-mcp/-/releases/latest");
}

/** openGitHubReleases 打开 GitHub 侧发布页（备用下载入口）。 */
function openGitHubReleases() {
    void Browser.OpenURL("https://github.com/linCoder96/todo-mcp/releases/latest");
}

/** openRepoPage 打开项目仓库主页（关于页引导链接）。 */
function openRepoPage() {
    void Browser.OpenURL("https://github.com/linCoder96/todo-mcp");
}

/** openOfficialSite 打开项目官网。 */
function openOfficialSite() {
    void Browser.OpenURL("https://todo-mcp-47-113-102-128.sslip.io/");
}
</script>

<template>
    <div class="settings">
        <nav class="settings-nav" role="tablist" aria-label="设置分区" aria-orientation="vertical">
            <h2 class="settings-title">设置</h2>
            <button
                v-for="t in TABS"
                :id="`settings-tab-${t.id}`"
                :key="t.id"
                class="nav-item"
                :class="{ active: activeTab === t.id }"
                role="tab"
                :aria-selected="activeTab === t.id"
                :aria-controls="`settings-panel-${t.id}`"
                @click="activeTab = t.id"
            >{{ t.label }}</button>
        </nav>
        <div class="settings-body">
            <section
                v-show="activeTab === 'appearance'"
                id="settings-panel-appearance"
                class="card"
                role="tabpanel"
                aria-labelledby="settings-tab-appearance"
            >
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

                <h4 class="appearance-sub">字体</h4>
                <p class="section-hint">选择界面字体；「自定义」可填本机已安装的字体名（如霞鹜文楷 LXGW WenKai）。</p>
                <div class="appearance-row">
                    <select
                        class="appearance-select"
                        :value="fontChoice"
                        aria-label="界面字体"
                        @change="pickFont(($event.target as HTMLSelectElement).value)"
                    >
                        <option v-for="f in FONT_FAMILIES" :key="f.value" :value="f.value">{{ f.label }}</option>
                        <option :value="CUSTOM_FONT">自定义…</option>
                    </select>
                    <input
                        v-if="fontChoice === CUSTOM_FONT"
                        v-model="customFont"
                        class="appearance-input"
                        type="text"
                        spellcheck="false"
                        placeholder="字体名，如 LXGW WenKai"
                        aria-label="自定义字体名"
                        @change="applyCustomFont"
                        @keydown.enter.prevent="applyCustomFont"
                    />
                </div>

                <h4 class="appearance-sub">字号</h4>
                <p class="section-hint">字号会整体等比缩放界面（文字、按钮、表格一起变化），当前 {{ Math.round(fontScale * 100) }}%。</p>
                <div class="theme-seg" role="radiogroup" aria-label="字号">
                    <button
                        v-for="s in FONT_SCALES"
                        :key="s.value"
                        class="theme-seg-item"
                        :class="{ active: fontScale === s.value }"
                        role="radio"
                        :aria-checked="fontScale === s.value"
                        @click="pickScale(s.value)"
                    >
                        <span class="theme-name">{{ s.label }}</span>
                        <span class="theme-hint">{{ s.hint }}</span>
                    </button>
                </div>
            </section>

            <section
                v-show="activeTab === 'storage'"
                id="settings-panel-storage"
                class="card"
                role="tabpanel"
                aria-labelledby="settings-tab-storage"
            >
                <h3 class="section-title">数据存放位置</h3>
                <p class="section-hint">
                    任务数据库（含 AI 对话记录）、图片与文件附件、归档文档、AI 技能都保存在同一个目录。更改位置会复制数据并自动重启应用；原位置数据保留，可自行删除。
                </p>

                <div class="storage-row">
                    <span class="storage-label">当前位置</span>
                    <code class="storage-path">{{ storageInfo?.dir ?? "读取中…" }}</code>
                    <span class="storage-badge" :class="{ custom: storageInfo?.custom }">
                        {{ storageInfo?.custom ? "自定义" : "默认位置" }}
                    </span>
                </div>
                <div v-if="storageInfo" class="storage-meta">
                    <span>数据库大小：{{ formatBytes(storageInfo.db_size) }}</span>
                    <span>默认位置：{{ storageInfo.default_dir }}</span>
                </div>

                <div class="update-actions">
                    <button class="small ghost" @click="openStorageDir">打开目录</button>
                    <button class="small primary" :disabled="storageBusy" @click="changeStorage">
                        {{ storageBusy ? "处理中…" : "更改位置…" }}
                    </button>
                </div>

                <p class="section-hint storage-note">
                    切换后 GUI 与 MCP 共用新位置。若 AI 客户端已连接 MCP，切换后请重启该客户端（或重新加载 MCP 服务），让新的 MCP 进程读到新位置。
                    目标目录已有 <code>todo.db</code> 时将直接采用该目录的数据（可用于从备份恢复），不会覆盖它。
                </p>

                <h4 class="appearance-sub">本地备份</h4>
                <p class="section-hint">
                    每天首次启动时自动备份一次数据库，快照存放在数据目录的 <code>backups/</code> 子文件夹（独立文件，不与正本混放）。
                </p>
                <div class="backup-row">
                    <label class="backup-switch-label">
                        <input
                            v-model="backupEnabled"
                            type="checkbox"
                            class="backup-switch"
                            aria-label="每日自动备份"
                            @change="saveBackupConfig"
                        />
                        <span>每日自动备份</span>
                    </label>
                    <label class="backup-keep-label">
                        保留
                        <input
                            v-model.number="backupKeep"
                            class="appearance-input backup-keep-input"
                            type="number"
                            min="1"
                            max="30"
                            aria-label="备份保留份数"
                            @change="saveBackupConfig"
                        />
                        份（1~30）
                    </label>
                    <span v-if="backupSaved" class="backup-saved">已保存</span>
                </div>
                <div class="update-actions">
                    <button class="small ghost" @click="api.OpenBackupsDir().catch(() => {})">打开备份目录</button>
                    <button class="small primary" :disabled="backupBusy" @click="backupNow">
                        {{ backupBusy ? "备份中…" : "立即备份" }}
                    </button>
                </div>

                <div v-if="backupList.length" class="backup-list">
                    <div v-for="b in backupList" :key="b.name" class="backup-item">
                        <code class="backup-name">{{ b.name }}</code>
                        <span class="backup-meta">{{ backupTime(b.at) }} · {{ formatBytes(b.size) }}</span>
                        <button class="small ghost backup-del" @click="deleteBackup(b.name)">删除</button>
                    </div>
                </div>
                <p class="section-hint storage-note">
                    恢复方法：关闭本应用，把 <code>backups/</code> 里的备份文件重命名为 <code>todo.db</code> 替换数据目录里的同名文件（或把备份复制到一个空目录后用「更改位置 → 直接使用」切换过去），再启动应用。
                </p>
                <h4 class="section-subtitle">Markdown 笔记目录</h4>
                <p class="section-hint">
                    笔记以真实 <code>.md</code> 文件保存在独立目录（默认在数据目录下的 <code>notes/</code>），可指向任意本地目录（如已有笔记文件夹）；GUI 与 MCP 共用。
                </p>
                <div class="storage-row">
                    <span class="storage-label">笔记目录</span>
                    <code class="storage-path">{{ noteConfig?.dir ?? "读取中…" }}</code>
                    <span class="storage-badge">{{ noteConfig ? noteConfig.noteCount + " 篇笔记" : "" }}</span>
                </div>
                <div class="update-actions">
                    <button class="small ghost" @click="openNotesDir">打开</button>
                    <button class="small primary" :disabled="noteBusy" @click="changeNotesDir">
                        {{ noteBusy ? "处理中…" : "修改" }}
                    </button>
                </div>
            </section>

            <section
                v-show="activeTab === 'ai'"
                id="settings-panel-ai"
                class="card"
                role="tabpanel"
                aria-labelledby="settings-tab-ai"
            >
                <h3 class="section-title">AI 模型</h3>
                <p class="section-hint">配置后可在左侧「✦ AI 助手」面板直接对话操作待办；密钥只保存在本机数据库。</p>

                <div class="theme-seg ai-seg" role="radiogroup" aria-label="AI 协议">
                    <button
                        v-for="p in AI_PROTOCOLS"
                        :key="p.value"
                        class="theme-seg-item ai-seg-item"
                        :class="{ active: aiForm.protocol === p.value }"
                        role="radio"
                        :aria-checked="aiForm.protocol === p.value"
                        :title="p.hint"
                        @click="aiForm.protocol = p.value"
                    >{{ p.label }}</button>
                </div>
                <p class="section-hint ai-proto-hint">{{ aiProtocolMeta.hint }}</p>

                <div class="ai-form">
                    <label class="ai-field">
                        <span class="ai-label">端点地址</span>
                        <input v-model="aiForm.base_url" type="text" :placeholder="aiProtocolMeta.placeholder" spellcheck="false" />
                    </label>
                    <label class="ai-field">
                        <span class="ai-label">API Key</span>
                        <span class="ai-key-row">
                            <input
                                v-model="aiForm.api_key"
                                :type="aiKeyVisible ? 'text' : 'password'"
                                placeholder="sk-…（本地推理可留空）"
                                spellcheck="false"
                                autocomplete="off"
                            />
                            <button class="small ghost ai-key-toggle" type="button" @click="aiKeyVisible = !aiKeyVisible">
                                {{ aiKeyVisible ? "隐藏" : "显示" }}
                            </button>
                        </span>
                    </label>
                    <label class="ai-field">
                        <span class="ai-label">模型名</span>
                        <input v-model="aiForm.model" type="text" placeholder="如 deepseek-chat / claude-sonnet-4-5 / gemini-2.0-flash" spellcheck="false" />
                    </label>
                    <div class="ai-field">
                        <span class="ai-label">联网搜索</span>
                        <div class="theme-seg ai-seg" role="radiogroup" aria-label="联网搜索源">
                            <button
                                v-for="p in SEARCH_PROVIDERS"
                                :key="p.value || 'off'"
                                class="theme-seg-item ai-seg-item"
                                :class="{ active: aiForm.search_provider === p.value }"
                                role="radio"
                                :aria-checked="aiForm.search_provider === p.value"
                                :title="p.hint"
                                @click="aiForm.search_provider = p.value"
                            >{{ p.label }}</button>
                        </div>
                        <p class="section-hint ai-proto-hint">{{ searchProviderMeta.hint }}</p>
                        <label v-if="aiForm.search_provider === 'tavily'" class="ai-search-key">
                            <span class="ai-label">Tavily API Key</span>
                            <input v-model="aiForm.search_api_key" type="password" placeholder="tvly-…" spellcheck="false" autocomplete="off" />
                        </label>
                    </div>
                    <div class="ai-field">
                        <span class="ai-label">可执行命令</span>
                        <div class="theme-seg ai-seg" role="radiogroup" aria-label="可执行命令开关">
                            <button
                                v-for="p in COMMAND_TOGGLE"
                                :key="String(p.value)"
                                class="theme-seg-item ai-seg-item"
                                :class="{ active: aiForm.run_command_enabled === p.value }"
                                role="radio"
                                :aria-checked="aiForm.run_command_enabled === p.value"
                                :title="p.hint"
                                @click="aiForm.run_command_enabled = p.value"
                            >{{ p.label }}</button>
                        </div>
                        <p class="section-hint ai-proto-hint">{{ commandToggleMeta.hint }}</p>
                    </div>
                    <label class="ai-field">
                        <span class="ai-label">助手人设（可选）</span>
                        <textarea v-model="aiForm.persona" rows="4" placeholder="留空用内置助手。写你希望它扮演的角色与风格，例如：你是我的项目协调员，说话直接，汇报只给结论和风险。"></textarea>
                    </label>
                </div>

                <div class="ai-actions">
                    <button class="primary small" :disabled="aiSaving" @click="saveAI">{{ aiSaving ? "保存中…" : "保存" }}</button>
                    <button class="small" :disabled="aiTesting" @click="testAI">{{ aiTesting ? "连接中…" : "测试连接" }}</button>
                    <span v-if="aiTestReply" class="ai-test-reply">模型回复：{{ aiTestReply }}</span>
                </div>

                <!-- 技能：目录里一个 .md 或一个含 SKILL.md 的目录包即一条技能，默认全启用，开关存 skills.json -->
                <div class="ai-skills">
                    <div class="ai-skills-head">
                        <h4>技能（可选）</h4>
                        <div class="ai-skills-actions">
                            <button class="small ghost" @click="openSkillsDir">打开技能目录</button>
                            <button class="small ghost" :disabled="skillsLoading" @click="loadSkills">{{ skillsLoading ? "刷新中…" : "刷新" }}</button>
                        </div>
                    </div>
                    <p class="section-hint">技能目录里一个 .md 文件，或一个含 SKILL.md 的目录包，都是一条技能（下次对话自动带上）；开关按条目记忆，条目名即开关键。</p>
                    <div v-for="sk in aiSkills?.Skills ?? []" :key="sk.Name" class="ai-skill-row">
                        <label class="ai-skill-name">
                            <input type="checkbox" :checked="sk.Enabled" @change="toggleSkill(sk)" />
                            <span>{{ sk.Title }}</span>
                        </label>
                        <span class="ai-skill-preview" :title="sk.Preview">{{ sk.Preview }}</span>
                        <span v-if="sk.FileCount > 0" class="ai-skill-time" :title="`技能包内含 ${sk.FileCount} 个兄弟文件（按需读取，不自动展开）`">+{{ sk.FileCount }} 文件</span>
                        <span class="ai-skill-time">{{ formatClock(sk.ModTime) }}</span>
                    </div>
                    <p v-if="aiSkills && (aiSkills.Skills?.length ?? 0) === 0" class="section-hint">
                        还没有技能——点「打开技能目录」，放一个 .md（写上想让助手遵循的规则），或放一个含 SKILL.md 的技能包目录（可带 lead-prompt.md 等兄弟文件）。
                    </p>
                </div>
            </section>

            <section
                v-show="activeTab === 'toolperm'"
                id="settings-panel-toolperm"
                class="card"
                role="tabpanel"
                aria-labelledby="settings-tab-toolperm"
            >
                <h3 class="section-title">工具权限</h3>
                <p class="section-hint">
                    内置助手每次调用工具前按三态准入：允许=直接执行；需确认=弹窗等你裁决，可点「本会话记住」（记住只在当前会话内生效，新会话仍需确认）；禁止=一律拒绝。这里的策略持久保存、对所有会话生效。
                </p>
                <div v-for="group in toolPermGroups" :key="group.category" class="perm-group">
                    <h4 class="perm-group-title">{{ group.category }}</h4>
                    <div v-for="entry in group.items" :key="entry.name" class="perm-row">
                        <span class="perm-name" :title="entry.name">{{ entry.name }}</span>
                        <span class="perm-desc" :title="entry.description">{{ entry.description }}</span>
                        <div class="theme-seg perm-seg" role="radiogroup" :aria-label="`${entry.name} 策略`">
                            <button
                                v-for="p in TOOL_POLICIES"
                                :key="p.value"
                                class="theme-seg-item perm-seg-item"
                                :class="{ active: entry.policy === p.value }"
                                role="radio"
                                :aria-checked="entry.policy === p.value"
                                :title="p.hint"
                                :disabled="toolPermSaving === entry.name"
                                @click="setToolPolicy(entry, p.value)"
                            >{{ p.label }}</button>
                        </div>
                        <button
                            v-if="!isDefaultPolicy(entry)"
                            class="small ghost perm-reset"
                            title="清除覆盖，回到代码默认策略"
                            :disabled="toolPermSaving === entry.name"
                            @click="resetToolPolicy(entry)"
                        >恢复默认</button>
                    </div>
                </div>
                <p v-if="!toolPermLoading && toolPermEntries.length === 0" class="section-hint">权限目录暂不可用（后端未返回条目）。</p>
            </section>

            <section
                v-show="activeTab === 'mobile'"
                id="settings-panel-mobile"
                class="card"
                role="tabpanel"
                aria-labelledby="settings-tab-mobile"
            >
                <h3 class="section-title">移动端访问</h3>
                <p class="section-hint">同一 Wi-Fi 下用手机扫码即可在浏览器里查看与更新待办（只做基础功能）。</p>

                <div v-if="mobileUrls.length > 0" class="mobile-box">
                    <div class="mobile-qr">
                        <img v-if="mobileUrls[mobileIndex].qr" :src="mobileUrls[mobileIndex].qr" alt="扫码访问二维码" class="mobile-qr-img" />
                        <p v-else class="mobile-nourl">二维码生成失败</p>
                    </div>
                    <div class="mobile-info">
                        <p class="mobile-label">访问地址</p>
                        <p class="mobile-url">{{ mobileUrls[mobileIndex].url }}</p>
                        <button class="small copy-btn" :class="{ copied: mobileCopy }" @click="copyMobileUrl">
                            {{ mobileCopy ? "已复制" : "复制" }}
                        </button>
                        <p v-if="mobileUrls.length > 1" class="mobile-hint">检测到多个网卡：如首选地址连不上，请切换到其它地址。</p>
                        <div v-if="mobileUrls.length > 1" class="mobile-switch">
                            <button
                                v-for="(_, i) in mobileUrls"
                                :key="i"
                                class="mobile-switch-item"
                                :class="{ active: mobileIndex === i }"
                                @click="pickMobile(i)"
                            >{{ i + 1 }}</button>
                        </div>
                    </div>
                </div>
                <p v-else class="mobile-nourl">移动端服务未启动。重启应用后重试；若持续不可用，请查看日志（MOBILE listening）。</p>

                <div class="mobile-regen">
                    <button class="small copy-btn" :disabled="regenerating || mobileUrls.length === 0" @click="regenerateMobile">
                        {{ regenerating ? "生成中…" : "重新生成令牌" }}
                    </button>
                    <p class="mobile-regen-hint">
                        地址与令牌已固定：重启应用后二维码不变，扫码一次长期可用（换 Wi-Fi 导致 IP 变化时需用新地址重扫）。
                        怀疑地址泄露时点此重新生成，旧地址立即失效。
                    </p>
                </div>
                <p class="section-hint">提示：手机与电脑需在同一局域网；公司网络或访客 Wi-Fi 可能隔离设备（AP 隔离），无法互访。</p>
            </section>

            <section
                v-show="activeTab === 'mcp'"
                id="settings-panel-mcp"
                class="card"
                role="tabpanel"
                aria-labelledby="settings-tab-mcp"
            >
                <h3 class="section-title">MCP 接入</h3>
                <div v-for="row in intro" :key="row.k" class="intro-row">
                    <span class="intro-key">{{ row.k }}</span>
                    <span class="intro-value">{{ row.v }}</span>
                </div>
                <p class="section-hint">30 个工具涵盖任务（含 start_task 开始 / reopen_task 重开）、字段、附件、归档、协作动态与 Markdown 笔记；详情见 docs/mcp.md。</p>

                <div class="install">
                    <h4 class="install-title">一键接入 AI 客户端</h4>
                    <p class="install-lead">不用复制文件、不用改配置：已自动识别本程序的安装位置，点一下就能把待办接入你电脑上的 AI 客户端。</p>
                    <div class="install-path">
                        <span class="install-path-label">当前程序位置（自动识别）</span>
                        <code class="install-path-value">{{ exePath || "未能取得程序路径，请使用下方手动配置" }}</code>
                    </div>

                    <div class="mcp-clients">
                        <div
                            v-for="c in mcpClients"
                            :key="c.id"
                            class="mcp-client"
                            :class="{ off: !c.installed, done: c.configured }"
                        >
                            <div class="mcp-client-main">
                                <span class="mcp-client-name">{{ c.name }}</span>
                                <span class="mcp-client-state">
                                    {{ !c.installed ? "未检测到（未安装）" : c.configured ? "已接入" : "已检测到，待接入" }}
                                </span>
                            </div>
                            <button
                                class="small copy-btn"
                                :disabled="!c.installed || !!mcpBusy"
                                @click="installMcpClient(c)"
                            >
                                {{ mcpBusy === c.id ? "写入中…" : c.configured ? "重新写入" : "一键接入" }}
                            </button>
                        </div>
                        <p v-if="mcpClients.length === 0" class="section-hint">
                            未检测到 AI 客户端（支持 WorkBuddy、ZCode、Claude Desktop）。安装其中任意一个后重新打开本页即可一键接入。
                        </p>
                    </div>

                    <ol class="install-steps">
                        <li>
                            <span class="step-no">1</span>
                            <span class="step-body">找到你正在用的 AI 客户端，点右侧的<b>一键接入</b>（自动写入配置，不影响该客户端里已有的其它 AI 工具；首次写入前会备份原配置）。</span>
                        </li>
                        <li>
                            <span class="step-no">2</span>
                            <span class="step-body">完全退出并重新打开该客户端（不是只关窗口，托盘图标也要退出）。</span>
                        </li>
                        <li>
                            <span class="step-no">3</span>
                            <span class="step-body">在客户端里对它说「用 todo-mcp 帮我新建一个任务」，约 2 秒后本窗口就能看到。</span>
                        </li>
                    </ol>

                    <details class="install-advanced">
                        <summary>给其它 AI 客户端用手动配置</summary>
                        <p class="section-hint">
                            其它支持「stdio + command」配置的客户端，可在其 MCP 配置里粘贴下面 JSON（Windows 路径反斜杠写成 <code>\\</code> 或用正斜杠 <code>/</code>，配置后重启客户端）。
                            ZCode 的配置形状不同（<code>mcp.servers</code>），请用上方一键接入。
                        </p>
                        <div class="cfg">
                            <pre class="cfg-code"><code>{{ mcpConfig }}</code></pre>
                            <button class="small copy-btn" :class="{ copied }" @click="copyConfig">{{ copied ? "已复制" : "复制" }}</button>
                        </div>
                    </details>
                </div>
            </section>

            <section
                v-show="activeTab === 'about'"
                id="settings-panel-about"
                class="card"
                role="tabpanel"
                aria-labelledby="settings-tab-about"
            >
                <h3 class="section-title">关于与更新</h3>
                <div class="about-row">
                    <span class="about-label">当前版本</span>
                    <span class="about-version">{{ displayVersion(appVersion) }}</span>
                </div>
                <div class="about-row">
                    <span class="about-label">官方网站</span>
                    <button class="about-link" title="在浏览器打开项目官网" @click="openOfficialSite">
                        todo-mcp-47-113-102-128.sslip.io ↗
                    </button>
                </div>
                <div class="about-row">
                    <span class="about-label">项目仓库</span>
                    <button class="about-link" title="在浏览器打开项目仓库" @click="openRepoPage">
                        github.com/linCoder96/todo-mcp ↗
                    </button>
                </div>
                <div class="about-row">
                    <span class="about-label">下载页</span>
                    <button class="about-link" title="在浏览器打开 CNB 发布页（默认下载源）" @click="openReleasePage">
                        cnb.cool/progowner/todo-mcp ↗
                    </button>
                    <button class="about-link" title="在浏览器打开 GitHub 发布页（备用）" @click="openGitHubReleases">
                        github.com Releases ↗
                    </button>
                </div>
                <p class="section-hint">检查更新默认走 CNB（国内直连快），不可用时自动回落 GitHub Releases；下载与安装只替换程序本体，不触碰你的任务数据。</p>

                <div class="update-actions">
                    <button
                        class="small ghost"
                        :disabled="updateChecking || installing"
                        @click="checkUpdate"
                    >{{ updateChecking ? "检查中…" : "检查更新" }}</button>
                    <span v-if="!appVersion" class="update-hint">开发构建：更新将安装最新发布版本</span>
                </div>

                <p v-if="updateError" class="update-error">{{ updateError }}</p>

                <p v-if="updateStatus && !updateStatus.has_update" class="update-latest">
                    已是最新版本 <b>{{ updateStatus.latest }}</b>
                </p>

                <div v-if="updateStatus && updateStatus.has_update" class="update-result">
                    <p class="update-latest">
                        发现新版本 <b>{{ updateStatus.latest }}</b>
                        <span class="update-current">（当前 {{ updateStatus.current || "开发构建" }}）</span>
                    </p>
                    <pre v-if="updateStatus.notes" class="update-notes">{{ updateStatus.notes }}</pre>

                    <div class="update-actions">
                        <button
                            v-if="updateStatus.can_install"
                            class="primary small"
                            :disabled="installing || !!updateDone"
                            @click="installUpdate"
                        >{{ installing ? "正在下载…" : updateDone ? "正在重启…" : `立即更新到 ${updateStatus.latest}` }}</button>
                        <button v-else class="primary small" @click="openReleasePage">打开下载页</button>
                        <span v-if="!updateStatus.can_install" class="update-hint">当前平台请到 Release 页手动下载</span>
                    </div>

                    <div v-if="installing || updateDone" class="update-progress">
                        <div class="progress-track">
                            <div
                                class="progress-fill"
                                :class="{ indeterminate: downloadPct < 0 && installing }"
                                :style="downloadPct >= 0 ? { width: downloadPct + '%' } : undefined"
                            ></div>
                        </div>
                        <p class="progress-text">
                            <template v-if="installing">
                                已下载 {{ downloadedText || "0 B" }}<template v-if="downloadTotalText"> / {{ downloadTotalText }}</template>
                                <template v-if="downloadPctText">（{{ downloadPctText }}）</template>
                            </template>
                            <template v-else>更新完成，应用即将重启…</template>
                        </p>
                    </div>
                    <p v-if="installError" class="update-error">{{ installError }}</p>
                </div>
            </section>
        </div>
    </div>
</template>

<style scoped>
/* 左侧分区导航 + 右侧单卡片内容区（沿用侧栏视觉：透明按钮、激活主色软底 + 左指示条）。
   根元素同时带 App 的 .main-panel（flex-direction: column），这里显式覆盖为 row。 */
.settings { height: 100%; display: flex; flex-direction: row; min-width: 0; overflow: hidden; }
.settings-nav {
    width: 156px;
    flex-shrink: 0;
    overflow: auto;
    padding: 14px 10px;
    border-right: 1px solid var(--border);
    background: color-mix(in srgb, var(--card) 60%, transparent);
    backdrop-filter: var(--blur);
    display: flex;
    flex-direction: column;
    gap: 2px;
}
.settings-title { font-size: 15px; font-weight: 650; letter-spacing: -0.01em; margin: 0 0 12px; padding: 0 12px; }
.nav-item {
    text-align: left;
    border-color: transparent;
    background: transparent;
    color: var(--muted);
    border-radius: var(--radius-sm);
    padding: 8px 12px;
    position: relative;
    transition: background 120ms ease, color 120ms ease;
}
.nav-item:hover { background: var(--hover); color: var(--text); }
.nav-item.active {
    background: var(--primary-soft);
    color: var(--primary);
    font-weight: 600;
}
.nav-item.active::before {
    content: "";
    position: absolute;
    left: -10px;
    top: 50%;
    transform: translateY(-50%);
    width: 3px;
    height: 16px;
    border-radius: 999px;
    background: var(--primary);
}
.settings-body { flex: 1; min-width: 0; overflow: auto; padding: 14px 16px 20px; }
.settings-body .card { margin-bottom: 0; }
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

/* 外观：字体选择行与字号分区 */
.appearance-sub { font-size: 12.5px; font-weight: 600; margin: 16px 0 4px; color: var(--text); }
.appearance-row { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; margin-bottom: 2px; }
.appearance-select,
.appearance-input {
    font: inherit;
    font-size: 12.5px;
    color: var(--text);
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 7px;
    padding: 5px 8px;
    min-width: 220px;
    outline: none;
}
.appearance-select:focus-visible,
.appearance-input:focus-visible { border-color: var(--primary); box-shadow: 0 0 0 2px var(--primary-soft); }
.appearance-input { flex: 1; min-width: 180px; }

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

/* 数据存放位置：路径行 + 状态徽章 */
.storage-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin: 12px 0 6px; }
.storage-label { font-size: 12px; color: var(--faint); flex-shrink: 0; }
.storage-path {
    font-family: ui-monospace, SFMono-Regular, Consolas, "Liberation Mono", monospace;
    font-size: 12px;
    color: var(--text);
    background: var(--hover);
    border: 1px solid var(--border);
    border-radius: 7px;
    padding: 4px 8px;
    word-break: break-all;
    line-height: 1.45;
}
.storage-badge {
    flex-shrink: 0;
    font-size: 11px;
    padding: 2px 8px;
    border-radius: 999px;
    color: var(--faint);
    background: var(--hover);
}
.storage-badge.custom { color: var(--primary); background: color-mix(in srgb, var(--primary) 12%, transparent); }
.storage-meta { display: flex; flex-direction: column; gap: 3px; font-size: 12px; color: var(--faint); margin-bottom: 10px; word-break: break-all; }
.storage-note code { font-size: 11.5px; }
.section-subtitle { margin: 18px 0 4px; font-size: 13px; font-weight: 600; color: var(--text); }

/* 本地备份（2026-12-17）：开关 + 保留份数 + 备份列表 */
.backup-row { display: flex; align-items: center; gap: 14px; flex-wrap: wrap; margin-bottom: 10px; }
.backup-switch-label { display: flex; align-items: center; gap: 7px; font-size: 12.5px; color: var(--text); cursor: pointer; }
.backup-switch { accent-color: var(--primary); width: 15px; height: 15px; cursor: pointer; }
.backup-keep-label { display: flex; align-items: center; gap: 6px; font-size: 12.5px; color: var(--faint); }
.backup-keep-input { width: 64px; padding: 4px 8px; }
.backup-saved { font-size: 12px; color: var(--primary); }
.backup-list { display: flex; flex-direction: column; margin-top: 4px; border-top: 1px solid var(--border); }
.backup-item {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 7px 2px;
    border-bottom: 1px solid var(--border);
    font-size: 12.5px;
}
.backup-name { color: var(--text); font-size: 12px; word-break: break-all; }
.backup-meta { flex: 1; color: var(--faint); font-size: 12px; white-space: nowrap; }
.backup-del { color: var(--faint); }
.backup-del:hover { color: var(--danger); }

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

/* 一键接入 AI 客户端：自动识别路径 + 客户端状态行 + 可折叠手动配置 */
.install-lead { font-size: 12px; line-height: 1.6; color: var(--muted); margin: 0 0 10px; }
.install-path {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 7px 10px;
    margin-bottom: 10px;
    background: var(--hover);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
}
.install-path-label { font-size: 11px; color: var(--faint); }
.install-path-value {
    font-family: ui-monospace, "Cascadia Code", Consolas, monospace;
    font-size: 11.5px;
    color: var(--text);
    word-break: break-all;
}
.mcp-clients { display: flex; flex-direction: column; gap: 6px; margin-bottom: 12px; }
.mcp-client {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--card);
}
.mcp-client.off { opacity: 0.55; }
.mcp-client.done { border-color: var(--ok); }
.mcp-client-main { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 1px; }
.mcp-client-name { font-size: 12.5px; font-weight: 600; color: var(--text); }
.mcp-client-state { font-size: 11.5px; color: var(--faint); }
.mcp-client.done .mcp-client-state { color: var(--ok); }
.install-advanced { margin-top: 12px; }
.install-advanced summary { cursor: pointer; font-size: 12px; color: var(--muted); margin-bottom: 8px; }

/* 移动端访问卡片：二维码 + 地址 + 多网卡切换 */
.mobile-box { display: flex; gap: 16px; align-items: flex-start; }
.mobile-qr {
    flex-shrink: 0;
    width: 128px;
    height: 128px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    display: flex;
    align-items: center;
    justify-content: center;
    background: #fff;
    overflow: hidden;
}
.mobile-qr-img { width: 100%; height: 100%; object-fit: contain; }
.mobile-info { flex: 1; min-width: 0; }
.mobile-label { font-size: 12px; font-weight: 600; color: var(--muted); margin: 0 0 4px; }
.mobile-url {
    font-family: ui-monospace, "Cascadia Code", Consolas, monospace;
    font-size: 11.5px;
    color: var(--text);
    word-break: break-all;
    margin: 0 0 8px;
    line-height: 1.5;
    background: var(--hover);
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    padding: 6px 8px;
}
.mobile-hint { font-size: 11.5px; color: var(--faint); margin: 8px 0 0; line-height: 1.5; }
.mobile-switch { display: flex; gap: 6px; margin-top: 10px; }
.mobile-switch-item {
    width: 24px; height: 24px;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--card);
    color: var(--muted);
    font-size: 12px; font-weight: 600;
    cursor: pointer;
}
.mobile-switch-item.active { background: var(--primary); border-color: var(--primary); color: var(--primary-text); }
.mobile-nourl { font-size: 12.5px; color: var(--faint); margin: 4px 0; line-height: 1.6; }
/* 重新生成令牌：按钮 + 说明同行（说明占余宽，按钮免被说明挤走） */
.mobile-regen { display: flex; gap: 10px; align-items: flex-start; margin-top: 10px; padding-top: 10px; border-top: 1px solid var(--border); }
.mobile-regen .copy-btn { flex-shrink: 0; }
.mobile-regen .copy-btn:disabled { opacity: 0.5; cursor: default; }
.mobile-regen-hint { flex: 1; font-size: 11.5px; color: var(--faint); margin: 2px 0 0; line-height: 1.55; }

/* AI 模型卡片：协议分段（复用 theme-seg）+ 紧凑表单 + 动作行 */
.ai-seg { margin-bottom: 8px; }
.ai-seg-item { min-width: 108px; padding: 6px 12px; font-size: 12.5px; font-weight: 600; }
.ai-proto-hint { margin-top: -2px; }
.ai-form { display: flex; flex-direction: column; gap: 9px; margin-top: 4px; }
.ai-field { display: flex; flex-direction: column; gap: 4px; }
.ai-label { font-size: 11.5px; font-weight: 600; color: var(--muted); }
.ai-field input, .ai-field textarea {
    width: 100%;
    font-size: 12.5px;
}
.ai-key-row { display: flex; gap: 6px; align-items: stretch; }
.ai-key-row input { flex: 1; min-width: 0; }
/* 联网搜索：Tavily key 输入与分段保持节奏一致 */
.ai-search-key { display: flex; flex-direction: column; gap: 4px; margin-top: 8px; }
/* AI 技能区块：分隔线 + 行式清单（开关/标题/预览/时间） */
.ai-skills {
    margin-top: 14px;
    padding-top: 12px;
    border-top: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 6px;
}
.ai-skills-head { display: flex; align-items: center; justify-content: space-between; }
.ai-skills-head h4 { margin: 0; font-size: 13px; }
.ai-skills-actions { display: flex; gap: 6px; }
.ai-skill-row { display: flex; align-items: baseline; gap: 8px; font-size: 12.5px; }
.ai-skill-name { display: flex; align-items: center; gap: 6px; white-space: nowrap; font-weight: 600; cursor: pointer; }
.ai-skill-preview { flex: 1; min-width: 0; color: var(--muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ai-skill-time { color: var(--muted); font-size: 11px; white-space: nowrap; }
.ai-key-toggle { flex-shrink: 0; align-self: stretch; }
.ai-actions { display: flex; align-items: center; gap: 8px; margin-top: 12px; flex-wrap: wrap; }
.ai-test-reply { font-size: 12px; color: var(--ok); word-break: break-all; }

/* 关于与更新 */
.about-row { display: flex; align-items: center; gap: 10px; margin-bottom: 8px; }
.about-label { color: var(--muted); font-size: 13px; }
.about-link {
    border: none; background: none; padding: 0; cursor: pointer;
    color: var(--primary); font-size: 13px;
}
.about-link:hover { text-decoration: underline; }
.about-version {
    font-family: ui-monospace, "Cascadia Mono", Consolas, monospace;
    font-size: 13px;
    padding: 2px 8px;
    border-radius: var(--radius-sm);
    background: var(--hover);
    border: 1px solid var(--border);
}
.update-actions { display: flex; align-items: center; gap: 10px; margin-top: 12px; flex-wrap: wrap; }
.update-hint { color: var(--muted); font-size: 12px; }
.update-error { color: var(--danger); font-size: 13px; margin-top: 10px; line-height: 1.5; }
.update-latest { font-size: 14px; margin-top: 10px; }
.update-current { color: var(--muted); font-weight: 400; font-size: 13px; }
.update-notes {
    margin-top: 10px;
    max-height: 180px;
    overflow: auto;
    padding: 10px 12px;
    border-radius: var(--radius-sm);
    background: var(--hover);
    border: 1px solid var(--border);
    font-size: 12px;
    line-height: 1.55;
    white-space: pre-wrap;
    word-break: break-word;
}
.update-progress { margin-top: 14px; }
.progress-track { height: 8px; border-radius: 999px; background: var(--hover); border: 1px solid var(--border); overflow: hidden; }
.progress-fill {
    height: 100%;
    border-radius: 999px;
    background: var(--primary);
    transition: width 200ms ease;
}
.progress-fill.indeterminate { width: 40%; animation: progress-slide 1.2s ease-in-out infinite; }
@keyframes progress-slide {
    0% { transform: translateX(-100%); }
    100% { transform: translateX(260%); }
}
.progress-text { margin-top: 6px; font-size: 12px; color: var(--muted); }

/* 窄窗口：左栏折成顶部横向页签（设置页仍可用，不被导航挤扁） */
@media (max-width: 720px) {
    .settings { flex-direction: column; }
    .settings-nav {
        width: auto;
        flex-direction: row;
        align-items: center;
        overflow-x: auto;
        padding: 8px 10px;
        border-right: none;
        border-bottom: 1px solid var(--border);
    }
    .settings-title { margin: 0 8px 0 2px; padding: 0; }
    .nav-item { white-space: nowrap; padding: 6px 12px; }
    .nav-item.active::before { display: none; }
}

@media (prefers-reduced-motion: reduce) {
    .theme-seg-item, .nav-item, .progress-fill { transition: none; }
    .progress-fill.indeterminate { animation: none; width: 100%; opacity: 0.5; }
}

/* 工具权限分区：紧凑连接式三态分段 + 规整栅格（不复用外观大胶囊） */
.perm-group { margin-bottom: 16px; max-width: 880px; }
.perm-group-title {
    margin: 0 0 8px;
    font-size: 12px;
    font-weight: 600;
    color: var(--muted);
}
.perm-row {
    display: grid;
    grid-template-columns: 160px minmax(0, 1fr) 172px auto;
    align-items: center;
    gap: 12px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    font-size: 12.5px;
}
.perm-row:hover { background: var(--hover); }
.perm-name {
    font-family: ui-monospace, Consolas, monospace;
    font-size: 12px;
    font-weight: 600;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
}
.perm-desc { color: var(--muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
/* 权限行三态分段：窄连接式（三段等分 172px 整体），不复用共享的 .ai-seg */
.perm-seg { width: 172px; padding: 2px; gap: 0; border-radius: 8px; }
.perm-seg-item {
    display: flex;
    flex-direction: row;
    align-items: center;
    justify-content: center;
    min-width: 0;
    flex: 1 1 0;
    padding: 3px 6px;
    font-size: 11.5px;
    border-radius: 6px;
}
.perm-seg-item + .perm-seg-item { margin-left: 2px; }
.perm-reset { flex-shrink: 0; padding: 2px 8px; font-size: 11px; }
</style>
