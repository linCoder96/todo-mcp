// 语音输入纯逻辑（2026-12-10，spike 结论见 memory voice-input-webview-speech-spike）：
// Windows WebView2 的 webkitSpeechRecognition 端到端可用（zh-CN 实测转写），Linux
// WebKitGTK 没有该 API——前端按特性探测降级。这里抽两个纯函数便于 vitest：
//   pickRecognitionCtor(globalLike) —— 特性探测，注入全局对象可测；
//   extractTranscript(event)        —— 从识别事件里拆「已定稿/中间」文本。
// 组件侧（QuickAdd）只做装配：🎤 开始/停止、中间结果回填输入框、结束后经 nlCreate 提交。

// SR 结果项的最小形状（沿用 webkitSpeechRecognition 事件结构；不引入 DOM 类型依赖）。
export interface SRAlternative {
    transcript: string;
}
export interface SRResultItem {
    readonly length: number;
    isFinal: boolean;
    [index: number]: SRAlternative;
}
export interface SREventLike {
    resultIndex: number;
    results: { readonly length: number; [index: number]: SRResultItem };
}

// 候选构造器的最小形状（两个平台前缀，缺一返回 null）。
export interface SRGlobalLike {
    SpeechRecognition?: unknown;
    webkitSpeechRecognition?: unknown;
}

// pickRecognitionCtor 特性探测：标准名优先（Chrome 无前缀），再退 webkit 前缀
//（WebView2/Edge/Safari）。没有则返回 null——调用方据此隐藏语音按钮（Linux 降级）。
export function pickRecognitionCtor(globalLike: SRGlobalLike | undefined): unknown | null {
    if (!globalLike) return null;
    if (globalLike.SpeechRecognition != null) return globalLike.SpeechRecognition;
    if (globalLike.webkitSpeechRecognition != null) return globalLike.webkitSpeechRecognition;
    return null;
}

// extractTranscript 把一次 onresult 事件拆成已定稿 + 中间文本：
// 从 resultIndex 起遍历（与规范一致，只处理本轮新增结果），isFinal 的拼进 final、
// 其余取最后一项（最新假设）拼进 interim。
export function extractTranscript(event: SREventLike): { final: string; interim: string } {
    let finalText = "";
    let interimText = "";
    for (let i = event.resultIndex; i < event.results.length; i++) {
        const item = event.results[i];
        const alt = item[item.length - 1];
        if (!alt) continue;
        if (item.isFinal) finalText += alt.transcript;
        else interimText += alt.transcript;
    }
    return { final: finalText, interim: interimText };
}

// composeDictation 合成输入框显示文本：**最新定稿 + 本轮中间**（替换语义）。
// 单次听写（continuous=false）里 SR 可能把一次发声拆成多个定稿（spike E2E 实测：
// TTS 一句话出「交周报。」+「明天下午3点交周报。」两个 final），累加会得到重复标题，
// 故最新 final 直接覆盖——一次发声只有一份权威转写。
export function composeDictation(latestFinal: string, interim: string): string {
    return (latestFinal + interim).trim();
}
