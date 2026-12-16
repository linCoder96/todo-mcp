// notification-logic 纯函数测试（chat-logic.test.ts 同款纪律：零 IO、确定性）。
import { describe, expect, it } from "vitest";
import {
    normalize, summarize, dedupeBefore, capList, lastUserContent, isFailedMessage, MAX_NOTIFICATIONS,
    type Notification,
} from "../notification-logic";

describe("normalize", () => {
    it("缺省 sticky 按类型默认：reminder/reply 常驻，其余不常驻", () => {
        expect(normalize({ kind: "reminder", text: "x" }).sticky).toBe(true);
        expect(normalize({ kind: "reply", text: "x" }).sticky).toBe(true);
        expect(normalize({ kind: "error", text: "x" }).sticky).toBe(false);
        expect(normalize({ kind: "ok", text: "x" }).sticky).toBe(false);
        expect(normalize({ kind: "info", text: "x" }).sticky).toBe(false);
    });
    it("显式 sticky 覆盖类型默认", () => {
        expect(normalize({ kind: "error", text: "x", sticky: true }).sticky).toBe(true);
        expect(normalize({ kind: "ok", text: "x", sticky: false }).sticky).toBe(false);
    });
    it("title 缺省空串、action/dedupeKey 透传", () => {
        const action = { label: "去更新", run: () => {} };
        const noTitle = normalize({ kind: "info", text: "x" });
        expect(noTitle.title).toBe("");
        const n = normalize({ kind: "info", text: "x", title: "T", action, dedupeKey: "update" });
        expect(n.title).toBe("T");
        expect(n.text).toBe("x");
        expect(n.action).toBe(action);
        expect(n.dedupeKey).toBe("update");
    });
});

describe("summarize", () => {
    it("折行与连续空白折叠为单行并截断", () => {
        expect(summarize("第一行\n第二行   有 空格", 60)).toBe("第一行 第二行 有 空格");
        const long = "一".repeat(80);
        expect(summarize(long, 40)).toBe("一".repeat(40) + "…");
    });
    it("去掉 markdown 标记：标题/粗斜体/行内代码/列表/引用", () => {
        const md = "## 标题\n- 项目 **加粗** *斜体* `code`\n> 引用";
        expect(summarize(md)).toBe("标题 项目 加粗 斜体 code 引用");
    });
    it("代码块与图片折成占位，链接保留文字", () => {
        expect(summarize("前 ```js\nvar a=1\n``` 后")).toBe("前 [代码] 后");
        expect(summarize("看图 ![图](http://a/b.png) 完")).toBe("看图 [图片] 完");
        expect(summarize("戳 [这里](http://a) 好")).toBe("戳 这里 好");
    });
    it("空/纯空白回复回落固定文案", () => {
        expect(summarize("")).toBe("（空回复）");
        expect(summarize("   \n  ")).toBe("（空回复）");
    });
});

describe("dedupeBefore", () => {
    const mk = (over: Partial<Notification>): Notification => ({
        id: 1, kind: "info", title: "", text: "t", sticky: false, createdAt: 0, ...over,
    });
    it("同键同作用域：新顶旧", () => {
        const list = [mk({ kind: "reminder", text: "旧提醒", dedupeKey: "update" }), mk({ id: 2, text: "别的" })];
        const out = dedupeBefore(list, { dedupeKey: "update", kind: "info" });
        expect(out.map((n) => n.text)).toEqual(["别的"]);
    });
    it("键不同或作用域不同：互不影响", () => {
        const list = [mk({ dedupeKey: "a" }), mk({ dedupeKey: "b" })];
        expect(dedupeBefore(list, { dedupeKey: "c", kind: "info" })).toHaveLength(2);
        // 作用域外（无 scope 的普通键）不跨域互删
        const scoped = [mk({ dedupeKey: "update" })];
        expect(dedupeBefore(scoped, { dedupeKey: "update", kind: "reminder" })).toHaveLength(0);
    });
    it("reply 通知：新的到来清掉全部旧 reply", () => {
        const list = [mk({ kind: "reply", text: "旧回复" }), mk({ kind: "reminder", text: "提醒" }), mk({ kind: "reply", text: "旧回复2" })];
        const out = dedupeBefore(list, { kind: "reply" });
        expect(out.map((n) => n.text)).toEqual(["提醒"]);
    });
    it("非 reply 不清理旧 reply", () => {
        const list = [mk({ kind: "reply", text: "旧回复" })];
        expect(dedupeBefore(list, { kind: "reminder" })).toHaveLength(1);
    });
});

describe("capList", () => {
    it("超上限丢最旧、保最新", () => {
        const list = Array.from({ length: 6 }, (_, i) => ({ id: i, kind: "info" as const, title: "", text: String(i), sticky: false, createdAt: 0 }));
        const out = capList(list);
        expect(out).toHaveLength(MAX_NOTIFICATIONS);
        expect(out.map((n) => n.id)).toEqual([2, 3, 4, 5]);
    });
    it("不超上限原样返回", () => {
        const list = [{ id: 1, kind: "info" as const, title: "", text: "t", sticky: false, createdAt: 0 }];
        expect(capList(list)).toBe(list);
    });
});

describe("lastUserContent / isFailedMessage", () => {
    const msgs = [
        { Role: "user", Content: "第一个问题" },
        { Role: "assistant", Content: "回答" },
        { Role: "tool", Content: "工具结果" },
        { Role: "user", Content: "第二个问题" },
    ];
    it("取最后一条用户消息正文", () => {
        expect(lastUserContent(msgs)).toBe("第二个问题");
    });
    it("无用户消息返回空串", () => {
        expect(lastUserContent([{ Role: "assistant", Content: "x" }])).toBe("");
        expect(lastUserContent([])).toBe("");
    });
    it("识别失败消息：assistant 且正文以出错前缀开头", () => {
        expect(isFailedMessage({ Role: "assistant", Content: "AI 回复出错：超时" })).toBe(true);
        expect(isFailedMessage({ Role: "assistant", Content: "正常回复" })).toBe(false);
        expect(isFailedMessage({ Role: "user", Content: "AI 回复出错" })).toBe(false);
    });
});
