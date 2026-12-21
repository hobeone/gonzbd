/**
 * ConnectionStore — centralized backend connectivity tracker.
 *
 * Owns all reconnection logic: when any store (queue, history, warnings)
 * or the WebSocket reports a failure, ConnectionStore tracks the state,
 * runs a lightweight health probe with exponential backoff, and signals
 * all consumers when connectivity is restored.
 *
 * Design:
 *  - HTTP failures: 2 consecutive → "disconnected" (avoids flashing on a single dropped request)
 *  - WebSocket close: immediate "disconnected" (authoritative signal)
 *  - Backoff: 1s → 2s → 4s → 8s → 16s → 32s → 60s (cap) with ±20% jitter
 *  - On reconnect: fires all registered onReconnected callbacks
 */
import { apiFetchOptions, isAuthExpiredResponse } from '#lib/utils.js';

const MIN_DELAY = 1000;
const MAX_DELAY = 60000;
const JITTER = 0.2;
const FAILURE_THRESHOLD = 2;
const AUTH_RELOAD_STORAGE_KEY = 'gonzbd_auth_reload_at';
const AUTH_RELOAD_COOLDOWN_MS = 15000;
const AUTH_RELOAD_DELAY_MS = 1500;
const PROBE_URL = '/api?mode=version&output=json';

type ReconnectCallback = () => void;
type AuthExpiredCallback = () => void;

class ConnectionStore {
	#connected = $state(true);
	#authExpired = $state(false);
	#authReloadSuppressed = $state(false);
	#retryCount = $state(0);
	#lastError = $state<string | null>(null);
	#nextRetryAt = $state<number | null>(null); // timestamp (Date.now() + delay)
	#probing = $state(false);

	#retryTimer: ReturnType<typeof setTimeout> | null = null;
	#authReloadTimer: ReturnType<typeof setTimeout> | null = null;
	#consecutiveFailures = 0;
	#callbacks = new Set<ReconnectCallback>();
	#authExpiredCallbacks = new Set<AuthExpiredCallback>();

	get connected() {
		return this.#connected;
	}
	get authExpired() {
		return this.#authExpired;
	}
	get authReloadSuppressed() {
		return this.#authReloadSuppressed;
	}
	get retryCount() {
		return this.#retryCount;
	}
	get lastError() {
		return this.#lastError;
	}
	get nextRetryAt() {
		return this.#nextRetryAt;
	}
	get probing() {
		return this.#probing;
	}

	constructor() {
		if (typeof window !== 'undefined') {
			document.addEventListener('visibilitychange', () => {
				if (document.visibilityState === 'visible') {
					if (!this.#connected && !this.#authExpired) {
						this.retryNow();
					} else if (this.#connected) {
						void this.#checkSession();
					}
				}
			});

			setInterval(
				() => {
					if (document.visibilityState === 'visible' && this.#connected) {
						void this.#checkSession();
					}
				},
				5 * 60 * 1000
			);
		}
	}

