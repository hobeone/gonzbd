import { render, screen } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { makeQueueSlot } from '#lib/stores/testing/fixtures.js';
import StatusBar from './StatusBar.svelte';
import {
	getSpeedBytesPerSec,
	getSpeedHistory,
	getTotalRemainingBytes,
	getSpeedLimitBytesPerSec,
	getBandwidthMaxBytesPerSec,
	getBandwidthPerc,
	setBandwidthPerc,
	getQueueSlots,
	isPaused
} from '#lib/stores/queue.svelte.js';
import { formatSpeed, formatSize } from '#lib/utils.js';

vi.mock('#lib/stores/queue.svelte.js', () => ({
	getSpeedBytesPerSec: vi.fn(),
	getSpeedHistory: vi.fn(),
	getTotalRemainingBytes: vi.fn(),
	getSpeedLimitBytesPerSec: vi.fn(),
	getBandwidthMaxBytesPerSec: vi.fn(),
	getBandwidthPerc: vi.fn(),
	setBandwidthPerc: vi.fn(),
	getQueueSlots: vi.fn(),
	isPaused: vi.fn()
}));

vi.mock('#lib/utils.js', async (importOriginal) => {
	const actual = await importOriginal<typeof import('#lib/utils.js')>();
	return {
		...actual,
		formatSpeed: vi.fn(),
		formatSize: vi.fn()
	};
});

// Mock SpeedGraph to avoid canvas issues in jsdom
vi.mock('./SpeedGraph.svelte', () => ({
	default: function SpeedGraphMock() {}
}));

describe('StatusBar', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(getSpeedBytesPerSec).mockReturnValue(1048576);
		vi.mocked(getSpeedHistory).mockReturnValue([]);
		vi.mocked(getTotalRemainingBytes).mockReturnValue(104857600);
		vi.mocked(getSpeedLimitBytesPerSec).mockReturnValue(0);
		vi.mocked(getBandwidthMaxBytesPerSec).mockReturnValue(10 * 1024 * 1024);
		vi.mocked(getBandwidthPerc).mockReturnValue(100);
		vi.mocked(setBandwidthPerc).mockResolvedValue(undefined);
		vi.mocked(formatSpeed).mockReturnValue('1.0 MB/s');
		vi.mocked(formatSize).mockReturnValue('100.0 MB');
		vi.mocked(getQueueSlots).mockReturnValue([
			makeQueueSlot({ nzo_id: '1' }),
			makeQueueSlot({ nzo_id: '2' }),
			makeQueueSlot({ nzo_id: '3' })
		]);
		vi.mocked(isPaused).mockReturnValue(false);
	});

	it('displays formatted speed', () => {
		render(StatusBar);
		expect(screen.getByText('1.0 MB/s')).toBeInTheDocument();
	});

	it('displays item count with correct pluralization', () => {
		render(StatusBar);
		expect(screen.getByText('3 items')).toBeInTheDocument();
	});

	it('displays singular for 1 item', () => {
		vi.mocked(getQueueSlots).mockReturnValue([makeQueueSlot({ nzo_id: '1' })]);
		render(StatusBar);
		expect(screen.getByText('1 item')).toBeInTheDocument();
	});

	it('displays remaining size', () => {
		render(StatusBar);
		expect(screen.getByText('100.0 MB left')).toBeInTheDocument();
	});

	it('shows -- for ETA when speed is 0', () => {
		vi.mocked(getSpeedBytesPerSec).mockReturnValue(0);
		render(StatusBar);
		expect(screen.getByText('ETA: --')).toBeInTheDocument();
	});

	it('shows PAUSED label when paused', () => {
		vi.mocked(isPaused).mockReturnValue(true);
		render(StatusBar);
		expect(screen.getByText('PAUSED')).toBeInTheDocument();
	});

	it('labels the limit with the rate the server reports in force', () => {
		// A speedlimit call sets the rate directly, so it can differ from
		// bandwidth_max scaled by bandwidth_perc.
		vi.mocked(getSpeedLimitBytesPerSec).mockReturnValue(5 * 1024 * 1024);
		vi.mocked(getBandwidthMaxBytesPerSec).mockReturnValue(10 * 1024 * 1024);
		vi.mocked(getBandwidthPerc).mockReturnValue(100);
		render(StatusBar);
		expect(screen.getByText('5M')).toBeInTheDocument();
	});

	it('labels no limit as Unlim', () => {
		vi.mocked(getSpeedLimitBytesPerSec).mockReturnValue(0);
		vi.mocked(getBandwidthMaxBytesPerSec).mockReturnValue(0);
		render(StatusBar);
		expect(screen.getByText('Unlim')).toBeInTheDocument();
	});

	it('does not show PAUSED when not paused', () => {
		vi.mocked(isPaused).mockReturnValue(false);
		render(StatusBar);
		expect(screen.queryByText('PAUSED')).not.toBeInTheDocument();
	});
});
