import { describe, expect, it } from "vitest";
import { parseSSEFrame, splitSSEFrames } from "../mobile/sse";

describe("splitSSEFrames", () => {
    it("切出完整帧并保留未闭合尾部", () => {
        const { frames, rest } = splitSSEFrames(
            "event: ai:delta\ndata: {\"text\":\"a\"}\n\nevent: ai:done\ndata: {}\n\nevent: ai:delta\ndata: {\"text\":\"b\"}",
        );
        expect(frames).toEqual(['event: ai:delta\ndata: {"text":"a"}', "event: ai:done\ndata: {}"]);
        expect(rest).toBe('event: ai:delta\ndata: {"text":"b"}');
    });

    it("兼容 \\r\\n 分隔", () => {
        const { frames, rest } = splitSSEFrames("event: x\r\ndata: 1\r\n\r\n");
        expect(frames).toEqual(["event: x\r\ndata: 1"]);
        expect(rest).toBe("");
    });

    it("无分隔符时整段留作 rest（等下次读入补全）", () => {
        const { frames, rest } = splitSSEFrames("event: x\ndata: 1");
        expect(frames).toEqual([]);
        expect(rest).toBe("event: x\ndata: 1");
    });

    it("丢弃纯空白帧", () => {
        const { frames, rest } = splitSSEFrames("\n\n   \n\nevent: x\ndata: 1\n\n");
        expect(frames).toEqual(["event: x\ndata: 1"]);
        expect(rest).toBe("");
    });

    it("空缓冲返回空结果", () => {
        expect(splitSSEFrames("")).toEqual({ frames: [], rest: "" });
    });
});

describe("parseSSEFrame", () => {
    it("解析 event 与 data", () => {
        expect(parseSSEFrame('event: ai:tool\ndata: {"name":"list_tasks"}')).toEqual({
            event: "ai:tool",
            data: '{"name":"list_tasks"}',
        });
    });

    it("缺省 event 回落 message", () => {
        expect(parseSSEFrame("data: hello")).toEqual({ event: "message", data: "hello" });
    });

    it("多行 data 以 \\n 连接", () => {
        expect(parseSSEFrame("data: 第一行\ndata: 第二行")).toEqual({
            event: "message",
            data: "第一行\n第二行",
        });
    });

    it("忽略注释行与未知头", () => {
        expect(parseSSEFrame(": keep-alive\nid: 7\nevent: ai:delta\ndata: x")).toEqual({
            event: "ai:delta",
            data: "x",
        });
    });

    it("无 data 行返回 null", () => {
        expect(parseSSEFrame("event: ai:done")).toBeNull();
        expect(parseSSEFrame(": 仅注释")).toBeNull();
    });

    it("冒号后的单个空格不属值（规范）", () => {
        expect(parseSSEFrame("data:  x")).toEqual({ event: "message", data: " x" });
    });

    it("值本身含冒号不被截断", () => {
        expect(parseSSEFrame("data: a:b:c")).toEqual({ event: "message", data: "a:b:c" });
    });

    it("无冒号的行按字段名处理、值为空", () => {
        expect(parseSSEFrame("data")).toEqual({ event: "message", data: "" });
    });
});
