<script setup lang="ts">
// 移动端清单页（2026-12-10）：单列自适应，只做基础功能。
// 清单 + 状态三态页签 + 搜索 + 悬浮 ＋ 新建（优先级/到期/语音听写）+ 详情抽屉
// （改标题/描述/到期、开始/完成/重开/归档、写动态）。不做：自定义字段编辑、
// 列显隐、分组、批量、日历、仪表盘、设置（桌面版功能）。
// 语音：复用桌面 voice.ts 纯函数；局域网 HTTP 直连非安全上下文时点击给明确
// 提示（浏览器拒绝麦克风），不无声失效。
import { computed, nextTick, onMounted, ref } from "vue";
import { listTasks, createTask, updateTask, taskAction, addComment, getTask, aiExtractVoice, ApiError } from "./api";
import VoiceConfirmDialog from "../components/VoiceConfirmDialog.vue";
import type { VoiceCreateInput } from "../voice-confirm";
import { fmtDateTime, toDatetimeLocal, fromDatetimeLocal, dueFlags, PRIORITY_LABELS, type Task } from "../format";
import { describeCron } from "../recurrence";
import { groupSubtaskRows } from "../subtask";
import { pickRecognitionCtor, extractTranscript, composeDictation, type SREventLike } from "../voice";
import { voiceProbe, voiceErrorHint } from "./voice";

type Tab = "待开始" | "进行中" | "已完成" | "全部";
const TABS: Tab[] = ["待开始", "进行中", "已完成", "全部"];

const tasks = ref<Task[]>([]);
const loading = ref(false);
const error = ref("");
const search = ref("");
const activeTab = ref<Tab>("全部");

// 详情抽屉
const drawer = ref(false);
const detail = ref<Task | null>(null);
const comments = ref<{ ID: string; Author: string; Body: string; CreatedAt: number }[]>([]);
const saving = ref(false);
const newComment = ref("");

// ---------- 悬浮 ＋ 新建 ----------
const composeOpen = ref(false);
const cTitle = ref("");
const cPriority = ref(0);
const cDue = ref("");
const cSaving = ref(false);
const cError = ref("");
const titleInput = ref<HTMLInputElement | null>(null);

function openCompose() {
    composeOpen.value = true;
    cError.value = "";
    // 底部弹层打开后聚焦标题框（移动端 autofocus 属性不弹键盘，手动聚焦更可靠）。
    void nextTick(() => titleInput.value?.focus());
}

function closeCompose() {
    composeOpen.value = false;
    // 关闭弹层时结束听写：标记丢弃，避免 onend 有定稿又弹确认窗。
    discardDictation = true;
    stopDictation();
    cTitle.value = "";
    cPriority.value = 0;
    cDue.value = "";
    cError.value = "";
}

async function submitCompose() {
    const title = cTitle.value.trim();
    if (!title || cSaving.value) return;
    cError.value = "";
    cSaving.value = true;
    try {
        await createTask({
            title,
            priority: cPriority.value > 0 ? cPriority.value : undefined,
            DueAt: fromDatetimeLocal(cDue.value) ?? undefined,
        });
        // 新任务是待开始；当前页签看不到时切回「全部」，确保新建立即可见。
        if (activeTab.value === "已完成") activeTab.value = "全部";
        // 统一走 closeCompose：顺带丢弃进行中的听写（2026-12-29 评审修复），
        // 避免 onend 有定稿时在已关闭的弹层之外弹出确认窗。
        closeCompose();
        await refresh();
    } catch (e) {
        cError.value = e instanceof ApiError ? e.message : String(e);
    } finally {
        cSaving.value = false;
    }
}

// ---------- 语音听写（新建弹层内） ----------
// 2026-12-28：识别中显示独立状态条 + 实时中间文本；识别结束不再回填标题框手动
// 保存，而是打开共享的轻量确认弹窗（AI 提取候选，失败/未配置降级本地规则解析），
// 确认后才创建。
const listening = ref(false);
const liveText = ref("");
const voiceHint = ref("");
const voiceTranscript = ref("");
const voiceConfirmOpen = ref(false);
// discardDictation 关闭弹层/取消听写时置位：onend 不再弹确认窗。
let discardDictation = false;

