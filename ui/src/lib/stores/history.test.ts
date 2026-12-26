import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

// Mock dependencies before importing the store.
vi.mock('#lib/api.js', () => ({
	fetchHistory: vi.fn(),
	postAction: vi.fn()
}));

vi.mock('./websocket.svelte', async () => {
	const { createWSMock } = await import('./testing/wsMock.js');
	return createWSMock();
});

vi.mock('./queue.svelte', () => ({
	refreshQueue: vi.fn()
}));

// Mock ConnectionStore — history store reports success/failure to it.
vi.mock('./connection.svelte', async () => {
	const { createConnectionMock } = await import('./testing/wsMock.js');
	return createConnectionMock();
});

import {
	capturedWSHandlers,
	capturedWSHandler,
	triggerReconnected,
	resetWSMock
} from './testing/wsMock.js';
import {
	getHistory,
	getHistorySlots,
	getHistoryPage,
	getHistoryLimit,
	setHistoryPage,
	setHistoryLimit,
	getHistoryFailedOnly,
	setHistoryFailedOnly,
	getHistorySearch,
	setHistorySearch,
	getHistoryError,
	startHistoryPolling,
	stopHistoryPolling,
	retryHistoryJob,
	deleteHistoryItem,
	cleanupHistory,
	purgeHistory
} from './history.svelte';
import { fetchHistory, postAction } from '#lib/api.js';
import { makeHistoryResponse, makeHistorySlot } from './testing/fixtures.js';
import { refreshQueue } from './queue.svelte';

const mockSlots = [
	makeHistorySlot({ nzo_id: 'nzo_1', name: 'Job1', status: 'Completed', category: 'TV' }),
	makeHistorySlot({ nzo_id: 'nzo_2', name: 'Job2', status: 'Failed', category: 'Movies' })
];

function mockHistoryOk(slots = mockSlots, total = 2) {
	vi.mocked(fetchHistory).mockResolvedValue(
		makeHistoryResponse({
			history: {
				slots,
				noofslots: total,
				total_size: '1 GB'
			}
		})
	);
}

