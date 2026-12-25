import { render, screen, fireEvent, within } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import QueueRow from './QueueRow.svelte';
import type { QueueResponse, QueueSlot } from '#lib/types.js';
import type { WSEvent } from '#lib/stores/websocket.svelte.js';
import { formatSize } from '#lib/utils.js';

vi.mock('#lib/stores/queue.svelte.js', () => ({
	pauseJob: vi.fn().mockResolvedValue(undefined),
	resumeJob: vi.fn().mockResolvedValue(undefined)
}));

vi.mock('#lib/api.js', () => ({
	fetchQueueJobDetail: vi.fn(),
	postAction: vi.fn()
}));

vi.mock('#lib/stores/warnings.svelte.js', () => ({
	showToast: vi.fn()
}));

// Captures the handler passed to subscribeWS so tests can simulate
// queue_updated events that drive drawer refreshes.
let capturedWSHandler: ((event: WSEvent) => void) | null = null;
vi.mock('#lib/stores/websocket.svelte.js', () => ({
	subscribeWS: vi.fn((handler: (event: WSEvent) => void) => {
		capturedWSHandler = handler;
		return () => {
			capturedWSHandler = null;
		};
	})
}));

import { pauseJob, resumeJob } from '#lib/stores/queue.svelte.js';
import { fetchQueueJobDetail, postAction } from '#lib/api.js';
import { showToast } from '#lib/stores/warnings.svelte.js';

