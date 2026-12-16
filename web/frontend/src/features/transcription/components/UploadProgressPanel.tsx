import { X, CheckCircle, AlertCircle, RotateCw } from "lucide-react";
import { Progress } from "@/components/ui/progress";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { formatBytes, formatDuration } from "@/features/transcription/utils/uploadWithProgress";

export interface UploadProgressItem {
    id: string;
    fileName: string;
    status: "uploading" | "success" | "error";
    error?: string;
    loaded: number;
    total: number;
    bytesPerSecond: number | null;
    etaSeconds: number | null;
}

interface UploadProgressPanelProps {
    items: UploadProgressItem[];
    onRetry: (index: number) => void;
    onDismiss: (index: number) => void;
    onDismissAll: () => void;
    className?: string;
}

function UploadProgressRow({
    item,
    onRetry,
    onDismiss,
}: {
    item: UploadProgressItem;
    onRetry: () => void;
    onDismiss: () => void;
}) {
    const percent = item.total > 0 ? Math.min(100, (item.loaded / item.total) * 100) : 0;
    const fullySent = item.total > 0 && item.loaded >= item.total;

    let detail: string;
    if (fullySent) {
        detail = "Processing on server…";
    } else if (item.total > 0) {
        detail = [
            `${formatBytes(item.loaded)} of ${formatBytes(item.total)}`,
            item.bytesPerSecond ? `${formatBytes(item.bytesPerSecond)}/s` : null,
            item.etaSeconds !== null ? `${formatDuration(item.etaSeconds)} left` : null,
        ]
            .filter(Boolean)
            .join(" · ");
    } else {
        detail = "Starting upload…";
    }

    return (
        <div className="rounded-[var(--radius-btn)] bg-[var(--bg-main)] border border-[var(--border-subtle)] p-3 text-sm">
            <div className="flex items-center gap-2">
                <div className="flex-shrink-0">
                    {item.status === "uploading" && (
                        <div className="w-4 h-4 border-2 border-[var(--brand-solid)] border-t-transparent rounded-full animate-spin motion-reduce:animate-none" />
                    )}
                    {item.status === "success" && <CheckCircle className="w-4 h-4 text-[var(--success)]" />}
                    {item.status === "error" && <AlertCircle className="w-4 h-4 text-[var(--error)]" />}
                </div>
                <div className="flex-1 min-w-0 truncate font-medium text-[var(--text-primary)]">
                    {item.fileName}
                </div>
                {item.status === "uploading" && (
                    <div className="flex-shrink-0 text-xs font-medium tabular-nums text-[var(--text-secondary)]">
                        {Math.floor(percent)}%
                    </div>
                )}
                {item.status === "success" && (
                    <div className="flex-shrink-0 text-xs font-medium text-[var(--success)]">Uploaded</div>
                )}
                {item.status === "error" && (
                    <div className="flex flex-shrink-0 items-center gap-1">
                        <Button
                            variant="ghost"
                            size="icon"
                            onClick={onRetry}
                            aria-label={`Retry upload of ${item.fileName}`}
                            className="h-8 w-8 cursor-pointer"
                        >
                            <RotateCw className="h-4 w-4" />
                        </Button>
                        <Button
                            variant="ghost"
                            size="icon"
                            onClick={onDismiss}
                            aria-label={`Dismiss ${item.fileName}`}
                            className="h-8 w-8 cursor-pointer"
                        >
                            <X className="h-4 w-4" />
                        </Button>
                    </div>
                )}
            </div>

            {item.status === "uploading" && (
                <div className="mt-2">
                    <Progress
                        value={percent}
                        aria-label={`Uploading ${item.fileName}`}
                        className="h-2 bg-[var(--secondary)]"
                        indicatorClassName={cn(
                            "bg-[var(--brand-solid)] motion-reduce:transition-none",
                            fullySent && "animate-pulse motion-reduce:animate-none"
                        )}
                    />
                    <div className="mt-1.5 text-xs text-[var(--text-secondary)] break-words">{detail}</div>
                </div>
            )}

            {item.status === "error" && item.error && (
                <div className="mt-1.5 text-xs text-[var(--error)] break-words">{item.error}</div>
            )}
        </div>
    );
}

export function UploadProgressPanel({
    items,
    onRetry,
    onDismiss,
    onDismissAll,
    className,
}: UploadProgressPanelProps) {
    if (items.length === 0) return null;

    const done = items.filter((item) => item.status === "success").length;
    const failed = items.filter((item) => item.status === "error").length;
    const active = items.some((item) => item.status === "uploading");

    let title = `Uploading files (${done}/${items.length})`;
    if (!active) {
        title =
            failed > 0
                ? `${failed} upload${failed > 1 ? "s" : ""} failed (${done}/${items.length} uploaded)`
                : `Uploaded ${done} file${done > 1 ? "s" : ""}`;
    }

    return (
        <div
            role="status"
            aria-live="polite"
            className={cn(
                "glass-card rounded-[var(--radius-card)] p-4 sm:p-6 shadow-[var(--shadow-float)] border border-[var(--border-subtle)] animate-in fade-in motion-reduce:animate-none",
                className
            )}
        >
            <div className="flex items-center justify-between gap-2 mb-3">
                <h3 className="min-w-0 truncate text-base font-bold tracking-tight text-[var(--text-primary)]">
                    {title}
                </h3>
                {!active && (
                    <Button
                        variant="ghost"
                        size="icon"
                        onClick={onDismissAll}
                        aria-label="Dismiss upload panel"
                        className="h-8 w-8 flex-shrink-0 cursor-pointer"
                    >
                        <X className="h-4 w-4" />
                    </Button>
                )}
            </div>

            <div className="space-y-2 max-h-64 overflow-y-auto pr-1 custom-scrollbar">
                {items.map((item, index) => (
                    <UploadProgressRow
                        key={item.id}
                        item={item}
                        onRetry={() => onRetry(index)}
                        onDismiss={() => onDismiss(index)}
                    />
                ))}
            </div>
        </div>
    );
}
