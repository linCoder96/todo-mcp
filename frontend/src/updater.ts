// 应用内更新的前端逻辑层：每日节流、进度百分比、字节格式化、版本展示文案。
// 红线：本模块只依赖 vue（不 import state / wails runtime），纯函数可直接 vitest；
// 事件订阅在 state.ts（Events.On 全局一次），网络全在 Go 侧 update 服务方法。
import { ref } from "vue";

/** localStorage 键：上次检查更新的 ISO 时间（静默检查每日节流用）。 */
export const LAST_CHECK_KEY = "todo-mcp.update.lastCheck";

/** 下载进度（update:progress 事件回填；SettingsView 进度条读这里）。 */
export const updateProgress = ref({ received: 0, total: 0 });

/** 安装完成事件里的新版本号（空串 = 未完成；update:done 回填）。 */
export const updateDone = ref("");

/**
 * shouldCheckToday 启动静默检查的每日节流：上次检查不是「今天」才检查。
 * 非法/缺失时间视为从未检查。
 */
export function shouldCheckToday(lastCheckISO: string | null, now: Date): boolean {
    if (!lastCheckISO) return true;
    const last = new Date(lastCheckISO);
    if (Number.isNaN(last.getTime())) return true;
    return (
        last.getFullYear() !== now.getFullYear() ||
        last.getMonth() !== now.getMonth() ||
        last.getDate() !== now.getDate()
    );
}

/**
 * progressPercent 下载百分比（0-100）；total 未知（<=0，无 Content-Length）返回 -1，
 * 前端据此显示不定进度条。
 */
export function progressPercent(received: number, total: number): number {
    if (!(total > 0)) return -1;
    const pct = Math.round((received / total) * 100);
    return Math.max(0, Math.min(100, pct));
}

/** formatBytes 人类可读字节数（15.2 MB；0/负数返回空串）。 */
export function formatBytes(n: number): string {
    if (!(n > 0)) return "";
    const units = ["B", "KB", "MB", "GB"];
    let v = n;
    let i = 0;
    while (v >= 1024 && i < units.length - 1) {
        v /= 1024;
        i++;
    }
    // 整数值不带小数（2 KB 而非 2.0 KB）；KB 以上 <10 且带小数才保留 1 位。
    const text = Number.isInteger(v) || v >= 10 ? Math.round(v).toString() : v.toFixed(1);
    return `${text} ${units[i]}`;
}

/** displayVersion 本地构建（-X 未注入，空串）显示「开发构建」。 */
export function displayVersion(v: string): string {
    return v ? v : "开发构建";
}
