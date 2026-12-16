import {
    createContext,
    useContext,
    useState,
    useCallback,
    useEffect,
    useRef,
    type PropsWithChildren,
} from "react";
import { useLocation } from "react-router-dom";
import { useAudioUpload, useMultiTrackUpload } from "@/features/transcription/hooks/useAudioFiles";
import { MultiTrackUploadDialog } from "@/features/transcription/components/MultiTrackUploadDialog";
import {
    UploadProgressPanel,
    type UploadProgressItem,
} from "@/features/transcription/components/UploadProgressPanel";
import {
    createSpeedEstimator,
    type UploadProgressEvent,
} from "@/features/transcription/utils/uploadWithProgress";

// Types
interface FileWithType {
    file: File;
    isVideo: boolean;
}

type UploadProgress = UploadProgressItem;

// What a retry needs to re-send the same request.
type UploadSource =
    | { kind: "file"; file: File; isVideo: boolean }
    | { kind: "multitrack"; files: File[]; aupFile: File; title: string };

type UploadEntry = UploadProgressItem & { source: UploadSource };

let entryCounter = 0;

function newEntry(fileName: string, source: UploadSource): UploadEntry {
    entryCounter += 1;
    return {
        id: `upload-${entryCounter}`,
        fileName,
        status: "uploading",
        loaded: 0,
        total: 0,
        bytesPerSecond: null,
        etaSeconds: null,
        source,
    };
}

interface GlobalUploadContextValue {
    // File upload
    handleFileSelect: (
        files: File | File[] | FileWithType | FileWithType[]
    ) => Promise<void>;
    // Multi-track
    handleMultiTrackUpload: (
        files: File[],
        aupFile: File,
        title: string
    ) => Promise<void>;
    openMultiTrackDialog: () => void;
    // Recording completion
    handleRecordingComplete: (blob: Blob, title: string) => Promise<void>;
    // State
    isUploading: boolean;
    uploadProgress: UploadProgress[];
    retryUpload: (index: number) => Promise<void>;
    dismissUpload: (index: number) => void;
    dismissAllUploads: () => void;
    // For Dashboard to render its own progress bar
    isOnDashboard: boolean;
}

const GlobalUploadContext = createContext<GlobalUploadContextValue | null>(
    null
);

