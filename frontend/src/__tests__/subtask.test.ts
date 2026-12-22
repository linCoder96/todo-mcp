// subtask 纯函数测试（nlparse/chat-logic 同款纪律：零 IO、确定性）。
import { describe, expect, it } from "vitest";
import { groupSubtaskRows, groupSubtasksInGroup, childProgressByParent } from "../subtask";
import type { Task } from "../format";

function task(id: string, overrides: Partial<Task> = {}): Task {
    return {
        ID: id, Title: `任务${id}`, Description: null, ParentID: null,
        Priority: 0, DueAt: null, StartAt: null, Recurrence: null, RunAt: null, RunFiredAt: null,
        Status: 0, ArchivedAt: null,
        CompletedAt: null, CreatedAt: 0, UpdatedAt: 0, Values: null,
        Images: null, Files: null, CommentCount: 0,
        ...overrides,
    };
}

describe("groupSubtaskRows", () => {
    it("子任务紧随父后，父带进度", () => {
        const rows = groupSubtaskRows([
            task("a"),                    // 顶层无关任务
            task("p1"),                   // 父
            task("c2", { ParentID: "p1", Status: 2 }),
            task("c1", { ParentID: "p1" }),
            task("b"),                    // 顶层无关任务
        ]);
        expect(rows.map((r) => [r.depth, r.task.ID])).toEqual([
            [0, "a"], [0, "p1"], [1, "c1"], [1, "c2"], [0, "b"],
        ]);
        const p1 = rows[1];
        expect(p1.progress).toEqual({ done: 1, total: 2 });
        expect(rows[2].parent?.ID).toBe("p1");
        expect(rows[0].progress).toBeNull();
    });

    it("父不在结果集时子任务按原位置平铺（孤儿口径）", () => {
        const rows = groupSubtaskRows([task("x"), task("orphan", { ParentID: "ghost" })]);
        expect(rows.map((r) => [r.depth, r.task.ID])).toEqual([[0, "x"], [0, "orphan"]]);
        expect(rows[1].progress).toBeNull();
    });

    it("全部完成的父进度为 done=total", () => {
        const rows = groupSubtaskRows([
            task("p"),
            task("c1", { ParentID: "p", Status: 2 }),
            task("c2", { ParentID: "p", Status: 2 }),
        ]);
        expect(rows[0].progress).toEqual({ done: 2, total: 2 });
    });

    it("无子任务的序列原样返回（回归：平铺行为不变）", () => {
        const tasks = [task("b"), task("a")];
        const rows = groupSubtaskRows(tasks);
        expect(rows.map((r) => r.task.ID)).toEqual(["b", "a"]);
        expect(rows.every((r) => r.depth === 0 && r.parent === null && r.progress === null)).toBe(true);
    });
});

describe("groupSubtasksInGroup", () => {
    it("子任务跟随父、不参与父级排序（按 id 创建序紧随父后）", () => {
        // 组内已按 store 排序：c2 因优先级高排到父前 p1 前，c1 排在 b 后。
        // 重排后 c2/c1 都应回到父 p1 下，顶层行的相对顺序不变。
        const rows = groupSubtasksInGroup([
            task("a"),
            task("c2", { ParentID: "p1", Priority: 3 }),
            task("p1"),
            task("b"),
            task("c1", { ParentID: "p1" }),
        ]);
        expect(rows.map((r) => [r.depth, r.task.ID, r.index])).toEqual([
            [0, "a", 0],
            [0, "p1", 2], [1, "c1", 2], [1, "c2", 2],
            [0, "b", 3],
        ]);
    });

    it("父不在结果集的子任务留在原组平铺（孤儿口径）", () => {
        const rows = groupSubtasksInGroup([task("x"), task("orphan", { ParentID: "ghost" })]);
        expect(rows.map((r) => [r.depth, r.task.ID])).toEqual([[0, "x"], [0, "orphan"]]);
    });

    it("无父子关系时保持组内原顺序与序号", () => {
        const rows = groupSubtasksInGroup([task("b"), task("a")]);
        expect(rows.map((r) => [r.task.ID, r.index])).toEqual([["b", 0], ["a", 1]]);
        expect(rows.every((r) => r.depth === 0)).toBe(true);
    });
});

describe("childProgressByParent", () => {
    it("按父聚合完成数（平铺视图父行徽标口径）", () => {
        const stats = childProgressByParent([
            task("p"),
            task("c1", { ParentID: "p", Status: 2 }),
            task("c2", { ParentID: "p" }),
            task("other"),
        ]);
        expect(stats.get("p")).toEqual({ done: 1, total: 2 });
        expect(stats.has("other")).toBe(false);
    });

    it("父不在结果集时不产生进度（孤儿口径与 groupSubtaskRows 一致）", () => {
        const stats = childProgressByParent([task("c", { ParentID: "p" })]);
        expect(stats.size).toBe(0);
    });
});
