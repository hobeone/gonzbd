import { render, screen, fireEvent, within } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { makeHistoryDetail, makeHistorySlot } from '#lib/stores/testing/fixtures.js';
import HistoryTable from './HistoryTable.svelte';
import {
	getHistorySlots,
	getHistory,
	getHistoryError,
	deleteHistoryItem,
	cleanupHistory,
	getHistoryFailedOnly,
	setHistoryFailedOnly,
	getHistorySearch,
	setHistorySearch
} from '#lib/stores/history.svelte.js';

// Mock the history store
vi.mock('#lib/stores/history.svelte.js', () => ({
	getHistorySlots: vi.fn(),
	getHistory: vi.fn(),
	getHistoryError: vi.fn(),
	deleteHistoryItem: vi.fn(),
	cleanupHistory: vi.fn(),
	getHistoryPage: vi.fn().mockReturnValue(0),
	getHistoryLimit: vi.fn().mockReturnValue(10),
	setHistoryPage: vi.fn(),
	getHistoryFailedOnly: vi.fn().mockReturnValue(false),
	setHistoryFailedOnly: vi.fn(),
	getHistorySearch: vi.fn().mockReturnValue(''),
	setHistorySearch: vi.fn()
}));

describe('HistoryTable', () => {
	const mockSlots = [
		makeHistorySlot({
			nzo_id: '456',
			name: 'Failed.Job',
			nzb_name: 'Failed.NZB',
			category: '*',
			status: 'Failed',
			size: '200 MB',
			completed: 1700000000,
			download_time: 100,
			bytes: 204800000,
			path: '/tmp/failed',
			fail_message: 'Too many articles failed'
		})
	];

	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(getHistorySlots).mockReturnValue(mockSlots);
		vi.mocked(getHistory).mockReturnValue(makeHistoryDetail({ noofslots: 1, slots: mockSlots }));
		vi.mocked(getHistoryError).mockReturnValue(null);
		vi.mocked(getHistorySearch).mockReturnValue('');
		vi.mocked(getHistoryFailedOnly).mockReturnValue(false);
	});

	it('opens delete confirmation dialog when history row delete is clicked', async () => {
		render(HistoryTable);

		const deleteBtn = screen.getByTitle('Delete');
		await fireEvent.click(deleteBtn);

		// Check if the dialog appears
		expect(screen.getByRole('heading', { name: 'Delete History Item' })).toBeInTheDocument();
		expect(screen.getByText(/Are you sure you want to delete/)).toBeInTheDocument();

		// The job name should appear in the dialog description
		const matches = screen.getAllByText('Failed.Job');
		expect(matches.length).toBeGreaterThan(1);
	});

	it('calls deleteHistoryItem with deleteFiles=true when checkbox is checked', async () => {
		render(HistoryTable);

		await fireEvent.click(screen.getByTitle('Delete'));

		const checkbox = screen.getByLabelText('Also delete downloaded files from disk');
		await fireEvent.click(checkbox);

		const confirmBtn = screen.getByRole('button', { name: 'Delete Item' });
		await fireEvent.click(confirmBtn);

		expect(deleteHistoryItem).toHaveBeenCalledWith('456', true);
	});

	it('calls deleteHistoryItem with deleteFiles=false when NOT checked', async () => {
		render(HistoryTable);

		await fireEvent.click(screen.getByTitle('Delete'));

		const confirmBtn = screen.getByRole('button', { name: 'Delete Item' });
		await fireEvent.click(confirmBtn);

		expect(deleteHistoryItem).toHaveBeenCalledWith('456', false);
	});

	it('updates search automatically after typing (debounced)', async () => {
		vi.useFakeTimers();
		render(HistoryTable);

		const searchInput = screen.getByPlaceholderText('Search history...');

		// Type 't'
		await fireEvent.input(searchInput, { target: { value: 't' } });
		expect(setHistorySearch).not.toHaveBeenCalled();

		// Type 'te'
		await fireEvent.input(searchInput, { target: { value: 'te' } });

		// Advance time partially (150ms)
		await vi.advanceTimersByTimeAsync(150);
		expect(setHistorySearch).not.toHaveBeenCalled();

		// Type 'test'
		await fireEvent.input(searchInput, { target: { value: 'test' } });

		// Advance time fully (300ms)
		await vi.advanceTimersByTimeAsync(300);

		expect(setHistorySearch).toHaveBeenCalledWith('test');
		expect(setHistorySearch).toHaveBeenCalledTimes(1);

		vi.useRealTimers();
	});

	it('updates failed-only toggle when clicked', async () => {
		render(HistoryTable);

		const checkbox = screen.getByLabelText('Failed only');
		await fireEvent.click(checkbox);

		expect(setHistoryFailedOnly).toHaveBeenCalledWith(true);
	});

	it('shows empty state when no history', () => {
		vi.mocked(getHistorySlots).mockReturnValue([]);
		vi.mocked(getHistory).mockReturnValue(makeHistoryDetail({ noofslots: 0 }));
		render(HistoryTable);

		expect(screen.getByText(/History is empty/i)).toBeInTheDocument();
	});

	it('shows error banner when getHistoryError returns non-null', () => {
		vi.mocked(getHistoryError).mockReturnValue('Database locked');
		render(HistoryTable);

		expect(screen.getByText(/Database locked/)).toBeInTheDocument();
	});

	it('opens cleanup popup and submits scope, preset age, and deleteFiles', async () => {
		vi.mocked(cleanupHistory).mockResolvedValue({ deleted: 0, failed: 0 });
		render(HistoryTable);

		await fireEvent.click(screen.getByRole('button', { name: 'Clean Up' }));

		const dialog = screen.getByRole('dialog', { name: 'Clean Up History' });
		expect(within(dialog).getByRole('heading', { name: 'Clean Up History' })).toBeInTheDocument();

		await fireEvent.click(within(dialog).getByRole('radio', { name: 'Failed only' }));
		await fireEvent.change(within(dialog).getByLabelText('Age'), { target: { value: '30' } });
		expect(within(dialog).getByLabelText('Also delete downloaded files from disk')).toBeChecked();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Clean Up' }));

		expect(cleanupHistory).toHaveBeenCalledWith('failed', 30, true);
	});

	it('unticks deleteFiles when switching from Failed only back to All entries', async () => {
		vi.mocked(cleanupHistory).mockResolvedValue({ deleted: 0, failed: 0 });
		render(HistoryTable);

		await fireEvent.click(screen.getByRole('button', { name: 'Clean Up' }));
		const dialog = screen.getByRole('dialog', { name: 'Clean Up History' });
		const checkbox = within(dialog).getByLabelText('Also delete downloaded files from disk');

		expect(checkbox).not.toBeChecked();
		await fireEvent.click(within(dialog).getByRole('radio', { name: 'Failed only' }));
		expect(checkbox).toBeChecked();
		await fireEvent.click(within(dialog).getByRole('radio', { name: 'All entries' }));
		expect(checkbox).not.toBeChecked();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Clean Up' }));

		expect(cleanupHistory).toHaveBeenCalledWith('all', null, false);
	});

	it('validates custom age input and prevents submission on invalid values', async () => {
		vi.mocked(cleanupHistory).mockResolvedValue({ deleted: 0, failed: 0 });
		render(HistoryTable);

		await fireEvent.click(screen.getByRole('button', { name: 'Clean Up' }));

		const dialog = screen.getByRole('dialog', { name: 'Clean Up History' });
		await fireEvent.change(within(dialog).getByLabelText('Age'), { target: { value: 'custom' } });

		const confirmBtn = within(dialog).getByRole('button', { name: 'Clean Up' });
		expect(confirmBtn).toBeDisabled();
		expect(within(dialog).getByRole('alert')).toBeInTheDocument();

		const customInput = within(dialog).getByLabelText('Older than (days)');
		for (const bad of ['0', '36501', '1.5', 'abc']) {
			await fireEvent.input(customInput, { target: { value: bad } });
			expect(confirmBtn).toBeDisabled();
			expect(within(dialog).getByRole('alert')).toBeInTheDocument();
		}

		await fireEvent.input(customInput, { target: { value: '14' } });
		expect(confirmBtn).not.toBeDisabled();
		expect(within(dialog).queryByRole('alert')).toBeNull();

		await fireEvent.click(within(dialog).getByRole('radio', { name: 'Completed only' }));
		await fireEvent.click(confirmBtn);

		expect(cleanupHistory).toHaveBeenCalledWith('completed', 14, false);
	});

	it('resets cleanup modal state on reopen and supports Any age', async () => {
		vi.mocked(cleanupHistory).mockResolvedValue({ deleted: 0, failed: 0 });
		render(HistoryTable);

		await fireEvent.click(screen.getByRole('button', { name: 'Clean Up' }));
		let dialog = screen.getByRole('dialog', { name: 'Clean Up History' });
		await fireEvent.click(within(dialog).getByRole('radio', { name: 'Failed only' }));
		await fireEvent.change(within(dialog).getByLabelText('Age'), { target: { value: '90' } });
		await fireEvent.click(within(dialog).getByLabelText('Also delete downloaded files from disk'));
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));

		await fireEvent.click(screen.getByRole('button', { name: 'Clean Up' }));
		dialog = screen.getByRole('dialog', { name: 'Clean Up History' });
		expect(within(dialog).getByRole('radio', { name: 'All entries' })).toBeChecked();
		expect(within(dialog).getByLabelText<HTMLSelectElement>('Age').value).toBe('any');
		expect(
			within(dialog).getByLabelText<HTMLInputElement>('Also delete downloaded files from disk')
				.checked
		).toBe(false);

		await fireEvent.click(within(dialog).getByRole('button', { name: 'Clean Up' }));
		expect(cleanupHistory).toHaveBeenCalledWith('all', null, false);
	});
});