// confirmVoiceCreate 语音确认弹窗确认后的创建回调（口径与 submitCompose 一致，
// DueAt 走 Go 字段名口径传 epoch 毫秒）。部分失败时先刷新已入库的条数再上抛，
// 错误文案带已完成条数，避免用户重试整批造成重复创建。
async function confirmVoiceCreate(items: VoiceCreateInput[]): Promise<void> {
    let created = 0;
    try {
        for (const it of items) {
            await createTask({
                title: it.title,
                priority: it.priority > 0 ? it.priority : undefined,
                DueAt: it.dueAt ?? undefined,
            });
            created++;
        }
    } catch (err) {
        if (created > 0) await refresh();
        const msg = err instanceof Error ? err.message : String(err);
        throw new Error(created > 0 ? `前 ${created} 条已创建，第 ${created + 1} 条失败：${msg}` : `创建失败：${msg}`);
    }
    if (activeTab.value === "已完成") activeTab.value = "全部";
    await refresh();
}

function onVoiceCreated() {
    closeCompose();
}

// 特性探测：无识别器 → 不渲染按钮；有但非安全上下文（HTTP 直连）→ 点击先提示。
const srCtor = pickRecognitionCtor(globalThis as never) as
    | (new () => {
        lang: string;
        interimResults: boolean;
        continuous: boolean;
        start(): void;
        stop(): void;
        onresult: ((e: SREventLike) => void) | null;
        onerror: ((e: { error: string }) => void) | null;
        onend: (() => void) | null;
      })
    | null;
const voice = voiceProbe(globalThis as never, typeof isSecureContext !== "undefined" ? isSecureContext : false);
const voiceAvailable = voice.supported;

let rec: InstanceType<NonNullable<typeof srCtor>> | null = null;

function startDictation() {
    // 确认弹窗开着时不接受新的听写：避免新一轮 onend 改写 transcript，弹窗里
    // 出现「新转写 + 旧候选」的错配（2026-12-29 评审修复）。
    if (!srCtor || listening.value || voiceConfirmOpen.value) return;
    if (voice.blockedByInsecure) {
        voiceHint.value = voiceErrorHint("not-allowed");
        return;
    }
    voiceHint.value = "";
    discardDictation = false;
    rec = new srCtor();
    rec.lang = "zh-CN";
    rec.interimResults = true;
    rec.continuous = false;
    // 定稿口径与桌面一致（composeDictation：最新 final 替换，不累加）。
    let lastFinal = "";
    rec.onresult = (e: SREventLike) => {
        const cur = extractTranscript(e);
        if (cur.final) lastFinal = cur.final;
        liveText.value = composeDictation(lastFinal, cur.interim);
    };
    rec.onerror = (e: { error: string }) => {
        voiceHint.value = voiceErrorHint(e.error);
    };
    rec.onend = () => {
        listening.value = false;
        liveText.value = "";
        const text = lastFinal.trim();
        if (discardDictation) {
            discardDictation = false;
            return;
        }
        if (text) {
            voiceTranscript.value = text;
            voiceConfirmOpen.value = true;
        }
    };
    listening.value = true;
    try {
        rec.start();
    } catch {
        listening.value = false;
        voiceHint.value = "语音识别启动失败";
    }
}

function stopDictation() {
    if (!listening.value) return;
    try { rec?.stop(); } catch { /* 已结束 */ }
}

function toggleDictation() {
    if (listening.value) stopDictation();
    else startDictation();
}

function statusLabel(s: number): string {
    return s === 0 ? "待开始" : s === 1 ? "进行中" : "已完成";
}

// tabFilter 页签过滤（口径与桌面一致：全部=未归档；已归档不进移动端列表）。
const filtered = computed(() => {
    let list = tasks.value;
    switch (activeTab.value) {
        case "待开始":
            list = list.filter((t) => t.Status === 0);
            break;
        case "进行中":
            list = list.filter((t) => t.Status === 1);
            break;
        case "已完成":
            list = list.filter((t) => t.Status === 2);
            break;
        default:
            break;
    }
    const q = search.value.trim();
    if (q) {
        const needle = q.toLowerCase();
        list = list.filter((t) => (t.Title + (t.Description ?? "")).toLowerCase().includes(needle));
    }
    return list;
});

