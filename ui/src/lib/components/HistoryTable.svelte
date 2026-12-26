<script lang="ts">
	import { untrack } from 'svelte';
	import {
		getHistorySlots,
		getHistory,
		getHistoryError,
		deleteHistoryItem,
		cleanupHistory,
		type CleanupScope,
		getHistoryPage,
		getHistoryLimit,
		setHistoryPage,
		getHistoryFailedOnly,
		setHistoryFailedOnly,
		getHistorySearch,
		setHistorySearch
	} from '#lib/stores/history.svelte.js';
	import Modal from '#lib/components/ui/Modal.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import Search from '@lucide/svelte/icons/search';
	import Loader2 from '@lucide/svelte/icons/loader-2';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import HistoryRow from './HistoryRow.svelte';
	import Pagination from './Pagination.svelte';
	import type { HistorySlot } from '#lib/types.js';
	import { showToast } from '#lib/stores/warnings.svelte.js';

	function slots() {
		return getHistorySlots();
	}

	let deleteTarget = $state<HistorySlot | null>(null);
	let showDeleteConfirm = $state(false);
	let deleteFiles = $state(false);
	let acting = $state(false);

	$effect(() => {
		if (showDeleteConfirm) {
			deleteFiles = false;
		}
	});

	function openDelete(slot: HistorySlot) {
		deleteTarget = slot;
		showDeleteConfirm = true;
	}

	async function remove() {
		if (!deleteTarget) return;
		acting = true;
		try {
			await deleteHistoryItem(deleteTarget.nzo_id, deleteFiles);
			showDeleteConfirm = false;
		} catch (e) {
			showToast(e instanceof Error ? e.message : String(e));
		} finally {
			acting = false;
		}
	}

	type AgePreset = 'any' | '7' | '30' | '90' | 'custom';

	let showCleanupModal = $state(false);
	let cleanupScope = $state<CleanupScope>('all');
	let cleanupAgePreset = $state<AgePreset>('any');
	let cleanupCustomDays = $state('');
	let cleanupDeleteFiles = $state(false);
	let cleanupDeleteFilesUserSet = $state(false);
	let cleaningUp = $state(false);

	let prevCleanupScope = $state<CleanupScope>('all');

	$effect(() => {
		if (showCleanupModal) {
			cleanupScope = 'all';
			prevCleanupScope = 'all';
			cleanupAgePreset = 'any';
			cleanupCustomDays = '';
			cleanupDeleteFiles = false;
			cleanupDeleteFilesUserSet = false;
		}
	});

	$effect(() => {
		if (!showCleanupModal) return;
		if (cleanupScope !== prevCleanupScope) {
			if (!cleanupDeleteFilesUserSet) {
				cleanupDeleteFiles = cleanupScope === 'failed';
			}
			prevCleanupScope = cleanupScope;
		}
	});

	let customAgeParsed = $derived.by(() => {
		if (cleanupAgePreset !== 'custom') {
			return { days: cleanupAgePreset === 'any' ? null : Number(cleanupAgePreset), error: null };
		}
		const raw = cleanupCustomDays.trim();
		if (!raw) {
			return { days: null, error: 'Enter a number of days between 1 and 36500.' };
		}
		if (!/^\d+$/.test(raw)) {
			return { days: null, error: 'Days must be a whole number between 1 and 36500.' };
		}
		const n = Number(raw);
		if (!Number.isInteger(n) || n < 1 || n > 36500) {
			return { days: null, error: 'Days must be between 1 and 36500.' };
		}
		return { days: n, error: null };
	});

	async function runCleanup() {
		if (customAgeParsed.error) return;
		cleaningUp = true;
		try {
			const res = await cleanupHistory(cleanupScope, customAgeParsed.days, cleanupDeleteFiles);
			showCleanupModal = false;
			if (res && typeof res === 'object') {
				const deleted = res.deleted ?? 0;
				const failed = res.failed ?? 0;
				if (failed > 0) {
					showToast(`Deleted ${deleted} item(s), ${failed} failed.`);
				}
			}
		} catch (e) {
			showToast(e instanceof Error ? e.message : String(e));
		} finally {
			cleaningUp = false;
		}
	}

	let localSearch = $state(getHistorySearch());

	$effect(() => {
		// Only trigger when localSearch changes
		const current = localSearch;

		const timeout = setTimeout(() => {
			untrack(() => {
				if (current !== getHistorySearch()) {
					setHistorySearch(current);
				}
			});
		}, 300);
		return () => clearTimeout(timeout);
	});
