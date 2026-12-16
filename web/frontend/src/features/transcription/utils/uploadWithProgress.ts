export interface UploadProgressEvent {
    loaded: number;
    total: number;
}

export interface UploadWithProgressOptions {
    url: string;
    formData: FormData;
    headers?: Record<string, string>;
    onProgress?: (progress: UploadProgressEvent) => void;
    signal?: AbortSignal;
    // 0 (default) means no timeout: large uploads on slow links are legitimate.
    timeoutMs?: number;
}

function errorMessageFromResponse(status: number, responseText: string): string {
    if (status === 413) {
        return "File is too large for the server";
    }
    try {
        const parsed = JSON.parse(responseText);
        if (parsed && typeof parsed.error === "string" && parsed.error) return parsed.error;
        if (parsed && typeof parsed.message === "string" && parsed.message) return parsed.message;
    } catch {
        // A proxy may answer with non-JSON; fall through to the generic message.
    }
    return `Upload failed (HTTP ${status})`;
}

// Multipart upload with byte-level progress. fetch cannot report upload
// progress, so this uses XMLHttpRequest.
export function uploadWithProgress<T = unknown>({
    url,
    formData,
    headers,
    onProgress,
    signal,
    timeoutMs = 0,
}: UploadWithProgressOptions): Promise<T> {
    return new Promise<T>((resolve, reject) => {
        if (signal?.aborted) {
            reject(new Error("Upload cancelled"));
            return;
        }

        const xhr = new XMLHttpRequest();
        xhr.open("POST", url);
        xhr.timeout = timeoutMs;

        // Content-Type is left unset so the browser adds the multipart boundary.
        Object.entries(headers ?? {}).forEach(([name, value]) => {
            if (name.toLowerCase() !== "content-type") {
                xhr.setRequestHeader(name, value);
            }
        });

        const onAbortSignal = () => xhr.abort();
        signal?.addEventListener("abort", onAbortSignal);
        const cleanup = () => signal?.removeEventListener("abort", onAbortSignal);

        xhr.upload.onprogress = (event) => {
            if (event.lengthComputable) {
                onProgress?.({ loaded: event.loaded, total: event.total });
            }
        };

        xhr.onload = () => {
            cleanup();
            if (xhr.status >= 200 && xhr.status < 300) {
                try {
                    resolve(JSON.parse(xhr.responseText) as T);
                } catch {
                    reject(new Error("The server answered with an unreadable response"));
                }
                return;
            }
            reject(new Error(errorMessageFromResponse(xhr.status, xhr.responseText)));
        };
        xhr.onerror = () => {
            cleanup();
            reject(new Error("Network error: check your connection and retry"));
        };
        xhr.ontimeout = () => {
            cleanup();
            reject(new Error("Upload timed out: check your connection and retry"));
        };
        xhr.onabort = () => {
            cleanup();
            reject(new Error("Upload cancelled"));
        };

        xhr.send(formData);
    });
}

export function formatBytes(bytes: number): string {
    if (!Number.isFinite(bytes) || bytes < 0) return "0 KB";
    const kb = 1024;
    if (bytes < kb * kb) return `${(bytes / kb).toFixed(1)} KB`;
    if (bytes < kb * kb * kb) return `${(bytes / (kb * kb)).toFixed(1)} MB`;
    return `${(bytes / (kb * kb * kb)).toFixed(1)} GB`;
}

export function formatDuration(seconds: number): string {
    const rounded = Math.max(1, Math.round(seconds));
    if (rounded < 60) return `${rounded} s`;
    const minutes = Math.floor(rounded / 60);
    if (minutes < 60) return `${minutes} min ${rounded % 60} s`;
    return `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}

interface SpeedSample {
    time: number;
    loaded: number;
}

export interface SpeedEstimate {
    bytesPerSecond: number | null;
    etaSeconds: number | null;
}

const WINDOW_MS = 4000;
const MIN_SAMPLES = 3;
const MIN_SPAN_MS = 500;

// Rolling-window speed estimator. Feed it every progress event; it returns
// null values until the window holds enough samples to be meaningful.
export function createSpeedEstimator(now: () => number = Date.now) {
    let samples: SpeedSample[] = [];

    return {
        add(loaded: number, total: number): SpeedEstimate {
            const time = now();
            samples.push({ time, loaded });
            samples = samples.filter((sample) => time - sample.time <= WINDOW_MS);

            if (samples.length < MIN_SAMPLES) {
                return { bytesPerSecond: null, etaSeconds: null };
            }
            const first = samples[0];
            const span = time - first.time;
            if (span < MIN_SPAN_MS) {
                return { bytesPerSecond: null, etaSeconds: null };
            }
            const bytesPerSecond = ((loaded - first.loaded) / span) * 1000;
            if (bytesPerSecond <= 0) {
                return { bytesPerSecond: null, etaSeconds: null };
            }
            return {
                bytesPerSecond,
                etaSeconds: Math.max(0, (total - loaded) / bytesPerSecond),
            };
        },
    };
}