// viewRows 过滤后的父子视图序列（2026-12-11 父子任务）：子随父缩进 + 父行
// 进度徽标；移动端单列卡片不折叠（全展开，保持一屏可扫）。父不在结果集的
// 子任务按原位置平铺（与桌面同口径）。
const viewRows = computed(() => groupSubtaskRows(filtered.value));

const counts = computed(() => ({
    all: tasks.value.length,
    pending: tasks.value.filter((t) => t.Status === 0).length,
    doing: tasks.value.filter((t) => t.Status === 1).length,
    done: tasks.value.filter((t) => t.Status === 2).length,
}));

async function refresh() {
    loading.value = true;
    error.value = "";
    try {
        tasks.value = await listTasks();
    } catch (e) {
        error.value = e instanceof ApiError ? e.message : String(e);
    } finally {
        loading.value = false;
    }
}

async function openDetail(id: string) {
    drawer.value = true;
    detail.value = null;
    try {
        const d = await getTask(id);
        detail.value = d.task;
        comments.value = (d.comments ?? []) as typeof comments.value;
        // 编辑字段初始化（仅详情加载时一次，避免 @focus 重写其它输入）。
        editTitle.value = d.task.Title;
        editDesc.value = d.task.Description ?? "";
        editDue.value = toDatetimeLocal(d.task.DueAt);
    } catch (e) {
        error.value = e instanceof ApiError ? e.message : String(e);
    }
}

async function act(action: string) {
    if (!detail.value || saving.value) return;
    saving.value = true;
    try {
        const t = await taskAction(detail.value.ID, action);
        detail.value = t;
        await refresh();
    } catch (e) {
        error.value = e instanceof ApiError ? e.message : String(e);
    } finally {
        saving.value = false;
    }
}

// 详情编辑字段（openDetail 时初始化）
const editTitle = ref("");
const editDesc = ref("");
const editDue = ref("");

async function saveEditor() {
    if (!detail.value || saving.value) return;
    const patch: Record<string, unknown> = { title: editTitle.value.trim() || detail.value.Title };
    if (editDesc.value !== (detail.value.Description ?? "")) {
        patch.description = editDesc.value === "" ? null : editDesc.value;
    }
    const due = fromDatetimeLocal(editDue.value);
    if (due !== detail.value.DueAt) {
        patch.due_at = due === null ? null : new Date(due).toISOString();
    }
    saving.value = true;
    try {
        detail.value = await updateTask(detail.value.ID, patch);
        await refresh();
    } catch (e) {
        error.value = e instanceof ApiError ? e.message : String(e);
    } finally {
        saving.value = false;
    }
}

async function submitComment() {
    if (!detail.value || !newComment.value.trim()) return;
    try {
        await addComment(detail.value.ID, newComment.value.trim());
        newComment.value = "";
        const d = await getTask(detail.value.ID);
        comments.value = (d.comments ?? []) as typeof comments.value;
    } catch (e) {
        error.value = e instanceof ApiError ? e.message : String(e);
    }
}

onMounted(refresh);
</script>

