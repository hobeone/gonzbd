<script lang="ts">
	import type { HistorySlot } from '#lib/types.js';
	import Modal from '#lib/components/ui/Modal.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { fetchHistoryScriptLog } from '#lib/api.js';
	import { retryHistoryJob } from '#lib/stores/history.svelte.js';
	import { showToast } from '#lib/stores/warnings.svelte.js';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import Loader2 from '@lucide/svelte/icons/loader-2';
	import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
	import ShieldOff from '@lucide/svelte/icons/shield-off';
	import Terminal from '@lucide/svelte/icons/terminal';
	import Trash2 from '@lucide/svelte/icons/trash-2';

	let { slot, onremove }: { slot: HistorySlot; onremove: () => void } = $props();

	let acting = $state(false);
	let showScriptLog = $state(false);
	let scriptLog = $state('');
	let scriptLogLoading = $state(false);
	let scriptLogError = $state('');

	let nzoId = $derived(slot.nzo_id);

	let hasScript = $derived(
		Boolean(slot.script_line) || (Boolean(slot.script) && slot.script.toLowerCase() !== 'none')
	);

	$effect(() => {
		if (!showScriptLog) return;
		const id = nzoId;
		let cancelled = false;
		scriptLog = '';
		scriptLogError = '';
		scriptLogLoading = true;
		fetchHistoryScriptLog(id)
			.then((res) => {
				if (cancelled) return;
				scriptLog = res.script_log;
			})
			.catch((e) => {
				if (cancelled) return;
				scriptLogError = e instanceof Error ? e.message : String(e);
			})
			.finally(() => {
				if (cancelled) return;
				scriptLogLoading = false;
			});
		return () => {
			cancelled = true;
		};
	});

	function statusVariant(): 'default' | 'destructive' | 'outline' {
		if (slot.status === 'Completed') return 'default';
		if (slot.status === 'Failed') return 'destructive';
		return 'outline';
	}

	function completedDate(): string {
		if (!slot.completed) return '--';
		return new Date(slot.completed * 1000).toLocaleString();
	}

	// A failed job the unwanted-extension check blocked (unwanted_ext 1) can be
	// retried with the extensions approved. A plain retry is checked again
	// under the current action.
	let unwantedBlocked = $derived(slot.status === 'Failed' && slot.unwanted_ext === 1);

	async function retry(allowUnwanted = false) {
		acting = true;
		try {
			await retryHistoryJob(slot.nzo_id, allowUnwanted);
		} catch (e) {
			showToast(e instanceof Error ? e.message : String(e));
		} finally {
			acting = false;
		}
	}

	let expanded = $state(false);

	function toggle() {
		expanded = !expanded;
	}

	function formatSpeed(bytes: number, seconds: number): string {
		if (seconds <= 0) return '0 B/s';
		const bps = bytes / seconds;
		if (bps < 1024) return `${Math.round(bps)} B/s`;
		if (bps < 1024 * 1024) return `${(bps / 1024).toFixed(1)} KB/s`;
		return `${(bps / (1024 * 1024)).toFixed(1)} MB/s`;
	}

	function formatDuration(seconds: number): string {
		if (seconds < 60) return `${seconds}s`;
		const mins = Math.floor(seconds / 60);
		const secs = seconds % 60;
		if (mins < 60) return `${mins}m ${secs}s`;
		const hours = Math.floor(mins / 60);
		const remainingMins = mins % 60;
		return `${hours}h ${remainingMins}m`;
	}

	function formatSize(bytes: number): string {
		if (bytes < 1024) return `${bytes} B`;
		if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
		if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
		return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
	}

	function stageLineClass(action: string): string {
		const marker = action.trimStart();
		if (marker.startsWith('Error:')) return 'text-red-600 dark:text-red-400 font-medium';
		if (marker.startsWith('⚠')) return 'text-amber-600 dark:text-amber-400 font-medium';
		if (marker.startsWith('✓')) return 'text-green-600 dark:text-green-400 font-medium';
		if (marker.startsWith('Skipped:')) return 'text-yellow-600 dark:text-yellow-400 font-medium';
		if (marker.startsWith('Running:')) return 'font-mono text-blue-600 dark:text-blue-400';
		if (marker.startsWith('Pipeline')) return 'font-semibold text-foreground';
		if (marker.includes('→')) return 'text-emerald-600 dark:text-emerald-400';
		if (
			marker.startsWith('Files ') ||
			marker.startsWith('Final ') ||
			marker.startsWith('Downloaded ') ||
			marker.startsWith('Servers:') ||
			marker.startsWith('Total:')
		)
			return 'font-medium text-foreground';
		if (action.startsWith('  ') || action.startsWith('-  '))
			return 'font-mono text-gray-600 dark:text-gray-400 pl-2';
		return 'text-muted-foreground';
	}
</script>

<tr
	class="border-b border-border/40 hover:bg-muted/30 text-foreground cursor-pointer transition-colors"
	onclick={toggle}
