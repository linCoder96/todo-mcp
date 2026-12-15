// 列显示顺序（列设置弹窗拖拽排序）：localStorage 持久化 + 纯排序函数。
// 与 state.ts 的列显隐（hiddenCols）同模式；独立成模块便于 vitest 离线单测。
import { ref } from "vue";

const COL_ORDER_STORAGE_KEY = "todo-mcp.colOrder";

function loadColOrder(): string[] {
    try {
        const raw = localStorage.getItem(COL_ORDER_STORAGE_KEY);
        if (raw) {
            const parsed: unknown = JSON.parse(raw);
            // 合法 JSON 但非字符串数组（如 {}）也要拦下，否则消费端 .map 会炸渲染
            if (Array.isArray(parsed) && parsed.every((k) => typeof k === "string")) return parsed as string[];
        }
    } catch {
        // 损坏的本地偏好按默认顺序处理
    }
    return [];
}

const colOrder = ref<string[]>(loadColOrder());

function persistColOrder() {
    try {
        localStorage.setItem(COL_ORDER_STORAGE_KEY, JSON.stringify(colOrder.value));
    } catch {
        // localStorage 不可用时静默（列顺序是会话级体验，非关键数据）
    }
}

/** 写入新的列顺序并持久化（拖拽排序落盘的唯一入口） */
export function setColOrder(order: string[]) {
    colOrder.value = order;
    persistColOrder();
}

/**
 * 把 dragKey 移动到 overKey 所在位置（一次 dragover 换位），返回新数组。
 * dragKey 必须全程固定为被拖项：若换位后把 dragKey 改成 overKey，DOM 重排后
 * 光标落在被拖行上，下一次 dragover 会把两者翻回原位，形成振荡。
 * @param keys 当前列 key 顺序
 * @param dragKey 被拖列（全程不变）
 * @param overKey 悬停目标列
 */
export function moveKey(keys: readonly string[], dragKey: string, overKey: string): string[] {
    const next = [...keys];
    const from = next.indexOf(dragKey);
    const to = next.indexOf(overKey);
    if (from < 0 || to < 0) return next;
    next.splice(from, 1);
    next.splice(to, 0, dragKey);
    return next;
}

/**
 * 按持久化列顺序排序（稳定）：未记录的列保持入参相对顺序，排在已记录列之后。
 * @param items 待排序项
 * @param order 持久化的列 key 顺序
 * @param keyOf 从项中取列 key
 */
export function sortByColOrder<T>(items: readonly T[], order: readonly string[], keyOf: (item: T) => string): T[] {
    const pos = new Map(order.map((k, i) => [k, i] as const));
    return [...items].sort(
        (a, b) => (pos.get(keyOf(a)) ?? Number.MAX_SAFE_INTEGER) - (pos.get(keyOf(b)) ?? Number.MAX_SAFE_INTEGER),
    );
}

export { colOrder };