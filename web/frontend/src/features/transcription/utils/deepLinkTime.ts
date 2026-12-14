const DEEP_LINK_TIME_PATTERN = /^\d+(\.\d+)?$/;

// Parses the `t` query value of a deep link into seconds. Anything that is not
// a plain non-negative integer or decimal is ignored so the page opens normally.
export function parseDeepLinkTime(raw: string | null): number | undefined {
    if (raw === null) return undefined;
    const trimmed = raw.trim();
    if (!DEEP_LINK_TIME_PATTERN.test(trimmed)) return undefined;
    const seconds = Number(trimmed);
    return Number.isFinite(seconds) ? seconds : undefined;
}
