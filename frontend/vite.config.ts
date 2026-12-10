import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";
import { resolve } from "node:path";

// 构建产物直接落进 app/guiweb/dist（Go 侧 go:embed all:dist）。
// outDir 在包外，emptyOutDir 显式确认；测试环境走 vitest 配置（见 vitest.config.ts）。
// 多入口：桌面（index.html）+ 移动端（src/mobile/index.html → /mobile.html）。
// 移动端页面不引用 @wailsio/runtime，纯 fetch，可被局域网浏览器打开。
export default defineConfig({
    plugins: [vue()],
    build: {
        outDir: "../app/guiweb/dist",
        emptyOutDir: true,
        target: "chrome120", // WebView2 131 常驻环境，无需兼容老内核
        rollupOptions: {
            input: {
                index: resolve(__dirname, "index.html"),
                // 移动端独立入口：根级 mobile.html → dist/mobile.html（Vite 按
                // 源码路径相对根输出，src/mobile/index.html 会落到嵌套路径，
                // Go 侧 /mobile.html 路由取不到，故放根级）。
                mobile: resolve(__dirname, "mobile.html"),
            },
        },
    },
});
