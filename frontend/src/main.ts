import { createApp } from "vue";
import App from "./App.vue";
import { init, toast } from "./state";
import { detailTaskId, attachImagePaths, attachFilePaths } from "./detail";
import { initChat, addDraftPaths } from "./chat";
import { initNotes } from "./notes";
import { Events } from "@wailsio/runtime";

// 前端异常全量上报到 Go 侧 stderr（TaskService.Log），web 壳排障通道。
import * as api from "./wailsjs/todo-mcp/app/guiweb/taskservice";
window.addEventListener("error", (e) => api.Log(`error: ${e.message} @${e.filename}:${e.lineno}:${e.colno}`));
window.addEventListener("unhandledrejection", (e) => api.Log(`rejection: ${String(e.reason)}`));

// wails 环境外（vite dev 直开浏览器）不启动数据回路。npm 版 @wailsio/runtime
// 不定义 window.wails（那是注入版 runtime.js 的副产物），改用 wails 生产页面
// 的固定 host 判定（Windows WebView2 下页面加载自 http://wails.localhost/）。
const inWails = location.hostname === "wails.localhost";
if (inWails) {
    init().catch((err) => toast(`启动失败: ${err}`));
    initChat(); // AI 流式事件回路（ai:delta / ai:done / ai:error）
    initNotes(); // 笔记目录刷新回路（tasks:changed 由 AI 工具调用后广播）

    // 原生文件拖放：Go 侧 WindowFilesDropped → DOM 落点识别 → 附加到当前目标。
    // 落点带 dropzone 标记的各自处理（详情抽屉附件区 / AI 聊天输入框），其余忽略。
    Events.On("files-dropped", (ev: { data?: { files?: string[]; dropZone?: string } }) => {
        const data = ev?.data;
        const files = (data?.files ?? []).map(String);
        if (files.length === 0) return;
        const zone = data?.dropZone ?? "";
        if (zone.includes("chat-dropzone")) {
            addDraftPaths(files);
            return;
        }
        if (!detailTaskId.value) return;
        if (zone && !zone.includes("detail-dropzone")) return;
        const images = files.filter((p) => /\.(png|jpe?g|gif|bmp|webp)$/i.test(p));
        const others = files.filter((p) => !images.includes(p));
        if (images.length > 0) void attachImagePaths(detailTaskId.value, images);
        if (others.length > 0) void attachFilePaths(detailTaskId.value, others);
    });
} else {
    api.Log(`页面在非 wails 环境打开（${location.href}），数据回路未启动`);
}

createApp(App).mount("#app");
