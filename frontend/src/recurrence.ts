// 任务定时（recurrence）纯逻辑（2026-12-15）：解析/匹配/展开一份标准 5 段
// cron 表达式「分 时 日 月 周」，供日历上历、下次预览、简易↔cron 互转使用。
//
// 与 Go 侧 app/store/recurrence.go 共用同一份 5 段语义：Go 只做**结构校验**
// （挡脏数据），本文件做**完整语义**（匹配/展开/预览/互转）。
//
// 取值范围：分 0-59 | 时 0-23 | 日 1-31 | 月 1-12 | 周 0-7（0 与 7 均为周日）。
// 每段支持 `*`、单值、范围 `a-b`、步长（`*/n`/`a-b/n`/`a/n`）、逗号列表。
//
// 匹配语义（与标准 cron 一致）：日 与 周 同时被限定（都非 `*`）时取 OR——
// crontab 惯例，便于表达「每月 1 号 或 每周一」。其一为 `*` 时只看另一个。
// 纯函数、零 IO：now/锚点由调用方注入，便于单测确定性。

// CronFields 解析后的字段集合，每项是一组允许的整数值。
export interface CronFields {
    minute: number[];
    hour: number[];
    /** 日字段是否为 `*`（用于「日/周 OR」判定） */
    domStar: boolean;
    /** 周字段是否为 `*` */
    dowStar: boolean;
    dom: number[];
    month: number[];
    dow: number[]; // 0-6（7 已归一为 0）
}

const RANGES = {
    minute: [0, 59] as const,
    hour: [0, 23] as const,
    dom: [1, 31] as const,
    month: [1, 12] as const,
    dow: [0, 7] as const,
};

// expandField 把一段（如 `1,3-5,10-20/2` 或 `*/15`）展开为允许值集合（升序去重）。
// star 返回该段是否为纯 `*`（`*/n` 不算 star）。
function expandField(text: string, min: number, max: number): { values: number[]; star: boolean } {
    const raw = text.trim();
    if (raw === "*") {
        const all: number[] = [];
        for (let v = min; v <= max; v++) all.push(v);
        return { values: all, star: true };
    }
    const values = new Set<number>();
    for (const item of raw.split(",")) {
        const it = item.trim();
        if (!it) continue;
        const [base, stepStr] = it.split("/");
        const step = stepStr === undefined ? 1 : Number(stepStr);
        if (!Number.isInteger(step) || step <= 0) continue; // 非法步长：忽略该子项
        let lo = min;
        let hi = max;
        if (base !== "*") {
            const dash = base.indexOf("-");
            if (dash === -1) {
                const v = Number(base);
                if (!Number.isInteger(v)) continue;
                if (stepStr === undefined) {
                    // 单值：只加该值（不展开）。
                    if (v >= min && v <= max) values.add(v);
                    continue;
                }
                // 起点+步长（如 10/5 → 10,15,20…）：从 v 到 max 按 step 展开。
                lo = v;
            } else {
                const a = Number(base.slice(0, dash));
                const b = Number(base.slice(dash + 1));
                if (!Number.isInteger(a) || !Number.isInteger(b)) continue;
                lo = a;
                hi = b;
                if (lo > hi) [lo, hi] = [hi, lo];
            }
        }
        for (let v = lo; v <= hi; v += step) {
            if (v >= min && v <= max) values.add(v);
        }
    }
    return { values: [...values].sort((a, b) => a - b), star: false };
}

// parseCron 解析 5 段 cron；段数不足/多余返回 null（调用方按「未定时/非法」处理）。
export function parseCron(expr: string | null | undefined): CronFields | null {
    if (!expr) return null;
    const fields = expr.trim().split(/\s+/);
    if (fields.length !== 5) return null;

    const minute = expandField(fields[0], ...RANGES.minute);
    const hour = expandField(fields[1], ...RANGES.hour);
    const dom = expandField(fields[2], ...RANGES.dom);
    const month = expandField(fields[3], ...RANGES.month);
    const dowRaw = expandField(fields[4], ...RANGES.dow);
    // 周字段 7 归一为 0（周日）；去重。
    const dowValues = new Set<number>();
    for (const v of dowRaw.values) dowValues.add(v === 7 ? 0 : v);

    if (
        minute.values.length === 0 || hour.values.length === 0 ||
        dom.values.length === 0 || month.values.length === 0 || dowValues.size === 0
    ) {
        return null; // 某段展开为空 → 视为非法（如 `0 9 * * 99`）
    }

    return {
        minute: minute.values,
        hour: hour.values,
        domStar: dom.star,
        dowStar: dowRaw.star,
        dom: dom.values,
        month: month.values,
        dow: [...dowValues].sort((a, b) => a - b),
    };
}

