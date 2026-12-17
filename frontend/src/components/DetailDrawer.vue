<script setup lang="ts">
// 任务详情抽屉（M2）：动态时间线（AI 经 MCP 写入的进度/结论 2 秒自刷）+ 评论
// 输入行 + 图片/文件附件（粘贴图片、原生拖放、系统文件选择）。
// 布局对应旧 GUI detailDrawer：动态最上（AI 回路主内容），附件其后。
// 动态区（2026-12-16）：垂直时间线——按日分组，AI/人分色节点 + 连接线 + 卡片。
import { computed, ref } from "vue";
import { Dialogs } from "@wailsio/runtime";
import { attachmentURL, beginEdit, closeDetail, detailComments, detailTaskId, postComment, attachImagePaths, attachFilePaths, pasteImage, removeAttachment } from "../detail";
import { flatTasks, result, toast } from "../state";
import { fmtDateTime, fmtDate } from "../format";
import type { Comment } from "../format";
import { describeCron } from "../recurrence";

const task = computed(() => {
    const id = detailTaskId.value;
    if (!id) return null;
    return flatTasks().find((t) => t.ID === id)
        ?? result.value.Groups?.flatMap((g) => g.Tasks).find((t) => t.ID === id)
        ?? null;
});

const draft = ref("");
const sending = ref(false);

async function send() {
    const body = draft.value.trim();
    if (!body || sending.value) return;
    sending.value = true;
    if (await postComment(body)) draft.value = "";
    sending.value = false;
}

// 文件选择（Wails 原生对话框返回系统路径，走 store copy 入库）。
async function pickFiles(kind: "image" | "file") {
    if (!detailTaskId.value) return;
    try {
        const paths = await Dialogs.OpenFile({
            Title: kind === "image" ? "选择图片" : "选择文件",
            AllowsMultipleSelection: true,
            CanChooseFiles: true,
            Filters: kind === "image"
                ? [{ DisplayName: "图片", Pattern: "*.png;*.jpg;*.jpeg;*.gif;*.bmp;*.webp" }]
                : [],
        });
        const list = (Array.isArray(paths) ? paths : []).map(String).filter(Boolean);
        if (list.length === 0) return;
        if (kind === "image") await attachImagePaths(detailTaskId.value, list);
        else await attachFilePaths(detailTaskId.value, list);
    } catch (err) {
        toast(err instanceof Error ? err.message : String(err), "error");
    }
}

// 粘贴：图片走 bytes（不落临时文件）；文本不劫持（交给当前输入控件）。
async function onPaste(e: ClipboardEvent) {
    const items = e.clipboardData?.items;
    if (!items || !detailTaskId.value) return;
    for (const item of items) {
        if (!item.type.startsWith("image/")) continue;
        const blob = item.getAsFile();
        if (!blob) continue;
        e.preventDefault();
        const b64 = await new Promise<string>((resolve) => {
            const reader = new FileReader();
            reader.onload = () => resolve(String(reader.result).split(",")[1] ?? "");
            reader.readAsDataURL(blob);
        });
        if (b64) await pasteImage(detailTaskId.value, b64, blob.name || "pasted.png");
        return; // 一次粘贴只处理第一张
    }
}

const images = computed(() => task.value?.Images ?? []);
const files = computed(() => task.value?.Files ?? []);

// ---------- 图片灯箱（点击缩略图全屏查看，左右切换） ----------
// 仅前端展示层：索引按 images 的 position 序（store 已排好），循环切换。
const viewerIdx = ref<number | null>(null);
const viewerImage = computed(() => (viewerIdx.value === null ? null : images.value[viewerIdx.value] ?? null));

function openViewer(i: number) {
    if (images.value[i]) viewerIdx.value = i;
}
function closeViewer() {
    viewerIdx.value = null;
}
function stepViewer(dir: 1 | -1) {
    if (viewerIdx.value === null) return;
    const n = images.value.length;
    if (n === 0) return;
    viewerIdx.value = (viewerIdx.value + dir + n) % n;
}
function onViewerKey(e: KeyboardEvent) {
    if (viewerIdx.value === null) return;
    if (e.key === "Escape") closeViewer();
    else if (e.key === "ArrowLeft") stepViewer(-1);
    else if (e.key === "ArrowRight") stepViewer(1);
}