describe('QueueRow', () => {
	const baseSlot: QueueSlot = {
		index: 0,
		nzo_id: '123',
		name: 'Test.NZB',
		filename: 'Test.NZB',
		cat: 'TV',
		priority: 'Normal',
		status: 'Downloading',
		user_paused: false,
		size: '100 MB',
		sizeleft: '50 MB',
		percentage: '50.5',
		remaining_bytes: 52428800,
		bytes: 104857600,
		mb: 100,
		mbleft: 50,
		pp: '3',
		script: 'none',
		password: '',
		failed_bytes: 0,
		bytes_durable: 0,
		progress_verified: true,
		repair_state: 'intact',
		recovery_bytes: 0,
		recovery_files: 0,
		current_stage: 'download',
		articles_remaining: 100,
		in_flight_articles: 0,
		eta_seconds: 0,
		current_file: ''
	};

	beforeEach(() => vi.clearAllMocks());

	it('shows the server refusal when a rename is rejected', async () => {
		const msg = 'dispatch: a job whose download has started cannot be renamed';
		vi.mocked(postAction).mockRejectedValueOnce(new Error(msg));
		render(QueueRow, { slot: baseSlot, onremove: () => {} });

		await fireEvent.click(screen.getByTitle('Rename'));
		const input = screen.getByRole('textbox');
		await fireEvent.input(input, { target: { value: 'Other' } });
		await fireEvent.keyDown(input, { key: 'Enter' });

		await vi.waitFor(() => expect(showToast).toHaveBeenCalledWith(msg));
		expect(baseSlot.name).toBe('Test.NZB');
	});

	it('renders progress bar and percentage', () => {
		render(QueueRow, { slot: baseSlot, onremove: () => {} });

		// Percentage text
		expect(screen.getByText('50.5%')).toBeInTheDocument();

		// Progress bar (Progress renders a plain div with role="progressbar")
		const progress = screen.getByRole('progressbar');
		expect(progress).toBeInTheDocument();
		expect(progress.getAttribute('aria-valuenow')).toBe('50.5');
	});

	it('applies pulse animation for active jobs', () => {
		const { container } = render(QueueRow, { slot: baseSlot, onremove: () => {} });

		// Find progress element
		const progress = container.querySelector('[data-slot="progress"]');
		expect(progress?.className).toContain('animate-pulse');
	});

	it('does not apply pulse animation for paused jobs', () => {
		const pausedSlot = { ...baseSlot, status: 'Paused' };
		const { container } = render(QueueRow, { slot: pausedSlot, onremove: () => {} });

		const progress = container.querySelector('[data-slot="progress"]');
		expect(progress?.className).not.toContain('animate-pulse');
	});

	it('does not apply pulse animation for queued jobs', () => {
		const queuedSlot = { ...baseSlot, status: 'Queued' };
		const { container } = render(QueueRow, { slot: queuedSlot, onremove: () => {} });

		const progress = container.querySelector('[data-slot="progress"]');
		expect(progress?.className).not.toContain('animate-pulse');
	});

	it('does not apply pulse animation for idle jobs', () => {
		const idleSlot = { ...baseSlot, status: 'Idle' };
		const { container } = render(QueueRow, { slot: idleSlot, onremove: () => {} });

		const progress = container.querySelector('[data-slot="progress"]');
		expect(progress?.className).not.toContain('animate-pulse');
	});

	it('renders job name', () => {
		const { container } = render(QueueRow, { slot: baseSlot, onremove: () => {} });
		expect(container.textContent).toContain('Test.NZB');
	});

	it('renders category', () => {
		const { container } = render(QueueRow, { slot: baseSlot, onremove: () => {} });
		expect(container.textContent).toContain('TV');
	});

	it('shows * for empty category', () => {
		const slot = { ...baseSlot, cat: '' };
		const { container } = render(QueueRow, { slot, onremove: () => {} });
		expect(container.textContent).toContain('*');
	});

	it('renders size', () => {
		const { container } = render(QueueRow, { slot: baseSlot, onremove: () => {} });
		expect(container.textContent).toContain('100 MB');
	});

	it('renders size left', () => {
		const { container } = render(QueueRow, { slot: baseSlot, onremove: () => {} });
		expect(container.textContent).toContain('50 MB');
	});

	it('delete button triggers onremove callback', async () => {
		const onremove = vi.fn();
		render(QueueRow, { slot: baseSlot, onremove });

		const deleteBtn = screen.getByTitle('Delete');
		await fireEvent.click(deleteBtn);

		expect(onremove).toHaveBeenCalled();
	});

	it('shows pause button title for active jobs', () => {
		render(QueueRow, { slot: baseSlot, onremove: () => {} });
		expect(screen.getByTitle('Pause')).toBeInTheDocument();
	});

	it('shows resume button title for individually paused jobs', () => {
		const pausedSlot = { ...baseSlot, status: 'Paused', user_paused: true };
		render(QueueRow, { slot: pausedSlot, onremove: () => {} });
		expect(screen.getByTitle('Resume')).toBeInTheDocument();
	});

	it('shows pause button for globally paused jobs that are not individually paused', async () => {
		const globallyPausedSlot = { ...baseSlot, status: 'Paused', user_paused: false };
		render(QueueRow, { slot: globallyPausedSlot, onremove: vi.fn() });

		const pauseBtn = screen.getByTitle('Pause');
		expect(pauseBtn).toBeInTheDocument();
		await fireEvent.click(pauseBtn);

		expect(pauseJob).toHaveBeenCalledWith('123');
		expect(resumeJob).not.toHaveBeenCalled();
	});

	// ── togglePause ──

	it('clicking pause button calls pauseJob for active jobs', async () => {
		render(QueueRow, { slot: baseSlot, onremove: vi.fn() });

		const pauseBtn = screen.getByTitle('Pause');
		await fireEvent.click(pauseBtn);

		expect(pauseJob).toHaveBeenCalledWith('123');
		expect(resumeJob).not.toHaveBeenCalled();
	});

	it('clicking resume button calls resumeJob for individually paused jobs', async () => {
		const pausedSlot = { ...baseSlot, status: 'Paused', user_paused: true };
		render(QueueRow, { slot: pausedSlot, onremove: vi.fn() });

		const resumeBtn = screen.getByTitle('Resume');
		await fireEvent.click(resumeBtn);

		expect(resumeJob).toHaveBeenCalledWith('123');
		expect(pauseJob).not.toHaveBeenCalled();
	});

	it('shows a toast when pauseJob fails', async () => {
		const msg = 'server error pausing job';
		vi.mocked(pauseJob).mockRejectedValueOnce(new Error(msg));
		render(QueueRow, { slot: baseSlot, onremove: vi.fn() });

		await fireEvent.click(screen.getByTitle('Pause'));

		await vi.waitFor(() => expect(showToast).toHaveBeenCalledWith(msg));
	});

	// ── Warning display ──

	it('shows an icon and text when slot.ingest_anomaly is set', () => {
		const warnSlot = { ...baseSlot, ingest_anomaly: 'Missing articles' };
		const { container } = render(QueueRow, { slot: warnSlot, onremove: vi.fn() });
		expect(container.textContent).toContain('Missing articles');
	});

	it('does not show a warning icon when no anomaly/reason field is set', () => {
		const { container } = render(QueueRow, { slot: baseSlot, onremove: vi.fn() });
		// No warning text or icon.
		expect(container.querySelector('.text-amber-600')).not.toBeInTheDocument();
	});

	// ── Fallback to filename ──

	it('uses filename when name is empty', () => {
		const slot = { ...baseSlot, name: '', filename: 'fallback.nzb' };
		const { container } = render(QueueRow, { slot, onremove: vi.fn() });
		expect(container.textContent).toContain('fallback.nzb');
	});

	// ── Drawer per-file table ──

	/**
	 * Regression test for the Svelte each_key_duplicate runtime error
	 * we hit in production: NZBs frequently contain multiple files with
	 * the same sanitized subject (e.g. main + sample with the same
	 * release name, or par2 blocks all sharing a single subject after
	 * sanitization). The drawer's keyed each block must use a stable
	 * identity that doesn't collide on duplicate names.
	 */
	it('drawer renders multiple files with duplicate names without each_key_duplicate', async () => {
		const dupName =
			'Transfixed.25.04.26.Ariel.Demure.Getting.His.Attention.XXX.1080p.MP4-Narcos_[1a57ee682';
		vi.mocked(fetchQueueJobDetail).mockResolvedValue({
			status: true,
			queue: {
				slots: [
					{
						...baseSlot,
						files: [
							{
								name: dupName,
								bytes: 1000,
								bytes_downloaded: 500,
								verified: true,
								state: 'downloading'
							},
							{ name: dupName, bytes: 2000, bytes_downloaded: 0, verified: true, state: 'queued' },
							{ name: dupName, bytes: 1500, bytes_downloaded: 1500, verified: true, state: 'done' }
						]
					}
				]
			}
		} as unknown as QueueResponse);

		// Capture any console.error from Svelte; if the keyed-each
		// machinery throws a duplicate-key error in dev mode it lands
		// here. The fix must keep this empty.
		const errSpy = vi.spyOn(console, 'error').mockImplementation(() => {});

		const { container } = render(QueueRow, { slot: baseSlot, onremove: () => {} });

		// Click the row to expand the drawer.
		const row = container.querySelector('tr[class*="cursor-pointer"]') as HTMLElement;
		expect(row).toBeTruthy();
		await fireEvent.click(row);

		// Wait for fetchQueueJobDetail to resolve and the drawer to
		// re-render. A microtask flush is enough since we mocked the
		// fetch as immediately-resolved.
		await vi.waitFor(() => {
			expect(fetchQueueJobDetail).toHaveBeenCalledWith('123');
		});
		await vi.waitFor(() => {
			// Three rows for three duplicate-named files; without the
			// fix Svelte either errors out or merges the rows.
			expect(screen.getAllByText(dupName)).toHaveLength(3);
		});

		// No each_key_duplicate (or any other Svelte error) was logged.
		const svelteErrors = errSpy.mock.calls
			.flat()
			.filter((arg) => typeof arg === 'string' && arg.includes('each_key_duplicate'));
		expect(svelteErrors).toEqual([]);
		errSpy.mockRestore();
	});

	/**
	 * Refresh-jank fix coverage: when a WS queue_updated event arrives
	 * and only some files' bytes_downloaded changed, the drawer should
	 * (a) call the detail endpoint at most once per FILES_REFRESH_MS
	 *     (currently 2 s) — proving the throttle still works, and
	 * (b) update the changed cell text without unmounting the row's
	 *     <tr> DOM node — proving the array is mutated in place rather
	 *     than wholesale replaced (keyed-each-by-index would reuse the
	 *     <tr> either way, but in-place update also avoids re-running
	 *     every cell expression on stable rows).
	 */
	it('drawer applies in-place updates without remounting unchanged rows', async () => {
		vi.useFakeTimers();
		try {
			const initialFiles = [
				{
					name: 'a.mkv',
					bytes: 1000,
					bytes_downloaded: 100,
					verified: true,
					state: 'downloading' as const
				},
				{
					name: 'b.mkv',
					bytes: 1000,
					bytes_downloaded: 1000,
					verified: true,
					state: 'done' as const
				}
			];
			vi.mocked(fetchQueueJobDetail).mockResolvedValue({
				status: true,
				queue: { slots: [{ ...baseSlot, files: initialFiles }] }
			} as unknown as QueueResponse);

			const { container } = render(QueueRow, { slot: baseSlot, onremove: () => {} });

			const row = container.querySelector('tr[class*="cursor-pointer"]') as HTMLElement;
			await fireEvent.click(row);

			await vi.waitFor(() => {
				expect(fetchQueueJobDetail).toHaveBeenCalledTimes(1);
			});
			await vi.waitFor(() => {
				expect(screen.getByText('a.mkv')).toBeInTheDocument();
			});

			// Capture the file row DOM node BEFORE the refresh.
			const aRowBefore = screen.getByText('a.mkv').closest('tr');
			expect(aRowBefore).toBeTruthy();

			// Updated payload: only bytes_downloaded on file[0] moves.
			vi.mocked(fetchQueueJobDetail).mockResolvedValue({
				status: true,
				queue: {
					slots: [
						{
							...baseSlot,
							files: [
								{
									name: 'a.mkv',
									bytes: 1000,
									bytes_downloaded: 500,
									verified: true,
									state: 'downloading' as const
								},
								{
									name: 'b.mkv',
									bytes: 1000,
									bytes_downloaded: 1000,
									verified: true,
									state: 'done' as const
								}
							]
						}
					]
				}
			} as unknown as QueueResponse);

			// Fire a burst of queue_updated events — the throttle must
			// coalesce them into one trailing fetch after 2 s.
			expect(capturedWSHandler).not.toBeNull();
			for (let i = 0; i < 5; i++) {
				capturedWSHandler!({ event: 'queue_updated' });
			}

			// Below the throttle window: still only the initial fetch.
			await vi.advanceTimersByTimeAsync(500);
			expect(fetchQueueJobDetail).toHaveBeenCalledTimes(1);

			// Cross the throttle window: exactly one additional fetch.
			await vi.advanceTimersByTimeAsync(2000);
			await vi.waitFor(() => {
				expect(fetchQueueJobDetail).toHaveBeenCalledTimes(2);
			});

			// The new bytes_downloaded value reaches the DOM.
			await vi.waitFor(() => {
				// Cell text uses formatSize: 500 bytes → "500 B".
				expect(screen.getByText('500 B')).toBeInTheDocument();
			});

			// And the <tr> DOM node for the unchanged row is the same
			// element reference: in-place mutation preserves identity.
			const aRowAfter = screen.getByText('a.mkv').closest('tr');
			expect(aRowAfter).toBe(aRowBefore);
		} finally {
			vi.useRealTimers();
		}
	});

	/**
	 * Production reproducer for "drawer flashes on every update": when
	 * the parent QueueTable re-fetches the queue (1 Hz) it passes a new
	 * `slot` reference to QueueRow, even when the underlying nzo_id is
	 * unchanged. The drawer's $effect must NOT re-fire its cleanup on
	 * slot-prop churn — doing so wipes the cached files array and the
	 * template briefly renders "Loading file list…" before the next
	 * fetch resolves.
	 *
	 * Asserts (a) only the throttled refresh fires fetchQueueJobDetail
	 * (slot replacements alone must not trigger fetches), and (b) the
	 * "Loading file list…" placeholder never re-appears once the table
	 * has rendered for the first time.
	 */
	it('drawer does not tear down when parent passes a fresh slot reference', async () => {
		vi.useFakeTimers();
		try {
			vi.mocked(fetchQueueJobDetail).mockResolvedValue({
				status: true,
				queue: {
					slots: [
						{
							...baseSlot,
							files: [
								{
									name: 'a.mkv',
									bytes: 1000,
									bytes_downloaded: 100,
									verified: true,
									state: 'downloading' as const
								}
							]
						}
					]
				}
			} as unknown as QueueResponse);

			const { container, rerender } = render(QueueRow, {
				slot: baseSlot,
				onremove: () => {}
			});
			const row = container.querySelector('tr[class*="cursor-pointer"]') as HTMLElement;
			await fireEvent.click(row);

			await vi.waitFor(() => expect(fetchQueueJobDetail).toHaveBeenCalledTimes(1));
			await vi.waitFor(() => expect(screen.getByText('a.mkv')).toBeInTheDocument());

			// Simulate three queue-store polls at 1 Hz: each rerenders
			// QueueRow with a *new slot object* (same nzo_id) just like
			// the parent's queue.poll() does. No WS event fired, so no
			// drawer refresh is expected.
			for (let tick = 0; tick < 3; tick++) {
				const fresh: QueueSlot = {
					...baseSlot,
					remaining_bytes: baseSlot.remaining_bytes - tick * 1000,
					eta_seconds: 60 - tick
				};
				await rerender({ slot: fresh, onremove: () => {} });
				await vi.advanceTimersByTimeAsync(1000);

				// The table row must still be rendered — the drawer
				// must not have flashed back to the loading placeholder.
				expect(screen.queryByText('Loading file list…')).toBeNull();
				expect(screen.getByText('a.mkv')).toBeInTheDocument();
			}

			// Slot churn must not have triggered any extra fetches.
			expect(fetchQueueJobDetail).toHaveBeenCalledTimes(1);
		} finally {
			vi.useRealTimers();
		}
	});

	/**
	 * Length change between fetches (e.g. NZB metadata corrected) must
	 * fall back to wholesale replacement; otherwise the in-place loop
	 * would skip the new entries.
	 */
	it('drawer handles file-list length change by replacing the array', async () => {
		vi.useFakeTimers();
		try {
			vi.mocked(fetchQueueJobDetail).mockResolvedValue({
				status: true,
				queue: {
					slots: [
						{
							...baseSlot,
							files: [
								{
									name: 'a.mkv',
									bytes: 1000,
									bytes_downloaded: 0,
									verified: true,
									state: 'queued' as const
								}
							]
						}
					]
				}
			} as unknown as QueueResponse);

			const { container } = render(QueueRow, { slot: baseSlot, onremove: () => {} });
			const row = container.querySelector('tr[class*="cursor-pointer"]') as HTMLElement;
			await fireEvent.click(row);
			await vi.waitFor(() => expect(fetchQueueJobDetail).toHaveBeenCalledTimes(1));
			await vi.waitFor(() => expect(screen.getByText('a.mkv')).toBeInTheDocument());

			// Refresh returns three files — length grew.
			vi.mocked(fetchQueueJobDetail).mockResolvedValue({
				status: true,
				queue: {
					slots: [
						{
							...baseSlot,
							files: [
								{
									name: 'a.mkv',
									bytes: 1000,
									bytes_downloaded: 0,
									verified: true,
									state: 'queued' as const
								},
								{
									name: 'b.mkv',
									bytes: 1000,
									bytes_downloaded: 0,
									verified: true,
									state: 'queued' as const
								},
								{
									name: 'c.mkv',
									bytes: 1000,
									bytes_downloaded: 0,
									verified: true,
									state: 'queued' as const
								}
							]
						}
					]
				}
			} as unknown as QueueResponse);

			capturedWSHandler!({ event: 'queue_updated' });
			await vi.advanceTimersByTimeAsync(2500);
			await vi.waitFor(() => expect(fetchQueueJobDetail).toHaveBeenCalledTimes(2));
			await vi.waitFor(() => {
				expect(screen.getByText('b.mkv')).toBeInTheDocument();
				expect(screen.getByText('c.mkv')).toBeInTheDocument();
			});
		} finally {
			vi.useRealTimers();
		}
	});

	it('renders direct unpack status and progress bar when active', async () => {
		const activeSlot: QueueSlot = {
			...baseSlot,
			direct_unpack: {
				active: true,
				current_set: 'test_set',
				completed_volumes: 3,
				total_volumes: 10,
				success_sets: ['set_a'],
				failed_sets: ['set_b']
			}
		};

		const { container } = render(QueueRow, { slot: activeSlot, onremove: () => {} });

		const row = container.querySelector('tr[class*="cursor-pointer"]') as HTMLElement;
		expect(row).toBeTruthy();
		await fireEvent.click(row);

		expect(screen.getByText('Extracting: test_set')).toBeInTheDocument();
		expect(screen.getByText('(3/10 vols)')).toBeInTheDocument();
		expect(screen.getByText('30%')).toBeInTheDocument();

		const progress = screen.getAllByRole('progressbar');
		const duProgress = progress.find(
			(p) => p.getAttribute('aria-valuenow') === '30' || p.getAttribute('aria-valuenow') === '3'
		);
		expect(duProgress).toBeTruthy();
	});

	it('renders direct unpack finished status when inactive', async () => {
		const finishedSlot: QueueSlot = {
			...baseSlot,
			direct_unpack: {
				active: false,
				success_sets: ['set_a', 'set_b'],
				failed_sets: ['set_c'],
				failed_reasons: {
					set_c: 'volume set_c.part01.rar had failed/missing download articles'
				}
			}
		};

		const { container } = render(QueueRow, { slot: finishedSlot, onremove: () => {} });

		const row = container.querySelector('tr[class*="cursor-pointer"]') as HTMLElement;
		expect(row).toBeTruthy();
		await fireEvent.click(row);

		expect(
			screen.getByText(/Unpack failed: volume had failed or missing download blocks/)
		).toBeInTheDocument();
		expect(screen.getByText('(2 OK, 1 Failed)')).toBeInTheDocument();
	});

	/**
	 * #325: the drawer lists every file in the NZB at full declared size,
	 * but the row's size excludes par2 recovery volumes the job does not
	 * expect to fetch. Without stating the excluded amount the drawer simply
	 * totals more than the row above it and nothing explains the gap.
	 */
	describe('held-back subtotal', () => {
		const withFiles = (files: unknown[]) =>
			vi.mocked(fetchQueueJobDetail).mockResolvedValue({
				status: true,
				queue: { slots: [{ ...baseSlot, files }] }
			} as unknown as QueueResponse);

		const openDrawer = async () => {
			const { container } = render(QueueRow, { slot: baseSlot, onremove: () => {} });
			const row = container.querySelector('tr[class*="cursor-pointer"]') as HTMLElement;
			expect(row).toBeTruthy();
			await fireEvent.click(row);
			await vi.waitFor(() => {
				expect(fetchQueueJobDetail).toHaveBeenCalledWith('123');
			});
		};

		it('states the bytes excluded from the row, summing held and skipped', async () => {
			withFiles([
				{ name: 'release.rar', bytes: 1000, bytes_downloaded: 1000, verified: true, state: 'done' },
				{
					name: 'x.vol000+01.par2',
					bytes: 300,
					bytes_downloaded: 0,
					verified: true,
					state: 'held'
				},
				{
					name: 'x.vol001+02.par2',
					bytes: 500,
					bytes_downloaded: 0,
					verified: true,
					state: 'skipped'
				}
			]);
			await openDrawer();

			// 300 held + 500 skipped. Both are excluded from the row's size,
			// so both belong in the subtotal — counting only 'held' would
			// under-report a job whose volumes were ruled unnecessary.
			await vi.waitFor(() => {
				expect(screen.getByText(/incl\. .* held back/)).toBeInTheDocument();
			});
			expect(screen.getByText(/incl\. 800(\.0)? ?B held back/)).toBeInTheDocument();
		});

		it('says nothing when no file is held back', async () => {
			withFiles([
				{ name: 'release.rar', bytes: 1000, bytes_downloaded: 1000, verified: true, state: 'done' },
				{ name: 'other.rar', bytes: 500, bytes_downloaded: 0, verified: true, state: 'queued' }
			]);
			await openDrawer();

			await vi.waitFor(() => {
				expect(screen.getByText('other.rar')).toBeInTheDocument();
			});
			// A job with nothing held back reconciles already; the note would
			// be noise on every ordinary job in the queue.
			expect(screen.queryByText(/held back/)).not.toBeInTheDocument();
		});
	});

	/**
	 * The drawer's Health cell is the third consumer of the same comparison
	 * the two backend abort gates make. It must not reach a verdict those
	 * gates decline to reach.
	 *
	 * Two ways it used to diverge: it weighed *total* failed bytes (which
	 * counts a failed par2 file as damage) against a capacity figure that
	 * excludes the par2 index, and it read zero capacity as proof of no
	 * repair data even when the job carries a par2 file that simply was not
	 * named as a volume.
	 */
	describe('health verdict', () => {
		const healthOf = async (repair_state: QueueSlot['repair_state'], failed_bytes = 0) => {
			const slot = { ...baseSlot, repair_state, failed_bytes };
			vi.mocked(fetchQueueJobDetail).mockResolvedValue({
				status: true,
				queue: { slots: [slot] }
			} as unknown as QueueResponse);
			const { container } = render(QueueRow, { slot, onremove: () => {} });
			const row = container.querySelector('tr[class*="cursor-pointer"]') as HTMLElement;
			await fireEvent.click(row);
			// Scoped to this render's own container: the loop below renders
			// several rows into the same document, and a global query would
			// match every one of them.
			const label = await within(container).findByText('Health');
			return label.parentElement?.querySelector('div') as HTMLElement;
		};

		it.each([
			['intact', 'Healthy', false],
			['repairable', 'Within repair data', false],
			['unknown', 'Repair data unknown', false],
			['no_capacity', 'No repair data', true],
			['beyond_capacity', 'Beyond repair', true]
		] as const)('renders %s as "%s"', async (state, text, isRed) => {
			const health = await healthOf(state, 200);
			expect(health.textContent).toBe(text);
			expect(/text-red/.test(health.className)).toBe(isRed);
		});

		it('explains in a tooltip that within-capacity is not a proven repair', async () => {
			const health = await healthOf('repairable', 200);
			expect(health.getAttribute('title')).toMatch(/not (a guarantee|proven)/i);
		});

		// The two states the backend uses to decline a verdict must never render
		// as a definite one. 'repairable' is the unsound direction of a byte
		// proxy and 'unknown' is unmeasured capacity, not absent capacity.
		it('never renders a red verdict for a state the backend withholds', async () => {
			for (const state of ['repairable', 'unknown'] as const) {
				const health = await healthOf(state, 200);
				expect(health.className).not.toMatch(/text-red/);
			}
		});

		// A par2 index that fails is a real failure worth showing, and not
		// content damage. Both statements have to hold in the same row.
		it('shows the failed bytes even when the content is intact', async () => {
			const health = await healthOf('intact', 50);
			expect(health.textContent).toBe('Healthy');
			expect(screen.getByText('50 B')).toBeInTheDocument();
			expect(health.className).not.toMatch(/text-red/);
		});
	});

	describe('unwanted-extension label', () => {
		it('labels a job the unwanted-extension check flagged', () => {
			render(QueueRow, {
				slot: { ...baseSlot, status: 'Paused', user_paused: true, labels: ['UNWANTED'] },
				onremove: () => {}
			});
			const badge = screen.getByTestId('unwanted-label');
			expect(badge.textContent).toContain('UNWANTED');
			expect(badge.getAttribute('title')).toContain('Resume');
		});

		it('omits the Resume hint on an approved UNWANTED job under global pause', () => {
			render(QueueRow, {
				slot: { ...baseSlot, status: 'Paused', user_paused: false, labels: ['UNWANTED'] },
				onremove: () => {}
			});
			const badge = screen.getByTestId('unwanted-label');
			expect(badge.textContent).toContain('UNWANTED');
			expect(badge.getAttribute('title')).not.toContain('Resume');
		});

		it('shows no label for an unflagged job', () => {
			render(QueueRow, { slot: { ...baseSlot, labels: [] }, onremove: () => {} });
			expect(screen.queryByTestId('unwanted-label')).toBeNull();
		});
	});

	describe('durability and stall state', () => {
		it('renders the stall reason so a parked job is not just a stopped one', () => {
			render(QueueRow, {
				slot: {
					...baseSlot,
					stall_reason:
						'Stalled: storage retryable fault on write "/data/x.bin": no space left on device'
				},
				onremove: () => {}
			});
			const badge = screen.getByTestId('stall-reason');
			expect(badge.getAttribute('title')).toContain('no space left on device');
			expect(badge.getAttribute('title')).toContain('/data/x.bin');
		});

		it('shows no stall badge for a healthy job', () => {
			render(QueueRow, { slot: baseSlot, onremove: () => {} });
			expect(screen.queryByTestId('stall-reason')).toBeNull();
		});

		it('deduplicates identical text shared by two fields', () => {
			// A fixture (or a genuine coincidence) can give two independent
			// fields the same sentence. It must render once, not twice — two
			// identical badges reads as two problems instead of one.
			render(QueueRow, {
				slot: {
					...baseSlot,
					ingest_anomaly: 'Stalled: disk full',
					stall_reason: 'Stalled: disk full'
				},
				onremove: () => {}
			});
			expect(screen.getAllByText('Stalled: disk full')).toHaveLength(1);
		});

		it('combines distinct concurrent anomalies rather than hiding one', () => {
			// The whole point of splitting Header.Warning into independent
			// fields was that one finding must not silently suppress another.
			// An {:else if} ladder in the template would recreate exactly that
			// bug one layer up, so both must reach the DOM.
			render(QueueRow, {
				slot: {
					...baseSlot,
					status: 'Paused',
					ingest_anomaly: '1 empty message-id',
					duplicate_reason: 'Duplicate NZB'
				},
				onremove: () => {}
			});
			expect(screen.getByText(/1 empty message-id/)).toBeInTheDocument();
			expect(screen.getByText(/Duplicate NZB/)).toBeInTheDocument();
		});

		it('shows the duplicate badge for an actively downloading forced duplicate', () => {
			// A forced duplicate is admitted running, not paused. Gating the
			// badge on Paused status hid this permanent, informational fact
			// from the row for exactly the jobs a user most needs to notice it
			// on — the ones now sharing download bandwidth with an original.
			render(QueueRow, {
				slot: {
					...baseSlot,
					status: 'Downloading',
					duplicate_reason: 'Duplicate NZB (Forced)'
				},
				onremove: () => {}
			});
			expect(screen.getByText('Duplicate NZB (Forced)')).toBeInTheDocument();
		});

		it('reports the written bytes in the size tooltip', () => {
			render(QueueRow, {
				slot: { ...baseSlot, bytes_durable: 1048576 },
				onremove: () => {}
			});
			const title = screen.getByTestId('durability-tooltip').getAttribute('title') ?? '';
			expect(title).toContain('written');
			expect(title).toContain(formatSize(1048576));
		});
	});

	describe('progress verification', () => {
		const HINT =
			'Progress from the download record; it is checked against the files when the job next runs.';

		it('marks an unverified slot with the unverified class and the hint', () => {
			const { container } = render(QueueRow, {
				slot: { ...baseSlot, progress_verified: false },
				onremove: () => {}
			});
			expect(container.querySelector('[role="progressbar"].unverified')).toBeTruthy();
			expect(screen.getByTestId('progress-cell').getAttribute('title')).toBe(HINT);
			expect(screen.getByText(HINT, { selector: '.sr-only' })).toBeInTheDocument();
		});

		it('renders neither the class nor the hint for a verified slot', () => {
			const { container } = render(QueueRow, { slot: baseSlot, onremove: () => {} });
			expect(container.querySelector('[role="progressbar"].unverified')).toBeNull();
			expect(screen.getByTestId('progress-cell').getAttribute('title')).toBeFalsy();
			expect(screen.queryByText(HINT)).toBeNull();
		});

		it('shows Checking files badge and active hint while verifying_files is true', () => {
			const VERIFYING_HINT = 'Checking downloaded files on disk to verify progress.';
			const { container } = render(QueueRow, {
				slot: {
					...baseSlot,
					status: 'Queued',
					current_stage: 'queued',
					progress_verified: false,
					verifying_files: true
				},
				onremove: () => {}
			});
			const badge = screen.getByText('Checking files');
			expect(badge).toBeInTheDocument();
			expect(badge.getAttribute('title')).toBe(
				'Reading back downloaded files from disk to verify progress'
			);
			expect(screen.queryByText('Queued')).toBeNull();
			const bar = container.querySelector('[role="progressbar"].unverified');
			expect(bar).toBeTruthy();
			expect(bar?.className).toContain('animate-pulse');
			expect(screen.getByTestId('progress-cell').getAttribute('title')).toBe(VERIFYING_HINT);
			expect(screen.getByText(VERIFYING_HINT, { selector: '.sr-only' })).toBeInTheDocument();
		});

		it('keeps Paused visible while verifying_files is true', () => {
			render(QueueRow, {
				slot: {
					...baseSlot,
					status: 'Paused',
					current_stage: 'paused',
					user_paused: true,
					progress_verified: false,
					verifying_files: true
				},
				onremove: () => {}
			});
			const badge = screen.getByText('Paused · Checking files');
			expect(badge).toBeInTheDocument();
			expect(badge.getAttribute('title')).toBe(
				'Reading back downloaded files from disk to verify progress'
			);
			expect(badge.querySelector('svg.animate-spin')).toBeTruthy();
		});

		it('lets progress_verified take precedence over verifying_files for badge, bar, and hint', () => {
			const { container } = render(QueueRow, {
				slot: {
					...baseSlot,
					status: 'Queued',
					current_stage: 'queued',
					progress_verified: true,
					verifying_files: true
				},
				onremove: () => {}
			});
			expect(screen.getByText('Queued')).toBeInTheDocument();
			expect(screen.queryByText(/Checking files/)).toBeNull();
			expect(container.querySelector('[role="progressbar"].unverified')).toBeNull();
			expect(screen.getByTestId('progress-cell').getAttribute('title')).toBeFalsy();
		});

		async function openDrawer(files: unknown[]) {
			vi.mocked(fetchQueueJobDetail).mockResolvedValue({
				status: true,
				queue: { slots: [{ ...baseSlot, files }] }
			} as unknown as QueueResponse);
			const view = render(QueueRow, { slot: baseSlot, onremove: () => {} });
			const row = view.container.querySelector('tr[class*="cursor-pointer"]') as HTMLElement;
			await fireEvent.click(row);
			await vi.waitFor(() => expect(screen.getByText('a.mkv')).toBeInTheDocument());
			return view;
		}

		it('shows a dot only for a drawer file that is not verified', async () => {
			await openDrawer([
				{ name: 'a.mkv', bytes: 1000, bytes_downloaded: 0, verified: false, state: 'queued' },
				{ name: 'b.mkv', bytes: 1000, bytes_downloaded: 0, verified: true, state: 'queued' }
			]);
			const dots = screen.getAllByLabelText('not yet verified');
			expect(dots).toHaveLength(1);
			expect(screen.getByText('a.mkv').closest('tr')!.contains(dots[0])).toBe(true);
		});

		it('flips a file verified flag in place on refresh', async () => {
			vi.useFakeTimers();
			try {
				await openDrawer([
					{ name: 'a.mkv', bytes: 1000, bytes_downloaded: 0, verified: false, state: 'queued' }
				]);
				expect(screen.getAllByLabelText('not yet verified')).toHaveLength(1);
				const before = screen.getByText('a.mkv').closest('tr');

				vi.mocked(fetchQueueJobDetail).mockResolvedValue({
					status: true,
					queue: {
						slots: [
							{
								...baseSlot,
								files: [
									{
										name: 'a.mkv',
										bytes: 1000,
										bytes_downloaded: 0,
										verified: true,
										state: 'queued'
									}
								]
							}
						]
					}
				} as unknown as QueueResponse);
				capturedWSHandler!({ event: 'queue_updated' });
				await vi.advanceTimersByTimeAsync(2500);
				await vi.waitFor(() => expect(screen.queryByLabelText('not yet verified')).toBeNull());
				expect(screen.getByText('a.mkv').closest('tr')).toBe(before);
			} finally {
				vi.useRealTimers();
			}
		});
	});

	describe('active article count badge', () => {
		it('appends in-flight article count on Downloading badge', () => {
			render(QueueRow, {
				slot: {
					...baseSlot,
					status: 'Downloading',
					current_stage: 'download',
					in_flight_articles: 12
				},
				onremove: () => {}
			});
			const badge = screen.getByText('Downloading · 12');
			expect(badge).toBeInTheDocument();
			expect(badge).toHaveAttribute('title', '12 articles in flight');
		});

		it('uses singular tooltip when 1 article is in flight', () => {
			render(QueueRow, {
				slot: {
					...baseSlot,
					status: 'Downloading',
					current_stage: 'download',
					in_flight_articles: 1
				},
				onremove: () => {}
			});
			const badge = screen.getByText('Downloading · 1');
			expect(badge).toHaveAttribute('title', '1 article in flight');
		});

		it('appends in-flight article count on Fetching (par2 re-fetch) badge', () => {
			render(QueueRow, {
				slot: { ...baseSlot, status: 'Fetching', current_stage: 'download', in_flight_articles: 4 },
				onremove: () => {}
			});
			expect(screen.getByText('Fetching · 4')).toBeInTheDocument();
		});

		it('omits count when in_flight_articles is 0', () => {
			render(QueueRow, {
				slot: {
					...baseSlot,
					status: 'Downloading',
					current_stage: 'download',
					in_flight_articles: 0
				},
				onremove: () => {}
			});
			const badge = screen.getByText('Downloading');
			expect(badge).toBeInTheDocument();
			expect(badge).not.toHaveAttribute('title');
		});

		it('omits count for non-download stages like Queued or Paused', () => {
			render(QueueRow, {
				slot: {
					...baseSlot,
					status: 'Queued',
					current_stage: 'queued',
					in_flight_articles: 0,
					current_file: 'part01.rar',
					eta_seconds: 0
				},
				onremove: () => {}
			});
			expect(screen.getByText('Queued')).toBeInTheDocument();
			expect(screen.queryByText(/↓ part01\.rar/)).toBeNull();

			render(QueueRow, {
				slot: {
					...baseSlot,
					status: 'Paused',
					current_stage: 'paused',
					in_flight_articles: 3
				},
				onremove: () => {}
			});
			const pausedBadge = screen.getByText('Paused');
			expect(pausedBadge).toBeInTheDocument();
			expect(pausedBadge).not.toHaveAttribute('title');
		});

		it('shows Articles Left in the drawer for a Queued slot while hiding ETA and Current File', async () => {
			vi.mocked(fetchQueueJobDetail).mockResolvedValue({
				status: true,
				queue: { slots: [{ ...baseSlot, files: [] }] }
			} as unknown as QueueResponse);
			const { container } = render(QueueRow, {
				slot: {
					...baseSlot,
					status: 'Queued',
					current_stage: 'queued',
					articles_remaining: 42,
					in_flight_articles: 0,
					eta_seconds: 60,
					current_file: 'part01.rar'
				},
				onremove: () => {}
			});

			const row = container.querySelector('tr[class*="cursor-pointer"]') as HTMLElement;
			await fireEvent.click(row);

			expect(screen.getByText('Articles Left')).toBeInTheDocument();
			expect(screen.getByText('42')).toBeInTheDocument();
			expect(screen.queryByText('ETA')).toBeNull();
			expect(screen.queryByText('Current File')).toBeNull();
		});

		it('hides Articles Left in the drawer while progress is unverified', async () => {
			vi.mocked(fetchQueueJobDetail).mockResolvedValue({
				status: true,
				queue: { slots: [{ ...baseSlot, files: [] }] }
			} as unknown as QueueResponse);
			const { container } = render(QueueRow, {
				slot: {
					...baseSlot,
					status: 'Paused',
					user_paused: true,
					progress_verified: false,
					articles_remaining: 42
				},
				onremove: () => {}
			});

			const row = container.querySelector('tr[class*="cursor-pointer"]') as HTMLElement;
			await fireEvent.click(row);

			expect(screen.queryByText('Articles Left')).toBeNull();
		});
	});
});
