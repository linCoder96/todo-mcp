// 自然语言快速录入解析（2026-12-09 方向B1）：把「明天下午3点交周报 !!」这类
// 一句话拆成结构化草稿（标题 + 可选优先级 + 可选到期时间），喂给新建流程。
// 纯函数、零 IO：入口 parseNL(text, now) 只依赖入参与参考时刻 now（可注入以便
// 单测确定性），不碰 store/网络/DOM。
//
// 预留语音输入：解析的输入就是一个字符串，将来语音识别（ASR）把语音转成文字后
// 直接喂 parseNL 即可，无需改动本模块——UI 侧新增一个「语音 → 文字 → parseNL」
// 的入口即可复用同一套解析语义。
//
// 解析口径（v1，够用的中文子集）：
//   优先级：「!!」/「!」/「!!!」后缀，或「高优先/中优先/低优先」字样。
//   到期：显式时刻「明天下午3点」「今天18:30」「周一」「3天后上午9点」等；
//         只写日期不写时刻的（明天/后天/周X/12月20日）按当天 23:59:59.999 计，
//         与 dueFlags 的「今天」界口径一致（当天不算逾期）。
//   标题：去掉已识别的时间/优先级片段后的剩余文本（trim + 压缩空白）。
// 解析不到的部分保持缺省（priority=undefined、dueAt=null），调用方按纯标题处理。

export interface NLTaskDraft {
    title: string;
    priority: number | undefined;
    dueAt: number | null;
}

// PRIORITY_TOKENS：优先级标记 → 数值（与 PRIORITY_LABELS 的 0无/1低/2中/3高 对齐）。
// 注意 !! 和 !!! 必须排在单个 ! 之前（先长后短）；轮到最后的 /!/ 时，说明文本里
// 不含连续 !!，故它只会匹配单个感叹号。
const PRIORITY_MARKS: Array<[RegExp, number]> = [
    [/!!!/, 3],
    [/!!/, 2],
    [/!/, 1],
    [/高优先(?:级)?|紧急/, 3],
    [/中优先(?:级)?/, 2],
    [/低优先(?:级)?/, 1],
];

// WEEKDAYS：周一=1 … 周日=7（对齐 Date.getDay()：周日=0）。
const WEEKDAYS: Array<[RegExp, number]> = [
    [/周一|星期一|礼拜一/, 1],
    [/周二|星期二|礼拜二/, 2],
    [/周三|星期三|礼拜三/, 3],
    [/周四|星期四|礼拜四/, 4],
    [/周五|星期五|礼拜五/, 5],
    [/周六|星期六|礼拜六/, 6],
    [/周日|星期日|礼拜日/, 0],
];

// RELATIVE_DAYS：长模式在前，避免「大后天」被「后天」先截断（offset 算错）。
const RELATIVE_DAYS: Array<[RegExp, number]> = [
    [/大后天/, 3],
    [/今天|今日/, 0],
    [/明天|明日/, 1],
    [/后天/, 2],
];

// parseNL 把一句自然语言拆成草稿。now 是参考时刻（缺省 Date.now()）。
export function parseNL(text: string, now: number = Date.now()): NLTaskDraft {
    let rest = text.trim();
    if (!rest) return { title: "", priority: undefined, dueAt: null };

    let priority: number | undefined;
    let dueAt: number | null = null;

    // 1) 优先级：取第一个命中的标记（!!! 比 !! 优先试），并从文本里移除。
    for (const [re, value] of PRIORITY_MARKS) {
        if (re.test(rest)) {
            priority = value;
            rest = rest.replace(re, " ");
            break;
        }
    }

    // 2) 到期时间：依次尝试「相对日 + 时刻」「相对日」「时刻」「周X」。
    //    每命中一种就把该片段从文本移除，剩余即标题。
    const consumed = consumeDue(rest, now);
    if (consumed) {
        dueAt = consumed.dueAt;
        rest = consumed.rest;
    }

    // 3) 标题：压缩空白、trim，去掉句尾标点（语音转写常带「。」，时间片段
    //    消费后残留在标题尾部）。
    const title = rest.replace(/\s+/g, " ").trim().replace(/[。.]+\s*$/, "").trim();
    return { title, priority, dueAt };
}

