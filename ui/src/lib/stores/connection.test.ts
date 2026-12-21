import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

// Stub window.location to capture reload calls
const mockLocation = {
	href: 'http://localhost/app',
	origin: 'http://localhost',
	pathname: '/app',
	searchParams: new URLSearchParams(),
	reload: vi.fn()
};

Object.defineProperty(window, 'location', {
	value: mockLocation,
	writable: true,
	configurable: true
});

// Stub fetch
const mockFetch = vi.fn<typeof fetch>();
vi.stubGlobal('fetch', mockFetch);

// Import the store under test
import {
	isConnected,
	isAuthExpired,
	isAuthReloadSuppressed,
	getLastError,
	getNextRetryAt,
	isProbing,
	reportFailure,
	reportDisconnect,
	reportAuthExpired,
	reportSuccess,
	retryNow,
	onReconnected,
	onAuthExpired,
	resetConnectionStoreForTest
} from './connection.svelte';

describe('ConnectionStore', () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.clearAllMocks();
		mockFetch.mockReset();
		window.sessionStorage.clear();

		// Reset location mockup
		mockLocation.href = 'http://localhost/app';
		mockLocation.reload.mockReset();

		// Restore to clean/success state before each test
		resetConnectionStoreForTest();
	});

	afterEach(() => {
		vi.useRealTimers();
	});

	it('should initialize with connected state', () => {
		expect(isConnected()).toBe(true);
		expect(isAuthExpired()).toBe(false);
		expect(getLastError()).toBeNull();
		expect(getNextRetryAt()).toBeNull();
		expect(isProbing()).toBe(false);
	});

	it('should require two failures to transition to disconnected', () => {
		reportFailure('first error');
		// Should still be connected
		expect(isConnected()).toBe(true);
		expect(getLastError()).toBe('first error');

		reportFailure('second error');
		// Should now be disconnected
		expect(isConnected()).toBe(false);
		expect(getLastError()).toBe('second error');
	});

	it('should disconnect immediately on websocket disconnect', () => {
		reportDisconnect('socket closed');
		expect(isConnected()).toBe(false);
		expect(getLastError()).toBe('socket closed');
	});

	it('should clear errors and reset on success', () => {
		reportDisconnect('socket closed');
		expect(isConnected()).toBe(false);

		reportSuccess();
		expect(isConnected()).toBe(true);
		expect(getLastError()).toBeNull();
	});

	it('should trigger registered onReconnected callbacks upon reconnection', () => {
		const callback = vi.fn();
		const unsubscribe = onReconnected(callback);

		// Disconnect first
		reportDisconnect('socket closed');
		expect(callback).not.toHaveBeenCalled();

		// Reconnect
		reportSuccess();
		expect(callback).toHaveBeenCalledTimes(1);

		// Disconnect and reconnect again
		reportDisconnect('socket closed');
		reportSuccess();
		expect(callback).toHaveBeenCalledTimes(2);

		// Unsubscribe and verify no more calls
		unsubscribe();
		reportDisconnect('socket closed');
		reportSuccess();
		expect(callback).toHaveBeenCalledTimes(2);
	});

	it('should set authExpired and disconnect on reportAuthExpired', () => {
		reportAuthExpired();
		expect(isConnected()).toBe(false);
		expect(isAuthExpired()).toBe(true);
		expect(getLastError()).toBe('Authentication expired');
	});

	it('should schedule exponential backoff health probes when disconnected', async () => {
		// Mock a failing fetch
		mockFetch.mockRejectedValue(new Error('Network error'));

		reportDisconnect('socket closed');
		expect(isConnected()).toBe(false);
		expect(getNextRetryAt()).not.toBeNull();

		const initialRetryAt = getNextRetryAt()!;
		expect(initialRetryAt).toBeGreaterThan(Date.now());

		// Advance timers to trigger the first probe
		await vi.runOnlyPendingTimersAsync();

		expect(mockFetch).toHaveBeenCalledTimes(1);
		const [probeUrl, probeOpts] = mockFetch.mock.calls[0];
		expect(probeUrl).toBe('/api?mode=version&output=json');
		expect(probeOpts?.redirect).toBe('manual');
		expect(new Headers(probeOpts?.headers).get('Accept')).toBe('application/json');

		// Still disconnected, so next probe should be scheduled (with exponential backoff)
		expect(isConnected()).toBe(false);
		expect(getNextRetryAt()).not.toBeNull();
		expect(getNextRetryAt()!).toBeGreaterThan(initialRetryAt);
	});

	it('should reconnect on successful health probe', async () => {
		// Mock a successful fetch
		mockFetch.mockResolvedValue({
			ok: true,
			status: 200,
			type: 'basic',
			url: 'http://localhost/api?mode=version&output=json'
		} as Response);

		const callback = vi.fn();
		onReconnected(callback);

		reportDisconnect('socket closed');
		expect(isConnected()).toBe(false);

		// Advance timers to trigger probe
		await vi.runOnlyPendingTimersAsync();

		expect(isConnected()).toBe(true);
		expect(callback).toHaveBeenCalled();
	});

	it('should trigger authExpired and navigate to current URL on opaqueredirect during probe', async () => {
		mockFetch.mockResolvedValue({
			ok: false,
			status: 0,
			type: 'opaqueredirect'
		} as Response);

		const authCb = vi.fn();
		const unsub = onAuthExpired(authCb);

		reportDisconnect('socket closed');
		expect(isConnected()).toBe(false);

		// Trigger probe
		await vi.runOnlyPendingTimersAsync();

		expect(isAuthExpired()).toBe(true);
		expect(isConnected()).toBe(false);
		expect(isProbing()).toBe(false);
		expect(authCb).toHaveBeenCalledTimes(1);

		// Navigation happens after 1.5s banner delay
		expect(mockLocation.reload).not.toHaveBeenCalled();
		await vi.advanceTimersByTimeAsync(1500);
		expect(mockLocation.reload).toHaveBeenCalledTimes(1);

		unsub();
	});

	it('should trigger authExpired and reload on 401 during probe', async () => {
		mockFetch.mockResolvedValue({
			ok: false,
			status: 401,
			type: 'basic'
		} as Response);

		reportDisconnect('socket closed');
		await vi.runOnlyPendingTimersAsync();

		expect(isAuthExpired()).toBe(true);
		await vi.advanceTimersByTimeAsync(1500);
		expect(mockLocation.reload).toHaveBeenCalledTimes(1);
	});

	it('should reload immediately when reportAuthExpired({ immediate: true }) is called', () => {
		reportAuthExpired({ immediate: true });
		expect(isAuthExpired()).toBe(true);
		expect(mockLocation.reload).toHaveBeenCalledTimes(1);
	});

	it('should be idempotent when reportAuthExpired is called multiple times', async () => {
		const authCb = vi.fn();
		const unsub = onAuthExpired(authCb);

		reportAuthExpired();
		reportAuthExpired();

		expect(authCb).toHaveBeenCalledTimes(1);
		await vi.advanceTimersByTimeAsync(1500);
		expect(mockLocation.reload).toHaveBeenCalledTimes(1);

		unsub();
	});

	it('should ignore late reportSuccess calls once authExpired is set', async () => {
		const reconnectCb = vi.fn();
		const unsub = onReconnected(reconnectCb);

		reportAuthExpired();
		// A slow pre-expiry 200 or open-endpoint probe must not undo expiry
		reportSuccess();

		expect(isAuthExpired()).toBe(true);
		expect(isConnected()).toBe(false);
		expect(reconnectCb).not.toHaveBeenCalled();
		expect(window.sessionStorage.getItem('gonzbd_auth_reload_at')).not.toBeNull();

		await vi.advanceTimersByTimeAsync(1500);
		expect(mockLocation.reload).toHaveBeenCalledTimes(1);

		unsub();
	});

	it('should suppress auto-reload when already reloaded within cooldown window', async () => {
		// Simulate a recent auth reload 5 seconds ago
		window.sessionStorage.setItem('gonzbd_auth_reload_at', String(Date.now() - 5000));

		reportAuthExpired();

		expect(isAuthExpired()).toBe(true);
		expect(isAuthReloadSuppressed()).toBe(true);

		await vi.advanceTimersByTimeAsync(60000);
		expect(mockLocation.reload).not.toHaveBeenCalled();
	});

	it('should ignore late reportFailure and reportDisconnect calls once authExpired is set', () => {
		reportAuthExpired();
		reportFailure('late fetch error');
		reportDisconnect('late ws close');

		expect(isAuthExpired()).toBe(true);
		expect(getLastError()).toBe('Authentication expired');
		expect(getNextRetryAt()).toBeNull();
	});

	it('should cancel pending timers and probe immediately when retryNow is called', () => {
		mockFetch.mockResolvedValue({
			ok: true,
			url: 'http://localhost/api?mode=version&output=json'
		} as Response);

		reportDisconnect('socket closed');
		expect(getNextRetryAt()).not.toBeNull();

		retryNow();

		// Probing starts synchronously on call
		expect(isProbing()).toBe(true);
		expect(getNextRetryAt()).toBeNull();
	});
});
