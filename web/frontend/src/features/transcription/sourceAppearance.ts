import {
    AtSign,
    CircleDot,
    FileAudio,
    Instagram,
    Layers,
    MessageCircle,
    Mic,
    MonitorPlay,
    Music2,
    PhoneCall,
    Smartphone,
    Video,
    type LucideIcon,
} from "lucide-react";

export interface SourceAppearance {
    icon: LucideIcon;
    tintClasses: string;
}

const appearances: Record<string, SourceAppearance> = {
    youtube: { icon: MonitorPlay, tintClasses: "bg-red-50 text-red-600 dark:bg-red-950 dark:text-red-400" },
    instagram: { icon: Instagram, tintClasses: "bg-fuchsia-50 text-fuchsia-600 dark:bg-fuchsia-950 dark:text-fuchsia-400" },
    tiktok: { icon: Music2, tintClasses: "bg-slate-100 text-slate-800 dark:bg-slate-800 dark:text-slate-200" },
    x: { icon: AtSign, tintClasses: "bg-slate-100 text-slate-800 dark:bg-slate-800 dark:text-slate-200" },
    plaud: { icon: Mic, tintClasses: "bg-violet-50 text-violet-600 dark:bg-violet-950 dark:text-violet-400" },
    call: { icon: PhoneCall, tintClasses: "bg-emerald-50 text-emerald-600 dark:bg-emerald-950 dark:text-emerald-400" },
    voice_memo: { icon: Smartphone, tintClasses: "bg-sky-50 text-sky-600 dark:bg-sky-950 dark:text-sky-400" },
    whatsapp: { icon: MessageCircle, tintClasses: "bg-green-50 text-green-600 dark:bg-green-950 dark:text-green-400" },
    omi: { icon: CircleDot, tintClasses: "bg-teal-50 text-teal-600 dark:bg-teal-950 dark:text-teal-400" },
    multitrack: { icon: Layers, tintClasses: "bg-amber-50 text-amber-600 dark:bg-amber-950 dark:text-amber-400" },
    video: { icon: Video, tintClasses: "bg-blue-50 text-blue-600 dark:bg-blue-950 dark:text-blue-400" },
    upload: { icon: FileAudio, tintClasses: "bg-[#FFFAF0] text-[#FF6D20]" },
};

// Unknown kinds fall back to a plain upload.
export function sourceAppearance(kind?: string): SourceAppearance {
    return (kind && appearances[kind]) || appearances.upload;
}

// Name of the site a source link opens, for "Watch on ..." links.
const sourceNames: Record<string, string> = {
    youtube: "YouTube",
    instagram: "Instagram",
    tiktok: "TikTok",
    x: "X",
};

export function sourceLinkLabel(kind?: string, isPost = false): string {
    const name = kind ? sourceNames[kind] : undefined;
    if (!name) return "Open original";
    return isPost ? `View on ${name}` : `Watch on ${name}`;
}