<template>
    <div class="m-app">
        <!-- 顶栏 -->
        <header class="m-header">
            <div class="m-title-row">
                <h1 class="m-brand">待办</h1>
                <span class="m-count">{{ counts.all }} 条</span>
            </div>
            <div class="m-search">
                <input v-model="search" type="search" placeholder="搜索任务" class="m-search-input" />
            </div>
        </header>

        <!-- 快捷新建：悬浮 ＋（底部弹层：标题/优先级/到期/语音） -->
        <button class="m-fab" aria-label="新建任务" @click="openCompose">＋</button>

        <!-- 新建弹层 -->
        <div v-if="composeOpen" class="m-overlay" @click.self="closeCompose">
            <section class="m-sheet">
                <header class="m-sheet-head">
                    <h2 class="m-sheet-title">新建任务</h2>
                    <button class="m-close" aria-label="关闭" @click="closeCompose">×</button>
                </header>
                <div class="m-sheet-body">
                    <div class="m-field">
                        <label class="m-label">标题</label>
                        <div class="m-title-with-voice">
                            <input
                                ref="titleInput"
                                v-model="cTitle"
                                type="text"
                                placeholder="输入标题，回车保存"
                                class="m-input"
                                @keydown.enter.prevent="submitCompose"
                            />
                            <button
                                v-if="voiceAvailable"
                                class="m-mic"
                                :class="{ active: listening }"
                                :aria-label="listening ? '结束听写' : '语音输入'"
                                @click="toggleDictation"
                            >🎤</button>
                        </div>
                        <div v-if="listening" class="m-voice-live">
                            <span class="m-voice-live-label">🎙 正在听写…（再点 🎤 结束）</span>
                            <span class="m-voice-live-text" aria-live="polite">{{ liveText || "请说话…" }}</span>
                        </div>
                        <p v-if="voiceHint" class="m-voice-hint">{{ voiceHint }}</p>
                    </div>
                    <div class="m-field">
                        <label class="m-label">优先级</label>
                        <div class="m-seg" role="radiogroup" aria-label="优先级">
                            <button
                                v-for="(label, i) in PRIORITY_LABELS"
                                :key="i"
                                class="m-seg-item"
                                :class="{ active: cPriority === i }"
                                role="radio"
                                :aria-checked="cPriority === i"
                                @click="cPriority = i"
                            >{{ label }}</button>
                        </div>
                    </div>
                    <div class="m-field">
                        <label class="m-label">到期时间（可选）</label>
                        <input v-model="cDue" type="datetime-local" class="m-input" />
                    </div>
                    <p v-if="cError" class="m-error">{{ cError }}</p>
                    <button class="m-btn m-btn-primary m-save" :disabled="cSaving || !cTitle.trim()" @click="submitCompose">保存</button>
                </div>
            </section>
        </div>

        <!-- 页签 -->
        <nav class="m-tabs">
            <button
                v-for="tab in TABS"
                :key="tab"
                class="m-tab"
                :class="{ active: activeTab === tab }"
                @click="activeTab = tab"
            >
                {{ tab }}<span class="m-tab-count">{{ counts[tab === "全部" ? "all" : tab === "待开始" ? "pending" : tab === "进行中" ? "doing" : "done"] }}</span>
            </button>
        </nav>

        <p v-if="error" class="m-error">{{ error }}</p>
        <p v-if="loading" class="m-hint">加载中…</p>

        <!-- 列表 -->
        <main class="m-list">
            <p v-if="!loading && filtered.length === 0" class="m-hint">没有任务</p>
            <article
                v-for="row in viewRows"
                :key="row.task.ID"
                class="m-card"
                :class="{ done: row.task.Status === 2, overdue: dueFlags(row.task).overdue, child: row.depth === 1 }"
                @click="openDetail(row.task.ID)"
            >
                <div class="m-card-head">
                    <span class="m-status" :class="'s' + row.task.Status">{{ statusLabel(row.task.Status) }}</span>
                    <span v-if="row.task.Priority > 0" class="m-priority" :class="'p' + row.task.Priority">P{{ row.task.Priority }}</span>
                    <span v-if="row.progress" class="m-sub" :class="{ done: row.progress.done === row.progress.total }">子 {{ row.progress.done }}/{{ row.progress.total }}</span>
                    <span v-if="row.task.Recurrence" class="m-sch" :title="describeCron(row.task.Recurrence) || row.task.Recurrence">⏰ {{ describeCron(row.task.Recurrence) || row.task.Recurrence }}</span>
                    <span v-if="row.task.DueAt" class="m-due" :class="{ overdue: dueFlags(row.task).overdue, today: dueFlags(row.task).dueToday }">
                        {{ fmtDateTime(row.task.DueAt) }}
                    </span>
                </div>
                <h2 class="m-card-title">{{ row.task.Title }}</h2>
                <p v-if="row.task.Description" class="m-card-desc">{{ row.task.Description }}</p>
                <div v-if="row.task.CommentCount > 0" class="m-card-foot">评 {{ row.task.CommentCount }}</div>
            </article>
        </main>

        <!-- 详情抽屉 -->
        <div v-if="drawer" class="m-overlay" @click.self="drawer = false">
            <section class="m-sheet">
                <header class="m-sheet-head">
                    <h2 class="m-sheet-title">{{ detail ? detail.Title : "加载中…" }}</h2>
                    <button class="m-close" @click="drawer = false">×</button>
                </header>

                <div v-if="detail" class="m-sheet-body">
                    <!-- 状态操作 -->
                    <div class="m-actions">
                        <button v-if="detail.Status === 0" class="m-btn m-btn-primary" :disabled="saving" @click="act('start')">开始</button>
                        <button v-if="detail.Status !== 2" class="m-btn m-btn-primary" :disabled="saving" @click="act('complete')">完成</button>
                        <button v-if="detail.Status === 2" class="m-btn" :disabled="saving" @click="act('reopen')">重开</button>
                        <button class="m-btn" :disabled="saving" @click="act('archive')">归档</button>
                    </div>

                    <!-- 编辑字段 -->
                    <div class="m-field">
                        <label class="m-label">标题</label>
                        <input v-model="editTitle" class="m-input" />
                    </div>
                    <div class="m-field">
                        <label class="m-label">描述</label>
                        <textarea v-model="editDesc" rows="3" class="m-input"></textarea>
                    </div>
                    <div class="m-field">
                        <label class="m-label">到期时间</label>
                        <input v-model="editDue" type="datetime-local" class="m-input" />
                    </div>
                    <button class="m-btn m-btn-primary m-save" :disabled="saving" @click="saveEditor">保存修改</button>

                    <p class="m-meta">
                        状态 {{ statusLabel(detail.Status) }} · 优先级 {{ PRIORITY_LABELS[detail.Priority] }} ·
                        创建 {{ fmtDateTime(detail.CreatedAt) }}
                    </p>

                    <!-- 动态 -->
                    <div class="m-comments">
                        <h3 class="m-subtitle">动态</h3>
                        <div class="m-comment-input">
                            <input v-model="newComment" class="m-input" placeholder="写条动态…" @keydown.enter.prevent="submitComment" />
                            <button class="m-btn" @click="submitComment">发送</button>
                        </div>
                        <p v-if="comments.length === 0" class="m-hint">暂无动态</p>
                        <div v-for="c in comments" :key="c.ID" class="m-comment">
                            <span class="m-comment-author">{{ c.Author }}</span>
                            <span class="m-comment-time">{{ fmtDateTime(c.CreatedAt) }}</span>
                            <p class="m-comment-body">{{ c.Body }}</p>
                        </div>
                    </div>
                </div>
            </section>
        </div>

        <VoiceConfirmDialog
            v-if="voiceConfirmOpen"
            :transcript="voiceTranscript"
            :extract="aiExtractVoice"
            :create="confirmVoiceCreate"
            @created="onVoiceCreated"
            @close="voiceConfirmOpen = false"
        />
    </div>
