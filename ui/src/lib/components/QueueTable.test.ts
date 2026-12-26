import { render, screen, fireEvent } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { makeQueueDetail, makeQueueSlot } from '#lib/stores/testing/fixtures.js';
import QueueTable from './QueueTable.svelte';
import {
	getQueueSlots,
	getQueue,
	getError,
	deleteJob,
	getQueueSearch,
	setQueueSearch
} from '#lib/stores/queue.svelte.js';

// Mock the queue store
vi.mock('#lib/stores/queue.svelte.js', () => ({
	getQueueSlots: vi.fn(),
	getQueue: vi.fn(),
	getError: vi.fn(),
	deleteJob: vi.fn(),
	getQueuePage: vi.fn().mockReturnValue(0),
	getQueueLimit: vi.fn().mockReturnValue(10),
	setQueuePage: vi.fn(),
	getQueueSearch: vi.fn().mockReturnValue(''),
	setQueueSearch: vi.fn()
}));

describe('QueueTable', () => {
	const mockSlots = [
		makeQueueSlot({
			nzo_id: '123',
			name: 'Test.NZB',
			filename: 'Test.NZB',
			cat: '*',
			priority: 'Normal',
			status: 'Downloading',
			size: '100 MB',
			sizeleft: '50 MB',
			percentage: '50',
			remaining_bytes: 52428800,
			bytes: 104857600,
			mb: 100,
			mbleft: 50,
			pp: '3',
			script: 'none',
			password: ''
		})
	];

	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(getQueueSlots).mockReturnValue(mockSlots);
		vi.mocked(getQueue).mockReturnValue(makeQueueDetail({ noofslots_total: 1, slots: mockSlots }));
		vi.mocked(getError).mockReturnValue(null);
		vi.mocked(getQueueSearch).mockReturnValue('');
	});

	it('opens delete confirmation dialog when row delete is clicked', async () => {
		render(QueueTable);

		const deleteBtn = screen.getByTitle('Delete');
		await fireEvent.click(deleteBtn);

		// Check if the dialog appears
		expect(screen.getByRole('heading', { name: 'Delete Job' })).toBeInTheDocument();
		expect(screen.getByText(/Are you sure you want to delete/)).toBeInTheDocument();

		// The job name should appear in the dialog description (multiple matches exist because of the row)
		const matches = screen.getAllByText('Test.NZB');
		expect(matches.length).toBeGreaterThan(1);
	});

	it('calls deleteJob with correct parameters from the table dialog', async () => {
		render(QueueTable);

		await fireEvent.click(screen.getByTitle('Delete'));

		const checkbox = screen.getByLabelText('Also delete downloaded files from disk');
		await fireEvent.click(checkbox);

		const confirmBtn = screen.getByRole('button', { name: 'Delete Job' });
		await fireEvent.click(confirmBtn);

		expect(deleteJob).toHaveBeenCalledWith('123', true);
	});

	it('updates search automatically after typing (debounced)', async () => {
		vi.useFakeTimers();
		render(QueueTable);

		const searchInput = screen.getByPlaceholderText('Search queue...');
		await fireEvent.input(searchInput, { target: { value: 'q-test' } });

		expect(setQueueSearch).not.toHaveBeenCalled();

		await vi.advanceTimersByTimeAsync(300);

		expect(setQueueSearch).toHaveBeenCalledWith('q-test');
		vi.useRealTimers();
	});

	it('shows empty state when no slots', () => {
		vi.mocked(getQueueSlots).mockReturnValue([]);
		vi.mocked(getQueue).mockReturnValue(makeQueueDetail({ noofslots_total: 0 }));
		render(QueueTable);

		expect(screen.getByText(/Queue is empty/i)).toBeInTheDocument();
	});

	it('shows error banner when getError returns non-null', () => {
		vi.mocked(getError).mockReturnValue('Connection refused');
		render(QueueTable);

		expect(screen.getByText(/Connection refused/)).toBeInTheDocument();
	});

	it('shows rebuilding banner from queue-level verifying_jobs even when slots are empty', () => {
		const { unmount } = render(QueueTable);
		expect(screen.queryByTestId('verifying-files-banner')).toBeNull();
		unmount();

		vi.mocked(getQueue).mockReturnValue(
			makeQueueDetail({
				noofslots_total: 1,
				verifying_jobs: 1
			})
		);
		const single = render(QueueTable);
		expect(screen.getByTestId('verifying-files-banner')).toHaveTextContent(
			/Checking downloaded files on disk for 1 job…/
		);
		single.unmount();

		vi.mocked(getQueueSlots).mockReturnValue([]);
		vi.mocked(getQueue).mockReturnValue(
			makeQueueDetail({
				noofslots_total: 0,
				verifying_jobs: 2
			})
		);
		render(QueueTable);
		expect(screen.getByTestId('verifying-files-banner')).toHaveTextContent(/2 jobs…/);
		expect(screen.getByText(/Queue is empty/i)).toBeInTheDocument();
	});
});
