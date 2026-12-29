// SSE 帧解析纯函数（移动端 AI 聊天，2026-12-29）：零 IO、零依赖。
//
// 移动端发送用 POST（EventSource 只支持 GET），故自行用 fetch + ReadableStream
// 读流，按 SSE 规范切帧：事件以空行分隔，event/data 为字段头。纯函数便于
// vitest 离线覆盖（见 __tests__/mobile-sse.test.ts）。

export interface SSEFrame {
    event: string;
    data: string;
}

// splitSSEFrames 从缓冲里切出完整帧（以空行分隔，兼容 \r\n），返回帧数组
// 与剩余未闭合内容（下次读入后继续拼接）。纯空白帧丢弃。
export function splitSSEFrames(buffer: string): { frames: string[]; rest: string } {
    const frames: string[] = [];
    let rest = buffer;
    for (;;) {
        const m = /\r?\n\r?\n/.exec(rest);
        if (!m) break;
        const frame = rest.slice(0, m.index);
        rest = rest.slice(m.index + m[0].length);
        if (frame.trim() !== "") frames.push(frame);
    }
    return { frames, rest };
}

// parseSSEFrame 解析单帧：取 event 头（缺省 message）与 data 行（多行以 \n
// 连接）。注释行（冒号开头）、空行与未知头忽略；无 data 行返回 null。
export function parseSSEFrame(frame: string): SSEFrame | null {
    let event = "message";
    const dataLines: string[] = [];
    for (const rawLine of frame.split(/\r?\n/)) {
        if (rawLine === "" || rawLine.startsWith(":")) continue;
        const colon = rawLine.indexOf(":");
        const field = colon < 0 ? rawLine : rawLine.slice(0, colon);
        let value = colon < 0 ? "" : rawLine.slice(colon + 1);
        if (value.startsWith(" ")) value = value.slice(1); // 规范：冒号后单空格不属值
        if (field === "event") event = value;
        else if (field === "data") dataLines.push(value);
    }
    if (dataLines.length === 0) return null;
    return { event, data: dataLines.join("\n") };
}