</template>

<style>
/* 移动端样式：单列自适应，无桌面样式依赖（自包含 token）。 */
:root {
    --mbg: #f3f4f8;
    --mcard: #ffffff;
    --mtext: #1a1d27;
    --mmuted: #5d6472;
    --mfaint: #9299a8;
    --mborder: #dcdfe8;
    --mprimary: #5b5bd6;
    --mprimary-strong: #4a4ac9;
    --mdanger: #d64545;
    --mok: #1e9e57;
    --mradius: 10px;
}
* { box-sizing: border-box; }
html, body { margin: 0; padding: 0; height: 100%; }
body {
    font-family: -apple-system, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif;
    background: var(--mbg);
    color: var(--mtext);
    -webkit-font-smoothing: antialiased;
    padding: env(safe-area-inset-top) env(safe-area-inset-right) env(safe-area-inset-bottom) env(safe-area-inset-left);
}
.m-app { max-width: 640px; margin: 0 auto; min-height: 100vh; display: flex; flex-direction: column; }

/* 顶栏 */
.m-header { padding: 14px 16px 8px; background: var(--mcard); border-bottom: 1px solid var(--mborder); position: sticky; top: 0; z-index: 10; }
.m-title-row { display: flex; align-items: baseline; justify-content: space-between; }
.m-brand { font-size: 20px; font-weight: 700; margin: 0; color: var(--mprimary); }
.m-count { font-size: 12px; color: var(--mmuted); }
.m-search { margin-top: 8px; }
.m-search-input { width: 100%; padding: 9px 12px; border: 1px solid var(--mborder); border-radius: var(--mradius); font-size: 14px; background: var(--mbg); }

