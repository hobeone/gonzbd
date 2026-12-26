import { render, screen, fireEvent } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import HistoryRow from './HistoryRow.svelte';
import { makeHistorySlot } from '#lib/stores/testing/fixtures.js';
import { fetchHistoryScriptLog } from '#lib/api.js';
import { retryHistoryJob } from '#lib/stores/history.svelte.js';

vi.mock('#lib/api.js', () => ({
	fetchHistoryScriptLog: vi.fn()
}));

vi.mock('#lib/stores/history.svelte.js', () => ({
	retryHistoryJob: vi.fn()
}));

vi.mock('#lib/stores/warnings.svelte.js', () => ({
	showToast: vi.fn()
}));

describe('HistoryRow', () => {
	const baseSlot = makeHistorySlot();

	beforeEach(() => {
		vi.clearAllMocks();
	});

	it('renders job name', () => {
		const { container } = render(HistoryRow, { slot: baseSlot, onremove: vi.fn() });
		// HistoryRow renders inside a <tr>, need a table wrapper for valid HTML
		expect(container.textContent).toContain('Completed.Job');
	});

	it('renders size', () => {
		const { container } = render(HistoryRow, { slot: baseSlot, onremove: vi.fn() });
		expect(container.textContent).toContain('200 MB');
	});

	it('renders category', () => {
		const { container } = render(HistoryRow, { slot: baseSlot, onremove: vi.fn() });
		expect(container.textContent).toContain('TV');
	});

	it('renders status', () => {
		const { container } = render(HistoryRow, { slot: baseSlot, onremove: vi.fn() });
		expect(container.textContent).toContain('Completed');
	});

	it('shows fail_message for failed jobs', () => {
		const failedSlot = { ...baseSlot, status: 'Failed', fail_message: 'Too many articles failed' };
		const { container } = render(HistoryRow, { slot: failedSlot, onremove: vi.fn() });
		expect(container.textContent).toContain('Too many articles failed');
	});

	it('shows retry button for failed jobs', () => {
		const failedSlot = { ...baseSlot, status: 'Failed', fail_message: 'Error' };
		render(HistoryRow, { slot: failedSlot, onremove: vi.fn() });
		expect(screen.getByTitle('Retry')).toBeInTheDocument();
	});

	it('does not show retry button for completed jobs', () => {
		render(HistoryRow, { slot: baseSlot, onremove: vi.fn() });
		expect(screen.queryByTitle('Retry')).not.toBeInTheDocument();
	});

	it('delete button triggers onremove callback', async () => {
		const onremove = vi.fn();
		render(HistoryRow, { slot: baseSlot, onremove });

		const deleteBtn = screen.getByTitle('Delete');
		await fireEvent.click(deleteBtn);

		expect(onremove).toHaveBeenCalled();
	});

	it('retry button calls retryHistoryJob', async () => {
		vi.mocked(retryHistoryJob).mockResolvedValue(undefined);
		const failedSlot = { ...baseSlot, status: 'Failed', fail_message: 'Error' };
		render(HistoryRow, { slot: failedSlot, onremove: vi.fn() });

		const retryBtn = screen.getByTitle('Retry');
		await fireEvent.click(retryBtn);

		expect(retryHistoryJob).toHaveBeenCalledWith('456', false);
	});

	// ── Unwanted extensions ──

	it('offers Retry anyway on a job the unwanted-extension check failed', async () => {
		vi.mocked(retryHistoryJob).mockResolvedValue(undefined);
		const slot = {
			...baseSlot,
			status: 'Failed',
			fail_message: 'Aborted, unwanted extension detected: setup.exe',
			unwanted_ext: 1
		};
		render(HistoryRow, { slot, onremove: vi.fn() });

		await fireEvent.click(screen.getByTitle('Retry anyway: allow the unwanted extensions'));

		expect(retryHistoryJob).toHaveBeenCalledWith('456', true);
	});

	it('plain Retry on a blocked job does not approve it', async () => {
		vi.mocked(retryHistoryJob).mockResolvedValue(undefined);
		const slot = { ...baseSlot, status: 'Failed', fail_message: 'x', unwanted_ext: 1 };
		render(HistoryRow, { slot, onremove: vi.fn() });

		await fireEvent.click(screen.getByTitle('Retry'));

		expect(retryHistoryJob).toHaveBeenCalledWith('456', false);
	});

	it.each([
		['a failed job the check did not block', { status: 'Failed', unwanted_ext: 0 }],
		['a failed job already approved', { status: 'Failed', unwanted_ext: 2 }],
		['a completed job', { status: 'Completed', unwanted_ext: 1 }]
	])('does not offer Retry anyway for %s', (_name, over) => {
		render(HistoryRow, { slot: { ...baseSlot, ...over }, onremove: vi.fn() });
		expect(screen.queryByTitle('Retry anyway: allow the unwanted extensions')).toBeNull();
	});

	// ── Edge cases ──

	it('shows * for empty category', () => {
		const slot = { ...baseSlot, category: '' };
		const { container } = render(HistoryRow, { slot, onremove: vi.fn() });
		expect(container.textContent).toContain('*');
	});

	it('shows -- when completed is 0', () => {
		const slot = { ...baseSlot, completed: 0 };
		const { container } = render(HistoryRow, { slot, onremove: vi.fn() });
		expect(container.textContent).toContain('--');
	});

	// ── Expanded detail view ──

	it('clicking the row expands detail panel', async () => {
		const { container } = render(HistoryRow, { slot: baseSlot, onremove: vi.fn() });
		const row = container.querySelector('tr')!;
		await fireEvent.click(row);

		// Expanded detail should show source info.
		expect(container.textContent).toContain('Source');
		expect(container.textContent).toContain('Completed.NZB');
	});

	it('expanded view shows path', async () => {
		const { container } = render(HistoryRow, { slot: baseSlot, onremove: vi.fn() });
		const row = container.querySelector('tr')!;
		await fireEvent.click(row);
		expect(container.textContent).toContain('/data/completed/job');
	});

	it('expanded view shows download stats', async () => {
		const { container } = render(HistoryRow, { slot: baseSlot, onremove: vi.fn() });
		const row = container.querySelector('tr')!;
		await fireEvent.click(row);
		expect(container.textContent).toContain('Download Stats');
		// 209715200 bytes / 120s = 1.7 MB/s
		expect(container.textContent).toContain('MB/s');
	});

	it('double-clicking the row collapses detail panel', async () => {
		const { container } = render(HistoryRow, { slot: baseSlot, onremove: vi.fn() });
		const row = container.querySelector('tr')!;
		await fireEvent.click(row);
		expect(container.textContent).toContain('Source');

		await fireEvent.click(row);
		expect(container.textContent).not.toContain('Source');
	});

	it('expanded view shows repair summary as N/A when empty', async () => {
		const { container } = render(HistoryRow, { slot: baseSlot, onremove: vi.fn() });
		const row = container.querySelector('tr')!;
		await fireEvent.click(row);
		expect(container.textContent).toContain('Repair Summary');
		expect(container.textContent).toContain('N/A');
	});

	it('expanded view shows download health percentage', async () => {
		const slot = { ...baseSlot, completeness: 98 };
		const { container } = render(HistoryRow, { slot, onremove: vi.fn() });
		const row = container.querySelector('tr')!;
		await fireEvent.click(row);
		expect(container.textContent).toContain('Download Health');
		expect(container.textContent).toContain('98%');
	});

	it('expanded view shows stage log when present', async () => {
		const slot = {
			...baseSlot,
			stage_log: [
				{ name: 'repair', actions: ['Completed in 2.5s', 'All files are correct'] },
				{ name: 'unpack', actions: ['Completed in 5.3s'] }
			]
		};
		const { container } = render(HistoryRow, { slot, onremove: vi.fn() });
		const row = container.querySelector('tr')!;
		await fireEvent.click(row);
		expect(container.textContent).toContain('Processing Stages');
		expect(container.textContent).toContain('repair');
		expect(container.textContent).toContain('unpack');
		expect(container.textContent).toContain('All files are correct');
	});

	it('colors per-file completion markers even when indented', async () => {
		const slot = {
			...baseSlot,
			stage_log: [
				{
					name: 'download',
					actions: [
						'File completion (1 of 3 incomplete):',
						'  ✓ movie.mkv — 100% (1.3 GB)',
						'  ⚠ extra.rar — 66% (6.5 MiB of 9.9 MiB received)',
						'  - extra.par2 — not downloaded',
						// Indented rename: same bug class — the marker (→) must
						// win over the leading-whitespace fallback.
						'  obfuscated.bin → Real.Name.mkv'
					]
				}
			]
		};
		const { container } = render(HistoryRow, { slot, onremove: vi.fn() });
		await fireEvent.click(container.querySelector('tr')!);

		const divs = Array.from(container.querySelectorAll('div'));
		const doneLine = divs.find((d) => d.textContent === '  ✓ movie.mkv — 100% (1.3 GB)');
		const shortLine = divs.find(
			(d) => d.textContent === '  ⚠ extra.rar — 66% (6.5 MiB of 9.9 MiB received)'
		);
		const deferredLine = divs.find((d) => d.textContent === '  - extra.par2 — not downloaded');
		const renameLine = divs.find((d) => d.textContent === '  obfuscated.bin → Real.Name.mkv');

		expect(doneLine?.className).toContain('text-green-600');
		expect(shortLine?.className).toContain('text-amber-600');
		expect(deferredLine?.className).toContain('text-gray-600');
		// Indented arrow line stays emerald instead of falling through to gray.
		expect(renameLine?.className).toContain('text-emerald-600');
	});

	it('expanded view shows post-processing time when > 0', async () => {
		const slot = { ...baseSlot, postproc_time: 45 };
		const { container } = render(HistoryRow, { slot, onremove: vi.fn() });
		const row = container.querySelector('tr')!;
		await fireEvent.click(row);
		expect(container.textContent).toContain('Post-Processing');
		expect(container.textContent).toContain('45s');
	});

	it('expanded view hides post-processing time when 0', async () => {
		const slot = { ...baseSlot, postproc_time: 0 };
		const { container } = render(HistoryRow, { slot, onremove: vi.fn() });
		const row = container.querySelector('tr')!;
		await fireEvent.click(row);
		expect(container.textContent).not.toContain('Post-Processing');
	});

	// ── Script log modal ──

	it('hides Script section and row action when script is none and script_line is empty', async () => {
		const { container } = render(HistoryRow, { slot: baseSlot, onremove: vi.fn() });
		expect(screen.queryByTitle('Script Output Log')).not.toBeInTheDocument();

		await fireEvent.click(container.querySelector('tr')!);
		expect(screen.queryByRole('button', { name: 'View Script Log' })).not.toBeInTheDocument();
	});

	it('expands Script summary and loads script log into modal on View Script Log click', async () => {
		vi.mocked(fetchHistoryScriptLog).mockResolvedValue({
			status: true,
			nzo_id: '456',
			script_log: 'line one\nline two\n'
		});
		const slot = { ...baseSlot, script: 'notify.sh', script_line: 'Ran notify.sh' };
		const { container } = render(HistoryRow, { slot, onremove: vi.fn() });

		await fireEvent.click(container.querySelector('tr')!);
		expect(container.textContent).toContain('notify.sh');
		expect(container.textContent).toContain('Ran notify.sh');

		await fireEvent.click(screen.getByRole('button', { name: 'View Script Log' }));

		expect(fetchHistoryScriptLog).toHaveBeenCalledWith('456');
		expect(await screen.findByText(/line one\s+line two/)).toBeInTheDocument();
	});

	it('shows empty placeholder when script_log is empty', async () => {
		vi.mocked(fetchHistoryScriptLog).mockResolvedValue({
			status: true,
			nzo_id: '456',
			script_log: ''
		});
		const slot = { ...baseSlot, script: 'notify.sh', script_line: 'Ran notify.sh' };
		render(HistoryRow, { slot, onremove: vi.fn() });

		await fireEvent.click(screen.getByTitle('Script Output Log'));

		expect(fetchHistoryScriptLog).toHaveBeenCalledWith('456');
		expect(await screen.findByText('No script output recorded.')).toBeInTheDocument();
		// Clicking the row-action button must not toggle row expansion.
		expect(screen.queryByText('Source')).not.toBeInTheDocument();
	});

	it('renders error alert when fetchHistoryScriptLog fails', async () => {
		vi.mocked(fetchHistoryScriptLog).mockRejectedValue(
			new Error('API 403: insufficient access level')
		);
		const slot = { ...baseSlot, script: 'notify.sh', script_line: 'Exit(1): boom' };
		const { container } = render(HistoryRow, { slot, onremove: vi.fn() });

		await fireEvent.click(container.querySelector('tr')!);
		await fireEvent.click(screen.getByRole('button', { name: 'View Script Log' }));

		const alert = await screen.findByRole('alert');
		expect(alert).toHaveTextContent('API 403: insufficient access level');
	});
});