// cronMatchesDay 判断某本地日期是否命中规则（只看 日/月/周；时分由日历不关心，
// 但为「下次发生」的计算完整性仍在 nextOccurrence 里用到）。
export function cronMatchesDay(fields: CronFields, day: Date): boolean {
    if (!fields.month.includes(day.getMonth() + 1)) return false;

    const domHit = fields.dom.includes(day.getDate());
    const dow = day.getDay(); // 0=周日
    const dowHit = fields.dow.includes(dow);

    if (fields.domStar && fields.dowStar) return true;
    if (fields.domStar) return dowHit;
    if (fields.dowStar) return domHit;
    return domHit || dowHit; // 两者都限定 → OR（crontab 惯例）
}

// cronMatches 判断某具体时刻是否命中（含时分）。
export function cronMatches(expr: string | null | undefined, at: Date): boolean {
    const fields = parseCron(expr);
    if (!fields) return false;
    if (!cronMatchesDay(fields, at)) return false;
    return fields.hour.includes(at.getHours()) && fields.minute.includes(at.getMinutes());
}

// nextOccurrence 从 from（含当天）起向后找第一次命中的「日 + 时分」时刻，
// 返回 Date（本地时间，秒/毫秒归零）；一年内找不到返回 null。
export function nextOccurrence(expr: string | null | undefined, from: Date = new Date()): Date | null {
    const fields = parseCron(expr);
    if (!fields) return null;
    const minHour = fields.hour[0];
    const minMinute = fields.minute[0];
    const cursor = new Date(from.getFullYear(), from.getMonth(), from.getDate(), minHour, minMinute, 0, 0);
    // 当天若时分已过，从次日重扫（逐日推进，最多 366 天防死循环）。
    const limit = 366;
    for (let i = 0; i <= limit; i++) {
        const day = new Date(cursor.getFullYear(), cursor.getMonth(), cursor.getDate() + i, 0, 0, 0, 0);
        if (!cronMatchesDay(fields, day)) continue;
        // 该日命中的所有 (时,分) 组合里取第一个 >= from。
        for (const h of fields.hour) {
            for (const m of fields.minute) {
                const candidate = new Date(day.getFullYear(), day.getMonth(), day.getDate(), h, m, 0, 0);
                if (candidate.getTime() >= from.getTime()) return candidate;
            }
        }
    }
    return null;
}

// ---------- 简易 ↔ cron 互转 ----------

// SimpleKind 简易频率档位。前四档只是 cron 的图形化生成器；
// "once" 是单次执行，落库在 tasks.run_at（不写 cron），到点由 GUI 调起 AI 会话。
export type SimpleKind = "daily" | "weekday" | "weekly" | "monthly" | "once";

export interface SimpleSpec {
    kind: SimpleKind;
    /** 本地日期 YYYY-MM-DD（仅 once 使用） */
    date?: string;
    /** 时间：0-23 */
    hour: number;
    /** 时间：0-59 */
    minute: number;
    /** weekly：周几，0=周日 … 6=周六（可多个） */
    dows: number[];
    /** monthly：几号（1-31，可多个） */
    doms: number[];
}

// WOW 简易频率标签。
export const SIMPLE_KIND_LABELS: Record<SimpleKind, string> = {
    daily: "每天",
    weekday: "工作日",
    weekly: "每周",
    monthly: "每月",
    once: "单次",
};

// WEEKDAY_NAMES 周几中文（0=周日）。
export const WEEKDAY_NAMES = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"] as const;

