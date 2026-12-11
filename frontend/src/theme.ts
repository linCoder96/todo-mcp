// 主题状态与切换（2026-12-11-theme-quick-toggle）：三态主题的唯一真源，
// 顶栏快捷按钮、设置页、启动加载三处共用同一份 mode ref——双向同步由共享
// 状态天然获得。持久化复用 state.ts 的 schedulePrefsSave（它每次保存都从
// data-theme 读 theme_mode，无需新增持久化路径）。
// 依赖方向红线：本模块不 import state（state 单向 import 本模块），避免循环。
import { ref } from "vue";

export type ThemeMode = "system" | "light" | "dark";

/** 当前选择的主题模式（唯一真源；"system" = 跟随系统） */
export const mode = ref<ThemeMode>("system");

/** domRoot 抽象真实 documentElement 与测试注入的假根（只需 dataset）。 */
interface DomRoot {
    dataset: Record<string, string | undefined>;
}

let systemDark: () => boolean = () =>
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-color-scheme: dark)").matches;

let injectedRoot: DomRoot | null = null;

function dom(): DomRoot {
    return injectedRoot ?? document.documentElement;
}

// _injectForTest 注入假环境（vitest 用；生产代码不得调用）。
export function _injectForTest(injected: { systemDark?: () => boolean; root?: DomRoot }): void {
    if (injected.systemDark) systemDark = injected.systemDark;
    if (injected.root) injectedRoot = injected.root;
}

/** resolvedTheme 当前生效主题：跟随系统时按系统 prefers-color-scheme 解析。 */
export function resolvedTheme(m: ThemeMode = mode.value, sysDark: boolean = systemDark()): "light" | "dark" {
    if (m === "system") return sysDark ? "dark" : "light";
    return m;
}

/** flipped 点击切换的目标：从当前生效主题翻转（跟随系统按系统解析值翻转，落显式值）。 */
export function flipped(m: ThemeMode = mode.value, sysDark: boolean = systemDark()): ThemeMode {
    return resolvedTheme(m, sysDark) === "dark" ? "light" : "dark";
}

/** applyMode 应用主题：跟随系统 = 移除 data-theme 覆盖（交还 prefers-color-scheme）。 */
export function applyMode(m: ThemeMode): void {
    mode.value = m;
    if (m === "system") delete dom().dataset.theme;
    else dom().dataset.theme = m;
}

/** toggleMode 一键翻转（顶栏按钮入口）：生效主题取反并落为显式值，返回新模式。 */
export function toggleMode(): ThemeMode {
    const next = flipped();
    applyMode(next);
    return next;
}

/** initFromPrefs 启动加载：回填 ViewPrefs.ThemeMode（损坏值按跟随系统兜底）。 */
export function initFromPrefs(saved: string | undefined): void {
    applyMode(saved === "light" || saved === "dark" ? saved : "system");
}