/* 悬浮 ＋ 新建按钮：右下角，避开 iOS 安全区；弹层（overlay z100）打开时自然被盖住 */
.m-fab {
    position: fixed;
    right: calc(16px + env(safe-area-inset-right));
    bottom: calc(18px + env(safe-area-inset-bottom));
    width: 54px;
    height: 54px;
    border: none;
    border-radius: 50%;
    background: linear-gradient(180deg, var(--mprimary), var(--mprimary-strong));
    color: #fff;
    font-size: 28px;
    line-height: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    box-shadow: 0 4px 16px color-mix(in srgb, var(--mprimary) 45%, transparent);
    cursor: pointer;
    z-index: 50;
}
.m-fab:active { transform: scale(0.96); }

/* 新建弹层内：标题框 + 🎤 */
.m-title-with-voice { display: flex; gap: 8px; align-items: stretch; }
.m-title-with-voice .m-input { flex: 1; }
.m-mic {
    flex: none;
    width: 42px;
    border: 1px solid var(--mborder);
    border-radius: var(--mradius);
    background: var(--mcard);
    font-size: 17px;
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
}
.m-mic.active {
    border-color: var(--mprimary);
    color: var(--mprimary);
    background: #e6e6fb;
    animation: mic-pulse 1.4s ease-in-out infinite;
}
@keyframes mic-pulse {
    0%, 100% { box-shadow: 0 0 0 0 rgba(91, 91, 214, 0.2); }
    50% { box-shadow: 0 0 0 6px rgba(91, 91, 214, 0.2); }
}
.m-voice-live {
    display: flex;
    flex-direction: column;
    gap: 2px;
    margin: 6px 2px 0;
    padding: 6px 10px;
    border: 1px solid rgba(91, 91, 214, 0.3);
    background: #e6e6fb;
    border-radius: 8px;
    font-size: 12px;
    line-height: 1.5;
    color: var(--mprimary);
}
.m-voice-live-label { font-weight: 600; }
.m-voice-live-text { color: var(--mtext); word-break: break-word; opacity: 0.85; }
.m-voice-hint { font-size: 12px; color: #9a6b00; margin: 6px 2px 0; line-height: 1.5; }

/* 优先级分段胶囊（与设置页主题段同风格） */
.m-seg { display: flex; gap: 2px; background: #eef0f7; border: 1px solid var(--mborder); border-radius: 999px; padding: 3px; }
.m-seg-item {
    flex: 1;
    padding: 7px 0;
    border: none;
    border-radius: 999px;
    background: transparent;
    color: var(--mmuted);
    font-size: 13px;
    font-weight: 600;
    cursor: pointer;
}
.m-seg-item.active { background: var(--mprimary); color: #fff; }
@media (prefers-reduced-motion: reduce) {
    .m-mic.active { animation: none; }
}

/* 页签 */
.m-tabs { display: flex; gap: 4px; padding: 8px 12px; background: var(--mcard); border-bottom: 1px solid var(--mborder); position: sticky; top: 92px; z-index: 9; overflow-x: auto; }
.m-tab { flex: 1; padding: 7px 4px; border: none; border-radius: 8px; background: transparent; color: var(--mmuted); font-size: 13px; font-weight: 600; white-space: nowrap; }
.m-tab.active { background: var(--mprimary); color: #fff; }
.m-tab-count { font-size: 11px; opacity: 0.75; margin-left: 3px; }

/* 列表 */
.m-list { flex: 1; padding: 12px 12px 88px; display: flex; flex-direction: column; gap: 10px; }
.m-card { background: var(--mcard); border: 1px solid var(--mborder); border-radius: var(--mradius); padding: 12px 14px; box-shadow: 0 1px 2px rgba(16,20,40,0.04); cursor: pointer; }
.m-card.done { opacity: 0.62; }
.m-card.overdue { border-left: 3px solid var(--mdanger); }
.m-card-head { display: flex; align-items: center; gap: 8px; margin-bottom: 6px; }
.m-status { font-size: 11px; font-weight: 600; padding: 2px 8px; border-radius: 999px; }
.m-status.s0 { background: #eef0f7; color: var(--mmuted); }
.m-status.s1 { background: #e6e6fb; color: var(--mprimary); }
.m-status.s2 { background: #e2f6ea; color: var(--mok); }

/* 父子任务（2026-12-11）：子任务缩进 + 父行进度徽标 */
.m-card.child { margin-left: 18px; }
.m-sub { font-size: 11px; font-weight: 600; padding: 2px 8px; border-radius: 999px; background: var(--mborder); color: var(--mmuted); }
.m-sub.done { background: #e2f6ea; color: var(--mok); }
.m-sch { font-size: 11px; font-weight: 600; padding: 2px 8px; border-radius: 999px; background: color-mix(in srgb, var(--mprimary) 12%, transparent); color: var(--mprimary); max-width: 140px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.m-priority { font-size: 11px; font-weight: 700; color: var(--mdanger); }
.m-due { font-size: 12px; color: var(--mmuted); margin-left: auto; }
.m-due.overdue { color: var(--mdanger); font-weight: 600; }
.m-due.today { color: #9a6b00; font-weight: 600; }
.m-card-title { font-size: 15px; font-weight: 650; margin: 0; line-height: 1.4; }
.m-card-desc { font-size: 13px; color: var(--mmuted); margin: 4px 0 0; line-height: 1.45; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.m-card-foot { font-size: 11px; color: var(--mfaint); margin-top: 6px; }

/* 按钮 / 输入 */
.m-btn { padding: 8px 14px; border: 1px solid var(--mborder); border-radius: var(--mradius); background: var(--mcard); color: var(--mtext); font-size: 13px; font-weight: 600; cursor: pointer; }
.m-btn:disabled { opacity: 0.5; }
.m-btn-primary { background: var(--mprimary); border-color: var(--mprimary); color: #fff; }
.m-input { width: 100%; padding: 9px 12px; border: 1px solid var(--mborder); border-radius: var(--mradius); font-size: 14px; font-family: inherit; }
.m-error { color: var(--mdanger); font-size: 13px; padding: 0 16px; margin: 6px 0; }
.m-hint { color: var(--mfaint); font-size: 13px; text-align: center; padding: 24px 16px; margin: 0; }

/* 详情抽屉（底部弹层） */
.m-overlay { position: fixed; inset: 0; background: rgba(16,20,40,0.35); z-index: 100; display: flex; align-items: flex-end; }
.m-sheet { background: var(--mcard); width: 100%; max-height: 88vh; border-radius: 16px 16px 0 0; display: flex; flex-direction: column; overflow: hidden; padding-bottom: env(safe-area-inset-bottom); }
.m-sheet-head { display: flex; align-items: center; justify-content: space-between; padding: 14px 16px; border-bottom: 1px solid var(--mborder); }
.m-sheet-title { font-size: 16px; font-weight: 650; margin: 0; }
.m-close { border: none; background: transparent; font-size: 24px; line-height: 1; color: var(--mmuted); cursor: pointer; padding: 0 4px; }
.m-sheet-body { padding: 14px 16px 20px; overflow-y: auto; }
.m-actions { display: flex; gap: 8px; flex-wrap: wrap; margin-bottom: 14px; }
.m-field { margin-bottom: 10px; }
.m-label { display: block; font-size: 12px; font-weight: 600; color: var(--mmuted); margin-bottom: 4px; }
.m-save { width: 100%; margin-top: 6px; }
.m-meta { font-size: 12px; color: var(--mfaint); margin: 10px 0 0; }
.m-subtitle { font-size: 14px; font-weight: 650; margin: 18px 0 8px; }
.m-comment-input { display: flex; gap: 8px; margin-bottom: 10px; }
.m-comment-input .m-input { flex: 1; }
.m-comment { padding: 8px 0; border-bottom: 1px solid var(--mborder); }
.m-comment-author { font-size: 12px; font-weight: 650; color: var(--mprimary); }
.m-comment-time { font-size: 11px; color: var(--mfaint); margin-left: 6px; }
.m-comment-body { font-size: 13px; margin: 4px 0 0; line-height: 1.5; }
</style>