// specToCron 把简易规格转成 5 段 cron。
export function specToCron(spec: SimpleSpec): string {
    const m = clampInt(spec.minute, 0, 59);
    const h = clampInt(spec.hour, 0, 23);
    switch (spec.kind) {
        case "once":
            return ""; // 单次执行落在 run_at，不生成 cron
        case "daily":
            return `${m} ${h} * * *`;
        case "weekday":
            return `${m} ${h} * * 1-5`;
        case "weekly": {
            const dows = spec.dows.length ? spec.dows : [1];
            return `${m} ${h} * * ${dows.map((d) => clampInt(d, 0, 6)).sort().join(",")}`;
        }
        case "monthly": {
            const doms = spec.doms.length ? spec.doms : [1];
            return `${m} ${h} ${doms.map((d) => clampInt(d, 1, 31)).sort().join(",")} * *`;
        }
    }
}

// cronToSpec 尝试把 cron 还原为简易规格；无法用简易表达时返回 null（UI 切到 Cron 页）。
export function cronToSpec(expr: string | null | undefined): SimpleSpec | null {
    const fields = parseCron(expr);
    if (!fields) return null;

    // 简易只支持单个时分。
    if (fields.minute.length !== 1 || fields.hour.length !== 1) return null;
    const minute = fields.minute[0];
    const hour = fields.hour[0];
    if (!fields.month.every((m) => m >= 1 && m <= 12) || fields.month.length !== 12) return null; // 需 month=*

    // daily: `m h * * *`
    if (fields.domStar && fields.dowStar) {
        return { kind: "daily", hour, minute, dows: [1], doms: [1] };
    }
    // weekday: `m h * * 1-5`
    if (fields.domStar && !fields.dowStar) {
        const dows = fields.dow;
        if (dows.length === 5 && dows.every((d, i) => d === [1, 2, 3, 4, 5][i])) {
            return { kind: "weekday", hour, minute, dows: [1], doms: [1] };
        }
        return { kind: "weekly", hour, minute, dows, doms: [1] };
    }
    // monthly: `m h doms * *`
    if (!fields.domStar && fields.dowStar) {
        return { kind: "monthly", hour, minute, dows: [1], doms: fields.dom };
    }
    // 日与周都限定 → 无法用简易表达。
    return null;
}

// describeCron 生成人话描述（角标 tooltip / 列表展示）。
export function describeCron(expr: string | null | undefined): string {
    const spec = cronToSpec(expr);
    if (spec) {
        const time = `${pad2(spec.hour)}:${pad2(spec.minute)}`;
        switch (spec.kind) {
            case "daily":
                return `每天 ${time}`;
            case "weekday":
                return `工作日 ${time}`;
            case "weekly":
                return `每周${spec.dows.map((d) => WEEKDAY_NAMES[d] ?? "").join("、")} ${time}`;
            case "monthly":
                return `每月 ${spec.doms.join("、")} 号 ${time}`;
        }
    }
    // 自定义 cron：原样展示。
    const fields = parseCron(expr);
    if (!fields) return "";
    return `cron ${expr!.trim()}`;
}

// expandOccurrences 展开一份定时规则在给定可见日内命中的所有日期键（本地日）。
// 供日历把一条定时任务虚拟铺到多个日期格上（不物化）。
export function expandOccurrences(
    expr: string | null | undefined,
    days: Date[],
    anchor: Date | null,
): string[] {
    const fields = parseCron(expr);
    if (!fields) return [];
    const hits: string[] = [];
    for (const day of days) {
        if (anchor && localDay(day).getTime() < localDay(anchor).getTime()) continue; // 锚点之前不发生
        if (cronMatchesDay(fields, day)) hits.push(dateKeyLocal(day));
    }
    return hits;
}

// ---------- 内部小工具 ----------

function pad2(n: number): string {
    return String(n).padStart(2, "0");
}

function clampInt(n: number, lo: number, hi: number): number {
    if (!Number.isFinite(n)) return lo;
    return Math.min(hi, Math.max(lo, Math.trunc(n)));
}

function localDay(d: Date): Date {
    return new Date(d.getFullYear(), d.getMonth(), d.getDate());
}

function dateKeyLocal(d: Date): string {
    return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
}