	reportAuthExpired(options?: { immediate?: boolean }): void {
		if (this.#authExpired) return;
		this.#authExpired = true;
		this.#connected = false;
		this.#lastError = 'Authentication expired';
		this.#consecutiveFailures = FAILURE_THRESHOLD;
		this.#probing = false;
		this.#nextRetryAt = null;
		this.#clearTimer();
		this.#fireAuthExpired();

		if (this.#recentlyReloadedForAuth()) {
			this.#authReloadSuppressed = true;
			return;
		}
		this.#markAuthReload();

		const navigate = () => {
			this.#authReloadTimer = null;
			window.location.reload();
		};
		if (options?.immediate) {
			navigate();
		} else {
			this.#authReloadTimer = setTimeout(navigate, AUTH_RELOAD_DELAY_MS);
		}
	}

	/**
	 * Called by any store when an HTTP fetch fails.
	 * Uses a threshold (2 failures) to avoid flashing on transient errors.
	 */
	reportFailure(error: string): void {
		if (this.#authExpired) return;
		this.#consecutiveFailures++;
		this.#lastError = error;

		if (this.#consecutiveFailures >= FAILURE_THRESHOLD && this.#connected) {
			this.#connected = false;
			this.#startBackoff();
		}
	}

	/**
	 * Called when the WebSocket closes. This is an authoritative signal
	 * that the backend is unreachable — bypasses the failure threshold
	 * and immediately shows the overlay.
	 */
	reportDisconnect(error: string): void {
		if (this.#authExpired) return;
		this.#lastError = error;
		this.#consecutiveFailures = FAILURE_THRESHOLD;
		if (this.#connected) {
			this.#connected = false;
			this.#startBackoff();
		}
	}

	/**
	 * Called by any store when an HTTP fetch or WS connection succeeds.
	 * Ignored once authExpired is set — expiry is terminal until the page
	 * reloads so a late in-flight 200 or open-endpoint probe cannot cancel
	 * the redirect or erase the reload-loop cooldown marker.
	 */
	reportSuccess(): void {
		if (this.#authExpired) return;
		if (!this.#connected) {
			this.#connected = true;
			this.#fireReconnected();
		}
		this.#consecutiveFailures = 0;
		this.#retryCount = 0;
		this.#lastError = null;
		this.#nextRetryAt = null;
		this.#clearTimer();
		this.#clearAuthReloadMarker();
	}

	/**
	 * Reset store state for unit tests. Not called in production code.
	 */
	resetForTest(): void {
		this.#connected = true;
		this.#authExpired = false;
		this.#authReloadSuppressed = false;
		this.#consecutiveFailures = 0;
		this.#retryCount = 0;
		this.#lastError = null;
		this.#nextRetryAt = null;
		this.#probing = false;
		this.#clearTimer();
		this.#clearAuthReloadTimer();
		this.#clearAuthReloadMarker();
	}

	/**
	 * Manually trigger an immediate reconnection attempt (e.g. "Retry Now" button).
	 */
	retryNow(): void {
		this.#clearTimer();
		void this.#probe();
	}

	/**
	 * Register a callback to be fired when connectivity is restored.
	 * Returns an unsubscribe function.
	 */
	onReconnected(callback: ReconnectCallback): () => void {
		this.#callbacks.add(callback);
		return () => {
			this.#callbacks.delete(callback);
		};
	}

	/**
	 * Register a callback to be fired when authentication expires.
	 * Returns an unsubscribe function.
	 */
	onAuthExpired(callback: AuthExpiredCallback): () => void {
		this.#authExpiredCallbacks.add(callback);
		return () => {
			this.#authExpiredCallbacks.delete(callback);
		};
	}

	#startBackoff(): void {
		if (this.#retryTimer) return; // already scheduled
		this.#scheduleProbe();
	}

	#scheduleProbe(): void {
		const baseDelay = Math.min(MIN_DELAY * Math.pow(2, this.#retryCount), MAX_DELAY);
		const jitter = baseDelay * JITTER * (2 * Math.random() - 1); // ±20%
		const delay = Math.round(baseDelay + jitter);

		this.#nextRetryAt = Date.now() + delay;
		this.#retryTimer = setTimeout(() => {
			this.#retryTimer = null;
			void this.#probe();
		}, delay);
	}

	async #probe(): Promise<void> {
		this.#probing = true;
		this.#nextRetryAt = null;

		try {
			const res = await fetch(PROBE_URL, apiFetchOptions());

			if (isAuthExpiredResponse(res)) {
				this.#probing = false;
				this.reportAuthExpired();
				return;
			}

			if (res && res.ok) {
				this.#probing = false;
				this.reportSuccess();
				return;
			}
		} catch {
			// Network error — still disconnected
		}

		this.#probing = false;
		this.#retryCount++;
		// Still disconnected, schedule next probe
		if (!this.#connected && !this.#authExpired) {
			this.#scheduleProbe();
		}
	}

	#fireReconnected(): void {
		for (const cb of this.#callbacks) {
			try {
				cb();
			} catch (e) {
				console.error('onReconnected callback error:', e);
			}
		}
	}

	#fireAuthExpired(): void {
		for (const cb of this.#authExpiredCallbacks) {
			try {
				cb();
			} catch (e) {
				console.error('onAuthExpired callback error:', e);
			}
		}
	}

	async #checkSession(): Promise<void> {
		try {
			const res = await fetch(PROBE_URL, apiFetchOptions());
			if (isAuthExpiredResponse(res)) {
				this.reportAuthExpired({ immediate: true });
			}
		} catch {
			// Ignore network errors to avoid false disconnect triggers during transient blips
		}
	}

	#recentlyReloadedForAuth(): boolean {
		try {
			const raw = window.sessionStorage?.getItem(AUTH_RELOAD_STORAGE_KEY);
			if (!raw) return false;
			const ts = Number(raw);
			return Number.isFinite(ts) && Date.now() - ts < AUTH_RELOAD_COOLDOWN_MS;
		} catch {
			return false;
		}
	}

	#markAuthReload(): void {
		try {
			window.sessionStorage?.setItem(AUTH_RELOAD_STORAGE_KEY, String(Date.now()));
		} catch {
			// Ignore storage errors (private browsing / disabled storage)
		}
	}

	#clearAuthReloadMarker(): void {
		try {
			window.sessionStorage?.removeItem(AUTH_RELOAD_STORAGE_KEY);
		} catch {
			// Ignore storage errors
		}
	}

	#clearTimer(): void {
		if (this.#retryTimer) {
			clearTimeout(this.#retryTimer);
			this.#retryTimer = null;
		}
	}

	#clearAuthReloadTimer(): void {
		if (this.#authReloadTimer) {
			clearTimeout(this.#authReloadTimer);
			this.#authReloadTimer = null;
		}
	}
}

const store = new ConnectionStore();

export const isConnected = () => store.connected;
export const isAuthExpired = () => store.authExpired;
export const isAuthReloadSuppressed = () => store.authReloadSuppressed;
export const getLastError = () => store.lastError;
export const getNextRetryAt = () => store.nextRetryAt;
export const isProbing = () => store.probing;
export const reportFailure = (error: string) => store.reportFailure(error);
export const reportDisconnect = (error: string) => store.reportDisconnect(error);
export const reportAuthExpired = (options?: { immediate?: boolean }) =>
	store.reportAuthExpired(options);
export const reportSuccess = () => store.reportSuccess();
export const retryNow = () => store.retryNow();
export const onReconnected = (cb: () => void) => store.onReconnected(cb);
export const onAuthExpired = (cb: () => void) => store.onAuthExpired(cb);
export const resetConnectionStoreForTest = () => store.resetForTest();
