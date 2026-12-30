// AI 工具权限目录的纯逻辑：设置页「工具权限」分区与聊天确认弹窗共用。
// 无 Vue 依赖，便于单测（__tests__/toolPermissions.test.ts）。

/** 三态策略：allow=允许 confirm=需确认 deny=禁止 */
export type ToolPolicy = "allow" | "confirm" | "deny";

/** 目录条目（TaskService.ToolPermissionCatalog 的元素，对齐 ToolPermissionDTO wire 形状）。 */
export interface ToolPermissionEntry {
    name: string;
    category: string;
    description: string;
    /** 生效策略（用户覆盖优先于代码默认） */
    policy: string;
    /** 代码默认策略 */
    default: string;
    /** 是否存在用户覆盖 */
    overridden: boolean;
}

export const POLICY_LABELS: Record<ToolPolicy, string> = {
    allow: "允许",
    confirm: "需确认",
    deny: "禁止",
};

/** policyLabel 策略中文标签；未知值原样返回（后端扩展新策略时不显示空白）。 */
export function policyLabel(policy: string): string {
    return POLICY_LABELS[policy as ToolPolicy] ?? policy;
}

export interface ToolPermissionGroup {
    category: string;
    items: ToolPermissionEntry[];
}

/** groupByCategory 按首次出现顺序稳定分组：不排序，同组内保持目录原序。 */
export function groupByCategory(entries: ToolPermissionEntry[]): ToolPermissionGroup[] {
    const groups: ToolPermissionGroup[] = [];
    const byCategory = new Map<string, ToolPermissionGroup>();
    for (const entry of entries) {
        let group = byCategory.get(entry.category);
        if (!group) {
            group = { category: entry.category, items: [] };
            byCategory.set(entry.category, group);
            groups.push(group);
        }
        group.items.push(entry);
    }
    return groups;
}

/** isDefaultPolicy 未覆盖且策略等于默认才算「默认」；覆盖后即使值恰好改回
 * 默认（显式改回）也不是默认态，仍要显示「恢复默认」。 */
export function isDefaultPolicy(entry: ToolPermissionEntry): boolean {
    return !entry.overridden && entry.policy === entry.default;
}

/** formatToolArgs 权限弹窗参数展示：args 是 JSON 字符串，能解析就美化缩进，
 * 失败原样返回。 */
export function formatToolArgs(args: string): string {
    try {
        return JSON.stringify(JSON.parse(args), null, 2);
    } catch {
        return args;
    }
}
