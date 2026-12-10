<script setup lang="ts">
// 任务详情抽屉（M2）：动态时间线（AI 经 MCP 写入的进度/结论 2 秒自刷）+ 评论
// 输入行 + 图片/文件附件（粘贴图片、原生拖放、系统文件选择）。
// 布局对应旧 GUI detailDrawer：动态最上（AI 回路主内容），附件其后。
import { computed, ref } from "vue";
import { Dialogs } from "@wailsio/runtime";
import { attachmentURL, beginEdit, closeDetail, detailComments, detailTaskId, postComment, attachImagePaths, attachFilePaths, pasteImage, removeAttachment } from "../detail";
import { flatTasks, result, toast } from "../state";
import { fmtDateTime } from "../format";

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

function fileSize(n: number): string {
    if (n < 1024) return `${n} B`;
    if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
    return `${(n / 1024 / 1024).toFixed(1)} MB`;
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
            <h3 class="task-title">{{ task.Title }}</h3>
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
                    <div v-for="img in images" :key="img.ID" class="thumb-card">
                        <img :src="attachmentURL('image', detailTaskId, img.StoredName)" :alt="img.FileName" loading="lazy" />
                        <div class="thumb-meta">
                            <span class="file-name" :title="img.FileName">{{ img.FileName }}</span>
                            <button class="small ghost danger-text" @click="removeAttachment('image', detailTaskId, img.ID)">删除</button>
                        </div>
                    </div>
                </div>
                <div v-for="f in files" :key="f.ID" class="file-row">
                    <a :href="attachmentURL('file', detailTaskId, f.StoredName)" :download="f.FileName">{{ f.FileName }}</a>
                    <span class="muted size">{{ fileSize(f.Size) }}</span>
                    <button class="small ghost danger-text" @click="removeAttachment('file', detailTaskId, f.ID)">删除</button>
                </div>
            </section>

            <!-- 任务动态（AI 协作回路） -->
            <section class="section">
                <h4 class="section-title">动态 <span class="count">{{ detailComments.length }}</span></h4>
                <p v-if="detailComments.length === 0" class="muted empty-hint">还没有动态；AI 的进度回报与你的评论都会出现在这里</p>
                <div v-for="c in detailComments" :key="c.ID" class="comment">
                    <div class="comment-head">
                        <span class="author">{{ c.Author }}</span>
                        <span v-if="c.Source === 'mcp'" class="pill source">MCP</span>
                        <span class="muted when">{{ fmtDateTime(c.CreatedAt) }}</span>
                    </div>
                    <p class="comment-body">{{ c.Body }}</p>
                </div>
            </section>
        </div>

        <footer class="drawer-footer">
            <textarea v-model="draft" rows="2" placeholder="写下评论，回车发送（Shift+回车换行）" @keydown.enter.exact.prevent="send" />
            <button class="primary small" :disabled="sending || !draft.trim()" @click="send">发送</button>
        </footer>
    </div>
</template>

<style scoped>
.drawer { position: fixed; right: 0; top: 0; bottom: 0; width: min(460px, 94vw); z-index: 120; background: var(--card); border-left: 1px solid var(--border); box-shadow: -8px 0 30px rgba(0,0,0,0.18); display: flex; flex-direction: column; }
.drawer-header { padding: 12px 16px; border-bottom: 1px solid var(--border); display: flex; align-items: center; justify-content: space-between; }
.drawer-header h2 { font-size: 15px; margin: 0; }
.header-actions { display: flex; gap: 6px; }
.drawer-body { flex: 1; overflow: auto; padding: 14px 16px; }
.task-title { margin: 0 0 4px; font-size: 16px; }
.task-desc { margin: 0 0 14px; color: var(--muted); white-space: pre-wrap; line-height: 1.5; }
.section { border-top: 1px solid var(--border); padding-top: 10px; margin-top: 12px; }
.section-title { margin: 0 0 8px; font-size: 12px; color: var(--muted); font-weight: 600; }
.count { font-weight: 400; }
.empty-hint { font-size: 12px; line-height: 1.5; }
.comment { margin-bottom: 10px; }
.comment-head { display: flex; align-items: center; gap: 6px; }
.author { font-size: 12px; font-weight: 600; }
.when { font-size: 11px; }
.comment-body { margin: 2px 0 0; white-space: pre-wrap; line-height: 1.5; font-size: 13px; }
.pill.source { background: var(--hover); color: var(--muted); font-size: 10px; padding: 1px 6px; }
.dropzone { border: 1px dashed var(--border); border-radius: 8px; padding: 10px; }
.attachment-tools { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.hint { font-size: 11px; }
.thumbs { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 10px; }
.thumb-card { width: 130px; border: 1px solid var(--border); border-radius: 6px; overflow: hidden; }
.thumb-card img { width: 100%; height: 96px; object-fit: cover; display: block; background: var(--hover); }
.thumb-meta { display: flex; align-items: center; justify-content: space-between; padding: 3px 5px; gap: 4px; }
.file-name { font-size: 11px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.file-row { display: flex; align-items: center; gap: 8px; padding: 5px 0; border-bottom: 1px solid var(--border); }
.file-row a { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.size { font-size: 11px; }
.drawer-footer { padding: 10px 16px; border-top: 1px solid var(--border); display: flex; align-items: flex-end; gap: 8px; }
.drawer-footer textarea { flex: 1; min-width: 0; resize: vertical; }
.muted { color: var(--muted); }
.danger-text { color: var(--danger); }
</style>