</script>

<div class="mb-4 flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
	<div class="relative w-full max-w-sm">
		<Search class="absolute left-3 top-1/2 -translate-y-1/2 size-4 text-muted-foreground" />
		<Input
			type="search"
			placeholder="Search history..."
			class="pl-9 h-9 text-xs rounded-full border-border bg-card focus-visible:ring-primary"
			bind:value={localSearch}
		/>
	</div>

	<div class="flex items-center gap-4">
		<label
			class="flex cursor-pointer items-center gap-2.5 text-xs text-foreground font-medium select-none"
		>
			<input
				type="checkbox"
				checked={getHistoryFailedOnly()}
				onchange={(e) => setHistoryFailedOnly(e.currentTarget.checked)}
				class="size-4 rounded border-border text-primary focus:ring-primary cursor-pointer accent-primary"
			/>
			<span>Failed only</span>
		</label>
		<Button
			variant="outline"
			size="sm"
			class="h-8 rounded-xl border-border bg-card text-xs font-medium text-foreground hover:bg-muted"
			onclick={() => (showCleanupModal = true)}
		>
			<Trash2 class="mr-1.5 size-3.5" />
			Clean Up
		</Button>
	</div>
</div>

{#if getHistoryError()}
	<div
		class="rounded-2xl border border-destructive/30 bg-destructive/10 p-4 text-xs font-semibold text-destructive"
	>
		API error: {getHistoryError()}
	</div>
{:else if slots().length === 0}
	<div
		class="flex h-12 items-center justify-center rounded-2xl border border-border/60 bg-card/60 px-4 text-xs font-medium text-muted-foreground"
	>
		{#if getHistory() === null}
			<div class="flex items-center gap-2">
				<Loader2 class="size-4 animate-spin text-muted-foreground" />
				<span>Loading download history...</span>
			</div>
		{:else}
			<span>History is empty</span>
		{/if}
	</div>
{:else}
	<div class="overflow-x-auto rounded-2xl border border-border/60 bg-card shadow-sm">
		<table class="w-full text-left">
			<thead
				class="border-b border-border/40 bg-muted/30 text-[11px] font-bold uppercase tracking-wider text-muted-foreground"
			>
				<tr>
					<th class="px-5 py-3.5">Name</th>
					<th class="px-5 py-3.5">Size</th>
					<th class="px-5 py-3.5">Status</th>
					<th class="px-5 py-3.5">Category</th>
					<th class="px-5 py-3.5">Completed</th>
					<th class="px-5 py-3.5 text-right">Actions</th>
				</tr>
			</thead>
			<tbody class="divide-y divide-border/30">
				{#each slots() as slot (slot.nzo_id)}
					<HistoryRow {slot} onremove={() => openDelete(slot)} />
				{/each}
			</tbody>
		</table>
	</div>

	<Pagination
		total={getHistory()?.noofslots ?? 0}
		limit={getHistoryLimit()}
		page={getHistoryPage()}
		onPageChange={setHistoryPage}
	/>
{/if}

<Modal
	bind:open={showDeleteConfirm}
	ariaLabel="Confirm Delete History Item"
	class="w-full max-w-sm p-6"
>
	<h2 class="text-base font-semibold text-foreground">Delete History Item</h2>
	<p class="mt-2 text-xs text-muted-foreground">
		Are you sure you want to delete <span class="font-medium text-foreground"
			>{deleteTarget?.name}</span
		> from history?
	</p>
	<div class="mt-4 flex items-center gap-2">
		<input
			type="checkbox"
			id="delete-files-history"
			bind:checked={deleteFiles}
			class="size-4 rounded border-border text-primary focus:ring-primary"
		/>
		<label for="delete-files-history" class="text-xs font-medium text-foreground cursor-pointer">
			Also delete downloaded files from disk
		</label>
	</div>
	<div class="mt-5 flex justify-end gap-2">
		<Button
			variant="outline"
			size="sm"
			class="rounded-xl border-border bg-card text-xs font-medium text-foreground hover:bg-muted"
			onclick={() => (showDeleteConfirm = false)}
		>
			Cancel
		</Button>
		<Button
			variant="destructive"
			size="sm"
			class="rounded-xl text-xs font-medium bg-red-600 hover:bg-red-700 text-white dark:bg-red-600 dark:hover:bg-red-700"
			onclick={remove}
			disabled={acting}
		>
			{acting ? 'Deleting...' : 'Delete Item'}
		</Button>
	</div>
</Modal>

<Modal bind:open={showCleanupModal} ariaLabel="Clean Up History" class="w-full max-w-md p-6">
	<h2 class="text-base font-semibold text-foreground">Clean Up History</h2>
	<p class="mt-1 text-xs text-muted-foreground">
		Remove history entries matching the selected scope and age.
	</p>

	<fieldset class="mt-4 space-y-2">
		<legend class="text-xs font-semibold text-muted-foreground">Scope</legend>
		<div class="grid grid-cols-3 gap-2">
			{#each [{ value: 'all', label: 'All entries' }, { value: 'completed', label: 'Completed only' }, { value: 'failed', label: 'Failed only' }] as opt (opt.value)}
				<label
					class="flex cursor-pointer items-center gap-2 rounded-lg border border-border px-2.5 py-2 text-xs font-medium text-foreground hover:bg-muted/40"
				>
					<input
						type="radio"
						name="cleanup-scope"
						value={opt.value}
						checked={cleanupScope === opt.value}
						onchange={() => (cleanupScope = opt.value as CleanupScope)}
						class="size-3.5 text-primary focus:ring-primary accent-primary"
					/>
					<span>{opt.label}</span>
				</label>
			{/each}
		</div>
	</fieldset>

	<div class="mt-4 space-y-1.5">
		<label for="cleanup-age" class="text-xs font-semibold text-muted-foreground">Age</label>
		<select
			id="cleanup-age"
			value={cleanupAgePreset}
			onchange={(e) => {
				cleanupAgePreset = e.currentTarget.value as AgePreset;
			}}
			class="flex h-9 w-full rounded-lg border border-input bg-transparent px-3 py-1 text-xs shadow-sm transition-colors focus:border-primary focus:outline-none focus:ring-1 focus:ring-primary"
		>
			<option value="any">Any age</option>
			<option value="7">Older than 7 days</option>
			<option value="30">Older than 30 days</option>
			<option value="90">Older than 90 days</option>
			<option value="custom">Custom</option>
		</select>
	</div>

	{#if cleanupAgePreset === 'custom'}
		<div class="mt-3 space-y-1.5">
			<label for="cleanup-custom-days" class="text-xs font-semibold text-muted-foreground">
				Older than (days)
			</label>
			<Input
				id="cleanup-custom-days"
				type="text"
				inputmode="numeric"
				placeholder="1–36500"
				value={cleanupCustomDays}
				oninput={(e) => {
					cleanupCustomDays = e.currentTarget.value;
				}}
				class="h-9 text-xs"
			/>
			{#if customAgeParsed.error}
				<p class="text-xs font-medium text-destructive" role="alert">
					{customAgeParsed.error}
				</p>
			{/if}
		</div>
	{/if}

	<div class="mt-4 flex items-center gap-2">
		<input
			type="checkbox"
			id="cleanup-delete-files"
			bind:checked={cleanupDeleteFiles}
			onchange={() => {
				cleanupDeleteFilesUserSet = true;
			}}
			class="size-4 rounded border-border text-primary focus:ring-primary"
		/>
		<label for="cleanup-delete-files" class="text-xs font-medium text-foreground cursor-pointer">
			Also delete downloaded files from disk
		</label>
	</div>

	<div class="mt-5 flex justify-end gap-2">
		<Button
			variant="outline"
			size="sm"
			class="rounded-xl border-border bg-card text-xs font-medium text-foreground hover:bg-muted"
			onclick={() => (showCleanupModal = false)}
		>
			Cancel
		</Button>
		<Button
			variant="destructive"
			size="sm"
			class="rounded-xl text-xs font-medium bg-red-600 hover:bg-red-700 text-white dark:bg-red-600 dark:hover:bg-red-700"
			onclick={runCleanup}
			disabled={cleaningUp || Boolean(customAgeParsed.error)}
		>
			{cleaningUp ? 'Cleaning up...' : 'Clean Up'}
		</Button>
	</div>
</Modal>