describe('History Store', () => {
	beforeEach(async () => {
		vi.useFakeTimers();
		vi.clearAllMocks();
		resetWSMock();
		stopHistoryPolling();
		// Reset singleton state — setters call poll(), so provide a mock response.
		vi.mocked(fetchHistory).mockResolvedValue(
			makeHistoryResponse({ history: { slots: [], noofslots: 0 } })
		);
		setHistoryPage(0);
		setHistoryLimit(10);
		setHistoryFailedOnly(false);
		setHistorySearch('');
		await vi.advanceTimersByTimeAsync(0);
		vi.clearAllMocks();
	});

	afterEach(() => {
		stopHistoryPolling();
		vi.useRealTimers();
	});

	// ── Default state ──

	it('has empty slots after reset', () => {
		expect(getHistorySlots()).toEqual([]);
	});

	it('returns empty slots when history is null', () => {
		expect(getHistorySlots()).toEqual([]);
	});

	it('defaults to page 0, limit 10', () => {
		expect(getHistoryPage()).toBe(0);
		expect(getHistoryLimit()).toBe(10);
	});

	it('defaults failedOnly to false', () => {
		expect(getHistoryFailedOnly()).toBe(false);
	});

	it('defaults search to empty string', () => {
		expect(getHistorySearch()).toBe('');
	});

	// ── Polling ──

	it('startHistoryPolling calls fetchHistory', async () => {
		mockHistoryOk();
		startHistoryPolling();
		await vi.advanceTimersByTimeAsync(0);

		expect(fetchHistory).toHaveBeenCalledTimes(1);
	});

	it('poll stores the returned history', async () => {
		mockHistoryOk();
		startHistoryPolling();
		await vi.advanceTimersByTimeAsync(0);

		expect(getHistory()).not.toBeNull();
		expect(getHistorySlots()).toHaveLength(2);
	});

	it('poll captures error', async () => {
		vi.mocked(fetchHistory).mockRejectedValue(new Error('network down'));
		startHistoryPolling();
		await vi.advanceTimersByTimeAsync(0);

		expect(getHistoryError()).toBe('network down');
	});

	it('poll clears error on success after failure', async () => {
		// First: error.
		vi.mocked(fetchHistory).mockRejectedValue(new Error('fail'));
		startHistoryPolling();
		await vi.advanceTimersByTimeAsync(0);
		expect(getHistoryError()).toBe('fail');

		// Explicitly re-poll (no fallback timer anymore).
		mockHistoryOk();
		setHistoryPage(0); // triggers poll
		await vi.advanceTimersByTimeAsync(0);

		expect(getHistoryError()).toBeNull();
	});

	// ── Pagination ──

	it('setHistoryPage triggers poll with offset', async () => {
		mockHistoryOk();
		startHistoryPolling();
		await vi.advanceTimersByTimeAsync(0);
		vi.clearAllMocks();

		mockHistoryOk();
		setHistoryPage(2);
		await vi.advanceTimersByTimeAsync(0);

		expect(fetchHistory).toHaveBeenCalledWith(20, 10, expect.any(Object));
		expect(getHistoryPage()).toBe(2);
	});

	it('setHistoryLimit resets page to 0', () => {
		setHistoryPage(3);
		mockHistoryOk();
		setHistoryLimit(25);

		expect(getHistoryPage()).toBe(0);
		expect(getHistoryLimit()).toBe(25);
	});

	// ── Filtering ──

	it('setHistoryFailedOnly resets page and includes status param', async () => {
		mockHistoryOk();
		startHistoryPolling();
		await vi.advanceTimersByTimeAsync(0);
		vi.clearAllMocks();

		mockHistoryOk();
		setHistoryFailedOnly(true);
		await vi.advanceTimersByTimeAsync(0);

		expect(getHistoryFailedOnly()).toBe(true);
		expect(getHistoryPage()).toBe(0);
		expect(fetchHistory).toHaveBeenCalledWith(0, 10, expect.objectContaining({ status: 'Failed' }));
	});

	it('setHistorySearch resets page and includes search param', async () => {
		mockHistoryOk();
		startHistoryPolling();
		await vi.advanceTimersByTimeAsync(0);
		vi.clearAllMocks();

		mockHistoryOk();
		setHistorySearch('my show');
		await vi.advanceTimersByTimeAsync(0);

		expect(getHistorySearch()).toBe('my show');
		expect(getHistoryPage()).toBe(0);
		expect(fetchHistory).toHaveBeenCalledWith(
			0,
			10,
			expect.objectContaining({ search: 'my show' })
		);
	});

	// ── Job actions ──

	it('deleteHistoryItem sends correct params', async () => {
		vi.mocked(postAction).mockResolvedValue({ status: true });
		mockHistoryOk();

		await deleteHistoryItem('nzo_1');

		expect(postAction).toHaveBeenCalledWith('history', { name: 'delete', value: 'nzo_1' });
		expect(refreshQueue).toHaveBeenCalled();
	});

	it('deleteHistoryItem with deleteFiles includes flag', async () => {
		vi.mocked(postAction).mockResolvedValue({ status: true });
		mockHistoryOk();

		await deleteHistoryItem('nzo_1', true);

		expect(postAction).toHaveBeenCalledWith('history', {
			name: 'delete',
			value: 'nzo_1',
			delete_files: '1'
		});
	});

	it('purgeHistory sends delete all', async () => {
		vi.mocked(postAction).mockResolvedValue({ status: true });
		mockHistoryOk();

		await purgeHistory(false);

		expect(postAction).toHaveBeenCalledWith('history', {
			name: 'delete',
			value: 'all',
			delete_files: '0'
		});
		expect(refreshQueue).toHaveBeenCalled();
	});

	it('purgeHistory with deleteFiles sends flag', async () => {
		vi.mocked(postAction).mockResolvedValue({ status: true });
		mockHistoryOk();

		await purgeHistory(true);

		expect(postAction).toHaveBeenCalledWith('history', {
			name: 'delete',
			value: 'all',
			delete_files: '1'
		});
	});

	it('cleanupHistory sends scope, older_than_days, and delete_files', async () => {
		vi.mocked(postAction).mockResolvedValue({ status: true });
		mockHistoryOk();

		await cleanupHistory('failed', 30, true);

		expect(postAction).toHaveBeenCalledWith('history', {
			name: 'delete',
			value: 'failed',
			delete_files: '1',
			older_than_days: '30'
		});
		expect(refreshQueue).toHaveBeenCalled();
	});

	it('cleanupHistory omits older_than_days when null', async () => {
		vi.mocked(postAction).mockResolvedValue({ status: true });
		mockHistoryOk();

		await cleanupHistory('completed', null, false);

		expect(postAction).toHaveBeenCalledWith('history', {
			name: 'delete',
			value: 'completed',
			delete_files: '0'
		});
		expect(refreshQueue).toHaveBeenCalled();
	});

	it('cleanupHistory resets page to 0 before polling', async () => {
		setHistoryPage(2);
		vi.mocked(postAction).mockResolvedValue({ status: true });
		mockHistoryOk();

		await cleanupHistory('all', 30, false);

		expect(getHistoryPage()).toBe(0);
	});

	it('retryHistoryJob sends retry action', async () => {
		vi.mocked(postAction).mockResolvedValue({ status: true });
		mockHistoryOk();

		await retryHistoryJob('nzo_2');

		expect(postAction).toHaveBeenCalledWith('history', { name: 'retry', value: 'nzo_2' });
	});

	it('retryHistoryJob with allowUnwanted approves the unwanted extensions', async () => {
		vi.mocked(postAction).mockResolvedValue({ status: true });
		mockHistoryOk();

		await retryHistoryJob('nzo_2', true);

		expect(postAction).toHaveBeenCalledWith('history', {
			name: 'retry',
			value: 'nzo_2',
			allow_unwanted: '1'
		});
	});

	// ── Lifecycle ──

	it('stopHistoryPolling prevents further polls (WS and reconnect)', async () => {
		mockHistoryOk();
		startHistoryPolling();
		await vi.advanceTimersByTimeAsync(0);
		expect(fetchHistory).toHaveBeenCalledTimes(1);
		vi.clearAllMocks();

		stopHistoryPolling();

		capturedWSHandler({ event: 'job_finalized', nzo_id: 'nzo_1' });
		triggerReconnected();
		await vi.advanceTimersByTimeAsync(0);

		expect(fetchHistory).not.toHaveBeenCalled();
	});

	it('calling startHistoryPolling twice does not double-subscribe', async () => {
		mockHistoryOk();
		startHistoryPolling();
		startHistoryPolling(); // Should be no-op.
		await vi.advanceTimersByTimeAsync(0);

		// Only 1 poll and 1 subscriber from the first start.
		expect(fetchHistory).toHaveBeenCalledTimes(1);
		expect(capturedWSHandlers.size).toBe(1);
	});

	// ── job_finalized event ──

	it('job_finalized triggers a refetch (queue→history transition)', async () => {
		mockHistoryOk();
		startHistoryPolling();
		await vi.advanceTimersByTimeAsync(0);
		vi.clearAllMocks();
		mockHistoryOk();

		expect(capturedWSHandlers.size).toBe(1);
		capturedWSHandler({ event: 'job_finalized', nzo_id: 'nzo_1' });
		await vi.advanceTimersByTimeAsync(0);

		expect(fetchHistory).toHaveBeenCalledTimes(1);
	});

	it('history_updated still triggers a refetch (in-history mutations)', async () => {
		mockHistoryOk();
		startHistoryPolling();
		await vi.advanceTimersByTimeAsync(0);
		vi.clearAllMocks();
		mockHistoryOk();

		capturedWSHandler({ event: 'history_updated' });
		await vi.advanceTimersByTimeAsync(0);

		expect(fetchHistory).toHaveBeenCalledTimes(1);
	});
});