export function GlobalUploadProvider({ children }: PropsWithChildren) {
    const { mutateAsync: uploadFile } = useAudioUpload();
    const { mutateAsync: uploadMultiTrack } = useMultiTrackUpload();
    const location = useLocation();

    // Check if we're on the dashboard (home page)
    const isOnDashboard = location.pathname === "/" || location.pathname === "";

    // Upload state
    const [uploadEntries, setUploadEntries] = useState<UploadEntry[]>([]);
    const uploadProgress: UploadProgress[] = uploadEntries;
    const isUploading = uploadEntries.some((entry) => entry.status === "uploading");
    const entriesRef = useRef<UploadEntry[]>([]);
    entriesRef.current = uploadEntries;

    const patchEntry = useCallback((id: string, patch: Partial<UploadEntry>) => {
        setUploadEntries((prev) =>
            prev.map((entry) => (entry.id === id ? { ...entry, ...patch } : entry))
        );
    }, []);

    // Runs one upload and keeps its entry up to date; never throws.
    const runEntry = useCallback(
        async (entry: UploadEntry) => {
            const estimator = createSpeedEstimator();
            patchEntry(entry.id, {
                status: "uploading",
                error: undefined,
                loaded: 0,
                total: 0,
                bytesPerSecond: null,
                etaSeconds: null,
            });
            const onProgress = ({ loaded, total }: UploadProgressEvent) => {
                const { bytesPerSecond, etaSeconds } = estimator.add(loaded, total);
                patchEntry(entry.id, { loaded, total, bytesPerSecond, etaSeconds });
            };

            try {
                if (entry.source.kind === "file") {
                    await uploadFile({
                        file: entry.source.file,
                        isVideo: entry.source.isVideo,
                        onProgress,
                    });
                } else {
                    await uploadMultiTrack({
                        files: entry.source.files,
                        aupFile: entry.source.aupFile,
                        title: entry.source.title,
                        onProgress,
                    });
                }
                patchEntry(entry.id, { status: "success", bytesPerSecond: null, etaSeconds: null });
            } catch (error) {
                patchEntry(entry.id, {
                    status: "error",
                    bytesPerSecond: null,
                    etaSeconds: null,
                    error: error instanceof Error ? error.message : "Upload failed",
                });
            }
        },
        [patchEntry, uploadFile, uploadMultiTrack]
    );

    const addEntries = useCallback((entries: UploadEntry[]) => {
        // Finished successes make room; running and failed items stay visible.
        setUploadEntries((prev) => [
            ...prev.filter((entry) => entry.status !== "success"),
            ...entries,
        ]);
    }, []);

    const retryUpload = useCallback(
        async (index: number) => {
            const entry = entriesRef.current[index];
            if (!entry || entry.status !== "error") return;
            await runEntry(entry);
        },
        [runEntry]
    );

    const dismissUpload = useCallback((index: number) => {
        const entry = entriesRef.current[index];
        if (!entry || entry.status === "uploading") return;
        setUploadEntries((prev) => prev.filter((item) => item.id !== entry.id));
    }, []);

    const dismissAllUploads = useCallback(() => {
        setUploadEntries((prev) => prev.filter((entry) => entry.status === "uploading"));
    }, []);

    // Auto-hide 3 seconds after everything succeeded; failures stay until dismissed.
    useEffect(() => {
        if (uploadEntries.length === 0) return;
        if (!uploadEntries.every((entry) => entry.status === "success")) return;
        const timer = setTimeout(() => setUploadEntries([]), 3000);
        return () => clearTimeout(timer);
    }, [uploadEntries]);

    // Multi-track dialog state
    const [isMultiTrackDialogOpen, setIsMultiTrackDialogOpen] = useState(false);
    const [multiTrackPreview, setMultiTrackPreview] = useState<{
        audioFiles: File[];
        aupFile: File;
        title: string;
    } | null>(null);

    const handleFileSelect = useCallback(
        async (files: File | File[] | FileWithType | FileWithType[]) => {
            // Normalize input to an array of FileWithType objects
            const fileArray = Array.isArray(files) ? files : [files];
            const processedFiles = fileArray.map((item) => {
                if ("file" in item && "isVideo" in item) {
                    return item;
                } else {
                    return { file: item as File, isVideo: false };
                }
            });

            if (processedFiles.length === 0) return;

            const entries = processedFiles.map((item) =>
                newEntry(item.file.name, { kind: "file", file: item.file, isVideo: item.isVideo })
            );
            addEntries(entries);

            // Upload files sequentially
            for (const entry of entries) {
                await runEntry(entry);
            }
        },
        [addEntries, runEntry]
    );

    const handleMultiTrackUpload = useCallback(
        async (files: File[], aupFile: File, title: string) => {
            const entry = newEntry(`${title} (${files.length} tracks)`, {
                kind: "multitrack",
                files,
                aupFile,
                title,
            });
            addEntries([entry]);
            await runEntry(entry);
        },
        [addEntries, runEntry]
    );

    const openMultiTrackDialog = useCallback(() => {
        setMultiTrackPreview(null);
        setIsMultiTrackDialogOpen(true);
    }, []);

    const handleRecordingComplete = useCallback(
        async (blob: Blob, title: string) => {
            const file = new File([blob], `${title}.webm`, { type: blob.type });
            await handleFileSelect(file);
        },
        [handleFileSelect]
    );

    const handleMultiTrackDialogClose = useCallback(() => {
        setIsMultiTrackDialogOpen(false);
        setMultiTrackPreview(null);
    }, []);

    const handleMultiTrackConfirm = useCallback(
        async (files: File[], aupFile: File, title: string) => {
            await handleMultiTrackUpload(files, aupFile, title);
            handleMultiTrackDialogClose();
        },
        [handleMultiTrackUpload, handleMultiTrackDialogClose]
    );


    const value: GlobalUploadContextValue = {
        handleFileSelect,
        handleMultiTrackUpload,
        openMultiTrackDialog,
        handleRecordingComplete,
        isUploading,
        uploadProgress,
        retryUpload,
        dismissUpload,
        dismissAllUploads,
        isOnDashboard,
    };

    return (
        <GlobalUploadContext.Provider value={value}>
            {children}

            {/* Floating progress card on every route except the dashboard,
                which renders the same panel inline */}
            {!isOnDashboard && uploadProgress.length > 0 && (
                <div className="fixed bottom-4 right-4 left-4 sm:left-auto z-[60] sm:w-[400px] max-w-[calc(100vw-2rem)]">
                    <UploadProgressPanel
                        items={uploadProgress}
                        onRetry={retryUpload}
                        onDismiss={dismissUpload}
                        onDismissAll={dismissAllUploads}
                        className="bg-[var(--bg-card)]"
                    />
                </div>
            )}

            {/* Multi-track Upload Dialog (global) */}
            <MultiTrackUploadDialog
                open={isMultiTrackDialogOpen}
                onOpenChange={handleMultiTrackDialogClose}
                onMultiTrackUpload={handleMultiTrackConfirm}
                prePopulatedFiles={multiTrackPreview?.audioFiles}
                prePopulatedAupFile={multiTrackPreview?.aupFile}
                prePopulatedTitle={multiTrackPreview?.title}
            />
        </GlobalUploadContext.Provider>
    );
}

// eslint-disable-next-line react-refresh/only-export-components
export function useGlobalUpload() {
    const ctx = useContext(GlobalUploadContext);
    if (!ctx) {
        throw new Error(
            "useGlobalUpload must be used within GlobalUploadProvider"
        );
    }
    return ctx;
}
