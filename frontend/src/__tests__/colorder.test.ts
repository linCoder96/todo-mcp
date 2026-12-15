import { describe, expect, it, vi } from "vitest";
import { moveKey, sortByColOrder } from "../colorder";

describe("colOrder 坏数据容错（loadColOrder 模块加载路径）", () => {
    // loadColOrder 在模块加载时执行：先 stub localStorage 再 resetModules 动态重导入
    async function loadWith(raw: string | null): Promise<string[]> {
        const map = new Map<string, string>();
        if (raw !== null) map.set("todo-mcp.colOrder", raw);
        vi.stubGlobal("localStorage", {
            getItem: (k: string) => map.get(k) ?? null,
            setItem: (k: string, v: string) => void map.set(k, v),
            removeItem: (k: string) => void map.delete(k),
        });
        vi.resetModules();
        try {
            const m = await import("../colorder");
            return [...m.colOrder.value];
        } finally {
            vi.unstubAllGlobals();
        }
    }

    it("坏 JSON、非数组、混入非字符串的数组都应回落默认空顺序", async () => {
        expect(await loadWith("{oops")).toEqual([]);
        expect(await loadWith("{}")).toEqual([]);
        expect(await loadWith("null")).toEqual([]);
        expect(await loadWith('["a",1]')).toEqual([]);
        expect(await loadWith(null)).toEqual([]);
    });

    it("合法字符串数组应原样读回", async () => {
        expect(await loadWith('["b","a"]')).toEqual(["b", "a"]);
    });
});

describe("moveKey", () => {
    it("应把被拖列移动到悬停列位置", () => {
        expect(moveKey(["A", "B", "C", "D"], "A", "B")).toEqual(["B", "A", "C", "D"]);
        expect(moveKey(["A", "B", "C", "D"], "D", "A")).toEqual(["D", "A", "B", "C"]);
    });

    it("dragKey 固定时被拖列重复悬停不产生来回翻转（振荡回归）", () => {
        // 首次 dragover(B)：A 移到 B 位；DOM 重排后光标落在 A 上，
        // 组件层 guard 跳过 dragover(A)。若 dragKey 被错误跟随为 B，
        // 下一步 moveKey(keys,"B","A") 会翻回原位——此用例钉死确定性换位。
        const keys = ["A", "B", "C", "D"];
        const once = moveKey(keys, "A", "B");
        expect(once).toEqual(["B", "A", "C", "D"]);
        expect(keys).toEqual(["A", "B", "C", "D"]); // 不改入参
    });

    it("未知 key 应原样返回", () => {
        expect(moveKey(["A", "B"], "X", "A")).toEqual(["A", "B"]);
        expect(moveKey(["A", "B"], "A", "X")).toEqual(["A", "B"]);
    });
});

describe("sortByColOrder", () => {
    it("应按持久化顺序重排已知列", () => {
        const items = [{ k: "title" }, { k: "priority" }, { k: "due_at" }];
        const out = sortByColOrder(items, ["due_at", "title", "priority"], (c) => c.k);
        expect(out.map((c) => c.k)).toEqual(["due_at", "title", "priority"]);
    });

    it("未记录的列应保持相对顺序并排在已记录列之后", () => {
        const items = [{ k: "a" }, { k: "new1" }, { k: "b" }, { k: "new2" }];
        const out = sortByColOrder(items, ["b"], (c) => c.k);
        expect(out.map((c) => c.k)).toEqual(["b", "a", "new1", "new2"]);
    });

    it("空顺序（首次使用）应原样返回且不改动入参", () => {
        const items = [{ k: "x" }, { k: "y" }];
        const out = sortByColOrder(items, [], (c) => c.k);
        expect(out.map((c) => c.k)).toEqual(["x", "y"]);
        expect(items.map((c) => c.k)).toEqual(["x", "y"]);
    });
});