// 移动端语音输入探测（2026-12-10）：转写纯函数直接复用桌面 voice.ts（无 wails
// 依赖），这里只补移动端特有的一层——「安全上下文」判定与错误码翻译。
//
// 为什么需要：局域网 HTTP 直连（http://192.168.x.x）不是安全上下文，Chrome /
// Safari 会在 start() 时拒绝麦克风（not-allowed）。按钮仍按特性探测渲染（iOS
// Safari 14.5+、Android Chrome 有 webkitSpeechRecognition），但点击时给出明确
// 原因，而不是无声失效。
import { pickRecognitionCtor, type SRGlobalLike } from "../voice";

// VoiceProbe 语音可用性探测结果。
export interface VoiceProbe {
    supported: boolean; // 浏览器有 SpeechRecognition API（无 → 按钮不渲染）
    // blockedByInsecure 有 API 但页面非安全上下文（HTTP 直连）——点击时先提示
    // 原因，不发起识别（发起必被拒）。
    blockedByInsecure: boolean;
}

// voiceProbe 特性 + 安全上下文探测（全局对象与 isSecureContext 注入，可测）。
export function voiceProbe(globalLike: SRGlobalLike | undefined, secureContext: boolean): VoiceProbe {
    const supported = pickRecognitionCtor(globalLike) !== null;
    return { supported, blockedByInsecure: supported && !secureContext };
}

// voiceErrorHint 识别错误码 → 人话（移动端 not-allowed 最常见：HTTP 直连被拒）。
export function voiceErrorHint(code: string): string {
    switch (code) {
        case "not-allowed":
        case "service-not-allowed":
            return "浏览器不允许录音：局域网 HTTP 直连属非安全上下文，麦克风被禁用";
        case "network":
            return "识别服务不可达（手机网络限制或浏览器不提供识别服务）";
        case "no-speech":
            return "没有听到声音，请再试一次";
        case "aborted":
            return ""; // 主动停止，不打扰
        default:
            return `语音识别失败（${code}）`;
    }
}