function fileSize(n: number): string {
    if (n < 1024) return `${n} B`;
    if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
    return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

// ---------- 动态时间线（按日分组） ----------
// detailComments 已是升序；按本地日历日切组，组内倒序（最新在上）便于阅读。
interface TimelineDay {
    key: string;
    label: string;
    items: Comment[];
}
const timeline = computed<TimelineDay[]>(() => {
    const days: TimelineDay[] = [];
    const index = new Map<string, TimelineDay>();
    for (const c of detailComments.value) {
        const key = fmtDate(c.CreatedAt);
        let day = index.get(key);
        if (!day) {
            day = { key, label: dayLabel(c.CreatedAt), items: [] };
            index.set(key, day);
            days.push(day);
        }
        day.items.push(c);
    }
    for (const day of days) day.items.reverse();
    return days.reverse();
});

// 组标题：今天 / 昨天 / 其余「M月d日（dddd）」。
function dayLabel(ms: number): string {
    const d = new Date(ms);
    const now = new Date();
    const startOf = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
    const diff = (startOf(now) - startOf(d)) / 86400000;
    if (diff === 0) return "今天";
    if (diff === 1) return "昨天";
    const week = ["日", "一", "二", "三", "四", "五", "六"][d.getDay()];
    return `${d.getMonth() + 1}月${d.getDate()}日（周${week}）`;
}

// "HH:mm" 24 小时制（时间线节点旁的紧凑时间）。
function fmtTime(ms: number): string {
    const d = new Date(ms);
    return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

// 节点首字：作者名首字符（AI → "AI" 全展示，人名取首字）。
function authorGlyph(author: string): string {
    if (/^AI$/i.test(author.trim())) return "AI";
    return [...author.trim()][0] ?? "?";
}

// 相对时间提示（title 悬浮）：x 分钟前 / x 小时前 / 超过一天给完整时间。
function relativeTime(ms: number): string {
    const diff = Date.now() - ms;
    if (diff < 60_000) return "刚刚";
    if (diff < 3_600_000) return `${Math.floor(diff / 60_000)} 分钟前`;
    if (diff < 86_400_000) return `${Math.floor(diff / 3_600_000)} 小时前`;
    return fmtDateTime(ms);
}

// 原生拖放由 Go 侧转「files-dropped」事件（目标带 id="detail-dropzone"）。
// 这里暴露当前任务 id 给全局监听器（main.ts / state.ts 使用）。
defineExpose({ taskId: detailTaskId });
</script>

<template>
    <div v-if="detailTaskId && task" class="drawer" @paste="onPaste">
        <header class="drawer-header">
            <h2>任务详情</h2>
            <div class="header-actions">
                <button class="small" @click="beginEdit(task)">编辑</button>
                <button class="small ghost" title="关闭" @click="closeDetail">✕</button>
            </div>
        </header>

        <div class="drawer-body">
            <h3 class="task-title">{{ task.Title }}<span v-if="task.Recurrence" class="sch-tag" :title="`定时：${describeCron(task.Recurrence) || task.Recurrence}`">⏰ {{ describeCron(task.Recurrence) || task.Recurrence }}</span></h3>
            <p v-if="task.Description" class="task-desc">{{ task.Description }}</p>

            <!-- 附件区（拖放目标）——置于动态之上（2026-12-10 用户指定） -->
            <section id="detail-dropzone" class="section dropzone">
                <h4 class="section-title">附件</h4>
                <div class="attachment-tools">
                    <button class="small" @click="pickFiles('image')">添加图片…</button>
                    <button class="small" @click="pickFiles('file')">添加文件…</button>
                    <span class="muted hint">可粘贴截图或将文件拖入此区域</span>
                </div>
                <div v-if="images.length > 0" class="thumbs">
                    <div
                        v-for="(img, i) in images"
                        :key="img.ID"
                        class="thumb-card"
                        role="button"
                        tabindex="0"
                        :aria-label="`查看图片 ${img.FileName}`"
                        @click="openViewer(i)"
                        @keydown.enter="openViewer(i)"
                        @keydown.space.prevent="openViewer(i)"
                    >
                        <img :src="attachmentURL('image', detailTaskId, img.StoredName)" :alt="img.FileName" loading="lazy" />
                        <div class="thumb-meta">
                            <span class="file-name" :title="img.FileName">{{ img.FileName }}</span>
                            <button class="small ghost danger-text" @click.stop="removeAttachment('image', detailTaskId, img.ID)">删除</button>
                        </div>
                    </div>
                </div>
                <div v-for="f in files" :key="f.ID" class="file-row">
                    <a :href="attachmentURL('file', detailTaskId, f.StoredName)" :download="f.FileName">{{ f.FileName }}</a>
                    <span class="muted size">{{ fileSize(f.Size) }}</span>
                    <button class="small ghost danger-text" @click="removeAttachment('file', detailTaskId, f.ID)">删除</button>
                </div>
            </section>

            <!-- 任务动态（AI 协作回路）：垂直时间线，按日分组 -->
            <section class="section">
                <h4 class="section-title">动态 <span class="count">{{ detailComments.length }}</span></h4>
                <p v-if="detailComments.length === 0" class="muted empty-hint">还没有动态；AI 的进度回报与你的评论都会出现在这里</p>
                <div v-for="day in timeline" :key="day.key" class="tl">
                    <div class="tl-day">
                        <span class="tl-day-dot" aria-hidden="true"></span>
                        <span class="tl-day-label">{{ day.label }}</span>
                        <span class="tl-day-line" aria-hidden="true"></span>
                    </div>
                    <ol class="tl-items">
                        <li v-for="c in day.items" :key="c.ID" class="tl-item" :class="{ ai: c.Source === 'mcp' }">
                            <span class="tl-node" :title="c.Author" aria-hidden="true">{{ authorGlyph(c.Author) }}</span>
                            <div class="tl-card">
                                <div class="tl-head">
                                    <span class="tl-author">{{ c.Author }}</span>
                                    <span v-if="c.Source === 'mcp'" class="pill source">MCP</span>
                                    <span class="tl-time" :title="relativeTime(c.CreatedAt)">{{ fmtTime(c.CreatedAt) }}</span>
                                </div>
                                <p class="tl-body">{{ c.Body }}</p>
                            </div>
                        </li>
                    </ol>
                </div>
            </section>
        </div>

        <footer class="drawer-footer">
            <textarea v-model="draft" rows="2" placeholder="写下评论，回车发送（Shift+回车换行）" @keydown.enter.exact.prevent="send" />
            <button class="primary small" :disabled="sending || !draft.trim()" @click="send">发送</button>
        </footer>

        <!-- 图片灯箱：点击缩略图全屏查看，←/→ 或箭头按钮切换，Esc/✕/点背景关闭 -->
        <div v-if="viewerImage" class="viewer" role="dialog" aria-modal="true" :aria-label="`查看图片：${viewerImage.FileName}`" @click.self="closeViewer" @keydown="onViewerKey">
            <button class="viewer-close" title="关闭 (Esc)" aria-label="关闭" @click="closeViewer">✕</button>
            <button
                v-if="images.length > 1"
                class="viewer-nav prev"
                title="上一张 (←)"
                aria-label="上一张"
                @click.stop="stepViewer(-1)"
            >‹</button>
            <figure class="viewer-figure" @click.stop>
                <img :src="attachmentURL('image', detailTaskId, viewerImage.StoredName)" :alt="viewerImage.FileName" />
                <figcaption>
                    <span class="viewer-name" :title="viewerImage.FileName">{{ viewerImage.FileName }}</span>
                    <span class="viewer-count">{{ (viewerIdx ?? 0) + 1 }} / {{ images.length }}</span>
                </figcaption>
            </figure>
            <button
                v-if="images.length > 1"
                class="viewer-nav next"
                title="下一张 (→)"
                aria-label="下一张"
                @click.stop="stepViewer(1)"
            >›</button>
        </div>
    </div>
</template>

<style scoped>
.drawer { position: fixed; right: 0; top: 0; bottom: 0; width: min(460px, 94vw); z-index: 120; background: var(--card); border-left: 1px solid var(--border); box-shadow: -8px 0 30px rgba(0,0,0,0.18); display: flex; flex-direction: column; }
.drawer-header { padding: 12px 16px; border-bottom: 1px solid var(--border); display: flex; align-items: center; justify-content: space-between; }
.drawer-header h2 { font-size: 15px; margin: 0; }
.header-actions { display: flex; gap: 6px; }
.drawer-body { flex: 1; overflow: auto; padding: 14px 16px; }
.task-title { margin: 0 0 4px; font-size: 16px; }
.sch-tag {
    display: inline-block; margin-left: 8px; vertical-align: middle;
    font-size: 11px; font-weight: 500; color: var(--primary);
    background: var(--primary-soft); border-radius: 999px; padding: 1px 9px;
}
.task-desc { margin: 0 0 14px; color: var(--muted); white-space: pre-wrap; line-height: 1.5; }
.section { border-top: 1px solid var(--border); padding-top: 10px; margin-top: 12px; }
.section-title { margin: 0 0 8px; font-size: 12px; color: var(--muted); font-weight: 600; }
.count { font-weight: 400; }
.empty-hint { font-size: 12px; line-height: 1.5; }
.dropzone { border: 1px dashed var(--border); border-radius: 8px; padding: 10px; }

/* ---------- 动态时间线（按日分组；AI/人 分色节点 + 连接线 + 卡片） ---------- */
.tl { margin-bottom: 4px; }
/* 日组标题行：日期点 + 标签 + 横线补位 */
.tl-day { display: flex; align-items: center; gap: 8px; margin: 10px 0 8px; }
.tl-day-dot {
    width: 8px; height: 8px; border-radius: 50%; flex-shrink: 0;
    background: var(--border-strong);
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--border-strong) 25%, transparent);
}
.tl-day-label {
    font-size: 11.5px; font-weight: 650; color: var(--muted);
    letter-spacing: 0.02em; flex-shrink: 0;
}
.tl-day-line { flex: 1; height: 1px; background: var(--border); opacity: 0.7; }
/* 条目列：左侧 28px 节点轨道，连接线用 li::before 串起来 */
.tl-items { list-style: none; margin: 0; padding: 0; }
.tl-item {
    position: relative;
    display: grid; grid-template-columns: 28px minmax(0, 1fr);
    padding-bottom: 10px;
}
/* 连接线：从节点圆心垂到下一节点（末条不画，用 .tl-item:last-child 截断） */
.tl-item::before {
    content: ""; position: absolute;
    left: 13.5px; top: 26px; bottom: -2px; width: 2px;
    background: var(--border);
    border-radius: 1px;
}
.tl-item:last-child::before { display: none; }
/* 节点：AI = 渐变主色圆片；人 = 中性描边圆片 */
.tl-node {
    align-self: start; justify-self: center;
    width: 28px; height: 28px; border-radius: 9px;
    display: grid; place-items: center;
    font-size: 10px; font-weight: 700; letter-spacing: 0.02em;
    position: relative; z-index: 1;
    background: var(--hover); color: var(--muted);
    border: 1px solid var(--border-strong);
}
.tl-item.ai .tl-node {
    background: linear-gradient(135deg, var(--primary), var(--primary-strong));
    color: var(--primary-text);
    border-color: transparent;
    box-shadow: 0 0 0 3px var(--primary-soft);
}
/* 内容卡片 */
.tl-card {
    min-width: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: color-mix(in srgb, var(--hover) 45%, transparent);
    padding: 8px 11px;
    transition: border-color .12s, box-shadow .12s;
}
.tl-card:hover {
    border-color: color-mix(in srgb, var(--primary) 35%, var(--border));
    box-shadow: var(--shadow-sm);
}
.tl-item.ai .tl-card { border-left: 2px solid var(--primary); }
.tl-head { display: flex; align-items: baseline; gap: 7px; margin-bottom: 3px; }
.tl-author { font-size: 12px; font-weight: 650; color: var(--text); }
.tl-time {
    margin-left: auto; font-size: 11px; color: var(--faint);
    font-variant-numeric: tabular-nums; flex-shrink: 0;
}
.tl-body {
    margin: 0; white-space: pre-wrap; word-break: break-word;
    line-height: 1.6; font-size: 12.5px; color: var(--text);
}
.pill.source { background: var(--primary-soft); color: var(--primary); font-size: 10px; padding: 1px 6px; }
.attachment-tools { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.hint { font-size: 11px; }
.thumbs { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 10px; }
.thumb-card { width: 130px; border: 1px solid var(--border); border-radius: 6px; overflow: hidden; cursor: zoom-in; transition: border-color .12s, box-shadow .12s; }
.thumb-card:hover { border-color: color-mix(in srgb, var(--primary) 45%, var(--border)); box-shadow: var(--shadow-sm); }
.thumb-card:focus-visible { outline: 2px solid var(--primary); outline-offset: -1px; }
.thumb-card img { width: 100%; height: 96px; object-fit: cover; display: block; background: var(--hover); pointer-events: none; }
.thumb-meta { display: flex; align-items: center; justify-content: space-between; padding: 3px 5px; gap: 4px; }
.file-name { font-size: 11px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.file-row { display: flex; align-items: center; gap: 8px; padding: 5px 0; border-bottom: 1px solid var(--border); }
.file-row a { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.size { font-size: 11px; }
.drawer-footer { padding: 10px 16px; border-top: 1px solid var(--border); display: flex; align-items: flex-end; gap: 8px; }
.drawer-footer textarea { flex: 1; min-width: 0; resize: vertical; }
.muted { color: var(--muted); }
.danger-text { color: var(--danger); }

/* ---------- 图片灯箱 ---------- */
.viewer {
    position: fixed; inset: 0; z-index: 210;
    background: rgba(5, 7, 14, 0.82);
    backdrop-filter: blur(6px);
    display: flex; align-items: center; justify-content: center;
    animation: viewer-in .16s ease-out;
}
@keyframes viewer-in { from { opacity: 0; } }
@media (prefers-reduced-motion: reduce) { .viewer { animation: none; } }
.viewer-close {
    position: absolute; top: 16px; right: 18px;
    width: 38px; height: 38px; border-radius: 50%;
    border: 1px solid rgba(255,255,255,0.18);
    background: rgba(255,255,255,0.08); color: #fff;
    font-size: 17px; cursor: pointer;
    display: grid; place-items: center;
    transition: background .12s;
}
.viewer-close:hover { background: rgba(255,255,255,0.18); }
.viewer-nav {
    position: absolute; top: 50%; transform: translateY(-50%);
    width: 46px; height: 74px; border-radius: 12px;
    border: 1px solid rgba(255,255,255,0.18);
    background: rgba(255,255,255,0.08); color: #fff;
    font-size: 30px; line-height: 1; cursor: pointer;
    display: grid; place-items: center;
    transition: background .12s;
}
.viewer-nav:hover { background: rgba(255,255,255,0.18); }
.viewer-nav.prev { left: 18px; }
.viewer-nav.next { right: 18px; }
.viewer-figure {
    margin: 0; max-width: calc(100vw - 160px); max-height: calc(100vh - 120px);
    display: flex; flex-direction: column; align-items: center; gap: 10px;
}
.viewer-figure img {
    max-width: 100%; max-height: calc(100vh - 180px);
    object-fit: contain; border-radius: 8px;
    box-shadow: 0 12px 40px rgba(0,0,0,0.5);
    background: rgba(255,255,255,0.04);
}
.viewer-figure figcaption {
    display: flex; align-items: center; gap: 14px;
    color: #e8eaf2; font-size: 12.5px;
}
.viewer-name { max-width: 60vw; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.viewer-count { color: rgba(232,234,242,0.6); font-variant-numeric: tabular-nums; }
</style>
