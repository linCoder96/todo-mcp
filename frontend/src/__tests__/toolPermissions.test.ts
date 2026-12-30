// toolPermissions.ts 纯函数单测（工具权限目录分组与策略标签）。
import { describe, expect, it } from "vitest";
import {
    formatToolArgs,
    groupByCategory,
    isDefaultPolicy,
    policyLabel,
    type ToolPermissionEntry,
} from "../toolPermissions";

function entry(partial: Partial<ToolPermissionEntry>): ToolPermissionEntry {
    return {
        name: "task_create",
        category: "任务",
        description: "创建任务",
        policy: "allow",
        default: "allow",
        overridden: false,
        ...partial,
    };
}

describe("groupByCategory", () => {
    it("按首次出现顺序分组，组内保持原序", () => {
        const got = groupByCategory([
            entry({ name: "a", category: "任务" }),
            entry({ name: "b", category: "笔记" }),
            entry({ name: "c", category: "任务" }),
            entry({ name: "d", category: "命令" }),
            entry({ name: "e", category: "笔记" }),
        ]);
        expect(got.map((g) => g.category)).toEqual(["任务", "笔记", "命令"]);
        expect(got[0].items.map((e) => e.name)).toEqual(["a", "c"]);
        expect(got[1].items.map((e) => e.name)).toEqual(["b", "e"]);
        expect(got[2].items.map((e) => e.name)).toEqual(["d"]);
    });

    it("同类条目不相邻时并入首个分组且顺序稳定", () => {
        const items = [
            entry({ name: "a", category: "任务" }),
            entry({ name: "b", category: "笔记" }),
            entry({ name: "c", category: "任务" }),
        ];
        expect(groupByCategory(items)).toEqual(groupByCategory([...items]));
        expect(groupByCategory(items)).toHaveLength(2);
    });

    it("空目录返回空数组", () => {
        expect(groupByCategory([])).toEqual([]);
    });
});

describe("policyLabel", () => {
    it("三态中文标签", () => {
        expect(policyLabel("allow")).toBe("允许");
        expect(policyLabel("confirm")).toBe("需确认");
        expect(policyLabel("deny")).toBe("禁止");
    });

    it("未知策略原样返回", () => {
        expect(policyLabel("audit")).toBe("audit");
    });
});

describe("isDefaultPolicy", () => {
    it("未覆盖且等于默认 → true", () => {
        expect(isDefaultPolicy(entry({ policy: "allow", default: "allow", overridden: false }))).toBe(true);
    });

    it("已覆盖但值恰好等于默认 → false（仍需显示恢复默认）", () => {
        expect(isDefaultPolicy(entry({ policy: "allow", default: "allow", overridden: true }))).toBe(false);
    });

    it("未覆盖但不等于默认 → false", () => {
        expect(isDefaultPolicy(entry({ policy: "confirm", default: "allow", overridden: false }))).toBe(false);
    });

    it("已覆盖且不等于默认 → false", () => {
        expect(isDefaultPolicy(entry({ policy: "deny", default: "allow", overridden: true }))).toBe(false);
    });
});

describe("formatToolArgs", () => {
    it("合法 JSON 美化为两空格缩进", () => {
        expect(formatToolArgs('{"title":"买牛奶","priority":1}')).toBe('{\n  "title": "买牛奶",\n  "priority": 1\n}');
    });

    it("非法 JSON 原样返回", () => {
        const raw = "不是 JSON {";
        expect(formatToolArgs(raw)).toBe(raw);
    });
});
