// 外观：界面字体与字号缩放（2026-12-14）。
// 主题在 theme.ts；本模块只管字体家族与整体缩放，与主题一样以 CSS 变量
// 落到 :root，启动时由 state.init 从 ViewPrefs 回填，设置页改动即时生效。
// 字号档位 = 整体等比缩放（.app 上 transform: scale），比只放大文字更不容易
// 挤压表格/按钮；body 的 font-family 走 --app-font 变量，输入控件 font: inherit。
// 依赖方向：不 import state（state 单向 import 本模块）。
import { ref } from "vue";

/** 字号档位（value 即缩放倍数；1 = 标准）。 */
export const FONT_SCALES: { value: number; label: string; hint: string }[] = [
    { value: 0.9, label: "小", hint: "90%" },
    { value: 1, label: "标准", hint: "100%" },
    { value: 1.1, label: "大", hint: "110%" },
    { value: 1.2, label: "特大", hint: "120%" },
];

/** 常用字体预设（value 为 CSS font-family 家族名；空 = 系统默认）。 */
export const FONT_FAMILIES: { value: string; label: string }[] = [
    { value: "", label: "系统默认（Segoe UI / 微软雅黑）" },
    { value: "Microsoft YaHei", label: "微软雅黑" },
    { value: "DengXian", label: "等线" },
    { value: "SimSun", label: "宋体" },
    { value: "KaiTi", label: "楷体" },
    { value: "FangSong", label: "仿宋" },
];

/** 当前字体家族（空 = 系统默认）。 */
export const fontFamily = ref("");
/** 当前缩放倍数（1 = 标准）。 */
export const fontScale = ref(1);

const MIN_SCALE = 0.8;
const MAX_SCALE = 1.6;

/** 测试注入的假根（只需 style 的 setProperty/removeProperty）。 */
interface StyleRoot {
    style: {
        setProperty(name: string, value: string): void;
        removeProperty(name: string): unknown;
    };
}

let injectedRoot: StyleRoot | null = null;

/** _injectForTest 注入假环境（vitest 用；生产代码不得调用）。 */
export function _injectForTest(root: StyleRoot | null): void {
    injectedRoot = root;
}

function root(): StyleRoot | null {
    if (injectedRoot) return injectedRoot;
    if (typeof document === "undefined") return null;
    return document.documentElement;
}

/** sanitizeScale 把任意值收敛到合法档位：非法/越界按标准 1 处理。 */
export function sanitizeScale(scale: number): number {
    if (!Number.isFinite(scale) || scale < MIN_SCALE || scale > MAX_SCALE) return 1;
    return Math.round(scale * 100) / 100;
}

/** sanitizeFamily 清理字体名（去引号/分号，限长）；空串 = 系统默认。 */
export function sanitizeFamily(family: string | undefined | null): string {
    return (family ?? "").replace(/["'`;{}\\\r\n]/g, "").trim().slice(0, 120);
}

/**
 * applyAppearance 应用字体与缩放：写 --app-font / --ui-scale 到 :root。
 * 字体为空时移除变量，回落到 App.vue 里的默认字体栈。
 */
export function applyAppearance(family: string | undefined | null, scale: number): void {
    const fam = sanitizeFamily(family);
    const sc = sanitizeScale(scale);
    fontFamily.value = fam;
    fontScale.value = sc;
    const el = root();
    if (!el) return;
    if (fam) {
        // 自定义字体后面始终带中文/系统兜底，避免字体缺失时回落到衬线体。
        el.style.setProperty("--app-font", `"${fam}", "Microsoft YaHei", system-ui, sans-serif`);
    } else {
        el.style.removeProperty("--app-font");
    }
    if (sc !== 1) el.style.setProperty("--ui-scale", String(sc));
    else el.style.removeProperty("--ui-scale");
}

/**
 * menuStyleAt 把鼠标视口坐标换算成浮层定位（left/top 的 px 字符串）。
 * .app 上的 transform: scale 让内部 position: fixed 的包含块变成缩放后的 .app，
 * 直接把 clientX/clientY 当 left/top 会被再放大一次（离左上越远偏得越多），
 * 故先除以缩放倍数，再按浮层尺寸收敛到窗口内。
 * @param clientX 鼠标视口 X
 * @param clientY 鼠标视口 Y
 * @param width 浮层宽度（布局 px）
 * @param height 浮层高度（布局 px）
 * @returns 可直接绑定到浮层 :style 的 left/top
 */
export function menuStyleAt(
    clientX: number,
    clientY: number,
    width: number,
    height: number,
): { left: string; top: string } {
    const sc = fontScale.value;
    const vw = typeof window === "undefined" ? Infinity : window.innerWidth / sc;
    const vh = typeof window === "undefined" ? Infinity : window.innerHeight / sc;
    const x = Math.max(8, Math.min(clientX / sc, vw - width - 8));
    const y = Math.max(8, Math.min(clientY / sc, vh - height - 8));
    return { left: `${x}px`, top: `${y}px` };
}

/** initAppearance 启动加载：回填 ViewPrefs.FontFamily / FontScale（损坏值兜底）。 */
export function initAppearance(family: string | undefined, scale: number | undefined): void {
    applyAppearance(family, scale ?? 1);
}
