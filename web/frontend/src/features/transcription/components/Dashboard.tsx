import { useState, useRef, useEffect } from "react";
import { Header } from "@/components/Header";
import { MainLayout } from "@/components/layout/MainLayout";
import { AudioFilesTable } from "./AudioFilesTable";
import { AutoTranscribeNotice } from "./AutoTranscribeNotice";
import { DragDropOverlay } from "@/components/DragDropOverlay";
import { UploadProgressPanel } from "./UploadProgressPanel";
import {
	groupFiles,
	convertToFileWithType,
	prepareMultiTrackFiles,
	hasValidFiles,
	getFileDescription,
	validateMultiTrackFiles
} from "@/utils/fileProcessor";
import { useGlobalUpload } from "@/contexts/GlobalUploadContext";

export function Dashboard() {
	// Get upload functionality from global context
	const {
		handleFileSelect,
		openMultiTrackDialog,
		uploadProgress,
		retryUpload,
		dismissUpload,
		dismissAllUploads,
	} = useGlobalUpload();

	// Drag and drop state (dashboard-specific UI)
	const [isDragging, setIsDragging] = useState(false);
	const [dragCount, setDragCount] = useState(0);
	const [draggedFileGroup, setDraggedFileGroup] = useState<ReturnType<typeof groupFiles> | null>(null);
	const dragCounter = useRef(0);

	const handleTranscribe = () => {
		// Table auto-refreshes when transcription starts via query invalidation
	};

	// Global drag and drop handlers
	useEffect(() => {
		const handleWindowDragEnter = (e: DragEvent) => {
			e.preventDefault();
			e.stopPropagation();
			dragCounter.current++;

			if (e.dataTransfer?.items && e.dataTransfer.items.length > 0) {
				setIsDragging(true);
				setDragCount(dragCounter.current);

				// Preview files being dragged
				const files = Array.from(e.dataTransfer.items)
					.filter(item => item.kind === 'file')
					.map(item => item.getAsFile())
					.filter((file): file is File => file !== null);

				if (files.length > 0) {
					const fileGroup = groupFiles(files);
					setDraggedFileGroup(fileGroup);
				}
			}
		};

		const handleWindowDragLeave = (e: DragEvent) => {
			e.preventDefault();
			e.stopPropagation();
			dragCounter.current--;

			if (dragCounter.current === 0) {
				setIsDragging(false);
				setDragCount(0);
				setDraggedFileGroup(null);
			}
		};

		const handleWindowDragOver = (e: DragEvent) => {
			e.preventDefault();
			e.stopPropagation();
		};

		const handleWindowDrop = async (e: DragEvent) => {
			e.preventDefault();
			e.stopPropagation();

			// Reset drag state
			dragCounter.current = 0;
			setIsDragging(false);
			setDragCount(0);
			setDraggedFileGroup(null);

			if (e.dataTransfer?.files) {
				const files = Array.from(e.dataTransfer.files);
				if (files.length === 0) return;

				const fileGroup = groupFiles(files);

				// Validate files
				if (!hasValidFiles(fileGroup)) {
					console.error('Invalid files dropped');
					return;
				}

				// Handle different file types
				if (fileGroup.type === 'multitrack') {
					const multiTrackFiles = prepareMultiTrackFiles(fileGroup);
					if (multiTrackFiles) {
						// Open the global multi-track dialog
						openMultiTrackDialog();
					}
				} else if (fileGroup.type === 'video') {
					const filesWithType = convertToFileWithType(fileGroup.files, true);
					await handleFileSelect(filesWithType);
				} else {
					await handleFileSelect(fileGroup.files);
				}
			}
		};

		window.addEventListener('dragenter', handleWindowDragEnter);
		window.addEventListener('dragleave', handleWindowDragLeave);
		window.addEventListener('dragover', handleWindowDragOver);
		window.addEventListener('drop', handleWindowDrop);

		return () => {
			window.removeEventListener('dragenter', handleWindowDragEnter);
			window.removeEventListener('dragleave', handleWindowDragLeave);
			window.removeEventListener('dragover', handleWindowDragOver);
			window.removeEventListener('drop', handleWindowDrop);
		};
	}, [handleFileSelect, openMultiTrackDialog]);

	return (
		<MainLayout
			className="min-h-screen bg-[var(--bg-main)]"
			header={<Header />}
		>
			{/* Upload Progress */}
			<UploadProgressPanel
				items={uploadProgress}
				onRetry={retryUpload}
				onDismiss={dismissUpload}
				onDismissAll={dismissAllUploads}
				className="mb-8"
			/>

			<AutoTranscribeNotice />

			<AudioFilesTable
				onTranscribe={handleTranscribe}
			/>


			{/* Drag and Drop Overlay */}
			<DragDropOverlay
				isDragging={isDragging}
				dragCount={dragCount}
				fileType={draggedFileGroup?.type}
				fileDescription={draggedFileGroup ? getFileDescription(draggedFileGroup) : undefined}
				errorMessage={draggedFileGroup && !hasValidFiles(draggedFileGroup)
					? (draggedFileGroup.type === 'multitrack'
						? validateMultiTrackFiles([...draggedFileGroup.files, draggedFileGroup.aupFile!]).error
						: "No supported files found")
					: undefined}
			/>
		</MainLayout>
	);
}
