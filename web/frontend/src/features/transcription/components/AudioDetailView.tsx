import { useRef, useState, useEffect, useCallback } from "react";
import { createPortal } from "react-dom";
import { useParams, useNavigate, useSearchParams } from "react-router-dom";
import { sourceAppearance, sourceLinkLabel } from "@/features/transcription/sourceAppearance";
import { SourceCaption } from "@/features/transcription/components/SourceCaption";
import { JobVisualsSection } from "@/features/transcription/components/JobVisualsSection";
import { PostImagesSection } from "@/features/transcription/components/PostImagesSection";
import { languageName } from "@/lib/languageName";
import { MoreVertical, Edit2, Activity, FileText, Bot, Check, Loader2, List, AlignLeft, ArrowDownCircle, MessageCircle, FileJson, Clock, AlertCircle, Users, Copy, Hash, Link2, Languages, ExternalLink, Images } from "lucide-react";
import { SplitButton } from "@/components/ui/split-button";
import { useToast } from "@/components/ui/toast";
import { Header } from "@/components/Header";

import { Button } from "@/components/ui/button";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { parseDeepLinkTime } from "@/features/transcription/utils/deepLinkTime";
import { EmberPlayer, type EmberPlayerRef } from "@/components/audio/EmberPlayer";
import { cn } from "@/lib/utils";

// Custom Hooks
import { useAudioDetail, useUpdateTitle, useTranscript, type ExecutionPath, type TranscriptSegment } from "@/features/transcription/hooks/useAudioDetail";
import { useSpeakerMappings } from "@/features/transcription/hooks/useTranscriptionSpeakers";
import { useTranscriptCopy } from "@/features/transcription/hooks/useTranscriptCopy";
import { useLLMReady } from "@/features/transcription/hooks/useTranscriptionSummary";
import { useTranscriptMode } from "@/hooks/use-transcript-mode";

// Sub-components
import { TranscriptSection } from "./audio-detail/TranscriptSection";
import { ExecutionInfoDialog } from "./audio-detail/ExecutionInfoDialog";
import { LogsDialog } from "./audio-detail/LogsDialog";
import { SummaryDialog } from "./audio-detail/SummaryDialog";
import { ChatSidePanel } from "./ChatSidePanel";
import { useIsMobile } from "@/hooks/use-mobile";

const EXECUTION_PATH_LABELS: Record<ExecutionPath, string> = {
    "remote": "GPU",
    "remote-fallback": "Fallback GPU",
    "local": "CPU",
    "local-fallback": "CPU fallback",
};

const isCPUPath = (path: ExecutionPath) => path === "local" || path === "local-fallback";

function executionPathTooltip(path: ExecutionPath, reason: string | undefined, processing: boolean): string {
    if (processing && isCPUPath(path)) {
        return "Slow path: transcribing on this server's CPU because no GPU host was available. Expect it to take about as long as the recording, or longer.";
    }
    if (reason) return reason;
    if (path === "local-fallback") return "No GPU host was available, so it ran on this server's CPU";
    if (path === "local") return "Ran on this server's CPU";
    return "Ran on a GPU host";
}

// Types
interface AudioDetailViewProps {
    audioId?: string; // Optional prop if used as a controlled component, though mainly route-based
}