// consumeDue 尝试从文本消费一个日期片段，返回到期毫秒与去掉该片段后的文本。
// 分支互斥：相对日词（今天/明天/…）→「N天后」→ 周X → 纯时刻。命中即返回。
function consumeDue(text: string, now: number): { dueAt: number; rest: string } | null {
    const base = new Date(now);

    // a) 相对日词（今天/明天/后天/大后天）+ 可选时刻
    for (const [re, offset] of RELATIVE_DAYS) {
        const m = re.exec(text);
        if (m) {
            let rest = removeAt(text, m.index, m[0].length);
            const time = takeTime(rest);
            return { dueAt: atDay(base, offset, time.hour, time.minute), rest: time.rest };
        }
    }

    // b) 「N天后」（无相对日字样）
    const afterN = /(\d+)\s*天后/.exec(text);
    if (afterN) {
        const rest0 = removeAt(text, afterN.index, afterN[0].length);
        const time = takeTime(rest0);
        return { dueAt: atDay(base, Number(afterN[1]), time.hour, time.minute), rest: time.rest };
    }

    // c) 周X（本周内，若已过或就是今天则推到下周同一周几）
    for (const [re, day] of WEEKDAYS) {
        const m = re.exec(text);
        if (m) {
            const rest0 = removeAt(text, m.index, m[0].length);
            const time = takeTime(rest0);
            let diff = (day - base.getDay() + 7) % 7;
            if (diff === 0) diff = 7;
            return { dueAt: atDay(base, diff, time.hour, time.minute), rest: time.rest };
        }
    }

    // d) 只有时刻（今天）
    const onlyTime = takeTime(text);
    if (onlyTime.hour !== null) {
        return { dueAt: atDay(base, 0, onlyTime.hour, onlyTime.minute), rest: onlyTime.rest };
    }

    return null;
}

// takeTime 从文本里消费一个时刻（「下午3点」「15:30」「18点」「3点」），
// 返回时:分与去掉片段后的文本。没时刻则 hour=null。只写日期不写时刻由调用方
// 兜底为当天 23:59:59.999。
function takeTime(text: string): { hour: number | null; minute: number; rest: string } {
    let rest = text;
    // 24 小时制 HH:MM 或 H点M分
    const hm = /(\d{1,2})[:：](\d{2})/.exec(rest);
    if (hm) {
        rest = removeAt(rest, hm.index, hm[0].length);
        return { hour: Number(hm[1]), minute: Number(hm[2]), rest };
    }
    // 「下午/晚上 X点[半]」/「上午 X点」/「X点[半]」
    const pmWord = /(?:下午|晚上|傍晚)/.exec(rest);
    const amWord = /(?:上午|早上|凌晨)/.exec(rest);
    const hPoint = /(\d{1,2})\s*(?:点|时)\s*(?:(\d{1,2})\s*分|半)?/.exec(rest);
    if (hPoint) {
        let hour = Number(hPoint[1]);
        let minute = hPoint[2] ? Number(hPoint[2]) : (hPoint[0].includes("半") ? 30 : 0);
        const isPM = !!pmWord;
        const isAM = !!amWord;
        if (isPM && hour < 12) hour += 12;
        if (isAM && hour === 12) hour = 0;
        // 取较靠后的匹配片段（pm/am 词可能在 hPoint 之前）
        const start = Math.min(
            hPoint.index,
            pmWord ? pmWord.index : hPoint.index,
            amWord ? amWord.index : hPoint.index,
        );
        const end = hPoint.index + hPoint[0].length;
        rest = removeAt(rest, start, end - start);
        return { hour, minute, rest };
    }
    if (pmWord && !hPoint) {
        // 「下午」无具体时刻 → 兜底 17:00
        rest = removeAt(rest, pmWord.index, pmWord[0].length);
        return { hour: 17, minute: 0, rest };
    }
    return { hour: null, minute: 0, rest };
}

// atDay 返回「base 往后 offset 天的 hour:minute」的本地 epoch 毫秒。
// hour/minute 为 null 时按当天 23:59:59.999（当天不算逾期的界）。
function atDay(base: Date, offset: number, hour: number | null, minute: number): number {
    const d = new Date(base.getFullYear(), base.getMonth(), base.getDate() + offset,
        hour === null ? 23 : hour,
        hour === null ? 59 : minute,
        hour === null ? 59 : 0,
        hour === null ? 999 : 0);
    return d.getTime();
}

// removeAt 去掉 text 中 [start, start+len) 的片段，用空格占位以保留词边界。
function removeAt(text: string, start: number, len: number): string {
    return text.slice(0, start) + " " + text.slice(start + len);
}
