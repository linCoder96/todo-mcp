import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

// 构建产物直接落进 app/guiweb/dist（Go 侧 go:embed all:dist）。
// outDir 在包外，emptyOutDir 显式确认；测试环境走 vitest 配置（见 vitest.config.ts）。
export default defineConfig({
    plugins: [vue()],
    build: {
        outDir: "../app/guiweb/dist",
        emptyOutDir: true,
        target: "chrome120", // WebView2 131 常驻环境，无需兼容老内核
    },
});