export const AudioDetailView = function AudioDetailView({ audioId: propAudioId }: AudioDetailViewProps) {
    const { audioId: paramAudioId } = useParams<{ audioId: string }>();
    const audioId = propAudioId || paramAudioId;
    const navigate = useNavigate();
    const [searchParams] = useSearchParams();
    const deepLinkTime = parseDeepLinkTime(searchParams.get('t'));

    // Refs
    const audioPlayerRef = useRef<EmberPlayerRef>(null);

    // State
    const [currentTime, setCurrentTime] = useState(0);
    const [isPlaying, setIsPlaying] = useState(false);
    const [isEditingTitle, setIsEditingTitle] = useState(false);
    const [newTitle, setNewTitle] = useState("");

    // Lifted Transcript State
    const [transcriptMode, setTranscriptMode] = useTranscriptMode();
    const [autoScrollEnabled, setAutoScrollEnabled] = useState(true);
    const [speakerRenameOpen, setSpeakerRenameOpen] = useState(false);

    // Dialog States
    const [executionDialogOpen, setExecutionDialogOpen] = useState(false);
    const [logsDialogOpen, setLogsDialogOpen] = useState(false);
    const [summaryDialogOpen, setSummaryDialogOpen] = useState(false);

    // Data Fetching
    const { data: audioFile, isLoading, error } = useAudioDetail(audioId || "");
    const { data: llmReady } = useLLMReady();
    const { mutate: updateTitle } = useUpdateTitle(audioId || "");
    // Fetch transcript & speakers here to support menu actions
    const { data: transcript } = useTranscript(audioId || "", true);
    const { data: speakerMappings = {} } = useSpeakerMappings(audioId || "", true);

    const { copyTXT, copyJSON } = useTranscriptCopy();
    const { toast } = useToast();

    const handleCopy = async (copy: typeof copyTXT, successTitle: string) => {
        if (!transcript) return;
        try {
            await copy(transcript, speakerMappings);
            toast({ title: successTitle });
        } catch {
            toast({ title: 'Could not copy to clipboard', description: 'The browser blocked clipboard access. Allow it for this site and try again.' });
        }
    };

    const copyText = async (text: string, successTitle: string) => {
        try {
            await navigator.clipboard.writeText(text);
            toast({ title: successTitle });
        } catch {
            toast({ title: 'Could not copy to clipboard', description: 'The browser blocked clipboard access. Allow it for this site and try again.' });
        }
    };

    const hasSpeakers =transcript?.segments?.some((segment: TranscriptSegment) => segment.speaker) ?? false;

    // State for Split View
    const [chatOpen, setChatOpen] = useState(false);
    const [sidebarWidth, setSidebarWidth] = useState(400);
    const [isResizing, setIsResizing] = useState(false);
    const splitContainerRef = useRef<HTMLDivElement>(null);
    const isMobile = useIsMobile();

    // Resizing Logic
    useEffect(() => {
        const handleMouseMove = (e: MouseEvent) => {
            if (!isResizing) return;
            const containerWidth = splitContainerRef.current?.getBoundingClientRect().width || window.innerWidth;
            const newWidth = containerWidth - e.clientX;
            // Constraints
            if (newWidth > 300 && newWidth < 800) {
                setSidebarWidth(newWidth);
            }
        };

        const handleMouseUp = () => {
            setIsResizing(false);
            document.body.style.cursor = 'default';
        };

        if (isResizing) {
            window.addEventListener('mousemove', handleMouseMove);
            window.addEventListener('mouseup', handleMouseUp);
            document.body.style.cursor = 'col-resize';
        }

        return () => {
            window.removeEventListener('mousemove', handleMouseMove);
            window.removeEventListener('mouseup', handleMouseUp);
        };
    }, [isResizing]);

    // Helpers




    // Effects
    useEffect(() => {
        if (audioFile) {
            setNewTitle(audioFile.title || "");
        }
    }, [audioFile]);

    // Handlers
    const handleTimeUpdate = useCallback((time: number) => {
        setCurrentTime(time);
    }, []);

    const handleTitleSave = () => {
        if (newTitle.trim() !== audioFile?.title) {
            updateTitle(newTitle);
        }
        setIsEditingTitle(false);
    };

    // Clicking a word plays from that word, not just moves the playhead.
    const handleSeek = (time: number) => {
        const player = audioPlayerRef.current;
        if (!player) return;
        player.seekTo(time);
        setCurrentTime(time);
        if (!player.isPlaying()) player.playPause();
    };

    if (!audioId) return <div>Invalid Audio ID</div>;

    // Render
    if (isLoading) {
        return (
            <div className="h-full flex items-center justify-center">
                <div className="animate-spin rounded-full h-8 w-8 border-b-2 border-primary"></div>
            </div>
        );
    }

    if (error || !audioFile) {
        return (
            <div className="h-full flex flex-col items-center justify-center gap-4">
                <p className="text-red-500">Failed to load audio details.</p>
                <Button onClick={() => navigate('/dashboard')}>Go to Dashboard</Button>
            </div>
        );
    }

    const isPost = audioFile.link_kind === "post";

    // Helper to format date "Premium" style
    const formattedDate = new Date(audioFile.created_at).toLocaleDateString("en-US", {
        month: "short",
        day: "numeric",
        year: "numeric"
    }).toUpperCase();

    return (
        <div className="h-screen flex flex-col bg-[var(--bg-main)] relative selection:bg-[var(--brand-light)] overflow-hidden">
            {/* Split Container */}
            <div ref={splitContainerRef} className="flex-1 flex overflow-hidden relative">
                {/* LEFT PANE (Main) */}
                <main className="flex-1 min-w-0 flex flex-col h-full relative z-0">


                    {/* Scrollable Content */}
                    <div className="flex-1 overflow-y-auto scrollbar-thin">
                        <div className="mx-auto w-full max-w-[960px] px-4 sm:px-6 py-6 pb-32">
                            <div className="mb-6 pb-6">
                                <Header />
                            </div>
                            <div className="space-y-6 sm:space-y-8">
                                {/* Sticky header: Title + Audio Player */}
                                <div className={cn(!isPost && "sticky top-0 z-10")}>
                                    {/* Title & Metadata */}
                                    <div className="space-y-4 glass-card rounded-[var(--radius-card)] border-[var(--border-subtle)] shadow-[var(--shadow-card)] p-4 md:p-6 mb-4">
                                    <div className="flex items-start justify-between gap-4">
                                        <div className="space-y-3 flex-1 min-w-0">
                                            {/* Title Edit Logic */}
                                            {isEditingTitle ? (
                                                <Input
                                                    value={newTitle}
                                                    onChange={(e) => setNewTitle(e.target.value)}
                                                    onBlur={handleTitleSave}
                                                    onKeyDown={(e) => e.key === 'Enter' && handleTitleSave()}
                                                    className="h-10 text-3xl font-bold tracking-tight bg-transparent border-none focus:ring-0 focus:outline-none p-0 placeholder:text-[var(--text-tertiary)]"
                                                    autoFocus
                                                />
                                            ) : (
                                                <div
                                                    className="group flex items-center gap-3 cursor-text"
                                                    onClick={() => setIsEditingTitle(true)}
                                                >
                                                    <h1 className="text-3xl font-bold tracking-tight text-[var(--text-primary)] truncate font-display">
                                                        {audioFile.title || "Untitled Recording"}
                                                    </h1>
                                                    <Edit2 className="h-4 w-4 text-[var(--text-tertiary)] opacity-0 group-hover:opacity-100 transition-opacity" />
                                                </div>
                                            )}

                                            {/* Source, language and profile */}
                                            {(() => {
                                                const languageTag = audioFile.parameters?.language as string | undefined;
                                                const ranWith = [languageTag ? languageName(languageTag) : null, audioFile.profile_name]
                                                    .filter(Boolean)
                                                    .join(" · ");
                                                const { icon: SourceIcon, tintClasses } = sourceAppearance(audioFile.source_kind);
                                                const hasSourceLink = audioFile.source_url && /^https?:\/\//i.test(audioFile.source_url);
                                                if (!audioFile.source_label && !ranWith) return null;
                                                return (
                                                    <>
                                                    <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-[var(--text-secondary)]">
                                                        {audioFile.source_label && (
                                                            <span className="inline-flex flex-wrap items-center gap-x-2 gap-y-1 min-w-0">
                                                                <span className={cn("flex h-6 w-6 shrink-0 items-center justify-center rounded-md", tintClasses)}>
                                                                    <SourceIcon className="h-3.5 w-3.5" />
                                                                </span>
                                                                <span className="min-w-0 break-words">{audioFile.source_label}</span>
                                                                {isPost && (
                                                                    <span className="inline-flex items-center gap-1 rounded-full border border-[var(--border-subtle)] bg-[var(--bg-card)] px-2 py-0.5 text-xs font-medium text-[var(--text-secondary)]">
                                                                        <Images className="h-3 w-3" />
                                                                        Post
                                                                    </span>
                                                                )}
                                                                {hasSourceLink && (
                                                                    <a
                                                                        href={audioFile.source_url}
                                                                        target="_blank"
                                                                        rel="noopener noreferrer"
                                                                        aria-label={sourceLinkLabel(audioFile.source_kind, isPost)}
                                                                        className="inline-flex items-center gap-1 whitespace-nowrap text-[var(--text-tertiary)] underline-offset-2 hover:underline hover:text-primary transition-colors"
                                                                    >
                                                                        <ExternalLink className="h-3.5 w-3.5 shrink-0" />
                                                                        {sourceLinkLabel(audioFile.source_kind, isPost)}
                                                                    </a>
                                                                )}
                                                            </span>
                                                        )}
                                                        {ranWith && (
                                                            <span className="inline-flex items-center gap-2">
                                                                <Languages className="h-4 w-4 text-[var(--text-tertiary)]" />
                                                                {ranWith}
                                                            </span>
                                                        )}
                                                    </div>
                                                    {audioFile.source_description && <SourceCaption caption={audioFile.source_description} />}
                                                    {audioFile.visuals_status && (isPost
                                                        ? <PostImagesSection jobId={audioFile.id} visualsStatus={audioFile.visuals_status} />
                                                        : <JobVisualsSection jobId={audioFile.id} visualsStatus={audioFile.visuals_status} />)}
                                                    </>
                                                );
                                            })()}

                                            {/* Badges */}
                                            <div className="flex items-center gap-3 text-xs font-medium uppercase tracking-wider text-[var(--text-tertiary)]">
                                                <span>{formattedDate}</span>
                                                <span className="w-1 h-1 rounded-full bg-[var(--text-tertiary)] opacity-50"></span>

                                                {/* Status Icon */}
                                                <div>
                                                    {audioFile.status === 'completed' && (
                                                        <Tooltip>
                                                            <TooltipTrigger asChild>
                                                                <div className="cursor-help text-emerald-500">
                                                                    <Check className="h-5 w-5" strokeWidth={2.5} />
                                                                </div>
                                                            </TooltipTrigger>
                                                            <TooltipContent>Completed</TooltipContent>
                                                        </Tooltip>
                                                    )}
                                                    {audioFile.status === 'processing' && (
                                                        <Tooltip>
                                                            <TooltipTrigger asChild>
                                                                <div className="cursor-help text-amber-500">
                                                                    <Loader2 className="h-5 w-5 animate-spin" strokeWidth={2.5} />
                                                                </div>
                                                            </TooltipTrigger>
                                                            <TooltipContent>Processing</TooltipContent>
                                                        </Tooltip>
                                                    )}
                                                    {audioFile.status === 'failed' && (
                                                        <Tooltip>
                                                            <TooltipTrigger asChild>
                                                                <div className="cursor-help text-red-500">
                                                                    <AlertCircle className="h-5 w-5" strokeWidth={2.5} />
                                                                </div>
                                                            </TooltipTrigger>
                                                            <TooltipContent>Failed</TooltipContent>
                                                        </Tooltip>
                                                    )}
                                                    {audioFile.status === 'pending' && (
                                                        <Tooltip>
                                                            <TooltipTrigger asChild>
                                                                <div className="cursor-help text-gray-400">
                                                                    <Clock className="h-5 w-5" strokeWidth={2.5} />
                                                                </div>
                                                            </TooltipTrigger>
                                                            <TooltipContent>Queued</TooltipContent>
                                                        </Tooltip>
                                                    )}
                                                </div>
                                                {audioFile.execution_path && !isPost && audioFile.status !== 'pending' && (
                                                    <Tooltip>
                                                        <TooltipTrigger asChild>
                                                            <span className={cn(
                                                                "cursor-help rounded-full border px-2 py-1 text-[10px]",
                                                                audioFile.status === 'processing' && isCPUPath(audioFile.execution_path)
                                                                    ? "border-amber-500/40 bg-amber-500/10 text-amber-600"
                                                                    : "border-[var(--border-subtle)] bg-[var(--bg-card)] text-[var(--text-secondary)]"
                                                            )}>
                                                                {audioFile.status === 'processing' && isCPUPath(audioFile.execution_path)
                                                                    ? "Slow path · CPU"
                                                                    : EXECUTION_PATH_LABELS[audioFile.execution_path]}
                                                            </span>
                                                        </TooltipTrigger>
                                                        <TooltipContent className="max-w-xs">
                                                            {executionPathTooltip(audioFile.execution_path, audioFile.execution_reason, audioFile.status === 'processing')}
                                                        </TooltipContent>
                                                    </Tooltip>
                                                )}
                                            </div>
                                        </div>

                                        {/* Action Menu */}
                                        {/* ... keeping existing Logic but updating Chat action ... */}
                                        {!isPost && (
                                        <div className="flex items-center gap-2">
                                            <SplitButton
                                                onClick={() => handleCopy(copyTXT, 'Conversation copied to clipboard')}
                                                primaryLabel="Copy conversation"
                                                primaryDisabled={!transcript}
                                                menuLabel="More copy options"
                                                items={[
                                                    { label: 'Copy Recording ID', icon: Hash, onSelect: () => copyText(audioFile.id, 'Recording ID copied') },
                                                    { label: 'Copy Link', icon: Link2, onSelect: () => copyText(window.location.href, 'Link copied') },
                                                    { label: 'Copy as JSON', icon: FileJson, onSelect: () => handleCopy(copyJSON, 'Conversation copied as JSON'), disabled: !transcript },
                                                ]}
                                            >
                                                <Copy className="h-4 w-4" />
                                                <span className="hidden sm:inline">Copy</span>
                                            </SplitButton>

                                            <DropdownMenu>
                                                <DropdownMenuTrigger asChild>
                                                    <Button
                                                        variant="outline"
                                                        size="icon"
                                                        aria-label="More actions"
                                                        title="More actions"
                                                        className="rounded-full border-[var(--border-subtle)] shadow-sm bg-[var(--bg-card)] hover:bg-[var(--bg-main)] transition-all cursor-pointer select-none"
                                                    >
                                                        <MoreVertical className="h-4 w-4 text-[var(--text-secondary)]" />
                                                    </Button>
                                                </DropdownMenuTrigger>
                                                <DropdownMenuContent align="end" className="w-56 glass-card rounded-[var(--radius-card)] shadow-[var(--shadow-float)] border-[var(--border-subtle)] p-1.5">
                                                    {/* ... (Menu Items same as before, update handlers) ... */}
                                                    {/* Only show timeline view toggle if transcript has word-level timestamps */}
                                                    {transcript?.word_segments && transcript.word_segments.length > 0 ? (
                                                        <DropdownMenuItem onClick={() => setTranscriptMode(transcriptMode === 'compact' ? 'expanded' : 'compact')} className="rounded-[8px] cursor-pointer">
                                                            {transcriptMode === 'compact' ? <List className="mr-2 h-4 w-4 opacity-70" /> : <AlignLeft className="mr-2 h-4 w-4 opacity-70" />}
                                                            {transcriptMode === 'compact' ? 'Timeline View' : 'Prose View'}
                                                        </DropdownMenuItem>
                                                    ) : (
                                                        <DropdownMenuItem disabled className="rounded-[8px] opacity-50 cursor-not-allowed">
                                                            <List className="mr-2 h-4 w-4 opacity-70" />
                                                            Timeline View (No timestamps)
                                                        </DropdownMenuItem>
                                                    )}
                                                    <DropdownMenuItem onClick={() => setAutoScrollEnabled(!autoScrollEnabled)} className="rounded-[8px] cursor-pointer">
                                                        <ArrowDownCircle className={cn("mr-2 h-4 w-4 opacity-70", autoScrollEnabled && "text-[var(--brand-solid)]")} />
                                                        Auto Scroll {autoScrollEnabled ? 'On' : 'Off'}
                                                    </DropdownMenuItem>
                                                    <DropdownMenuSeparator className="bg-[var(--border-subtle)] my-1" />
                                                    <DropdownMenuItem onClick={() => setChatOpen(!chatOpen)} className="rounded-[8px] cursor-pointer">
                                                        <MessageCircle className={cn("mr-2 h-4 w-4 opacity-70", chatOpen && "text-[var(--brand-solid)]")} />
                                                        Chat with Audio
                                                    </DropdownMenuItem>
                                                    <DropdownMenuItem onClick={() => setSummaryDialogOpen(true)} className="rounded-[8px] cursor-pointer text-[var(--brand-solid)] focus:text-[var(--brand-solid)] focus:bg-[var(--brand-light)]">
                                                        <Bot className="mr-2 h-4 w-4" /> AI Summary
                                                    </DropdownMenuItem>
                                                    <DropdownMenuSeparator className="bg-[var(--border-subtle)] my-1" />
                                                    <DropdownMenuItem onClick={() => setExecutionDialogOpen(true)} className="rounded-[8px] cursor-pointer">
                                                        <Activity className="mr-2 h-4 w-4 opacity-70" /> Execution Info
                                                    </DropdownMenuItem>
                                                    <DropdownMenuItem onClick={() => setLogsDialogOpen(true)} className="rounded-[8px] cursor-pointer">
                                                        <FileText className="mr-2 h-4 w-4 opacity-70" /> View Logs
                                                    </DropdownMenuItem>
                                                </DropdownMenuContent>
                                            </DropdownMenu>
                                        </div>
                                        )}
                                    </div>
                                </div>

                                    {/* Audio Player */}
                                    {!isPost && (
                                    <div className="glass-card rounded-[var(--radius-card)] border-[var(--border-subtle)] shadow-[var(--shadow-card)] p-4 md:p-6 mb-8 transition-all duration-300 hover:shadow-[var(--shadow-float)] flex items-center gap-3">
                                        <div className="flex-1 min-w-0">
                                            <EmberPlayer
                                                ref={audioPlayerRef}
                                                audioId={audioId}
                                                initialTime={deepLinkTime}
                                                onTimeUpdate={handleTimeUpdate}
                                                onPlayStateChange={setIsPlaying}
                                            />
                                        </div>
                                        {hasSpeakers && (
                                            <Tooltip>
                                                <TooltipTrigger asChild>
                                                    <Button
                                                        variant="outline"
                                                        size="icon"
                                                        onClick={() => setSpeakerRenameOpen(true)}
                                                        aria-label="Rename speakers"
                                                        className="flex-shrink-0 rounded-full border-[var(--border-subtle)] shadow-sm bg-[var(--bg-card)] hover:bg-[var(--bg-main)] transition-all"
                                                    >
                                                        <Users className="h-4 w-4 text-[var(--text-secondary)]" />
                                                    </Button>
                                                </TooltipTrigger>
                                                <TooltipContent>Rename speakers</TooltipContent>
                                            </Tooltip>
                                        )}
                                    </div>
                                    )}
                                </div>

                                {/* Transcript */}
                                {!isPost && (
                                <TranscriptSectionWrapper
                                    audioId={audioId}
                                    currentTime={currentTime}
                                    onSeek={handleSeek}
                                    transcript={transcript}
                                    speakerMappings={speakerMappings}
                                    transcriptMode={transcriptMode}
                                    autoScrollEnabled={autoScrollEnabled}
                                    scrollToTime={deepLinkTime}
                                    speakerRenameOpen={speakerRenameOpen}
                                    setSpeakerRenameOpen={setSpeakerRenameOpen}
                                    isPlaying={isPlaying}
                                />
                                )}
                            </div>
                        </div>
                    </div>
                </main>

                {/* Handlers & Right Pane (Desktop Split) */}
                {chatOpen && !isMobile && (
                    <>
                        {/* Resizer Handle */}
                        <div
                            // 1. Container: Wider hit area (w-3 = 12px) for easy grabbing, transparent bg
                            className="w-1 flex justify-center cursor-col-resize z-30 flex-shrink-0 group relative select-none"
                            onMouseDown={() => setIsResizing(true)}
                        >
                            {/* 2. Visual Line: The actual thin line the user sees */}
                            <div className="w-[1px] h-full bg-[var(--border-subtle)] transition-colors group-hover:bg-[var(--brand-solid)] group-active:bg-[var(--brand-solid)]" />
                        </div>
                        {/* Right Pane */}
                        {/* Right Pane */}
                        <div style={{ width: sidebarWidth }} className="flex-shrink-0 h-full  bg-[var(--bg-card)] z-20">
                            <ChatSidePanel
                                transcriptionId={audioId}
                                isOpen={chatOpen}
                                onClose={() => setChatOpen(false)}
                                isMobile={false}
                            />
                        </div>
                    </>
                )}
            </div>

            {/* Dialogs */}
            <ExecutionInfoDialog
                audioId={audioId}
                isOpen={executionDialogOpen}
                onClose={setExecutionDialogOpen}
            />
            <LogsDialog
                audioId={audioId}
                isOpen={logsDialogOpen}
                onClose={setLogsDialogOpen}
            />
            <SummaryDialog
                audioId={audioId}
                isOpen={summaryDialogOpen}
                onClose={setSummaryDialogOpen}
                llmReady={llmReady ?? null}
            />

            {/* Mobile / Overlay Chat */}
            {chatOpen && isMobile && createPortal(
                <div className="fixed inset-0 z-[50] flex justify-end bg-background/80 backdrop-blur-sm animate-in fade-in duration-200">
                    <div className="w-full h-full bg-[var(--bg-card)] shadow-2xl animate-in slide-in-from-right duration-300">
                        <ChatSidePanel
                            transcriptionId={audioId}
                            isOpen={chatOpen} onClose={() => setChatOpen(false)}
                            isMobile={true}
                        />
                    </div>
                </div>,
                document.body
            )}
        </div>
    );
};

// Thin wrapper kept for prop grouping consistency with the rest of the view.
function TranscriptSectionWrapper({ audioId, currentTime, transcript, isPlaying, ...props }: any) { // eslint-disable-line @typescript-eslint/no-explicit-any
    return (
        <TranscriptSection
            audioId={audioId}
            currentTime={currentTime}
            transcript={transcript}
            isPlaying={isPlaying}
            className="font-transcript"
            {...props}
        />
    );
}
