import { describe, it, expect, vi, beforeEach } from 'vitest';
import {
	fetchJSON,
	fetchQueue,
	fetchHistory,
	fetchVersion,
	fetchWarnings,
	fetchScripts,
	fetchCategories,
	setConfig,
	postAction,
	uploadNzb,
	fetchStatusOverview,
	fetchCheckUpdate
} from './api';

// Mock global fetch
const mockFetch = vi.fn<(input: string, init?: RequestInit) => Promise<Response>>();
globalThis.fetch = mockFetch as unknown as typeof fetch;

function mockOk(data: unknown) {
	mockFetch.mockResolvedValue({
		ok: true,
		status: 200,
		statusText: 'OK',
		json: () => Promise.resolve(data)
	} as Response);
}

function mockError(status: number, statusText: string, body?: unknown) {
	mockFetch.mockResolvedValue({
		ok: false,
		status,
		statusText,
		json: () => (body ? Promise.resolve(body) : Promise.reject(new Error('no body')))
	} as Response);
}

describe('API Wrappers', () => {
	beforeEach(() => {
		mockFetch.mockReset();
	});

	// ── fetchJSON ──────────────────────────────────────────

	describe('fetchJSON', () => {
		it('returns parsed JSON on success', async () => {
			mockOk({ version: '1.0.0' });
			const result = await fetchJSON('/api?mode=version&output=json');
			expect(result).toEqual({ version: '1.0.0' });
		});

		it('throws on HTTP 500 with status text', async () => {
			mockError(500, 'Internal Server Error', {});
			await expect(fetchJSON('/api?mode=version')).rejects.toThrow(
				'API 500: Internal Server Error'
			);
		});

		it('extracts error field from JSON error body', async () => {
			mockError(400, 'Bad Request', { error: 'missing mode parameter' });
			await expect(fetchJSON('/api')).rejects.toThrow('missing mode parameter');
		});

		it('falls back to status text when error body has no error field', async () => {
			mockError(404, 'Not Found', { message: 'not helpful' });
			await expect(fetchJSON('/api?mode=nope')).rejects.toThrow('API 404: Not Found');
		});

		it('passes redirect: manual and Accept: application/json to fetch', async () => {
			mockOk({ version: '1.0.0' });
			await fetchJSON('/api?mode=version&output=json');
			const [, opts] = mockFetch.mock.calls[0];
			expect(opts?.redirect).toBe('manual');
			expect(new Headers(opts?.headers).get('Accept')).toBe('application/json');
		});

		it('suppresses rejection and triggers auth-expired state on opaqueredirect', async () => {
			const { isAuthExpired, resetConnectionStoreForTest } =
				await import('./stores/connection.svelte');
			resetConnectionStoreForTest();
			mockFetch.mockResolvedValue({
				ok: false,
				status: 0,
				type: 'opaqueredirect'
			} as Response);

			let settled = false;
			fetchJSON('/api?mode=queue&output=json').then(
				() => {
					settled = true;
				},
				() => {
					settled = true;
				}
			);
			await Promise.resolve();
			await Promise.resolve();

			expect(isAuthExpired()).toBe(true);
			expect(settled).toBe(false);
			resetConnectionStoreForTest();
		});

		it('suppresses rejection and triggers auth-expired state on 200 text/html', async () => {
			const { isAuthExpired, resetConnectionStoreForTest } =
				await import('./stores/connection.svelte');
			resetConnectionStoreForTest();
			mockFetch.mockResolvedValue({
				ok: true,
				status: 200,
				type: 'basic',
				headers: new Headers({ 'Content-Type': 'text/html; charset=utf-8' })
			} as Response);

			let settled = false;
			fetchJSON('/api?mode=queue&output=json').then(
				() => {
					settled = true;
				},
				() => {
					settled = true;
				}
			);
			await Promise.resolve();
			await Promise.resolve();

			expect(isAuthExpired()).toBe(true);
			expect(settled).toBe(false);
			resetConnectionStoreForTest();
		});
	});

	// ── fetchQueue ─────────────────────────────────────────

	describe('fetchQueue', () => {
		beforeEach(() => mockOk({ status: true, queue: { slots: [] } }));

		it('constructs URL with pagination', async () => {
			await fetchQueue(10, 10);
			const url = new URL(mockFetch.mock.calls[0][0], 'http://localhost');
			expect(url.searchParams.get('mode')).toBe('queue');
			expect(url.searchParams.get('start')).toBe('10');
			expect(url.searchParams.get('limit')).toBe('10');
		});

		it('constructs URL with search', async () => {
			await fetchQueue(0, 10, { search: 'test' });
			const url = new URL(mockFetch.mock.calls[0][0], 'http://localhost');
			expect(url.searchParams.get('search')).toBe('test');
		});

		it('uses defaults for start and limit', async () => {
			await fetchQueue();
			const url = new URL(mockFetch.mock.calls[0][0], 'http://localhost');
			expect(url.searchParams.get('start')).toBe('0');
			expect(url.searchParams.get('limit')).toBe('10');
		});
	});

	// ── fetchHistory ──────────────────────────────────────

	describe('fetchHistory', () => {
		beforeEach(() => mockOk({ status: true, history: { slots: [] } }));

		it('constructs URL with pagination and filters', async () => {
			await fetchHistory(20, 10, { status: 'Failed', search: 'my-job' });
			const url = new URL(mockFetch.mock.calls[0][0], 'http://localhost');
			expect(url.searchParams.get('mode')).toBe('history');
			expect(url.searchParams.get('start')).toBe('20');
			expect(url.searchParams.get('limit')).toBe('10');
			expect(url.searchParams.get('status')).toBe('Failed');
			expect(url.searchParams.get('search')).toBe('my-job');
		});
	});

	// ── fetchVersion ──────────────────────────────────────

	describe('fetchVersion', () => {
		it('returns version response', async () => {
			mockOk({ status: true, version: '4.3.0' });
			const result = await fetchVersion();
			expect(result).toEqual({ status: true, version: '4.3.0' });
		});

		it('sends mode=version', async () => {
			mockOk({ status: true, version: '4.3.0' });
			await fetchVersion();
			const url = new URL(mockFetch.mock.calls[0][0], 'http://localhost');
			expect(url.searchParams.get('mode')).toBe('version');
		});
	});

	// ── fetchWarnings ─────────────────────────────────────

	describe('fetchWarnings', () => {
		it('returns warnings array', async () => {
			mockOk({ status: true, warnings: ['disk full', 'slow'] });
			const result = await fetchWarnings();
			expect(result.warnings).toEqual(['disk full', 'slow']);
		});

		it('sends mode=warnings', async () => {
			mockOk({ status: true, warnings: [] });
			await fetchWarnings();
			const url = new URL(mockFetch.mock.calls[0][0], 'http://localhost');
			expect(url.searchParams.get('mode')).toBe('warnings');
		});
	});

	// ── fetchScripts ──────────────────────────────────────

	describe('fetchScripts', () => {
		it('unwraps scripts from nested response', async () => {
			mockOk({ scripts: ['cleanup.sh', 'notify.sh'] });
			const result = await fetchScripts();
			expect(result).toEqual(['cleanup.sh', 'notify.sh']);
		});

		it('sends mode=get_scripts', async () => {
			mockOk({ scripts: [] });
			await fetchScripts();
			const url = new URL(mockFetch.mock.calls[0][0], 'http://localhost');
			expect(url.searchParams.get('mode')).toBe('get_scripts');
		});
	});

	// ── fetchCategories ───────────────────────────────────

	describe('fetchCategories', () => {
		it('unwraps categories from nested response', async () => {
			mockOk({ categories: ['*', 'TV', 'Movies'] });
			const result = await fetchCategories();
			expect(result).toEqual(['*', 'TV', 'Movies']);
		});

		it('sends mode=get_cats', async () => {
			mockOk({ categories: [] });
			await fetchCategories();
			const url = new URL(mockFetch.mock.calls[0][0], 'http://localhost');
			expect(url.searchParams.get('mode')).toBe('get_cats');
		});
	});

	// ── setConfig ─────────────────────────────────────────

	describe('setConfig', () => {
		it('sends POST with mode in URL and data in FormData', async () => {
			mockOk({ status: true });
			await setConfig('general', 'host', '0.0.0.0');

			expect(mockFetch).toHaveBeenCalledTimes(1);
			const [url, opts] = mockFetch.mock.calls[0];
			// mode must be in the URL query string for the backend router
			const parsed = new URL(url, 'http://localhost');
			expect(parsed.searchParams.get('mode')).toBe('set_config');
			expect(opts?.method).toBe('POST');

			const body = opts?.body as FormData;
			expect(body.get('mode')).toBeNull();
			expect(body.get('section')).toBe('general');
			expect(body.get('keyword')).toBe('host');
			expect(body.get('value')).toBe('0.0.0.0');
		});

		it('converts boolean value to string', async () => {
			mockOk({ status: true });
			await setConfig('downloads', 'top_only', true);

			const body = mockFetch.mock.calls[0][1]?.body as FormData;
			expect(body.get('value')).toBe('true');
		});

		it('converts numeric value to string', async () => {
			mockOk({ status: true });
			await setConfig('general', 'port', 4289);

			const body = mockFetch.mock.calls[0][1]?.body as FormData;
			expect(body.get('value')).toBe('4289');
		});

		it('throws on non-ok response', async () => {
			mockError(500, 'Internal Server Error');
			await expect(setConfig('general', 'host', '0.0.0.0')).rejects.toThrow(
				'Set Config 500: Internal Server Error'
			);
		});
	});

	// ── postAction ────────────────────────────────────────

	describe('postAction', () => {
		it('sends POST with mode and params', async () => {
			mockOk({ status: true });
			await postAction('pause');

			expect(mockFetch).toHaveBeenCalledTimes(1);
			const [url, opts] = mockFetch.mock.calls[0];
			const parsed = new URL(url, 'http://localhost');
			expect(parsed.searchParams.get('mode')).toBe('pause');
			expect(parsed.searchParams.get('output')).toBe('json');
			expect(opts?.method).toBe('POST');
		});

		it('includes additional params', async () => {
			mockOk({ status: true });
			await postAction('queue', { name: 'delete', value: 'abc123' });

			const [url, opts] = mockFetch.mock.calls[0];
			const parsed = new URL(url, 'http://localhost');
			expect(parsed.searchParams.get('mode')).toBe('queue');
			expect(parsed.searchParams.get('name')).toBe('delete');
			expect(parsed.searchParams.get('value')).toBe('abc123');
			expect(opts?.method).toBe('POST');
		});
	});

	// ── uploadNzb ─────────────────────────────────────────

	describe('uploadNzb', () => {
		it('sends POST with mode in URL and file in FormData', async () => {
			mockOk({ status: true });
			const file = new File(['<nzb>test</nzb>'], 'test.nzb', {
				type: 'application/x-nzb'
			});

			await uploadNzb(file);

			expect(mockFetch).toHaveBeenCalledTimes(1);
			const [url, opts] = mockFetch.mock.calls[0];
			// mode must be in the URL query string for the backend router
			const parsed = new URL(url, 'http://localhost');
			expect(parsed.searchParams.get('mode')).toBe('addfile');
			expect(opts?.method).toBe('POST');

			const body = opts?.body as FormData;
			expect(body.get('mode')).toBeNull();
			expect(body.get('nzbfile')).toBeInstanceOf(File);
		});

		it('throws on non-ok response', async () => {
			mockError(413, 'Payload Too Large');
			const file = new File(['big'], 'big.nzb');

			await expect(uploadNzb(file)).rejects.toThrow('Upload 413: Payload Too Large');
		});

		it('extracts error field from JSON error body on upload failure', async () => {
			mockError(400, 'Bad Request', { status: false, error: 'parse NZB: bad' });
			const file = new File(['bad'], 'bad.nzb');

			await expect(uploadNzb(file)).rejects.toThrow('parse NZB: bad');
		});
	});

	// ── fetchStatusOverview ───────────────────────────────

	describe('fetchStatusOverview', () => {
		it('sends mode=status_overview', async () => {
			mockOk({
				status: true,
				general: {
					version: '1.0.0',
					commit: 'abc123',
					build_date: '2026-01-01',
					go_version: 'go1.26.4',
					uptime_seconds: 3661,
					hostname: 'host',
					local_ip: '192.168.1.1',
					config_path: '/etc/gonzbd.yaml',
					download_dir: '/downloads',
					complete_dir: '/complete',
					admin_dir: '/admin',
					script_dir: '/scripts',
					log_dir: '/logs',
					par2: { path: '/usr/bin/par2', version: '0.8.1' },
					unrar: { path: '/usr/bin/unrar', version: '6.2' },
					sevenzip: { path: '/usr/bin/7z', version: '21.07' }
				},
				system: {
					os: 'linux',
					arch: 'amd64',
					download_dir_free_bytes: 2048,
					min_free_space_bytes: 512
				}
			});

			const result = await fetchStatusOverview();

			const url = new URL(mockFetch.mock.calls[0][0], 'http://localhost');
			expect(url.searchParams.get('mode')).toBe('status_overview');
			expect(result.general.hostname).toBe('host');
			expect(result.system.os).toBe('linux');
		});
	});

	// ── fetchCheckUpdate ──────────────────────────────────

	describe('fetchCheckUpdate', () => {
		it('sends mode=status&name=check_update', async () => {
			mockOk({ status: true, result: { status: 'up_to_date' } });

			const result = await fetchCheckUpdate();

			const url = new URL(mockFetch.mock.calls[0][0], 'http://localhost');
			expect(url.searchParams.get('mode')).toBe('status');
			expect(url.searchParams.get('name')).toBe('check_update');
			expect(result.result.status).toBe('up_to_date');
		});

		it('propagates update_available with latest_version', async () => {
			mockOk({
				status: true,
				result: { status: 'update_available', latest_version: 'v2.0.0' }
			});

			const result = await fetchCheckUpdate();

			expect(result.result.status).toBe('update_available');
			expect(result.result.latest_version).toBe('v2.0.0');
		});

		it('rejects on a server error, letting callers fall back to unknown', async () => {
			mockError(500, 'Internal Server Error');

			await expect(fetchCheckUpdate()).rejects.toThrow();
		});
	});
});
