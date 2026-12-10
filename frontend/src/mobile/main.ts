// 移动端入口（2026-12-10）：局域网浏览器打开，无 Wails runtime。
// 从 URL hash 取令牌并初始化 App；令牌缺失显示未授权提示。
import { createApp } from "vue";
import App from "./App.vue";
import { setToken, readToken } from "./api";

const t = readToken();
if (t) setToken(t);

createApp(App).mount("#mobile-app");
