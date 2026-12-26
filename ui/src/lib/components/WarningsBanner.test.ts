import { render, screen, fireEvent } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { makeQueueSlot } from '#lib/stores/testing/fixtures.js';
import WarningsBanner from './WarningsBanner.svelte';
import {
	getWarnings,
	getWarningCount,
	getWarningsError,
	clearWarnings
} from '#lib/stores/warnings.svelte.js';
import { getQueueSlots } from '#lib/stores/queue.svelte.js';

vi.mock('#lib/stores/warnings.svelte.js', () => ({
	getWarnings: vi.fn(),
	getWarningCount: vi.fn(),
	getWarningsError: vi.fn(),
	clearWarnings: vi.fn()
}));

vi.mock('#lib/stores/queue.svelte.js', () => ({
	getQueueSlots: vi.fn()
}));

describe('WarningsBanner', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(getWarnings).mockReturnValue([]);
		vi.mocked(getWarningCount).mockReturnValue(0);
		vi.mocked(getWarningsError).mockReturnValue(null);
		vi.mocked(getQueueSlots).mockReturnValue([]);
	});

	it('is hidden when no warnings and no errors', () => {
		const { container } = render(WarningsBanner);
		expect(container.querySelector('.rounded-lg')).toBeNull();
	});

	it('shows duplicate NZB banner when queue has duplicate reasons', () => {
		vi.mocked(getQueueSlots).mockReturnValue([
			makeQueueSlot({
				nzo_id: '1',
				status: 'Paused',
				user_paused: true,
				duplicate_reason: 'Duplicate NZB'
			}),
			makeQueueSlot({
				nzo_id: '2',
				status: 'Paused',
				user_paused: true,
				duplicate_reason: 'Duplicate NZB'
			})
		]);
		render(WarningsBanner);

		expect(screen.getByText('Duplicate NZBs found:')).toBeInTheDocument();
		expect(screen.getByText(/2 jobs added in paused state/)).toBeInTheDocument();
	});

	it('counts duplicates that are also malformed', () => {
		// ingest_anomaly and duplicate_reason are independent fields now, so a
		// job that is both must not be dropped from either count.
		vi.mocked(getQueueSlots).mockReturnValue([
			makeQueueSlot({
				nzo_id: '1',
				status: 'Paused',
				user_paused: true,
				duplicate_reason: 'Duplicate NZB'
			}),
			makeQueueSlot({
				nzo_id: '2',
				status: 'Paused',
				user_paused: true,
				ingest_anomaly: 'NZB had malformed segments discarded at ingest: 1 unusable message-id',
				duplicate_reason: 'Duplicate NZB'
			}),
			makeQueueSlot({
				nzo_id: '3',
				status: 'Paused',
				user_paused: true,
				ingest_anomaly: 'NZB had malformed segments discarded at ingest: 2 empty message-id'
			}),
			makeQueueSlot({ nzo_id: '4', status: 'Paused', user_paused: true })
		]);
		render(WarningsBanner);

		expect(screen.getByText('Duplicate NZBs found:')).toBeInTheDocument();
		expect(screen.getByText(/2 jobs added in paused state/)).toBeInTheDocument();
	});

	it('excludes forced duplicates, which are not paused', () => {
		// A forced duplicate is added and left running, so counting it under
		// "added in paused state" would be a false statement about the queue.
		vi.mocked(getQueueSlots).mockReturnValue([
			makeQueueSlot({
				nzo_id: '1',
				status: 'Paused',
				user_paused: true,
				duplicate_reason: 'Duplicate NZB'
			}),
			makeQueueSlot({
				nzo_id: '2',
				status: 'Downloading',
				user_paused: false,
				duplicate_reason: 'Duplicate NZB (Forced)'
			}),
			makeQueueSlot({
				nzo_id: '3',
				status: 'Downloading',
				user_paused: false,
				ingest_anomaly: 'NZB had malformed segments discarded at ingest: 1 empty message-id',
				duplicate_reason: 'Duplicate NZB (Forced)'
			})
		]);
		render(WarningsBanner);

		expect(screen.getByText(/1 job added in paused state/)).toBeInTheDocument();
	});

	it('excludes a forced duplicate the user paused after the fact', () => {
		// duplicate_reason is never cleared, so a forced duplicate the user
		// later pauses has user_paused true with duplicate_reason still
		// 'Duplicate NZB (Forced)'. Only the exact reason text distinguishes it.
		vi.mocked(getQueueSlots).mockReturnValue([
			makeQueueSlot({
				nzo_id: '1',
				status: 'Paused',
				user_paused: true,
				duplicate_reason: 'Duplicate NZB (Forced)'
			})
		]);
		render(WarningsBanner);

		expect(screen.queryByText('Duplicate NZBs found:')).not.toBeInTheDocument();
	});

	it('stops counting a duplicate once the user resumes it', () => {
		// duplicate_reason is never cleared once set, so resuming a
		// duplicate-flagged job still carries it. The banner must key off
		// per-job pause intent, not status alone, so a global pause does not
		// re-count an already-resumed duplicate.
		vi.mocked(getQueueSlots).mockReturnValue([
			makeQueueSlot({
				nzo_id: '1',
				status: 'Downloading',
				user_paused: false,
				duplicate_reason: 'Duplicate NZB'
			}),
			makeQueueSlot({
				nzo_id: '2',
				status: 'Paused',
				user_paused: false,
				duplicate_reason: 'Duplicate NZB'
			})
		]);
		const { container } = render(WarningsBanner);

		expect(screen.queryByText('Duplicate NZBs found:')).not.toBeInTheDocument();
		expect(container.querySelector('.rounded-lg')).toBeNull();
	});

	it('does not count a duplicate paused mid-postproc while still running', () => {
		// Pausing during post-processing sets user_paused immediately while the
		// current step keeps running (e.g. Extracting). Require both user_paused
		// and status === 'Paused'.
		vi.mocked(getQueueSlots).mockReturnValue([
			makeQueueSlot({
				nzo_id: '1',
				status: 'Extracting',
				user_paused: true,
				duplicate_reason: 'Duplicate NZB'
			})
		]);
		const { container } = render(WarningsBanner);

		expect(screen.queryByText('Duplicate NZBs found:')).not.toBeInTheDocument();
		expect(container.querySelector('.rounded-lg')).toBeNull();
	});

	it('shows warning count when warnings exist', () => {
		vi.mocked(getWarningCount).mockReturnValue(3);
		vi.mocked(getWarnings).mockReturnValue(['warn1', 'warn2', 'warn3']);
		render(WarningsBanner);

		expect(screen.getByText(/3 warnings/)).toBeInTheDocument();
	});

	it('shows warning list items', () => {
		vi.mocked(getWarningCount).mockReturnValue(2);
		vi.mocked(getWarnings).mockReturnValue(['Disk almost full', 'Server timeout']);
		render(WarningsBanner);

		expect(screen.getByText('Disk almost full')).toBeInTheDocument();
		expect(screen.getByText('Server timeout')).toBeInTheDocument();
	});

	it('collapse/expand toggle works', async () => {
		vi.mocked(getWarningCount).mockReturnValue(1);
		vi.mocked(getWarnings).mockReturnValue(['test warning']);
		render(WarningsBanner);

		// Initially expanded
		expect(screen.getByText('test warning')).toBeInTheDocument();

		// Collapse
		const collapseBtn = screen.getByLabelText('Collapse warnings');
		await fireEvent.click(collapseBtn);

		expect(screen.queryByText('test warning')).not.toBeInTheDocument();

		// Expand again
		const expandBtn = screen.getByLabelText('Expand warnings');
		await fireEvent.click(expandBtn);

		expect(screen.getByText('test warning')).toBeInTheDocument();
	});

	it('clear all button calls clearWarnings', async () => {
		vi.mocked(getWarningCount).mockReturnValue(1);
		vi.mocked(getWarnings).mockReturnValue(['test']);
		vi.mocked(clearWarnings).mockResolvedValue(undefined);
		render(WarningsBanner);

		const clearBtn = screen.getByText('Clear all');
		await fireEvent.click(clearBtn);

		expect(clearWarnings).toHaveBeenCalled();
	});

	it('shows API error message', () => {
		vi.mocked(getWarningCount).mockReturnValue(1);
		vi.mocked(getWarningsError).mockReturnValue('Connection refused');
		render(WarningsBanner);

		expect(screen.getByText(/API error: Connection refused/)).toBeInTheDocument();
	});
});