>
	<td class="px-5 py-3.5 max-w-[200px] sm:max-w-xs md:max-w-sm lg:max-w-md xl:max-w-lg">
		<div class="flex items-center gap-2">
			<ChevronRight
				class="size-4 text-muted-foreground transition-transform duration-200 {expanded
					? 'rotate-90'
					: ''} select-none"
			/>
			<div class="font-semibold truncate text-sm text-foreground" title={slot.name}>
				{slot.name}
			</div>
		</div>
		{#if slot.fail_message}
			<div
				class="ml-6 mt-0.5 text-xs text-destructive truncate font-semibold"
				title={slot.fail_message}
			>
				{slot.fail_message}
			</div>
		{/if}
	</td>
	<td class="px-5 py-3.5 text-xs font-mono font-medium whitespace-nowrap tabular-nums"
		>{slot.size}</td
	>
	<td class="px-5 py-3.5">
		<Badge variant={statusVariant()} class="text-[11px] font-semibold px-2 py-0.5 rounded-full">
			{slot.status}
		</Badge>
	</td>
	<td class="px-5 py-3.5 text-xs font-semibold">{slot.category || '*'}</td>
	<td class="px-5 py-3.5 text-xs font-mono font-medium whitespace-nowrap tabular-nums"
		>{completedDate()}</td
	>
	<td class="px-5 py-3.5">
		<div class="flex gap-1 justify-end">
			{#if slot.script_line !== ''}
				<Button
					variant="ghost"
					size="icon-xs"
					onclick={(e) => {
						e.stopPropagation();
						showScriptLog = true;
					}}
					disabled={acting}
					class="rounded-full text-muted-foreground hover:text-foreground hover:bg-muted transition-colors"
					title="Script Output Log"
					aria-label="Script Output Log"
				>
					<Terminal class="size-3.5" />
				</Button>
			{/if}
			{#if slot.status === 'Failed'}
				<Button
					variant="ghost"
					size="icon-xs"
					onclick={(e) => {
						e.stopPropagation();
						retry();
					}}
					disabled={acting}
					class="rounded-full text-primary hover:bg-primary/10 transition-colors"
					title="Retry"
				>
					<RotateCcw class="size-3.5" />
				</Button>
			{/if}
			{#if unwantedBlocked}
				<Button
					variant="ghost"
					size="icon-xs"
					onclick={(e) => {
						e.stopPropagation();
						retry(true);
					}}
					disabled={acting}
					class="rounded-full text-amber-500 hover:bg-amber-500/10 transition-colors"
					title="Retry anyway: allow the unwanted extensions"
				>
					<ShieldOff class="size-3.5" />
				</Button>
			{/if}
			<Button
				variant="ghost"
				size="icon-xs"
				onclick={(e) => {
					e.stopPropagation();
					onremove();
				}}
				disabled={acting}
				class="rounded-full text-destructive hover:bg-destructive/10 transition-colors"
				title="Delete"
			>
				<Trash2 class="size-3.5" />
			</Button>
		</div>
		<!-- svelte-ignore a11y_no_static_element_interactions a11y_click_events_have_key_events -->
		<div
			onclick={(e: MouseEvent) => e.stopPropagation()}
			onkeydown={(e: KeyboardEvent) => e.stopPropagation()}
		>
			<Modal bind:open={showScriptLog} ariaLabel="Script Output Log" class="w-full max-w-2xl p-6">
				<div class="flex items-start justify-between gap-4">
					<div class="min-w-0">
						<h2 class="text-base font-semibold text-foreground">Script Output Log</h2>
						<p class="mt-0.5 truncate text-xs text-muted-foreground" title={slot.name}>
							{slot.name}
						</p>
					</div>
					<Button
						variant="outline"
						size="sm"
						class="rounded-xl border-border bg-card text-xs font-medium text-foreground hover:bg-muted"
						onclick={() => (showScriptLog = false)}
					>
						Close
					</Button>
				</div>

				{#if scriptLogLoading}
					<div class="mt-4 flex items-center gap-2 text-xs text-muted-foreground">
						<Loader2 class="size-4 animate-spin" />
						<span>Loading script output...</span>
					</div>
				{:else if scriptLogError}
					<div
						class="mt-4 rounded-xl border border-destructive/30 bg-destructive/10 p-3 text-xs font-medium text-destructive"
						role="alert"
					>
						{scriptLogError}
					</div>
				{:else if scriptLog}
					<pre
						class="mt-4 max-h-96 overflow-auto rounded-xl border border-border bg-muted/40 p-3 font-mono text-xs whitespace-pre-wrap break-words text-foreground">{scriptLog}</pre>
				{:else}
					<p class="mt-4 text-xs text-muted-foreground">No script output recorded.</p>
				{/if}
			</Modal>
		</div>
	</td>
</tr>

{#if expanded}
	<tr class="border-b border-border/40 bg-muted/20 text-foreground">
		<td colspan="6" class="px-6 py-4">
			{#if slot.fail_message}
				<div class="mb-4 rounded-2xl border border-destructive/30 bg-destructive/10 px-4 py-3">
					<div class="text-[10px] font-bold uppercase tracking-wider text-destructive">
						Failure Reason
					</div>
					<div class="mt-1 text-xs text-destructive font-semibold">{slot.fail_message}</div>
				</div>
			{/if}
			<div class="grid grid-cols-2 gap-x-8 gap-y-4 text-xs">
				<div class="space-y-3">
					<div>
						<div class="text-[10px] font-bold uppercase tracking-wider text-primary">Source</div>
						<div class="mt-1 font-mono text-xs text-foreground break-all font-medium">
							{slot.nzb_name}
						</div>
					</div>
					<div>
						<div class="text-[10px] font-bold uppercase tracking-wider text-primary">Path</div>
						<div class="mt-1 font-mono text-xs text-foreground break-all font-medium">
							{slot.path}
						</div>
					</div>
					<div>
						<div class="text-[10px] font-bold uppercase tracking-wider text-primary">
							Download Health
						</div>
						<div class="mt-1 flex items-center gap-2">
							{#if slot.completeness > 0}
								<div class="flex h-2 w-24 overflow-hidden rounded-full bg-muted">
									<div
										class="h-full rounded-full transition-all {slot.completeness >= 100
											? 'bg-emerald-500'
											: slot.completeness >= 95
												? 'bg-amber-500'
												: 'bg-red-500'}"
										style="width: {slot.completeness}%"
									></div>
								</div>
								<span
									class="text-xs font-mono font-semibold {slot.completeness >= 100
										? 'text-emerald-500'
										: slot.completeness >= 95
											? 'text-amber-500'
											: 'text-red-500'}"
								>
									{slot.completeness}%
								</span>
							{:else}
								<span class="text-xs text-muted-foreground font-semibold">N/A</span>
							{/if}
						</div>
					</div>
					<div>
						<div class="text-[10px] font-bold uppercase tracking-wider text-primary">
							Repair Summary
						</div>
						<div class="mt-1 text-foreground break-all font-medium">{slot.url_info || 'N/A'}</div>
					</div>
				</div>
				<div class="space-y-3">
					<div>
						<div class="text-[10px] font-bold uppercase tracking-wider text-primary">
							Download Stats
						</div>
						<div class="mt-1 text-foreground font-medium font-mono">
							Downloaded in {formatDuration(slot.download_time)} at {formatSpeed(
								slot.downloaded > 0 ? slot.downloaded : slot.bytes,
								slot.download_time
							)}
						</div>
						{#if slot.downloaded > 0 && slot.downloaded !== slot.bytes}
							<div class="text-xs text-muted-foreground font-semibold font-mono mt-0.5">
								{formatSize(slot.downloaded)} of {formatSize(slot.bytes)} received ({formatSize(
									slot.bytes - slot.downloaded
								)} failed)
							</div>
						{/if}
					</div>
					{#if slot.postproc_time > 0}
						<div>
							<div class="text-[10px] font-bold uppercase tracking-wider text-primary">
								Post-Processing
							</div>
							<div class="mt-1 text-foreground font-medium font-mono">
								Completed in {formatDuration(slot.postproc_time)}
							</div>
						</div>
					{/if}
					<div>
						<div class="text-[10px] font-bold uppercase tracking-wider text-primary">Servers</div>
						<div class="mt-1 text-foreground italic break-all font-medium">
							{slot.meta || 'N/A'}
						</div>
					</div>
					{#if hasScript}
						<div>
							<div class="text-[10px] font-bold uppercase tracking-wider text-primary">Script</div>
							<div class="mt-1 space-y-1.5">
								{#if slot.script && slot.script.toLowerCase() !== 'none'}
									<div class="font-mono text-xs font-medium text-foreground">{slot.script}</div>
								{/if}
								{#if slot.script_line}
									<div class="text-xs text-muted-foreground break-all">{slot.script_line}</div>
								{/if}
								<Button
									variant="outline"
									size="xs"
									class="rounded-lg"
									onclick={() => (showScriptLog = true)}
								>
									View Script Log
								</Button>
							</div>
						</div>
					{/if}
				</div>
			</div>

			{#if slot.stage_log.length > 0}
				<div class="mt-4 border-t border-border/40 pt-4">
					<div class="text-[10px] font-bold uppercase tracking-wider text-primary mb-3">
						Processing Stages
					</div>
					<div class="space-y-2">
						{#each slot.stage_log as stage (stage.name)}
							<div class="rounded-2xl border border-border/40 bg-card p-3.5">
								<div class="text-xs font-bold capitalize text-primary">{stage.name}</div>
								{#if stage.actions.length > 0}
									<div class="mt-2 space-y-0.5">
										{#each stage.actions as action, ai (ai)}
											{#if action === ''}
												<div class="h-1"></div>
											{:else}
												<div class="whitespace-pre-wrap text-xs {stageLineClass(action)}">
													{action}
												</div>
											{/if}
										{/each}
									</div>
								{/if}
							</div>
						{/each}
					</div>
				</div>
			{/if}
		</td>
	</tr>
{/if}
